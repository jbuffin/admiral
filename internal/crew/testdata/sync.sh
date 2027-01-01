#!/bin/sh
# Re-vendors the shared fixtures from a local jbuffin/skills checkout, keeping symlinks,
# and records the checkout's short commit in each folder's SOURCE.
# Usage: internal/crew/testdata/sync.sh <path to the skills checkout> [crew-resolution|mission-files]
set -eu

usage() { echo "usage: $0 <path to the skills checkout> [crew-resolution|mission-files]" >&2; exit 2; }
[ $# -eq 1 ] || [ $# -eq 2 ] || usage
case "${2-}" in
"") folders="crew-resolution mission-files" ;;
crew-resolution | mission-files) folders=$2 ;;
*) usage ;;
esac

# Every folder is checked before any is replaced.
for folder in $folders; do
	from="$1/fixtures/$folder"
	[ -d "$from" ] || { echo "$from not found" >&2; exit 1; }
	changes=$(git -C "$1" status --porcelain -- "fixtures/$folder")
	if [ -n "$changes" ]; then
		echo "the fixtures in $1 have uncommitted changes; the recorded commit would be wrong" >&2
		exit 1
	fi
done
sha=$(git -C "$1" rev-parse --short HEAD)

here="$(cd "$(dirname "$0")" && pwd)"
for folder in $folders; do
	rm -rf "${here:?}/$folder"
	cp -RP "$1/fixtures/$folder" "$here/$folder"
	printf 'jbuffin/skills %s\n' "$sha" >"$here/$folder/SOURCE"
	echo "synced $folder from jbuffin/skills $sha"
done
