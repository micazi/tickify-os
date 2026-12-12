#!/bin/sh
set -eu

if [ "${TICKIFY_CHANGELOG_AMENDING:-0}" = "1" ]; then
	exit 0
fi

repo_root=$(git rev-parse --show-toplevel)
cd "$repo_root"

subject=$(git log -1 --format=%s HEAD | tr -d '\r')
if ! printf '%s\n' "$subject" | grep -Eq '^release: [0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(: .+)?$'; then
	exit 0
fi

rest=${subject#release: }
case "$rest" in
	*': '*)
		rel_ver=${rest%%: *}
		rel_msg=${rest#*: }
		;;
	*)
		rel_ver=$rest
		rel_msg=''
		;;
esac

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

if [ "$already_present" -eq 1 ]; then
	exit 0
fi

entries=''
if git rev-parse --verify --quiet HEAD^ >/dev/null 2>&1; then
	prev_release=$(git log --grep='^release: ' --format=%H -n 1 HEAD^ 2>/dev/null || true)
	if [ -n "$prev_release" ]; then
		range="${prev_release}..HEAD^"
	else
		range='HEAD^'
	fi

	commits=$(git log --no-merges --format=%s "$range")
	while IFS= read -r subj; do
		[ -z "$subj" ] && continue
		if printf '%s\n' "$subj" | grep -Eq '^(feat|fix|test|docs|style|perf|chore|refactor)(\([a-z][a-z0-9-]*\))?!?: .+'; then
			header=${subj%%: *}
			desc=${subj#*: }
			bang=''
			case "$header" in
				*!)
					bang='!'
					header=${header%!}
					;;
			esac
			upper_header=$(printf '%s' "$header" | tr 'a-z' 'A-Z')
			entry="- **${upper_header}${bang}**: ${desc}"
			if [ -z "$entries" ]; then
				entries=$entry
			else
				entries="$entries
$entry"
			fi
		fi
	done <<EOF
$commits
EOF
fi

tmp_changelog=$(mktemp "$repo_root/.changelog.XXXXXX")
{
	if [ -n "$rel_msg" ]; then
		printf '## %s: %s\n' "$rel_ver" "$rel_msg"
	else
		printf '## %s\n' "$rel_ver"
	fi
	if [ -n "$entries" ]; then
		printf '\n%s\n' "$entries"
	fi
	if [ -f "$changelog_file" ] && [ -s "$changelog_file" ]; then
		printf '\n'
		cat "$changelog_file"
	fi
} > "$tmp_changelog"

mv "$tmp_changelog" "$changelog_file"
git add CHANGELOG.md
TICKIFY_CHANGELOG_AMENDING=1 git commit --amend --no-edit --no-verify -- CHANGELOG.md
