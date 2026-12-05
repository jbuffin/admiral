#!/bin/sh
set -u
name=$(basename "$0" .sh)
hits=$(git grep -nE "crewApi\(\{ *key[ :,}]" -- 'web/src')
status=$?
[ "$status" -le 1 ] || exit 2
[ -z "$hits" ] && exit 0
printf '%s: %s\n' "$name" "pass the LocalFleet from localFleet(), so another station's fleet cannot reach this station's crew" >&2
printf '%s\n' "$hits" >&2
exit 1
