#!/bin/sh
set -u
name=$(basename "$0" .sh)
found=$(git grep -nE '^[^#]*cancel-in-progress:' -- '.github/workflows')
[ $? -le 1 ] || exit 2
hits=$(printf '%s\n' "$found" | grep -vE 'cancel-in-progress: *false *(#.*)?$')
[ -z "$hits" ] && exit 0
printf '%s: %s\n' "$name" "let supersede.yml cancel older runs; cancel-in-progress can cancel one of two runs for the same commit, which leaves the PR red" >&2
printf '%s\n' "$hits" >&2
exit 1
