#!/bin/sh
set -u
name=$(basename "$0" .sh)
lock=web/package-lock.json
tracked=$(git ls-files -- "$lock") || exit 2
if [ -z "$tracked" ]; then
	printf '%s: %s\n' "$name" "$lock is not tracked, so its install scripts cannot be checked" >&2
	exit 1
fi
found=$(jq -r '.packages | to_entries[] | select(.value.hasInstallScript == true) | .key' "$lock") || exit 2
# An install script runs code on every npm ci, so a new one needs a read before it lands.
bad=$(printf '%s\n' "$found" | grep -vxE 'node_modules/esbuild|node_modules/fsevents|node_modules/vite/node_modules/fsevents' | grep -v '^$')
[ -z "$bad" ] && exit 0
printf '%s: %s\n' "$name" "read each package's install script below, then add it to the list in scripts/checks/install-scripts.sh" >&2
printf '%s\n' "$bad" >&2
exit 1
