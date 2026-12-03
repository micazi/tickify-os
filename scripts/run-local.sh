#!/bin/sh
set -eu

caller_dir=$PWD
project_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)

usage() {
	cat <<'EOF'
Usage: ./scripts/run-local.sh [options] [--] [tickify args...]

Options:
  -h, --help             Show this help message and exit
  --env-file <path>      Load environment variables from <path> (overrides ENV_FILE)
  --build-web            Run `npm --prefix web run build` before compiling Go
  --no-vite              Do not start Vite even when ENABLE_LIVE_DEV_SERVER=true
  --                     Pass remaining arguments directly to tickify

Examples:
  ./scripts/run-local.sh
  ./scripts/run-local.sh --build-web
  ./scripts/run-local.sh --no-vite
  ./scripts/run-local.sh admin reset
  LOG_LEVEL=debug ./scripts/run-local.sh --env-file .env.local
EOF
}

env_file_arg=''
build_web=0
no_vite=0

while [ $# -gt 0 ]; do
	case "$1" in
		-h|--help)
			usage
			exit 0
			;;
		--env-file)
			if [ $# -lt 2 ]; then
				printf '%s\n' '--env-file requires a file path.' >&2
				exit 2
			fi
			env_file_arg=$2
			shift 2
			;;
		--env-file=*)
			env_file_arg=${1#--env-file=}
			if [ -z "$env_file_arg" ]; then
				printf '%s\n' '--env-file requires a non-empty file path.' >&2
				exit 2
			fi
			shift
			;;
		--build-web)
			build_web=1
			shift
			;;
		--no-vite)
			no_vite=1
			shift
			;;
		--)
			shift
			break
			;;
		-*)
			printf 'Unknown option: %s\n' "$1" >&2
			usage >&2
			exit 2
			;;
		*)
			break
			;;
	esac
done

is_default_env=0
if [ -n "$env_file_arg" ]; then
	env_file=$env_file_arg
elif [ -n "${ENV_FILE:-}" ]; then
	env_file=$ENV_FILE
else
	env_file="$project_dir/.env"
	is_default_env=1
fi

case "$env_file" in
	/*) ;;
	*) env_file="$caller_dir/$env_file" ;;
esac

cd "$project_dir"

if [ ! -f "$env_file" ]; then
	if [ "$is_default_env" -eq 1 ]; then
		printf '%s\n' 'Missing .env. Copy .env.example to .env first.' >&2
	else
		printf 'Missing env file: %s\n' "$env_file" >&2
	fi
	exit 1
fi

trim_left() {
	val=$1
	while :; do
		case "$val" in
			' '*) val=${val# } ;;
			'	'*) val=${val#	} ;;
			*) break ;;
		esac
	done
	printf '%s' "$val"
}

trim_right() {
	val=$1
	while :; do
		case "$val" in
			*' ') val=${val% } ;;
			*'	') val=${val%	} ;;
			*) break ;;
		esac
	done
	printf '%s' "$val"
}

load_env_file() {
	file_path=$1
	cr=$(printf '\r')
	loaded_keys=''
	line_no=0

	while IFS= read -r line || [ -n "$line" ]; do
		line_no=$((line_no + 1))
		line=${line%$cr}
		trimmed=$(trim_left "$line")

		case "$trimmed" in
			''|'#'*) continue ;;
		esac

		case "$trimmed" in
			'export '*) trimmed=$(trim_left "${trimmed#export }") ;;
			'export	'*) trimmed=$(trim_left "${trimmed#export	}") ;;
		esac

		case "$trimmed" in
			*=*) ;;
			*)
				printf 'Invalid line %d in %s: expected KEY=VALUE.\n' "$line_no" "$file_path" >&2
				exit 1
				;;
		esac

		key=$(trim_right "${trimmed%%=*}")
		case "$key" in
			''|[0-9]*|*[!A-Za-z0-9_]*)
				printf 'Invalid variable name on line %d in %s.\n' "$line_no" "$file_path" >&2
				exit 1
				;;
		esac

		raw_val=$(trim_right "$(trim_left "${trimmed#*=}")")
		val=$raw_val
		if [ "${#raw_val}" -ge 2 ]; then
			case "$raw_val" in
				\"*\")
					val=${raw_val#\"}
					val=${val%\"}
					;;
				\'*\')
					val=${raw_val#\'}
					val=${val%\'}
					;;
			esac
		fi

		is_caller_override=0
		case " $loaded_keys " in
			*" $key "*) is_caller_override=0 ;;
			*)
				eval "if [ \"\${${key}+set}\" = set ]; then is_caller_override=1; fi"
				;;
		esac

		if [ "$is_caller_override" -eq 0 ]; then
			export "$key=$val"
			loaded_keys="$loaded_keys $key"
		fi
	done < "$file_path"
}

load_env_file "$env_file"

if [ "${ADMIN_PASSWORD:-}" = 'replace_with_a_strong_password' ]; then
	printf '%s\n' 'ADMIN_PASSWORD still uses the .env.example placeholder. Update it before running.' >&2
	exit 1
fi
if [ "${SECRET_KEY:-}" = 'replace_with_a_random_secret_at_least_32_characters' ]; then
	printf '%s\n' 'SECRET_KEY still uses the .env.example placeholder. Update it before running.' >&2
	exit 1
fi

is_subcommand=0
if [ $# -gt 0 ]; then
	is_subcommand=1
fi

run_vite=0
if [ "$is_subcommand" -eq 0 ] && [ "$no_vite" -eq 0 ] && [ "${ENABLE_LIVE_DEV_SERVER:-false}" = 'true' ]; then
	run_vite=1
fi

if ! command -v go >/dev/null 2>&1; then
	printf '%s\n' 'Missing Go toolchain (`go` not found on PATH). Install Go 1.26.10 or newer.' >&2
	exit 1
fi

if [ "$build_web" -eq 1 ] || [ "$run_vite" -eq 1 ]; then
	if ! command -v npm >/dev/null 2>&1; then
		printf '%s\n' 'Missing Node/npm (`npm` not found on PATH), required for dashboard build or live dev.' >&2
		exit 1
	fi
	if [ ! -d web/node_modules ]; then
		printf '%s\n' 'Missing web/node_modules. Run `npm --prefix web ci` first.' >&2
		exit 1
	fi
fi

if [ "$build_web" -eq 1 ]; then
	npm --prefix web run build
fi

if [ "$is_subcommand" -eq 0 ] && [ "${ENABLE_EMBEDDED_DASHBOARD:-true}" != 'false' ] && [ ! -f internal/server/web/dist/index.html ]; then
	printf '%s\n' 'Missing embedded dashboard assets (internal/server/web/dist/index.html). Re-run with --build-web or run `npm --prefix web run build`.' >&2
	exit 1
fi

mkdir -p .local/bin
bin_path="$project_dir/.local/bin/tickify"
app_version='dev'
if [ -f "$project_dir/VERSION" ]; then
	app_version=$(tr -d ' \t\r\n' < "$project_dir/VERSION")
fi
go build -ldflags "-X github.com/micazi/tickify-os/internal/core/config.AppVersion=${app_version}" -o "$bin_path" ./cmd/tickify

if [ "$run_vite" -eq 0 ]; then
	exec "$bin_path" "$@"
fi

api_host=${HOST:-127.0.0.1}
api_port=${PORT:-8080}
vite_port=${LIVE_DEV_SERVER_PORT:-5173}
data_dir=${DATA_DIR:-./.local/data}

printf 'Starting Tickify local dev environment:\n' >&2
printf '  API:       http://%s:%s\n' "$api_host" "$api_port" >&2
printf '  Vite UI:   http://127.0.0.1:%s\n' "$vite_port" >&2
printf '  DATA_DIR:  %s\n' "$data_dir" >&2

state_dir=$(mktemp -d "${TMPDIR:-/tmp}/tickify-dev.XXXXXX")
go_watcher_pid=''
vite_watcher_pid=''
sleep_pid=''
has_pkill=0
if command -v pkill >/dev/null 2>&1; then
	has_pkill=1
fi

stop_pid_tree() {
	pid=$1
	if [ -z "$pid" ]; then
		return 0
	fi
	kill -TERM "$pid" 2>/dev/null || true
	if [ "$has_pkill" -eq 1 ]; then
		pkill -TERM -P "$pid" 2>/dev/null || true
	fi
}

cleanup() {
	if [ -n "$sleep_pid" ]; then
		kill -TERM "$sleep_pid" 2>/dev/null || true
	fi
	if [ -f "$state_dir/vite.pid" ]; then
		stop_pid_tree "$(cat "$state_dir/vite.pid" 2>/dev/null || true)"
	fi
	if [ -f "$state_dir/go.pid" ]; then
		stop_pid_tree "$(cat "$state_dir/go.pid" 2>/dev/null || true)"
	fi
	if [ -n "$vite_watcher_pid" ]; then
		kill -TERM "$vite_watcher_pid" 2>/dev/null || true
	fi
	if [ -n "$go_watcher_pid" ]; then
		kill -TERM "$go_watcher_pid" 2>/dev/null || true
	fi
	if [ -n "$go_watcher_pid" ]; then
		wait "$go_watcher_pid" 2>/dev/null || true
	fi
	if [ -n "$vite_watcher_pid" ]; then
		wait "$vite_watcher_pid" 2>/dev/null || true
	fi
	rm -rf "$state_dir"
}

on_int() {
	trap - INT TERM EXIT
	cleanup
	exit 130
}

on_term() {
	trap - INT TERM EXIT
	cleanup
	exit 143
}

on_exit() {
	trap - INT TERM EXIT
	cleanup
}

trap on_int INT
trap on_term TERM
trap on_exit EXIT

start_watcher() {
	name=$1
	shift
	(
		trap '' INT
		child=''
		trap 'if [ -n "$child" ]; then kill -TERM "$child" 2>/dev/null || true; fi' TERM
		"$@" &
		child=$!
		printf '%s\n' "$child" > "$state_dir/$name.pid"
		set +e
		wait "$child"
		rc=$?
		set -e
		printf '%s\n' "$rc" > "$state_dir/$name.exit.tmp"
		mv "$state_dir/$name.exit.tmp" "$state_dir/$name.exit"
		exit "$rc"
	) &
}

start_watcher go "$bin_path"
go_watcher_pid=$!

start_watcher vite npm --prefix web run dev
vite_watcher_pid=$!

exit_code=0
while :; do
	if [ -f "$state_dir/go.exit" ]; then
		exit_code=$(cat "$state_dir/go.exit")
		if [ "$exit_code" -eq 0 ]; then
			exit_code=1
		fi
		break
	fi
	if [ -f "$state_dir/vite.exit" ]; then
		exit_code=$(cat "$state_dir/vite.exit")
		if [ "$exit_code" -eq 0 ]; then
			exit_code=1
		fi
		break
	fi
	sleep 1 &
	sleep_pid=$!
	wait "$sleep_pid" 2>/dev/null || true
	sleep_pid=''
done

trap - INT TERM EXIT
cleanup
exit "$exit_code"
