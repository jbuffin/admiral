#!/bin/sh
# The leash over one test directory: sh leash.sh <dir> <tmux>, with stdin a pipe the test process holds.
# It reads one line. "done" means the test cleaned up after itself. Anything else ("reap", or end of file because
# the test process died) kills what the test left under <dir>, then removes <dir>.
# Shared by Go's tmuxtest (embedded) and web/e2e/fixtures.ts; change it for both.
read -r word
[ "$word" = done ] && exit 0
dir=$1 tmux=$2
# A process the test held, such as an Admiral that would start its server again: only while it still runs what it
# ran when held, since a pid that exited since may have been reused.
if [ -f "$dir/.leash-pids" ]; then
	tab=$(printf '\t')
	while IFS=$tab read -r pid argv0; do
		case "$(ps -o args= -p "$pid" 2>/dev/null)" in "$argv0"*) kill -9 "$pid" 2>/dev/null ;; esac
	done <"$dir/.leash-pids"
fi
# Each kill-server is bounded: a server that stopped answering would hold it forever, and the pkill below ends it.
find "$dir" -type s 2>/dev/null | while read -r sock; do
	"$tmux" -S "$sock" kill-server 2>/dev/null &
	client=$!
	# && so a sleep ended by the pkill below never kills a pid that wait already reaped.
	(sleep 10 && kill -9 "$client" 2>/dev/null) &
	bound=$!
	wait "$client"
	pkill -P "$bound" 2>/dev/null; kill "$bound" 2>/dev/null
done
# A server whose socket is gone still names it with -S. -9: a stuck server never handles TERM, and kill-server above
# already hung up the panes of every server that answered.
pkill -KILL -f -- "-S $dir/" 2>/dev/null
real=$(cd "$dir" 2>/dev/null && pwd -P)
[ -n "$real" ] && [ "$real" != "$dir" ] && pkill -KILL -f -- "-S $real/" 2>/dev/null
rm -rf "$dir"
