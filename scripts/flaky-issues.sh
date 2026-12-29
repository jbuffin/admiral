#!/bin/sh
# Files one GitHub issue per flaky Playwright test, or comments on the open one.
# A flaky test failed and then passed on a retry: the run stays green, and this
# issue is how the flake gets tracked to its fix (docs/agents/testing.md).
#
# Usage: scripts/flaky-issues.sh <flaky.json> <runner name>
# Reads GITHUB_* from Actions, GH_TOKEN for gh and TRACES_URL, the artifact
# holding the failed attempt's trace, when one was uploaded. With no file, it does nothing.
set -eu
report=$1
runner=$2
[ -s "$report" ] || exit 0

label=flaky
run_url="$GITHUB_SERVER_URL/$GITHUB_REPOSITORY/actions/runs/$GITHUB_RUN_ID"
case ${GITHUB_REF:-} in
refs/pull/*) where="PR #$(echo "$GITHUB_REF" | cut -d/ -f3) (\`${GITHUB_HEAD_REF:-}\`)" ;;
*) where="\`${GITHUB_REF_NAME:-unknown}\`" ;;
esac

# Every shard may run this at once; --force makes a second create a no-op update.
gh label create "$label" --force --color B60205 --description "A test that failed, then passed on a retry" >/dev/null

open=$(gh issue list --label "$label" --state open --limit 1000 --json number,title)
summary=${GITHUB_STEP_SUMMARY:-/dev/null}
printf '### Flaky tests (%s)\n\nEach failed, then passed on a retry. Fix it at its cause.\n\n' "$runner" >>"$summary"

jq -c '.[]' "$report" | while read -r flaky; do
	key=$(printf "%s\n" "$flaky" | jq -r .key)
	title=$(printf 'Flaky on %s: %s' "$runner" "$key" | cut -c1-250)
	file=$(printf "%s\n" "$flaky" | jq -r .file)
	line=$(printf "%s\n" "$flaky" | jq -r .line)
	attempts=$(printf "%s\n" "$flaky" | jq -r .attempts)
	error=$(printf "%s\n" "$flaky" | jq -r .error)
	step=$(printf "%s\n" "$flaky" | jq -r '.step // empty' | cut -c1-300)
	link="$GITHUB_SERVER_URL/$GITHUB_REPOSITORY/blob/$GITHUB_SHA/$file#L$line"
	seen="Failed, then passed on attempt $attempts, on $runner at \`$(echo "$GITHUB_SHA" | cut -c1-8)\` on $where: [run]($run_url).

~~~~text
${step:+$step

}$error
~~~~${TRACES_URL:+

[Trace of the failed attempt]($TRACES_URL), while GitHub keeps the artifact.}"
	number=$(printf "%s\n" "$open" | jq -r --arg t "$title" '[.[] | select(.title == $t)][0].number // empty')
	if [ -n "$number" ]; then
		gh issue comment "$number" --body "$seen" >/dev/null
	else
		number=$(gh issue create --label "$label" --title "$title" --body "[$file:$line]($link) is flaky: it failed, then passed on a retry, so the run stayed green. Each later flake adds a comment here.

A flake is a bug. Find the race and fix it at its cause, as docs/agents/testing.md says. A longer timeout or more retries is not a fix.

$seen" | sed 's|.*/||')
	fi
	printf -- '- %s: #%s\n' "$key" "$number" >>"$summary"
done
