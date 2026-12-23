#!/usr/bin/env bash
# Prove that a database made by the last released Tickify OS upgrades to this checkout.
#
# The released server is started on an empty, temporary data directory and filled through its
# own API. It is then stopped and backed up, and the current checkout is started on the same
# data. The checks cover the schema, the stored data, the API, sign-in, keys, devices, a
# second start, the released server's refusal of the upgraded database, and the restore.
#
# Needs bash, curl, git, Go, Node 24 and, for the published image, Docker. Works with the
# bash 3.2 that ships with macOS. Never reads .env or .local and touches no other data.
set -euo pipefail

project_dir=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
helper="$project_dir/scripts/admin/test-upgrade.mjs"
image_repo=ghcr.io/micazi/tickify-os
migrations_dir=internal/data/sqlite/migrations

usage() {
	cat <<'EOF'
Usage: ./scripts/admin/test-upgrade.sh [options]

Upgrades a database made by the last released Tickify OS with the current checkout,
including uncommitted changes, and checks the result. Everything runs in a temporary
directory on random 127.0.0.1 ports. The last release is the newest version tag
reachable from HEAD.

Options:
  --from <version>            Released version to upgrade from (for example 1.0.0)
  --source image|build|auto   How to run the release: the published Docker image, a
                              build of the release tag, or the image with a build as
                              fallback (default: auto)
  --keep                      Keep the work directory (data, backup, logs and the
                              generated test secrets)
  -h, --help                  Show this help

Exits non-zero and names the failed check when the upgrade is not safe.
EOF
}

from=''
source_kind=auto
keep=0
need_value() { if [ $# -lt 2 ] || [ -z "$2" ]; then printf '%s needs a value.\n' "$1" >&2; exit 2; fi; }
while [ $# -gt 0 ]; do
	case "$1" in
		-h|--help) usage; exit 0 ;;
		--from) need_value "$@"; from=${2#v}; shift 2 ;;
		--source) need_value "$@"; source_kind=$2; shift 2 ;;
		--keep) keep=1; shift ;;
		*) printf 'Unknown option: %s\n' "$1" >&2; usage >&2; exit 2 ;;
	esac
done
case "$source_kind" in image|build|auto) ;; *) printf -- '--source must be image, build or auto.\n' >&2; exit 2 ;; esac

for tool in curl git go node tar; do
	command -v "$tool" >/dev/null 2>&1 || { printf 'Missing %s on PATH.\n' "$tool" >&2; exit 1; }
done
[ "$(node -p 'process.versions.node.split(".")[0]')" -ge 24 ] || { printf 'Node 24 or later is required.\n' >&2; exit 1; }
tool() { node --no-warnings "$helper" "$@"; }

say() { printf '%s\n' "$*"; }
step() { printf '\n== %s\n' "$*"; }

# --- Cleanup and failure reporting ---
work=''
server_pid=''
container=''
relay_pid=''
server_log=''
check='set up'
reported=0
checks_passed=0

# Test secrets, tokens and keys are removed from anything that is printed.
redact() {
	sed -E \
		-e "s/(${password_first:-@none@}|${password_new:-@none@}|${secret_key:-@none@}|${relay_key:-@none@})/[redacted]/g" \
		-e 's/(tk|tkd|tkr)_[A-Za-z0-9_-]{16,}/\1_[redacted]/g'
}

stop_container() {
	[ -n "$container" ] || return 0
	docker rm -f "$container" >/dev/null 2>&1 || true
	container=''
}

stop_process() {
	local pid=$1 tries=0
	kill -TERM "$pid" 2>/dev/null || true
	while kill -0 "$pid" 2>/dev/null && [ "$tries" -lt 120 ]; do tries=$((tries + 1)); sleep 0.1; done
	kill -KILL "$pid" 2>/dev/null || true
	wait "$pid" 2>/dev/null || true
}

cleanup() {
	local status=$?
	trap '' INT TERM HUP
	set +e
	if [ "$status" -ne 0 ] && [ "$reported" -eq 0 ]; then
		if [ "$status" -eq 130 ] || [ "$status" -eq 143 ] || [ "$status" -eq 129 ]; then
			printf '\nInterrupted during: %s\n' "$check" >&2
		else
			printf '\nFAILED: %s\n' "$check" >&2
			show_log >&2
		fi
	fi
	stop_container
	[ -z "$server_pid" ] || stop_process "$server_pid"
	[ -z "$relay_pid" ] || stop_process "$relay_pid"
	if [ -n "$work" ]; then
		if [ "$keep" -eq 1 ]; then
			printf '\nKept %s (it holds the generated test secrets).\n' "$work"
		else
			rm -rf "$work"
		fi
	fi
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

show_log() {
	if [ -n "$container" ]; then docker logs "$container" > "$server_log" 2>&1; fi
	if [ -n "$server_log" ] && [ -s "$server_log" ]; then
		say "Server log (last 30 lines):"
		tail -n 30 "$server_log" | redact | cut -c1-600
	fi
}

# fail [detail] reports the current check as failed and stops.
fail() {
	reported=1
	printf '\nFAILED: %s\n' "$check" >&2
	[ $# -eq 0 ] || printf '%s\n' "$*" | redact >&2
	show_log >&2
	exit 1
}
begin() { check=$1; }
pass() { checks_passed=$((checks_passed + 1)); say "  ok  $check${1:+ ($1)}"; }
note() { printf '%s\n' "$1" | sed 's/^/      /'; }
# verify <check> <helper arguments...> runs a helper comparison as one named check.
verify() {
	local output
	begin "$1"; shift
	output=$(tool "$@" 2>&1) || fail "$output"
	pass
	[ -z "$output" ] || note "$output"
}

work=$(mktemp -d "${TMPDIR:-/tmp}/tickify-upgrade.XXXXXX")
work=$(cd "$work" && pwd -P)
chmod 700 "$work"
data="$work/data"
mkdir -m 700 "$data" "$work/logs" "$work/old" "$work/new"

# --- What is being tested ---
begin "find the released version"
git -C "$project_dir" rev-parse --git-dir >/dev/null 2>&1 || fail "$project_dir is not a Git checkout."
if [ -n "$from" ]; then
	tag="v$from"
else
	tag=$(git -C "$project_dir" tag --merged HEAD --list 'v[0-9]*' --sort=-v:refname | awk '!found && /^v[0-9]+\.[0-9]+\.[0-9]+$/ { print; found = 1 }')
	[ -n "$tag" ] || fail "No release tag (vX.Y.Z) is reachable from HEAD. Fetch the tags or pass --from."
	from=${tag#v}
fi
git -C "$project_dir" rev-parse --verify --quiet "refs/tags/$tag^{commit}" >/dev/null || fail "There is no tag $tag."
old_commit=$(git -C "$project_dir" rev-parse --short "refs/tags/$tag^{commit}")
new_version=$(tr -d ' \t\r\n' < "$project_dir/VERSION")
new_commit=$(git -C "$project_dir" rev-parse --short HEAD)
[ -z "$(git -C "$project_dir" status --porcelain)" ] || new_commit="$new_commit plus uncommitted changes"
old_files=$(git -C "$project_dir" ls-tree --name-only "$tag:$migrations_dir" | grep '\.sql$' | sort)
new_files=$(cd "$project_dir/$migrations_dir" && ls -1 -- *.sql | sort)
added_files=$(comm -13 <(printf '%s\n' "$old_files") <(printf '%s\n' "$new_files"))

step "Upgrade test"
say "Released: $from (tag $tag, commit $old_commit)"
say "Current:  VERSION $new_version (commit $new_commit)"
say "Released migrations: $(echo $old_files)"
if [ -n "$added_files" ]; then
	say "New migrations:      $(echo $added_files)"
else
	say "New migrations:      none. The release and this checkout have the same migrations."
fi

begin "released migrations are unchanged"
for file in $old_files; do
	[ -f "$project_dir/$migrations_dir/$file" ] || fail "$file was released in $tag and has been removed or renamed."
	git -C "$project_dir" show "$tag:$migrations_dir/$file" | cmp -s - "$project_dir/$migrations_dir/$file" ||
		fail "$file differs from the copy released in $tag. Databases that already ran it would never see the change. Add a new migration instead."
done
pass

# --- Build ---
step "Prepare the two servers"
# Never contact a real relay: all runs point at a port on this machine.
relay_port=$(tool port)

build() {
	local dir=$1 version=$2 out=$3
	(cd "$dir" && CGO_ENABLED=0 go build -trimpath -ldflags "-X github.com/micazi/tickify-os/internal/core/config.AppVersion=$version" -o "$out" ./cmd/tickify)
}

begin "build the current checkout"
build "$project_dir" "$new_version" "$work/new/tickify" > "$work/logs/build-new.log" 2>&1 || fail "$(tail -n 20 "$work/logs/build-new.log")"
pass

begin "get the released server"
image=''
if [ "$source_kind" != build ]; then
	why=''
	if ! command -v docker >/dev/null 2>&1; then why="Docker is not installed."
	elif ! docker info >/dev/null 2>&1; then why="Docker is not running."
	elif ! docker pull -q "$image_repo:$from" > "$work/logs/pull.log" 2>&1; then why="Could not pull $image_repo:$from: $(tail -n 2 "$work/logs/pull.log")"
	fi
	if [ -z "$why" ]; then
		image=$(docker image inspect --format '{{index .RepoDigests 0}}' "$image_repo:$from")
		old_source=image
	elif [ "$source_kind" = image ]; then
		fail "$why"
	else
		say "$why Building $tag instead."
	fi
fi
if [ -z "$image" ]; then
	old_source=build
	mkdir "$work/old-source"
	git -C "$project_dir" archive --format=tar "$tag" | tar -xf - -C "$work/old-source"
	build "$work/old-source" "$from" "$work/old/tickify" > "$work/logs/build-old.log" 2>&1 || fail "$(tail -n 20 "$work/logs/build-old.log")"
fi
pass
if [ "$old_source" = image ]; then note "published image $image"; else note "built from tag $tag, commit $old_commit"; fi

# --- Settings and server control ---
password_first="pw$(tool secret)"
password_new="pw$(tool secret)"
secret_key="sk$(tool secret)"
relay_key="tkr_$(tool secret)"
cat > "$work/server.env" <<EOF
HOST=127.0.0.1
ADMIN_USER=upgrade-admin
ADMIN_PASSWORD=$password_first
SECRET_KEY=$secret_key
SERVER_TITLE=Upgrade test
RATE_LIMIT_ADMIN_LOGIN=false
LOG_FORMAT=text
PUSH_RELAY_URL=http://127.0.0.1:$relay_port
EOF
chmod 600 "$work/server.env"

base_url=''
run_number=0

# launch old|new <data dir> starts a server without waiting for it.
launch() {
	local which=$1 dir=$2 port
	run_number=$((run_number + 1))
	server_log="$work/logs/server-$run_number-$which.log"
	: > "$server_log"
	if [ "$which" = old ] && [ "$old_source" = image ]; then
		container="tickify-upgrade-$$-$RANDOM$RANDOM"
		# The current user owns the data directory, so both releases can use the same files.
		docker run -d --name "$container" --user "$(id -u):$(id -g)" --env-file "$work/server.env" \
			-e HOST=0.0.0.0 -e PORT=8080 -e DATA_DIR=/data -v "$dir:/data" -p 127.0.0.1::8080 "$image" \
			> "$work/logs/docker-run.log" 2>&1 || fail "$(cat "$work/logs/docker-run.log")"
	else
		port=$(tool port)
		base_url="http://127.0.0.1:$port"
		env -i PATH="$PATH" HOME="$work" TMPDIR="$work" PORT="$port" DATA_DIR="$dir" \
			bash -c 'while IFS= read -r line; do export "$line"; done < "$1"; exec "$2"' launch "$work/server.env" "$work/$which/tickify" \
			> "$server_log" 2>&1 &
		server_pid=$!
	fi
}

running() {
	if [ -n "$container" ]; then
		[ "$(docker inspect --format '{{.State.Running}}' "$container" 2>/dev/null)" = true ]
	else
		kill -0 "$server_pid" 2>/dev/null
	fi
}

# start old|new <data dir> starts a server and waits until it answers.
start() {
	local tries=0 address
	launch "$1" "$2"
	while :; do
		running || fail "The server stopped while starting."
		if [ -n "$container" ]; then
			address=$(docker port "$container" 8080/tcp 2>/dev/null | head -n 1) || address=''
			base_url="http://$address"
		fi
		curl -q --noproxy '*' -sf -m 2 -o /dev/null "$base_url/healthz" 2>/dev/null && break
		tries=$((tries + 1))
		[ "$tries" -lt 300 ] || fail "No answer from the server within 30 seconds."
		sleep 0.1
	done
}

# stop ends the running server with SIGTERM and requires a clean exit.
stop() {
	local code=0 tries=0
	if [ -n "$container" ]; then
		docker stop -t 15 "$container" >/dev/null 2>&1 || fail "Could not stop the container."
		code=$(docker inspect --format '{{.State.ExitCode}}' "$container")
		docker logs "$container" > "$server_log" 2>&1
		[ "$code" = 0 ] || fail "The server exited with code $code."
		stop_container
	else
		kill -TERM "$server_pid" 2>/dev/null || fail "The server was no longer running."
		while kill -0 "$server_pid" 2>/dev/null; do
			tries=$((tries + 1))
			[ "$tries" -lt 150 ] || fail "The server did not stop within 15 seconds."
			sleep 0.1
		done
		wait "$server_pid" || code=$?
		server_pid=''
		[ "$code" -eq 0 ] || fail "The server exited with code $code."
	fi
	# A later check that fails is not about this server, so do not print its log.
	server_log=''
}

# --- Requests ---
response="$work/response"
status=''

# request <who> <method> <path> [json]. <who> is a cookie jar (jar:a), a token or key, or "none".
request() {
	local who=$1 method=$2 path=$3 body=${4:-}
	local args=(-q --noproxy '*' -s -o "$response" -w '%{http_code}' -X "$method" -m 30)
	case "$who" in
		jar:*) args+=(-A "upgrade-test ${who#jar:}" -b "$work/cookies-${who#jar:}" -c "$work/cookies-${who#jar:}") ;;
		none) ;;
		*) args+=(-H "authorization: Bearer $who") ;;
	esac
	if [ -n "$body" ]; then args+=(-H 'content-type: application/json' --data-binary "$body"); fi
	: > "$response"
	status=$(curl "${args[@]}" "$base_url$path") || status=000
}

# call <expected status> <request arguments...> fails the current check on any other answer.
call() {
	local want=$1; shift
	request "$@"
	[ "$status" = "$want" ] || fail "$2 $3 answered $status, expected $want: $(head -c 600 "$response")"
}

# value <dotted path> reads a field of the last response.
value() { tool json "$response" "$1" || fail "The response has no $1: $(head -c 600 "$response")"; }

iso_in() {
	node -e 'console.log(new Date(Date.now() + Number(process.argv[1]) * 1000).toISOString().replace(/\.\d+Z$/, "Z"))' "$1"
}

# A six-digit code may be used once, so each sign-in takes a later 30-second step.
totp_step=0
next_code() {
	local now
	now=$(( $(date +%s) / 30 ))
	if [ "$totp_step" -lt "$now" ]; then totp_step=$now; else totp_step=$((totp_step + 1)); fi
	while [ "$totp_step" -gt $(( $(date +%s) / 30 + 1 )) ]; do sleep 1; done
	code=$(tool totp "$totp_secret" "$totp_step")
}

credentials() { printf '{"username":"upgrade-admin","password":"%s"%s}' "$1" "${2:+,\"code\":\"$2\"}"; }

# --- Fill the released server ---
step "Fill the release through its API"
begin "start the released server on an empty data directory"
start old "$data"
pass

begin "fill the old release"
call 200 jar:a POST /api/v1/session "$(credentials "$password_first")"
call 200 jar:a GET /api/v1/admin/system
[ "$(value version)" = "$from" ] || fail "The released server reports version $(value version), expected $from."
call 200 jar:a PUT /api/v1/admin/account/password "{\"current_password\":\"$password_first\",\"new_password\":\"$password_new\"}"

# Two-factor authentication and a second browser session.
call 200 jar:a POST /api/v1/admin/2fa/setup "{\"password\":\"$password_new\"}"
totp_secret=$(value secret)
next_code
call 200 jar:a POST /api/v1/admin/2fa/confirm "{\"code\":\"$code\"}"
recovery_code=$(value recovery_codes.0)
second_recovery_code=$(value recovery_codes.1)
call 200 jar:b POST /api/v1/session "$(credentials "$password_new" "$recovery_code")"

# Settings.
call 200 jar:a PUT /api/v1/admin/preferences '{"language":"de","theme_mode":"dark","time_zone":"Europe/Berlin"}'
call 200 jar:a PUT /api/v1/admin/appearance/colors '{"light_primary":"#1D4ED8","dark_primary":"#93C5FD"}'
logo='iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=='
call 200 jar:a PUT /api/v1/admin/appearance/logo/light "{\"mime_type\":\"image/png\",\"data\":\"$logo\"}"
call 200 jar:a PUT /api/v1/admin/appearance/logo/dark "{\"mime_type\":\"image/png\",\"data\":\"$logo\"}"

# Topics and Tickers.
for name in deploys ci billing temporary; do
	call 201 jar:a POST /api/v1/topics "{\"name\":\"$name\",\"description\":\"Upgrade test $name\"}"
done
new_ticker() {
	call 201 jar:a POST /api/v1/tickers "$1"
	ticker_id=$(value id)
	ticker_key=$(value key)
}
new_ticker '{"name":"Deploy bot","description":"Sends everything"}'; key=$ticker_key
new_ticker '{"name":"CI runner","topics_restricted":true,"allowed_topics":["ci","deploys"]}'; key_restricted=$ticker_key
new_ticker '{"name":"Notifier","allowed_types":["notification"]}'; key_notes=$ticker_key
new_ticker '{"name":"Old script"}'; key_revoked=$ticker_key; revoked_id=$ticker_id

# Devices: two paired, one pairing left waiting.
pair() {
	call 201 jar:a POST /api/v1/admin/devices/pairings "{\"password\":\"$password_new\"}"
	call 201 none POST /api/v1/devices/pair "{\"code\":\"$(value code)\",\"device_name\":\"$1\",\"platform\":\"$2\",\"platform_version\":\"$3\",\"app_version\":\"1.0.0\"}"
	device_token=$(value token)
	device_id=$(value device.id)
}
pair "Test phone" ios 18.2; token=$device_token
pair "Test tablet" android 15
call 200 jar:a PATCH "/api/v1/admin/devices/$device_id" '{"name":"Kitchen tablet"}'
call 201 jar:a POST /api/v1/admin/devices/pairings "{\"password\":\"$password_new\"}"

# Notifications.
call 201 "$key" POST /api/v1/notify '{"title":"Backup finished","message":"1.2 GB in 4m. Grüße, 日本, \"quoted\"","priority":"high","url":"https://example.com/backups/42","image_url":"https://example.com/chart.png","topics":["deploys","temporary"]}'
call 201 "$key_restricted" POST /api/v1/notify '{"title":"Build failed","priority":"urgent","topics":["ci"]}'
call 201 "$key_notes" POST /api/v1/notify '{"title":"Invoice paid","topics":["billing"]}'
call 201 "$key_notes" POST /api/v1/notify '{"title":"Hidden from History"}'
hidden_id=$(value id)
call 201 "$key_revoked" POST /api/v1/notify '{"title":"Last message before revocation"}'
call 204 jar:a DELETE "/api/v1/tickers/$revoked_id"

# Progress: every state, both modes, with child steps.
progress() { call "$1" "$key" PUT "/api/v1/progress/$2" "$3"; }
progress 201 done-job '{"title":"Release","sequence":1,"progress_type":"percentage","children":[{"id":"build","title":"Build","allocation":40},{"id":"ship","title":"Ship","allocation":60}]}'
progress 200 done-job.build '{"sequence":1,"status":"completed"}'
progress 200 done-job.ship '{"sequence":1,"status":"completed","message":"Shipped"}'
progress 200 done-job '{"sequence":2,"status":"completed"}'
done_id=$(value id)
progress 201 running-job '{"title":"Nightly backup","sequence":1,"progress_type":"raw","raw_total":1500,"inactivity_timeout_seconds":86400,"children":[{"id":"files","title":"Files","raw_total":500},{"id":"archive","title":"Archive","raw_total":1000}]}'
progress 200 running-job.files '{"sequence":1,"raw_current":250}'
progress 201 running-pct '{"title":"Index rebuild","sequence":1,"progress_type":"percentage","inactivity_timeout_seconds":0,"children":[{"id":"scan","title":"Scan","allocation":30}]}'
progress 200 running-pct.scan '{"sequence":1,"percentage":50}'
progress 201 raw-done '{"title":"Import","sequence":1,"progress_type":"raw","raw_total":10,"raw_current":3}'
progress 200 raw-done '{"sequence":2,"status":"completed"}'
progress 201 failed-job '{"title":"Deploy","sequence":1,"progress_type":"percentage","percentage":20}'
progress 200 failed-job '{"sequence":2,"status":"failed","message":"Disk full"}'
progress 201 acked-job '{"title":"Migration","sequence":1,"progress_type":"percentage"}'
progress 200 acked-job '{"sequence":2,"status":"failed"}'
call 200 jar:a POST "/api/v1/progress/$(value id)/ack"
progress 201 stalled-job '{"title":"Stalled sync","sequence":1,"progress_type":"percentage","inactivity_timeout_seconds":1}'

# Decisions: waiting, answered, timed out, cancelled and disconnected.
options='"options":[{"id":"run","label":"Run now"},{"id":"hold","label":"Hold"}]'
decide() {
	call 201 "$key" POST /api/v1/decide "{\"request_id\":\"$1\",\"title\":\"$2\",$3,$options}"
	decision_id=$(value id)
}
tomorrow=$(iso_in 86400)
decide waiting "Promote to production?" "\"deadline_at\":\"$tomorrow\",\"default_option\":\"hold\",\"priority\":\"high\",\"topics\":[\"deploys\"]"; waiting=$decision_id
decide waiting-device "Restart the workers?" "\"deadline_at\":\"$tomorrow\""; waiting_device=$decision_id
decide answered "Rotate the key?" "\"deadline_at\":\"$tomorrow\""; answered=$decision_id
call 200 jar:a POST "/api/v1/decisions/$answered/respond" '{"option_id":"run"}'
decide answered-device "Prune snapshots?" "\"deadline_at\":\"$tomorrow\""; answered_device=$decision_id
call 200 "$token" POST "/api/v1/decisions/$answered_device/respond" '{"option_id":"hold"}'
decide expiring "Keep the preview?" "\"deadline_at\":\"$(iso_in 2)\",\"default_option\":\"hold\""; expiring=$decision_id
decide cancelled "Retry the upload?" "\"deadline_at\":\"$tomorrow\""; cancelled=$decision_id
call 200 "$key" DELETE "/api/v1/decisions/$cancelled"
call 201 "$key" POST "/api/v1/decide?await=true" "{\"request_id\":\"await-timeout\",\"title\":\"Continue?\",\"timeout_seconds\":1,\"default_option\":\"hold\",$options}"
awaited=$(value id)
# The caller goes away while it waits.
curl -q --noproxy '*' -s -m 1 -o /dev/null -H "authorization: Bearer $key" -H 'content-type: application/json' \
	--data-binary "{\"request_id\":\"await-lost\",\"title\":\"Still there?\",\"timeout_seconds\":3600,$options}" \
	"$base_url/api/v1/decide?await=true" || true

# History: clear selected Ticks, then everything under one Topic.
clear_history() {
	call 200 jar:a POST /api/v1/feed/history/preview "$1"
	call 200 jar:a POST /api/v1/feed/history/delete "${1%\}},\"confirmation\":\"$(value confirmation)\"}"
}
clear_history "{\"ids\":[\"$hidden_id\",\"$done_id\"]}"
call 200 jar:a GET '/api/v1/feed?topics=%5B%22billing%22%5D'
clear_history "{\"all\":true,\"filter_key\":\"$(value filter_key)\",\"topics\":[\"billing\"]}"

# A Topic deleted after use stays on older Ticks.
call 204 jar:a DELETE /api/v1/topics/temporary

# Wait until the server has ended the short deadlines. It looks for stalled Progress every 15
# seconds.
tries=0
while :; do
	call 200 "$key" GET /api/v1/progress/stalled-job
	[ "$(value progress.status)" != failed ] || break
	tries=$((tries + 1))
	[ "$tries" -lt 40 ] || fail "The stalled Progress did not time out within 40 seconds."
	sleep 1
done
call 200 "$key" GET "/api/v1/decisions/$expiring"
[ "$(value decision.status)" = timed_out ] || fail "The Decision with a short deadline did not time out."
pass

# record <directory> saves what the API answers about the stored data.
record() {
	local out=$1 cursor page=0 id mode
	mkdir -p "$out"
	get() {
		local name=$1 who=$2 path=$3
		call 200 "$who" GET "$path"
		cp "$response" "$out/$name"
	}
	get feed jar:a /api/v1/feed
	get feed-second-session jar:b /api/v1/feed
	get feed-device "$token" /api/v1/feed
	get feed-notifications jar:a '/api/v1/feed?types=%5B%22notification%22%5D'
	get feed-ci jar:a '/api/v1/feed?topics=%5B%22ci%22%5D'
	get feed-active jar:a '/api/v1/feed?active_only=true'
	cursor=''
	while [ "$page" -lt 20 ]; do
		get "feed-page-$page" jar:a "/api/v1/feed?limit=3${cursor:+&cursor=$cursor}"
		page=$((page + 1))
		cursor=$(tool json "$response" next_cursor) || cursor=''
		[ -n "$cursor" ] || break
	done
	get tickers jar:a /api/v1/tickers
	get topics jar:a /api/v1/topics
	get account jar:a /api/v1/admin/account
	get sessions jar:a /api/v1/admin/sessions
	get system jar:a /api/v1/admin/system
	get devices jar:a /api/v1/admin/devices
	get device-me "$token" /api/v1/devices/me
	get appearance none /api/v1/appearance
	for mode in light dark; do get "logo-$mode" none "/api/v1/appearance/logo/$mode"; done
	for id in done-job running-job running-pct raw-done failed-job acked-job stalled-job; do get "progress-$id" "$key" "/api/v1/progress/$id"; done
	for id in $waiting $waiting_device $answered $answered_device $expiring $cancelled $awaited; do get "decision-$id" "$key" "/api/v1/decisions/$id"; done
}

begin "record the old API responses"
record "$work/api-old"
pass

begin "stop the released server cleanly"
stop
pass

tool snapshot "$data" "$work/old.json"
verify "the release holds every kind of data" coverage "$work/old.json"

# --- Backup, as in docs/OPERATIONS.md: stop, then archive the whole data directory ---
begin "back up the data directory"
(umask 077; tar -czf "$work/backup.tar.gz" -C "$data" .) || fail "tar could not write the backup."
tar -tzf "$work/backup.tar.gz" > "$work/backup.list" || fail "The backup cannot be read."
grep -q 'tickify\.db$' "$work/backup.list" || fail "The backup holds no tickify.db."
pass

# --- Upgrade ---
step "Upgrade to the current checkout"
begin "a new install of the current checkout"
mkdir -m 700 "$work/fresh"
start new "$work/fresh"
stop
tool snapshot "$work/fresh" "$work/fresh.json"
pass

begin "the current checkout starts on the old database"
start new "$data"
stop
pass
tool snapshot "$data" "$work/upgraded.json"

verify "schema version and recorded migrations" version "$work/upgraded.json" "$new_files"
verify "integrity and foreign keys" integrity "$work/upgraded.json"
verify "upgraded schema equals a new install" schema "$work/upgraded.json" "$work/fresh.json"
verify "old data is unchanged" data "$work/old.json" "$work/upgraded.json" "$work/fresh.json" "$added_files"

begin "a second start changes nothing"
start new "$data"
stop
tool snapshot "$data" "$work/second.json"
output=$(tool identical "$work/upgraded.json" "$work/second.json") || fail "$output"
pass

# --- The upgraded server ---
step "Use the upgraded server"
# Started directly, not through tool(), so that $! is the relay itself.
node --no-warnings "$helper" relay "$relay_port" "$work/relay.log" > "$work/logs/relay.log" 2>&1 &
relay_pid=$!

begin "start the upgraded server"
start new "$data"
pass

begin "old API responses still match"
record "$work/api-new"
output=$(tool api "$work/api-old" "$work/api-new" "$new_version") || fail "$output"
pass
note "$output"

begin "old sessions, password and two-factor authentication"
call 200 jar:a GET /api/v1/admin/account
call 200 jar:b GET /api/v1/admin/account
call 401 jar:c POST /api/v1/session "$(credentials "$password_first")"
call 202 jar:c POST /api/v1/session "$(credentials "$password_new")"
next_code
call 200 jar:c POST /api/v1/session "$(credentials "$password_new" "$code")"
call 200 jar:d POST /api/v1/session "$(credentials "$password_new" "$second_recovery_code")"
call 401 jar:e POST /api/v1/session "$(credentials "$password_new" "$recovery_code")"
pass

begin "old Ticker keys and paired device"
call 201 "$key" POST /api/v1/notify '{"title":"After the upgrade","topics":["deploys"]}'
call 201 "$key_restricted" POST /api/v1/notify '{"title":"CI after the upgrade","topics":["ci"]}'
call 403 "$key_restricted" POST /api/v1/notify '{"title":"Outside the allowlist","topics":["billing"]}'
call 403 "$key_notes" PUT /api/v1/progress/not-allowed '{"title":"No","sequence":1,"progress_type":"percentage"}'
call 401 "$key_revoked" POST /api/v1/notify '{"title":"Revoked"}'
call 200 "$token" GET /api/v1/devices/me
pass

begin "answer waiting Decisions and update running Progress"
call 200 jar:a POST "/api/v1/decisions/$waiting/respond" '{"option_id":"run"}'
[ "$(value decision.status)" = chosen ] || fail "The waiting Decision was not answered."
call 200 "$token" POST "/api/v1/decisions/$waiting_device/respond" '{"option_id":"hold"}'
call 200 "$key" PUT /api/v1/progress/running-job.files '{"sequence":2,"status":"completed"}'
call 200 "$key" PUT /api/v1/progress/running-job.archive '{"sequence":1,"raw_current":400}'
call 200 "$key" PUT /api/v1/progress/running-job.archive '{"sequence":2,"status":"completed"}'
call 200 "$key" PUT /api/v1/progress/running-job '{"sequence":2,"status":"completed"}'
call 200 "$key" PUT /api/v1/progress/running-pct.scan '{"sequence":2,"status":"completed"}'
pass

begin "new writes, including push settings and an encrypted push"
call 201 "$key" PUT /api/v1/progress/new-job '{"title":"New after upgrade","sequence":1,"progress_type":"percentage"}'
call 201 "$key" POST /api/v1/decide "{\"request_id\":\"new\",\"title\":\"New after upgrade?\",\"deadline_at\":\"$tomorrow\",$options}"
call 200 jar:a PUT /api/v1/admin/appearance/colors '{"light_primary":"#7C3AED","dark_primary":"#C4B5FD"}'
call 201 jar:a POST /api/v1/admin/devices/pairings "{\"password\":\"$password_new\"}"
call 201 none POST /api/v1/devices/pair "{\"code\":\"$(value code)\",\"device_name\":\"Encrypted phone\",\"platform\":\"android\",\"enc_public_key\":\"$(tool x25519)\"}"
encrypted_token=$(value token)
call 200 "$encrypted_token" PUT /api/v1/devices/me/push '{"env":"fcm","token":"upgrade-test-push-token"}'
call 200 jar:a PUT /api/v1/admin/push-relay "{\"key\":\"$relay_key\"}"
[ "$(value check.status)" = ok ] || fail "The push settings check was $(value check.status)."
call 201 "$key" POST /api/v1/notify '{"title":"Push me"}'
tries=0
until grep -q '^push sealed$' "$work/relay.log" 2>/dev/null; do
	tries=$((tries + 1))
	[ "$tries" -lt 100 ] || fail "No encrypted push reached the stand-in relay within 10 seconds."
	sleep 0.1
done
call 204 jar:a DELETE /api/v1/admin/push-relay
call 200 jar:a GET /api/v1/feed
pass

begin "stop the upgraded server cleanly"
stop
pass
stop_process "$relay_pid"
relay_pid=''
tool snapshot "$data" "$work/used.json"
verify "integrity after use" integrity "$work/used.json"

# --- Rollback ---
step "Roll back"
if [ -n "$added_files" ]; then
	begin "the release refuses the upgraded database and leaves it alone"
	before=$(git hash-object "$data/tickify.db")
	launch old "$data"
	tries=0
	while running; do
		if [ -n "$container" ]; then
			address=$(docker port "$container" 8080/tcp 2>/dev/null | head -n 1) || address=''
			base_url="http://$address"
		fi
		if curl -q --noproxy '*' -sf -m 1 -o /dev/null "$base_url/healthz" 2>/dev/null; then fail "$from started on the upgraded database."; fi
		tries=$((tries + 1))
		[ "$tries" -lt 200 ] || fail "$from neither started nor stopped within 20 seconds."
		sleep 0.1
	done
	code=0
	if [ -n "$container" ]; then
		code=$(docker inspect --format '{{.State.ExitCode}}' "$container")
		docker logs "$container" > "$server_log" 2>&1
		stop_container
	else
		wait "$server_pid" || code=$?
		server_pid=''
	fi
	[ "$code" != 0 ] || fail "$from exited successfully instead of refusing the database."
	grep -q 'newer than supported' "$server_log" || fail "$from stopped, but not because the database is newer."
	[ "$(git hash-object "$data/tickify.db")" = "$before" ] || fail "$from modified the database file."
	tool snapshot "$data" "$work/refused.json"
	output=$(tool identical "$work/used.json" "$work/refused.json") || fail "$output"
	pass
else
	say "  --  skipped: with no new migration the release can open the upgraded database"
fi

begin "restore the backup and run the release again"
mkdir -m 700 "$work/restored"
tar -xzf "$work/backup.tar.gz" -C "$work/restored"
tool snapshot "$work/restored" "$work/restored.json"
output=$(tool identical "$work/old.json" "$work/restored.json") || fail "$output"
start old "$work/restored"
record "$work/api-restored"
output=$(tool api "$work/api-old" "$work/api-restored" "$from" --exact) || fail "$output"
next_code
call 200 jar:f POST /api/v1/session "$(credentials "$password_new" "$code")"
call 200 "$token" GET /api/v1/devices/me
call 201 "$key" POST /api/v1/notify '{"title":"After the rollback"}'
stop
pass

step "Result"
say "$from upgrades to the current checkout: $checks_passed checks passed in ${SECONDS}s (released server from $old_source)."
