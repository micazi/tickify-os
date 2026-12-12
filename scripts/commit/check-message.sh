#!/bin/sh
set -eu

if [ $# -lt 1 ] || [ ! -f "$1" ]; then
	printf 'commit-msg: missing commit message file\n' >&2
	exit 2
fi

subject=$(head -n 1 "$1" | tr -d '\r')

# The command adapter verifies an isolated staged snapshot before committing.
if [ -n "${TICKIFY_EXPECTED_COMMIT_TREE:-}" ]; then
	repo_root=$(git rev-parse --show-toplevel)
	checker="$repo_root/scripts/shared/check-commit-message.mjs"
	case "$subject" in
		release:*|release\(*)
			raw_version=$(git show ':VERSION' | tr -d ' \t\r\n')
			node "$checker" --release-version "${raw_version%%+*}" -- "$1"
			;;
		*)
			node "$checker" -- "$1"
			;;
	esac

	if [ "$(git write-tree)" != "$TICKIFY_EXPECTED_COMMIT_TREE" ]; then
		printf '%s\n' 'commit-msg: staged changes differ from the verified snapshot.' >&2
		exit 1
	fi
	exit 0
fi

case "$subject" in
	'Merge '*|'Revert "'*|'fixup! '*|'squash! '*)
		exit 0
		;;
esac

case "$subject" in
	release:*)
		if ! printf '%s\n' "$subject" | grep -Eq '^release: [0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(: .+)?$'; then
			printf "commit-msg: invalid release commit subject '%s'\n" "$subject" >&2
			printf 'Expected: release: <semver> or release: <semver>: <message>\n' >&2
			exit 1
		fi

		rest=${subject#release: }
		case "$rest" in
			*': '*)
				rel_ver=${rest%%: *}
				;;
			*)
				rel_ver=$rest
				;;
		esac

		repo_root=$(git rev-parse --show-toplevel)
		cd "$repo_root"

		if ! git cat-file -e :VERSION 2>/dev/null; then
			printf 'commit-msg: VERSION must be staged before committing a release.\n' >&2
			exit 1
		fi
		if ! git diff --quiet -- VERSION; then
			printf 'commit-msg: VERSION has unstaged changes. Stage VERSION first (git add VERSION).\n' >&2
			exit 1
		fi

		raw_version=$(git show ':VERSION' | tr -d ' \t\r\n')
		version_base=${raw_version%%+*}
		if [ "$version_base" != "$rel_ver" ]; then
			printf "commit-msg: release version '%s' does not match staged VERSION '%s' (base '%s'). Update and stage VERSION first.\n" "$rel_ver" "$raw_version" "$version_base" >&2
			exit 1
		fi

		changelog_file="$repo_root/CHANGELOG.md"
		already_present=0
		if [ -f "$changelog_file" ]; then
			while IFS= read -r line || [ -n "$line" ]; do
				line=$(printf '%s' "$line" | tr -d '\r')
				case "$line" in
					"## ${rel_ver}"|"## ${rel_ver}: "*)
						already_present=1
						break
						;;
				esac
			done < "$changelog_file"
		fi

		if [ "$already_present" -eq 0 ] && [ -f "$changelog_file" ] && ! git diff --quiet -- CHANGELOG.md; then
			printf 'commit-msg: CHANGELOG.md has unstaged changes; stage or stash them before creating a release commit.\n' >&2
			exit 1
		fi

		exit 0
		;;
esac

repo_root=$(git rev-parse --show-toplevel)
exec node "$repo_root/scripts/shared/check-commit-message.mjs" -- "$1"
