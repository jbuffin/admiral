#!/bin/sh
# A unit test waits on a signal, never on the clock: time.Sleep in a test passes
# on a quiet machine and flakes on a loaded runner. unit-test-sleep.baseline holds
# each file's count from before this check; a file may only go down. Lower its
# line when you remove a sleep, and delete the line at zero.
set -u
name=$(basename "$0" .sh)
baseline=scripts/checks/unit-test-sleep.baseline

# The checks' own tests hold sleeps as fixture strings.
counts=$(git grep -c 'time\.Sleep(' -- '*_test.go' ':!e2e/*' ':!scripts/checks/*')
status=$?
[ "$status" -le 1 ] || exit 2

over=$(printf '%s\n' "$counts" | awk -F: -v base="$baseline" '
	BEGIN { while ((getline line < base) > 0) { split(line, f, " "); allowed[f[1]] = f[2] } }
	$0 != "" {
		have = $2 + 0; may = ($1 in allowed) ? allowed[$1] + 0 : 0
		if (have > may) printf "%s: %d time.Sleep, %d allowed\n", $1, have, may
		else if (have < may) printf "LOWER %s: %d time.Sleep, baseline says %d\n", $1, have, may
	}')
[ -z "$over" ] && exit 0
printf '%s: %s\n' "$name" "wait on a channel, a gate or an injected clock, not time.Sleep (docs/agents/testing.md); lower $baseline when a count drops" >&2
printf '%s\n' "$over" >&2
exit 1
