#!/bin/sh
set -eu

project_dir=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)

usage() {
	cat <<'EOF'
Usage: ./scripts/admin/install-hooks.sh [options]

Configure Git in tickify-os to use .githooks/ via core.hooksPath.

Options:
  -h, --help       Show this help message and exit
  --uninstall      Unset core.hooksPath
EOF
}

uninstall=0
while [ $# -gt 0 ]; do
	case "$1" in
		-h|--help)
			usage
			exit 0
			;;
		--uninstall)
			uninstall=1
			shift
			;;
		*)
			printf 'Unknown option: %s\n' "$1" >&2
			usage >&2
			exit 2
			;;
	esac
done

cd "$project_dir"

if ! git rev-parse --git-dir >/dev/null 2>&1; then
	printf 'Not inside a Git repository: %s\n' "$project_dir" >&2
	exit 1
fi

if [ "$uninstall" -eq 1 ]; then
	if git config --get core.hooksPath >/dev/null 2>&1; then
		git config --unset core.hooksPath
		printf '%s\n' 'Unset core.hooksPath.'
	else
		printf '%s\n' 'core.hooksPath is already unset.'
	fi
	exit 0
fi

for hook in pre-commit commit-msg post-commit pre-push; do
	hook_path="$project_dir/.githooks/$hook"
	if [ ! -f "$hook_path" ]; then
		printf 'Missing hook file: %s\n' "$hook_path" >&2
		exit 1
	fi
	chmod +x "$hook_path"
done

git config core.hooksPath .githooks
printf '%s\n' 'Configured Git core.hooksPath to .githooks'
