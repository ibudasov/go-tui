#!/bin/sh
# Update an example recording and the examples index.
# Usage: ./update.sh table/table-auto
set -eu

if [ "$#" -ne 1 ]; then
    printf 'Usage: %s <example-path>\n' "$0" >&2
    exit 2
fi

EXAMPLES=$(CDPATH= cd -- "$(dirname "$0")" && pwd -P)
if ! EXAMPLE=$(CDPATH= cd -- "$EXAMPLES/$1" 2>/dev/null && pwd -P); then
    printf 'Example directory not found: %s\n' "$1" >&2
    exit 1
fi
case "$EXAMPLE/" in
    "$EXAMPLES/"*) ;;
    *) printf 'Example must be inside %s: %s\n' "$EXAMPLES" "$1" >&2; exit 1 ;;
esac
if [ ! -f "$EXAMPLE/main.go" ]; then
    printf 'Example has no main.go: %s\n' "$1" >&2
    exit 1
fi

cd "$EXAMPLE"
"$EXAMPLES/record.sh"
"$EXAMPLES/index.sh"
