#!/bin/sh
# Accepts a run as the dry run of a tag: this repository's windows-release.yml,
# started by hand on main, succeeded, and its files are still kept.
#
#   sh dryrun.sh <run id> <tag>
set -eu
id=$1 tag=$2

refuse() { echo "::error::run $id $*" >&2; exit 1; }

api=repos/$GITHUB_REPOSITORY/actions/runs/$id
run=$(gh api "$api" --jq '[.repository.full_name, .path, .event, .head_branch, .conclusion, .run_attempt] | @tsv' 2>&1) ||
	refuse "cannot be read: $run"
IFS='	' read -r repo path event branch conclusion attempt <<EOF
$run
EOF
[ "$repo" = "$GITHUB_REPOSITORY" ] || refuse "belongs to another repository"
[ "${path%%@*}" = .github/workflows/windows-release.yml ] || refuse "is of another workflow, not windows-release.yml"
[ "$event" = workflow_dispatch ] || refuse "was not started by workflow_dispatch"
[ "$branch" = main ] || refuse "did not run on main"
[ "$conclusion" = success ] || refuse "did not succeed"
# A re-run builds again under the same ID, so its files may not be the ones checked by hand.
[ "$attempt" = 1 ] || refuse "was re-run: make a new dry run"

# Only a dry run uploads this artifact, so a real run is refused here.
expired=$(gh api "$api/artifacts" --jq ".artifacts[] | select(.name == \"windows-$tag\") | .expired" 2>&1) ||
	refuse "cannot list its files: $expired"
case $expired in
false) ;;
true) refuse "has expired: make a new dry run" ;;
*) refuse "has no windows-$tag files: give the ID of a dry run of $tag" ;;
esac
