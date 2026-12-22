#!/bin/sh
set -u
name=$(basename "$0" .sh)
found=$(git grep -nE '^[^#]*cancel-in-progress:' -- '.github/workflows')
[ $? -le 1 ] || exit 2
hits=$(printf '%s\n' "$found" | grep -vE 'cancel-in-progress: *false *(#.*)?$')
[ -z "$hits" ] && exit 0
printf '%s: %s\n' "$name" "let supersede.yml cancel older runs; cancel-in-progress can cancel the run GitHub reads a required check from, which blocks the merge" >&2
printf '%s\n' "$hits" >&2
exit 1
