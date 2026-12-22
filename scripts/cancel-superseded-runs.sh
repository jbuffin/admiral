#!/bin/sh
# Cancels a pull request's superseded CI runs: for each workflow, every unfinished
# run but the one with the newest check suite. GitHub reads a required check from
# the newest suite, and one stack push can start two runs of a workflow for the
# same commit, so a workflow's own cancel-in-progress may cancel the run that counts.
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
	| group_by(.path)[]
	| sort_by(.check_suite_id)[:-1][]
	| select(.status != "completed")
	| .id')

status=0
for id in $superseded; do
	echo "Canceling superseded run $id"
	gh api --method POST "repos/$GITHUB_REPOSITORY/actions/runs/$id/cancel" >/dev/null && continue
	# A run that finished since the listing refuses the cancel.
	[ "$(gh api "repos/$GITHUB_REPOSITORY/actions/runs/$id" --jq .status)" = completed ] || status=1
done
exit $status
