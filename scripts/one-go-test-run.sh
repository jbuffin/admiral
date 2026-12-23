#!/bin/sh
# Runs its command once no other worktree on this Mac is running one through here: many Go test runs at once,
# each running programs it then deletes, can crash macOS's syspolicyd and freeze the screen.
# The kernel drops the lock when lockf ends, however it ends, so a killed run leaves nothing to clean up.
# Linux has no lockf and runs the command as it is.
set -u
if [ -n "${GO_TEST_LOCK_HELD:-}" ] || ! command -v lockf >/dev/null 2>&1; then
	exec "$@"
fi
dir=$HOME/Library/Caches/admiral-tests
mkdir -p "$dir" || exit 1
lock=$dir/go-test.lock
lockf -k -s -t 0 "$lock" true || echo "waiting for another Go test run on this Mac to end ($lock)" >&2
export GO_TEST_LOCK_HELD=1
exec lockf -k "$lock" "$@"
