#!/bin/sh
set -eu

project_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
if [ "${1:-}" = --pre-push ]; then
    cd "$project_dir"
    go vet ./...
    go test ./...
    exec npm --prefix web test
fi

if [ "$#" -gt 1 ]; then
    printf '%s\n' 'Usage: scripts/test.sh [source-directory]' >&2
    exit 2
fi
if [ "$#" -eq 1 ]; then
    cd -- "$1"
else
    cd "$project_dir"
fi

# Keep intermediate output off the source tree, especially Vite's embedded output.
temp_dir=$(mktemp -d "${TMPDIR:-/tmp}/tickify-os-verify.XXXXXX")
trap 'rm -rf -- "$temp_dir"' EXIT
trap 'exit 1' HUP INT TERM

raw_version=$(tr -d ' \t\r\n' < VERSION)
base_version=${raw_version%%+*}
if ! printf '%s\n' "$base_version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$'; then
    printf '%s\n' 'verify: invalid VERSION' >&2
    exit 1
fi
case "$raw_version" in
    *+*)
        if ! printf '%s\n' "${raw_version#*+}" | grep -Eq '^[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*$'; then
            printf '%s\n' 'verify: invalid build metadata in VERSION' >&2
            exit 1
        fi
        ;;
esac

unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then
    printf 'Unformatted Go files:\n%s\n' "$unformatted" >&2
    exit 1
fi

go vet ./...
go test -race -count=1 ./...

if [ ! -x web/node_modules/.bin/tsc ] || [ ! -x web/node_modules/.bin/vite ]; then
    npm --prefix web ci --prefer-offline
fi
npm --prefix web test
npm --prefix web run build -- --outDir "$temp_dir/dist"
if ! diff -qr internal/server/web/dist "$temp_dir/dist"; then
    printf '%s\n' 'verify: embedded dashboard differs from the verification build. Run npm --prefix web run build and stage the dist changes for a commit.' >&2
    exit 1
fi

go build -buildvcs=false -o "$temp_dir/tickify" ./cmd/tickify
