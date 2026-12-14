#!/bin/sh
# One-off: removes the permission prompts e2e tests wrote into Admiral's logs. With no ship running, run
#   sh scripts/clean-test-permissions.sh ~/.admiral/permissions
# Before it changes anything it copies the directory to <dir>.bak-<timestamp>.
set -eu

[ $# -eq 1 ] && [ -d "$1" ] || { echo "usage: $0 <permissions directory>" >&2; exit 2; }
command -v jq >/dev/null || { echo "$0: jq is required" >&2; exit 2; }
dir=$1
while [ "${dir%/}" != "$dir" ] && [ "$dir" != / ]; do dir=${dir%/}; done

tmp=$(mktemp -d)
trap 'rm -rf "${tmp:?}"' EXIT
: >"$tmp/ids"

# Selects each test ask (a crew mate or scout Bash call with no command and no cwd) and its answers, as $i and the line.
# shellcheck disable=SC2016
find_lines='
[inputs | (try fromjson catch null) | if type == "object" then . else {} end] as $lines
| def test: .ev == "ask" and (.crew == "mate" or .crew == "scout") and (.call | type == "object")
    and .call.tool == "Bash" and (.call.command // "") == "" and (.call.cwd // "") == "";
  (reduce ($lines[] | select(test) | .id | strings) as $id ({}; .[$id] = true)) as $gone
| range($lines | length) as $i | $lines[$i]
| select(test or (.ev == "answer" and (.id | type == "string") and $gone[.id]))'

# Every log is read before any is changed, so a failure here leaves the directory as it was.
n=0
for log in "$dir"/*.jsonl; do
	# The backup copies a link, not its target, so no link is ever written through.
	{ [ ! -L "$log" ] && [ -f "$log" ]; } || continue
	n=$((n + 1))
	# An id is data from the log: the sed script holds line numbers only, and ids stay JSON strings.
	jq -Rrn "$find_lines | \"\\(\$i + 1)d\"" <"$log" >"$tmp/found"
	[ -s "$tmp/found" ] || continue
	jq -Rn "$find_lines | .id | strings" <"$log" >>"$tmp/ids"
	mv "$tmp/found" "$tmp/$n.sed"
	printf '%s\n' "$log" >"$tmp/$n.log"
done

if ! ls "$tmp"/*.log >/dev/null 2>&1; then
	echo "no test lines in $dir"
	exit 0
fi

backup=$dir.bak-$(date -u +%Y%m%dT%H%M%SZ)
mkdir -m 700 "$backup"
cp -Rp "$dir/." "$backup/"
echo "backup: $backup"

for script in "$tmp"/*.sed; do
	log=$(cat "${script%.sed}.log")
	LC_ALL=C sed -f "$script" "$log" >"$tmp/kept"
	cat "$tmp/kept" >"$log"
	echo "$log: $(wc -l <"$script" | tr -d ' ') lines removed"
done

# The open prompts of each tmux pane: a removed ask left there could take a later prompt's answer.
for open in "$dir"/.open/*; do
	{ [ ! -L "$open" ] && [ -f "$open" ]; } || continue
	left=$(jq -c --slurpfile ids "$tmp/ids" '
		(reduce $ids[] as $id ({}; if $id == "" then . else .[$id] = true end)) as $gone
		| if any(.[]; $gone[.id // ""]) then map(select($gone[.id // ""] | not)) else empty end' "$open" 2>/dev/null) || continue
	case $left in
	'') continue ;;
	'[]') rm -- "${open:?}" ;;
	*) printf '%s' "$left" >"$open" ;;
	esac
	echo "$open: removed test prompts"
done
