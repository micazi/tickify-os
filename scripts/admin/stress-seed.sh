#!/usr/bin/env bash
# Wipe the local Tickify database, start Tickify, then fill it with Notification, Decision and
# Progress Ticks (including child jobs). The script then updates, completes, fails and answers
# part of them so History has every state, and times every request it makes.
#
# Needs bash, curl, awk and sort. Works with the bash 3.2 that ships with macOS.
set -euo pipefail

project_dir=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)

usage() {
	cat <<'EOF'
Usage: ./scripts/admin/stress-seed.sh [options]

Clears the local database, starts Tickify with ./scripts/run.sh, seeds it and prints
request timings. Tickify must be stopped first, because the database is deleted.

Options:
  --env-file <path>     Env file to read (default: .env)
  --url <url>           Tickify base URL (default: http://HOST:PORT from the env file)
  --no-reset            Keep the database and seed the Tickify that is already running
  --yes                 Do not ask before deleting the database
  --stop                Stop the Tickify this script started when it finishes
  --tickers <n>         Tickers to create (default 5, max 8)
  --notifications <n>   Notification Ticks (default 240)
  --jobs <n>            Progress jobs (default 30; every third has 3 child steps)
  --updates <n>         Progress updates per job before it finishes (default 4)
  --decisions <n>       Decision Ticks (default 18)
  --parallel <n>        Concurrent workers for the write bursts (default 8)
  -h, --help            Show this help

Example:
  ./scripts/admin/stress-seed.sh --yes --notifications 1000 --parallel 16
EOF
}

env_file=''
base_url=''
reset=1
assume_yes=0
stop_after=0
n_tickers=5
n_notes=240
n_jobs=30
n_updates=4
n_decisions=18
parallel=8

need_value() { if [ $# -lt 2 ] || [ -z "$2" ]; then printf '%s needs a value.\n' "$1" >&2; exit 2; fi; }
need_number() { case "$2" in ''|*[!0-9]*) printf '%s needs a whole number.\n' "$1" >&2; exit 2 ;; esac; }

while [ $# -gt 0 ]; do
	case "$1" in
		-h|--help) usage; exit 0 ;;
		--env-file) need_value "$@"; env_file=$2; shift 2 ;;
		--url) need_value "$@"; base_url=${2%/}; shift 2 ;;
		--no-reset) reset=0; shift ;;
		--yes) assume_yes=1; shift ;;
		--stop) stop_after=1; shift ;;
		--tickers) need_value "$@"; need_number "$1" "$2"; n_tickers=$2; shift 2 ;;
		--notifications) need_value "$@"; need_number "$1" "$2"; n_notes=$2; shift 2 ;;
		--jobs) need_value "$@"; need_number "$1" "$2"; n_jobs=$2; shift 2 ;;
		--updates) need_value "$@"; need_number "$1" "$2"; n_updates=$2; shift 2 ;;
		--decisions) need_value "$@"; need_number "$1" "$2"; n_decisions=$2; shift 2 ;;
		--parallel) need_value "$@"; need_number "$1" "$2"; parallel=$2; shift 2 ;;
		*) printf 'Unknown option: %s\n' "$1" >&2; usage >&2; exit 2 ;;
	esac
done
[ "$n_tickers" -ge 1 ] || n_tickers=1
[ "$n_tickers" -le 8 ] || n_tickers=8
[ "$parallel" -ge 1 ] || parallel=1

for tool in curl awk sort sed; do
	command -v "$tool" >/dev/null 2>&1 || { printf 'Missing %s on PATH.\n' "$tool" >&2; exit 1; }
done

# --- Settings from the env file (values already in the environment win, like scripts/run.sh) ---
case "${env_file:-}" in
	'') env_file="$project_dir/.env" ;;
	/*) ;;
	*) env_file="$PWD/$env_file" ;;
esac
if [ ! -f "$env_file" ]; then
	printf 'Missing env file: %s (copy .env.example to .env first).\n' "$env_file" >&2
	exit 1
fi
env_value() {
	local key=$1 line value
	line=$(grep -E "^[[:space:]]*(export[[:space:]]+)?$key[[:space:]]*=" "$env_file" | tail -n 1 || true)
	value=${line#*=}
	value=$(printf '%s' "$value" | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//' -e 's/\r$//')
	case "$value" in
		\"*\") value=${value#\"}; value=${value%\"} ;;
		\'*\') value=${value#\'}; value=${value%\'} ;;
	esac
	printf '%s' "$value"
}
HOST=${HOST:-$(env_value HOST)}
PORT=${PORT:-$(env_value PORT)}
DATA_DIR=${DATA_DIR:-$(env_value DATA_DIR)}
ADMIN_USER=${ADMIN_USER:-$(env_value ADMIN_USER)}
ADMIN_PASSWORD=${ADMIN_PASSWORD:-$(env_value ADMIN_PASSWORD)}
HOST=${HOST:-127.0.0.1}
PORT=${PORT:-8080}
DATA_DIR=${DATA_DIR:-./.local/data}
case "$HOST" in 0.0.0.0|'::'|'[::]') HOST=127.0.0.1 ;; esac
[ -n "$base_url" ] || base_url="http://$HOST:$PORT"
case "$DATA_DIR" in /*) ;; *) DATA_DIR="$project_dir/${DATA_DIR#./}" ;; esac
if [ -z "$ADMIN_USER" ] || [ -z "$ADMIN_PASSWORD" ]; then
	printf 'ADMIN_USER and ADMIN_PASSWORD must be set in %s.\n' "$env_file" >&2
	exit 1
fi

work=$(mktemp -d "${TMPDIR:-/tmp}/tickify-stress.XXXXXX")
jar="$work/cookies"
timings="$work/timings"
: > "$timings"
server_pid=''
cleanup() {
	if [ "$stop_after" -eq 1 ] && [ -n "$server_pid" ]; then kill "$server_pid" 2>/dev/null || true; fi
	rm -rf "$work"
}
trap cleanup EXIT

say() { printf '%s\n' "$*"; }
step() { printf '\n== %s\n' "$*"; }
now_ms() { if date +%s%N 2>/dev/null | grep -qv N; then echo $(( $(date +%s%N) / 1000000 )); else echo $(( $(date +%s) * 1000 )); fi; }
iso_in() {
	local at=$(( $(date +%s) + $1 ))
	if date -u -d "@0" >/dev/null 2>&1; then date -u -d "@$at" +%Y-%m-%dT%H:%M:%SZ; else date -u -r "$at" +%Y-%m-%dT%H:%M:%SZ; fi
}
is_up() { curl -s -o /dev/null -m 2 "$base_url/api/v1/appearance"; }

# req <label> <method> <path> <session|ticker key> [json] [body file]
# Records "label status seconds" and leaves the response body in the given file.
req() {
	local label=$1 method=$2 path=$3 auth=$4 body=${5:-} out=${6:-} result
	local scratch=0
	if [ -z "$out" ]; then out="$work/body.$label.$$.$RANDOM"; scratch=1; fi
	local args=(-s -o "$out" -w '%{http_code} %{time_total}' -X "$method" -H 'content-type: application/json' -m 30)
	if [ "$auth" = session ]; then args+=(-b "$jar" -c "$jar"); else args+=(-H "authorization: Bearer $auth"); fi
	if [ -n "$body" ]; then args+=(--data-binary "$body"); fi
	result=$(curl "${args[@]}" "$base_url$path" || echo "000 0")
	printf '%s %s\n' "$label" "$result" >> "$timings"
	case "$result" in 2*) [ "$scratch" -eq 0 ] || rm -f "$out"; return 0 ;; esac
	# Keep the first failing request and response per endpoint for the report.
	if [ ! -f "$work/error.$label" ]; then
		{ printf '%s %s -> %s\n%s\n' "$method" "$path" "${result%% *}" "$body"; [ "$out" = /dev/null ] || cat "$out" 2>/dev/null; } > "$work/error.$label" 2>/dev/null || true
	fi
	[ "$scratch" -eq 0 ] || rm -f "$out"
	return 1
}
# First "field":"value" in a response body. Top-level ids and keys come first in Tickify responses.
json_field() { grep -o "\"$1\":\"[^\"]*\"" "$2" | head -n 1 | sed -e "s/^\"$1\":\"//" -e 's/"$//'; }

# --- Reset ---
if [ "$reset" -eq 1 ]; then
	step "Reset"
	if is_up; then
		say "Tickify is running at $base_url. Stop it first so the database can be deleted,"
		say "or pass --no-reset to seed the running server without clearing it."
		exit 1
	fi
	say "This deletes the Tickify database in $DATA_DIR (tickify.db and its -wal and -shm files)."
	say "Tickers, Ticks, topics, devices, sessions, 2FA and branding are lost. The admin account is recreated from $(basename "$env_file")."
	if [ "$assume_yes" -ne 1 ]; then
		if [ ! -t 0 ]; then say "Pass --yes to confirm when not running in a terminal."; exit 1; fi
		printf 'Type "reset" to continue: '
		read -r answer
		[ "$answer" = reset ] || { say "Nothing deleted."; exit 1; }
	fi
	rm -f "$DATA_DIR/tickify.db" "$DATA_DIR/tickify.db-wal" "$DATA_DIR/tickify.db-shm"
	say "Database deleted."

	step "Start Tickify"
	mkdir -p "$project_dir/.local"
	server_log="$project_dir/.local/stress-seed-server.log"
	"$project_dir/scripts/run.sh" --no-vite --env-file "$env_file" > "$server_log" 2>&1 &
	server_pid=$!
	say "Building and starting (log: .local/stress-seed-server.log) ..."
	tries=0
	until is_up; do
		tries=$((tries + 1))
		if ! kill -0 "$server_pid" 2>/dev/null; then say "Tickify exited. Last log lines:"; tail -n 20 "$server_log"; exit 1; fi
		[ "$tries" -lt 240 ] || { say "Tickify did not answer at $base_url within 2 minutes."; exit 1; }
		sleep 0.5
	done
	say "Tickify is up at $base_url (pid $server_pid)."
else
	is_up || { say "Nothing answers at $base_url. Start Tickify or drop --no-reset."; exit 1; }
fi

started=$(now_ms)

# --- Sign in ---
step "Sign in"
if ! req "session.login" POST /api/v1/session session "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASSWORD\"}" "$work/login.json"; then
	say "Sign-in failed. Check ADMIN_USER and ADMIN_PASSWORD (2FA accounts are not supported)."
	cat "$work/login.json" 2>/dev/null; echo
	exit 1
fi
say "Signed in as $ADMIN_USER."

# --- Topics and Tickers ---
step "Topics and Tickers"
topics="deploys ci backups billing bench infra alerts growth"
for topic in $topics; do req "topics.create" POST /api/v1/topics session "{\"name\":\"$topic\"}" || true; done
run=$(date +%H%M%S)
ticker_names="Deploy bot|CI runner|Backup agent|Billing|Bench runner|Infra monitor|Growth tracker|Release manager"
keys=''
i=0
IFS='|'
for name in $ticker_names; do
	[ "$i" -lt "$n_tickers" ] || break
	[ "$reset" -eq 1 ] || name="$name $run"
	if req "tickers.create" POST /api/v1/tickers session "{\"name\":\"$name\",\"description\":\"Stress seed: $name\"}" "$work/ticker.json"; then
		keys="$keys $(json_field key "$work/ticker.json")"
	fi
	i=$((i + 1))
done
unset IFS
set -- $keys
[ $# -ge 1 ] || { say "Could not create Tickers."; tail -n 5 "$timings"; exit 1; }
ticker_count=$#
keys_list="$keys"
key_at() { local index=$1; set -- $keys_list; local n=$(( index % $# + 1 )); eval "printf '%s' \"\${$n}\""; }
say "$(echo $topics | wc -w | tr -d ' ') topics, $ticker_count Tickers."

topic_at() { local index=$1; set -- $topics; local n=$(( index % $# + 1 )); eval "printf '%s' \"\${$n}\""; }

# Start <parallel> copies of a worker function and wait for them (not for the Tickify server).
run_workers() {
	local fn=$1 w=0 pids=''
	while [ "$w" -lt "$parallel" ]; do "$fn" "$w" & pids="$pids $!"; w=$((w + 1)); done
	for pid in $pids; do wait "$pid" || true; done
}

# --- Notifications (parallel burst) ---
step "Notifications: $n_notes with $parallel workers"
note_titles=(
	"Build passed on main|412 tests in 2m 03s"
	"Build failed on main|3 of 412 tests failed in api/feed_test.go"
	"Payment received|EUR 49.00 from Acme GmbH, invoice INV-2041"
	"New sign-up|team@northwind.dev joined the Pro plan"
	"Nightly backup finished|1.2 GB in 4m 12s"
	"Disk usage at 87%|Volume /data on nas-01 is getting full"
	"Certificate renews in 14 days|tickify.example.com"
	"Deploy finished|v1.4.2 is live on 6 nodes"
	"Webhook delivery failed|POST to hooks.example.com returned 502 three times"
	"Weekly report sent|Sent to 4 recipients"
)
notes_worker() {
	local w=$1 i entry title message priority url
	i=$w
	while [ "$i" -lt "$n_notes" ]; do
		entry=${note_titles[$(( i % ${#note_titles[@]} ))]}
		title=${entry%%|*}; message=${entry#*|}
		priority=normal
		[ $(( i % 6 )) -eq 0 ] && priority=high
		[ $(( i % 17 )) -eq 0 ] && priority=urgent
		url=''
		[ $(( i % 5 )) -eq 0 ] && url=",\"url\":\"https://example.com/runs/$i\""
		req "notify" POST /api/v1/notify "$(key_at "$i")" "{\"title\":\"$title #$i\",\"message\":\"$message\",\"priority\":\"$priority\",\"topics\":[\"$(topic_at "$i")\"]$url}" || true
		i=$(( i + parallel ))
	done
}
run_workers notes_worker
say "Done."

# --- Progress jobs ---
# Job i: every third has three child steps (percentage). The rest alternate percentage and raw.
# After the updates: i % 5 in {0,1} completes, i % 5 == 2 fails, the rest stay running.
step "Progress jobs: $n_jobs, $n_updates updates each, $parallel workers"
job_worker() {
	local w=$1 i key ext seq u pct cur total children outcome c plan steps
	i=$w
	while [ "$i" -lt "$n_jobs" ]; do
		key=$(key_at "$i"); ext="stress-$run-$i"; seq=1
		outcome=running
		case $(( i % 5 )) in 0|1) outcome=complete ;; 2) outcome=fail ;; esac
		if [ $(( i % 3 )) -eq 0 ]; then
			children='[{"id":"build","title":"Build","allocation":30},{"id":"test","title":"Test","allocation":30},{"id":"ship","title":"Ship","allocation":40}]'
			req "progress.create.parent" PUT "/api/v1/progress/$ext" "$key" "{\"title\":\"Pipeline run $i\",\"message\":\"Build, test and ship\",\"progress_type\":\"percentage\",\"percentage\":0,\"sequence\":1,\"topics\":[\"$(topic_at "$i")\"],\"children\":$children}" || true
			# A completed pipeline finishes every step. A failed or running one has finished Build,
			# is part way through Test and has not started Ship.
			for c in build test ship; do
				plan=full
				if [ "$outcome" != complete ]; then
					case "$c" in test) plan=partial ;; ship) plan=none ;; esac
				fi
				[ "$plan" != none ] || continue
				steps=$n_updates
				[ "$plan" = full ] || steps=$(( (n_updates + 1) / 2 ))
				u=1
				while [ "$u" -le "$steps" ]; do
					seq=$((seq + 1)); pct=$(( u * 90 / n_updates ))
					req "progress.update.child" PUT "/api/v1/progress/$ext.$c" "$key" "{\"sequence\":$seq,\"percentage\":$pct,\"message\":\"$c: $pct%\"}" || true
					u=$((u + 1))
				done
				if [ "$plan" = full ]; then
					seq=$((seq + 1))
					req "progress.complete.child" PUT "/api/v1/progress/$ext.$c" "$key" "{\"sequence\":$seq,\"percentage\":100,\"status\":\"completed\"}" || true
				fi
			done
		elif [ $(( i % 2 )) -eq 0 ]; then
			req "progress.create" PUT "/api/v1/progress/$ext" "$key" "{\"title\":\"Import batch $i\",\"progress_type\":\"percentage\",\"percentage\":0,\"sequence\":1,\"priority\":\"$([ $(( i % 7 )) -eq 0 ] && echo high || echo normal)\",\"topics\":[\"$(topic_at "$i")\"]}" || true
			u=1
			while [ "$u" -le "$n_updates" ]; do
				seq=$((seq + 1)); pct=$(( u * 90 / n_updates ))
				req "progress.update" PUT "/api/v1/progress/$ext" "$key" "{\"sequence\":$seq,\"percentage\":$pct,\"message\":\"Step $u of $n_updates\"}" || true
				u=$((u + 1))
			done
		else
			total=$(( 500 + i * 37 ))
			req "progress.create" PUT "/api/v1/progress/$ext" "$key" "{\"title\":\"Sync records $i\",\"progress_type\":\"raw\",\"raw_total\":$total,\"raw_current\":0,\"sequence\":1,\"priority\":\"$([ $(( i % 11 )) -eq 0 ] && echo urgent || echo normal)\",\"topics\":[\"$(topic_at "$i")\"]}" || true
			u=1
			while [ "$u" -le "$n_updates" ]; do
				seq=$((seq + 1)); cur=$(( total * u * 9 / (n_updates * 10) ))
				req "progress.update" PUT "/api/v1/progress/$ext" "$key" "{\"sequence\":$seq,\"raw_current\":$cur}" || true
				u=$((u + 1))
			done
		fi
		seq=$((seq + 1))
		case "$outcome" in
			complete) req "progress.complete" PUT "/api/v1/progress/$ext" "$key" "{\"sequence\":$seq,\"status\":\"completed\",\"message\":\"Finished\"}" || true ;;
			fail) req "progress.fail" PUT "/api/v1/progress/$ext" "$key" "{\"sequence\":$seq,\"status\":\"failed\",\"message\":\"Stopped: worker ran out of disk space\"}" || true ;;
		esac
		i=$(( i + parallel ))
	done
}
run_workers job_worker
say "Done."

# --- Decisions ---
# Decision i: even ones are answered right away, every fifth gets a 90-second deadline so it times
# out on its own a little later, and the rest wait for an answer.
step "Decisions: $n_decisions (half answered)"
decision_titles=(
	"Promote build to production?|Run now|Hold|Roll back"
	"Prune snapshots older than 30 days?|Prune|Skip tonight"
	"Rotate the API signing key?|Rotate|Skip"
	"Restart the worker pool?|Restart now|Wait"
	"Approve refund for INV-2041?|Approve|Decline"
	"Run database migration 0007?|Run now|Postpone|Abort"
)
i=0
while [ "$i" -lt "$n_decisions" ]; do
	entry=${decision_titles[$(( i % ${#decision_titles[@]} ))]}
	title=${entry%%|*}; rest=${entry#*|}
	options=''; first=''; n=0
	IFS='|'
	for label in $rest; do
		n=$((n + 1)); id="o$n"; [ -n "$first" ] || first=$id
		options="$options${options:+,}{\"id\":\"$id\",\"label\":\"$label\"}"
	done
	unset IFS
	deadline=$(iso_in $(( 600 + i * 1500 )))
	[ $(( i % 5 )) -eq 4 ] && deadline=$(iso_in 90)
	default=''
	[ $(( i % 3 )) -ne 0 ] && default=",\"default_option\":\"o$n\""
	if req "decide" POST /api/v1/decide "$(key_at "$i")" "{\"request_id\":\"stress-$run-$i\",\"title\":\"$title\",\"message\":\"Stress seed decision $i\",\"options\":[$options]$default,\"deadline_at\":\"$deadline\",\"priority\":\"$([ $(( i % 4 )) -eq 1 ] && echo high || echo normal)\",\"topics\":[\"$(topic_at "$i")\"]}" "$work/decision.json"; then
		if [ $(( i % 2 )) -eq 0 ]; then
			id=$(json_field id "$work/decision.json")
			[ -z "$id" ] || req "decisions.respond" POST "/api/v1/decisions/$id/respond" session "{\"option_id\":\"$first\"}" || true
		fi
	fi
	i=$((i + 1))
done
say "Done."

# --- Reads ---
step "Feed reads"
r=0
while [ "$r" -lt 10 ]; do req "feed.first" GET /api/v1/feed session || true; r=$((r + 1)); done
req "feed.filter.notifications" GET '/api/v1/feed?types=%5B%22notification%22%5D' session || true
req "feed.filter.topic" GET '/api/v1/feed?topics=%5B%22ci%22%5D' session || true
cursor=''; pages=0
while :; do
	if [ -n "$cursor" ]; then path="/api/v1/feed?cursor=$cursor"; else path=/api/v1/feed; fi
	req "feed.page" GET "$path" session "" "$work/page.json" || break
	pages=$((pages + 1))
	cursor=$(sed -n 's/.*"next_cursor":"\([^"]*\)".*/\1/p' "$work/page.json" | head -n 1)
	[ -n "$cursor" ] && [ "$pages" -lt 200 ] || break
done
say "Paged through History in $pages pages."

finished=$(now_ms)

# --- Report ---
step "Request timings (ms)"
printf '%-26s %6s %6s %8s %8s %8s %8s\n' endpoint count errors avg p50 p95 max
for label in $(awk '{print $1}' "$timings" | sort -u); do
	awk -v l="$label" '$1 == l { print $3 * 1000, ($2 ~ /^2/ ? 0 : 1) }' "$timings" | sort -n | awk -v l="$label" '
		{ t[NR] = $1; sum += $1; err += $2 }
		END {
			p50 = t[int((NR - 1) * 0.50) + 1]; p95 = t[int((NR - 1) * 0.95) + 1]
			printf "%-26s %6d %6d %8.1f %8.1f %8.1f %8.1f\n", l, NR, err, sum / NR, p50, p95, t[NR]
		}'
done
total=$(wc -l < "$timings" | tr -d ' ')
errors=$(awk '$2 !~ /^2/' "$timings" | wc -l | tr -d ' ')
elapsed=$(( finished - started ))
[ "$elapsed" -gt 0 ] || elapsed=1
printf '\n%s requests, %s errors, %s.%03ss wall time, %s requests/s.\n' "$total" "$errors" $(( elapsed / 1000 )) $(( elapsed % 1000 )) $(( total * 1000 / elapsed ))
if [ "$errors" -gt 0 ]; then
	say "Failed requests by endpoint and status:"
	awk '$2 !~ /^2/ { print "  " $1 " " $2 }' "$timings" | sort | uniq -c
	for file in "$work"/error.*; do
		[ -f "$file" ] || continue
		say ""; say "First failure for ${file##*/error.}:"; head -c 600 "$file"; echo
	done
fi

say ""
say "Open $base_url to see the result."
if [ -n "$server_pid" ]; then
	if [ "$stop_after" -eq 1 ]; then say "Stopping Tickify (pid $server_pid)."; else say "Tickify keeps running (pid $server_pid). Stop it with: kill $server_pid"; fi
fi
