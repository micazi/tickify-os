#!/bin/sh
set -eu

repo_root=$(git rev-parse --show-toplevel)
cd "$repo_root"

node scripts/shared/check-staged-files.mjs
node scripts/shared/check-credentials.mjs

# The command adapter has already verified this exact staged snapshot.
if [ -n "${TICKIFY_EXPECTED_COMMIT_TREE:-}" ]; then
	if [ "$(git write-tree)" != "$TICKIFY_EXPECTED_COMMIT_TREE" ]; then
		printf '%s\n' 'pre-commit: staged changes differ from the verified snapshot.' >&2
		exit 1
	fi
	exit 0
fi

staged_files=$(git diff --cached --name-only --diff-filter=ACMR)
if [ -z "$staged_files" ]; then
	exit 0
fi

# Validate VERSION if staged.
version_staged=0
while IFS= read -r file; do
	if [ "$file" = "VERSION" ]; then
		version_staged=1
		break
	fi
done <<EOF
$staged_files
EOF

if [ "$version_staged" -eq 1 ]; then
	raw_version=$(git show ':VERSION' | tr -d ' \t\r\n')
	if [ -z "$raw_version" ]; then
		printf 'pre-commit: VERSION must not be empty\n' >&2
		exit 1
	fi
	base_version=${raw_version%%+*}
	if ! printf '%s\n' "$base_version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$'; then
		printf "pre-commit: invalid VERSION '%s' (expected SemVer, e.g. 1.0.0 or 1.0.0-rc+26120212)\n" "$raw_version" >&2
		exit 1
	fi
	case "$raw_version" in
		*+*)
			build_meta=${raw_version#*+}
			if ! printf '%s\n' "$build_meta" | grep -Eq '^[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*$'; then
				printf "pre-commit: invalid build metadata in VERSION '%s'\n" "$raw_version" >&2
				exit 1
			fi
			;;
	esac
fi

# Verify staged Go blobs with gofmt.
go_files=''
while IFS= read -r file; do
	[ -z "$file" ] && continue
	case "$file" in
		*.go)
			if [ -z "$go_files" ]; then
				go_files=$file
			else
				go_files="$go_files
$file"
			fi
			;;
	esac
done <<EOF
$staged_files
EOF

if [ -n "$go_files" ]; then
	if ! command -v gofmt >/dev/null 2>&1; then
		printf 'pre-commit: gofmt not found in PATH\n' >&2
		exit 1
	fi
	unformatted=''
	while IFS= read -r file; do
		[ -z "$file" ] && continue
		if [ -n "$(git show ":$file" | gofmt -l)" ]; then
			if [ -z "$unformatted" ]; then
				unformatted=$file
			else
				unformatted="$unformatted
$file"
			fi
		fi
	done <<EOF
$go_files
EOF
	if [ -n "$unformatted" ]; then
		printf 'pre-commit: unformatted Go file(s) staged (run gofmt -w and re-stage):\n%s\n' "$unformatted" >&2
		exit 1
	fi
fi

# When web inputs are staged, check TypeScript and embedded dist/ parity.
web_changed=0
dist_staged=0
while IFS= read -r file; do
	[ -z "$file" ] && continue
	case "$file" in
		web/src/*|web/index.html|web/package.json|web/package-lock.json|web/vite.config.ts|web/tsconfig.json|web/public/*)
			web_changed=1
			;;
		internal/server/web/dist/*)
			dist_staged=1
			;;
	esac
done <<EOF
$staged_files
EOF

if [ "$web_changed" -eq 1 ]; then
	if [ "$dist_staged" -eq 0 ]; then
		printf 'pre-commit: web/ changes are staged without internal/server/web/dist/ updates. Run: npm --prefix web run build\n' >&2
		exit 1
	fi
	tsc_bin="$repo_root/web/node_modules/.bin/tsc"
	if [ ! -x "$tsc_bin" ]; then
		printf 'pre-commit: %s not found or not executable. Run: npm --prefix web ci\n' "$tsc_bin" >&2
		exit 1
	fi
	"$tsc_bin" --noEmit -p "$repo_root/web/tsconfig.json"
fi
