#!/bin/sh
set -u
name=$(basename "$0" .sh)
lock=web/package-lock.json
tracked=$(git ls-files -- "$lock") || exit 2
[ -n "$tracked" ] || exit 0
found=$(jq -r '.packages | to_entries[] | select(.value.hasInstallScript == true) | .key' "$lock") || exit 2
# esbuild and fsevents are the dependencies known to run code at install time.
bad=$(printf '%s\n' "$found" | grep -vxE 'node_modules/esbuild|node_modules/fsevents|node_modules/vite/node_modules/fsevents' | grep -v '^$')
[ -z "$bad" ] && exit 0
printf '%s: %s\n' "$name" "read each package's install script below, then add it to the list in scripts/checks/install-scripts.sh" >&2
printf '%s\n' "$bad" >&2
exit 1
