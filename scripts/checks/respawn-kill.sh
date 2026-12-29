#!/bin/sh
set -u
name=$(basename "$0" .sh)
hits=$(git grep -nE 'respawn-(pane|window)(",.*"-k"| (([^;&|"]|"[^"]*")* )?-k)' -- '*.go' \
	':!internal/sessionhost/paneenv.go' ':!internal/sessionhost/tmuxtest/respawn.go' \
	':!internal/cli/guard_tmux.go' ':!internal/cli/guard_runners_test.go')
status=$?
[ "$status" -le 1 ] || exit 2
[ -z "$hits" ] && exit 0
printf '%s: %s\n' "$name" "end the pane's program before respawning it (respawnIsolated, or tmuxtest.Respawn in a test): a respawn that kills it can hang the tmux server" >&2
printf '%s\n' "$hits" >&2
exit 1
