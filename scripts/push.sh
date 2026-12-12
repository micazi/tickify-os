#!/bin/sh
set -eu

usage() {
    printf '%s\n' 'Usage: ./scripts/push.sh [--dry-run] <remote>...'
}

dry_run=0
case "${1:-}" in
    --dry-run) dry_run=1; shift ;;
    --help|-h) usage; exit 0 ;;
esac
if [ "$#" -eq 0 ]; then
    usage >&2
    exit 2
fi

repo_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd -P)
cd "$repo_root"
if [ "$(git rev-parse --show-toplevel)" != "$repo_root" ]; then
    printf '%s\n' 'push: initialize the Tickify OS Git checkout first' >&2
    exit 1
fi
remote_names=$(git remote)
for remote do
    case "$remote" in
        ''|-*)
            usage >&2
            exit 2
            ;;
    esac
    if ! printf '%s\n' "$remote_names" | grep -Fxq -- "$remote"; then
        printf 'push: Git remote %s is not configured\n' "$remote" >&2
        exit 2
    fi
done

branch_ref=$(git symbolic-ref --quiet HEAD) || {
    printf '%s\n' 'push: check out the branch to push first' >&2
    exit 1
}
commit=$(git rev-parse --verify 'HEAD^{commit}')
refspec="$commit:$branch_ref"

temp_dir=$(mktemp -d "${TMPDIR:-/tmp}/tickify-os-push.XXXXXX")
trap 'rm -rf -- "$temp_dir"' EXIT
trap 'exit 1' HUP INT TERM
mkdir "$temp_dir/source"
git archive --format=tar --output="$temp_dir/source.tar" "$commit"
tar -xf "$temp_dir/source.tar" -C "$temp_dir/source"
"$repo_root/scripts/test.sh" "$temp_dir/source"

failed=0
# The pinned snapshot already passed verification. Run Git hooks on live pushes.
for remote do
    if git push --dry-run --no-verify --no-follow-tags --recurse-submodules=no "$remote" "$refspec"; then
        printf 'push: %s preflight passed for %s\n' "$remote" "$branch_ref"
    else
        printf 'push: %s preflight failed for %s\n' "$remote" "$branch_ref" >&2
        failed=1
    fi
done
if [ "$failed" -ne 0 ] || [ "$dry_run" -eq 1 ]; then
    exit "$failed"
fi

for remote do
    if git push --no-follow-tags --recurse-submodules=no "$remote" "$refspec"; then
        printf 'push: %s updated %s from %s\n' "$remote" "$branch_ref" "$commit"
    else
        printf 'push: %s failed to update %s\n' "$remote" "$branch_ref" >&2
        failed=1
    fi
done
exit "$failed"
