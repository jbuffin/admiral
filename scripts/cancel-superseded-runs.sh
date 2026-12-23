#!/bin/sh
# Cancels a pull request's superseded CI runs: every unfinished run of a commit other
# than the one the newest CI or Linux run is for. A push doesn't start a macOS run, so
# macOS can't say which commit that is: a label added as a push lands can start the old
# commit's macOS run last. One stack push can start two runs of a workflow for the same
# commit, and both must finish: a canceled one stays in the commit's check rollup and
# turns it red, although the other run passed.
#
# Usage: scripts/cancel-superseded-runs.sh <PR number> <head branch>
# Reads GITHUB_REPOSITORY from Actions and GH_TOKEN for gh.
set -eu
pr=$1
branch=$2

runs=$(gh api --method GET "repos/$GITHUB_REPOSITORY/actions/runs" \
	-f event=pull_request -f branch="$branch" -F per_page=100)
superseded=$(printf '%s\n' "$runs" | jq -r --argjson pr "$pr" '
	[.workflow_runs[]
		| select(.path | test("/(ci|linux|macos)\\.yml"))
		| select(any(.pull_requests[]; .number == $pr))]
	| (map(select(.path | test("/(ci|linux)\\.yml"))) | max_by(.check_suite_id).head_sha) as $head
	| .[]
	| select($head != null and .head_sha != $head and .status != "completed")
	| .id')

status=0
for id in $superseded; do
	echo "Canceling superseded run $id"
	gh api --method POST "repos/$GITHUB_REPOSITORY/actions/runs/$id/cancel" >/dev/null && continue
	# A run that finished since the listing refuses the cancel.
	[ "$(gh api "repos/$GITHUB_REPOSITORY/actions/runs/$id" --jq .status)" = completed ] || status=1
done
exit $status
