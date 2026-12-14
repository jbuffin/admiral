#!/bin/sh
# One-off: removes the permission prompts e2e tests wrote into Admiral's logs. Stop Admiral, then run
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

# Prints "<line number> <id>" for each test ask (a crew mate or scout call with no command and no cwd) and its answers.
# shellcheck disable=SC2016
find_lines='
[inputs | (try fromjson catch null) | if type == "object" then . else {} end] as $lines
| def test: .ev == "ask" and (.crew == "mate" or .crew == "scout") and (.call | type == "object")
    and (.call.command // "") == "" and (.call.cwd // "") == "";
  (reduce ($lines[] | select(test) | .id | strings) as $id ({}; .[$id] = true)) as $gone
| range($lines | length) as $i | $lines[$i]
| select(test or (.ev == "answer" and (.id | type == "string") and $gone[.id]))
| "\($i + 1) \(.id // "")"'

# Every log is read before any is changed, so a failure here leaves the directory as it was.
n=0
for log in "$dir"/*.jsonl; do
	[ -f "$log" ] || continue
	n=$((n + 1))
	jq -Rrn "$find_lines" <"$log" >"$tmp/found"
	[ -s "$tmp/found" ] || continue
	awk '{ print $1 "d" }' "$tmp/found" >"$tmp/$n.sed"
	awk 'NF > 1 { print $2 }' "$tmp/found" >>"$tmp/ids"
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
	[ -f "$open" ] || continue
	left=$(jq -c --rawfile ids "$tmp/ids" '
		(reduce ($ids | split("\n")[]) as $id ({}; if $id == "" then . else .[$id] = true end)) as $gone
		| if any(.[]; $gone[.id // ""]) then map(select($gone[.id // ""] | not)) else empty end' "$open" 2>/dev/null) || continue
	case $left in
	'') continue ;;
	'[]') rm -- "${open:?}" ;;
	*) printf '%s' "$left" >"$open" ;;
	esac
	echo "$open: removed test prompts"
done
