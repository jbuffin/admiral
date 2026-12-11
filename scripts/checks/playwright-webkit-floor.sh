#!/bin/sh
set -u
name=$(basename "$0" .sh)
hits=$(git grep -nE '"@playwright/test": *"[^0-9]*1\.(([0-9]|[1-5][0-9]|6[0-3])\.|64\.0")' -- 'web/package.json')
status=$?
[ "$status" -le 1 ] || exit 2
[ -z "$hits" ] && exit 0
printf '%s: %s\n' "$name" "keep @playwright/test at 1.64.1 or newer; older Linux WebKit builds crash their network process (libsoup use-after-free)" >&2
printf '%s\n' "$hits" >&2
exit 1
