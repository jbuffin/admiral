#!/bin/sh
# Refuses a tag or inputs windows-release.yml cannot release, and prints the
# tag's version and commit. Run it in a checkout that has the tags.
#
#   sh check.sh <tag> <dry_run: true|false> <dry_run_id>
set -eu
tag=$1 dry_run=$2 dry_run_id=$3

refuse() { echo "::error::$*" >&2; exit 1; }

# matches <value> <pattern> holds when the whole value does; grep alone takes any one line of it.
matches() {
	case $1 in *'
'*) return 1 ;; esac
	printf '%s\n' "$1" | grep -Eq "$2"
}

matches "$tag" '^v[0-9]+\.[0-9]+\.[0-9]+$' || refuse "tag must be an existing v<x.y.z> tag"
case $dry_run in
true) ;;
false) matches "$dry_run_id" '^[0-9]+$' || refuse "a real run needs dry_run_id, the run ID of the dry run whose files to attach" ;;
*) refuse "dry_run must be true or false" ;;
esac
commit=$(git rev-parse -q --verify "refs/tags/$tag^{commit}") || refuse "there is no tag $tag"
for path in packaging/makezip packaging/install.ps1 cmd/admiralw; do
	git cat-file -e "$commit:$path" 2>/dev/null || refuse "$tag predates the Windows port: it has no $path"
done
echo "version=${tag#v}"
echo "commit=$commit"
