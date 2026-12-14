#!/bin/sh
# Tests scripts/clean-test-permissions.sh through its command line, only ever against fixtures in a temp dir.
set -u

root=$(cd "$(dirname "$0")/.." && pwd)
script=$root/scripts/clean-test-permissions.sh
tmp=$(mktemp -d) || exit 2
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/home"

fails=0
out=
code=0

fail() {
	echo "FAIL: $1"
	fails=$((fails + 1))
}

# run [args]: runs the script from $tmp with a throwaway HOME, sets $out and $code.
run() {
	if [ ! -f "$script" ]; then
		out="missing $script"
		code=127
		return
	fi
	out=$(cd "$tmp" && HOME=$tmp/home sh "$script" "$@" 2>&1)
	code=$?
}

expect_pass() {
	if [ "$code" -ne 0 ]; then
		fail "$1: want exit 0, got $code: $out"
		return 1
	fi
}

expect_fail() {
	if [ "$code" -eq 0 ] || [ "$code" -eq 127 ]; then
		fail "$1: want a failing exit, got $code: $out"
		return 1
	fi
}

same() {
	cmp -s "$1" "$2" || fail "$3: $(diff "$1" "$2" 2>&1)"
}

same_tree() {
	d=$(diff -r "$1" "$2" 2>&1) || fail "$3: $d"
}

# ask <id> <crew-or-empty> <call-json>
ask() {
	crew=
	[ -z "$2" ] || crew="\"crew\":\"$2\","
	printf '{"ev":"ask","at":"2026-11-19T04:37:07.7505Z","id":"%s",%s"harness":"claude","call":%s}\n' "$1" "$crew" "$3"
}

# answer <id> <allow|deny>
answer() {
	printf '{"ev":"answer","at":"2026-11-18T19:02:35.372166Z","id":"%s","answer":"%s","by":"unknown"}\n' "$1" "$2"
}

bare='{"tool":"Bash","kind":"shell"}'

# open <ids...>: a .open file holding one entry per id.
open() {
	sep=
	printf '['
	for id in "$@"; do
		printf '%s{"id":"%s","ship":"alpha","key":"Bash\\u0000null","harness":"claude"}' "$sep" "$id"
		sep=,
	done
	printf ']'
}

backups() {
	find "$(dirname "$1")" -maxdepth 1 -name "$(basename "$1").bak-*"
}

# new_case <name>: a fresh permissions directory in $dir.
new_case() {
	dir=$tmp/$1/permissions
	mkdir -p "$dir/.open" "$dir/.read"
}

new_case main
{
	ask t1 mate "$bare"
	answer t1 allow
	ask k1 scout '{"tool":"Bash","kind":"shell","command":"make build"}'
	ask t2 scout "$bare"
	ask k2 mate '{"tool":"Bash","kind":"shell","cwd":"/work/alpha"}'
	answer k1 allow
	ask k3 '' "$bare"
	ask k4 helper "$bare"
	answer t2 deny
	answer orphan allow
	# Spacing, key order and escapes a rewrite through jq would change.
	echo '{ "id":"k5", "ev":"ask",  "crew":"scout", "call":{ "command":"a && b" } }'
	echo '{"ev":"later-kind","id":"k6","crew":"scout"}'
	echo 'not json at all'
} >"$dir/alpha.jsonl"
sed -n '3p;5p;6p;7p;8p;10p;11p;12p;13p' "$dir/alpha.jsonl" >"$tmp/alpha.want"
{
	ask t3 mate "$bare"
	ask t4 scout "$bare"
	ask t5 scout "$bare"
	answer t3 allow
	answer t4 allow
	answer t5 allow
	ask t6 mate "$bare"
} >"$dir/bravo.jsonl"
{
	ask k7 scout '{"tool":"Read","kind":"read","cwd":"/work/charlie"}'
	answer k7 allow
	ask k8 scout '{"tool":"Read","kind":"read"}'
	answer k8 allow
} >"$dir/charlie.jsonl"
cp "$dir/charlie.jsonl" "$tmp/charlie.want"
open t1 k2 t2 >"$dir/.open/1"
open t6 >"$dir/.open/2"
open k3 k4 >"$dir/.open/3"
cp "$dir/.open/3" "$tmp/open3.want"
echo 42 >"$dir/.read/session-one"
ask t7 mate "$bare" >"$dir/notes.txt"
cp "$dir/notes.txt" "$tmp/notes.want"
cp -R "$dir" "$tmp/pristine"

run "$dir"
if expect_pass "cleanup"; then
	same "$tmp/alpha.want" "$dir/alpha.jsonl" "alpha.jsonl keeps every other line byte for byte"
	[ -f "$dir/bravo.jsonl" ] && [ -s "$dir/bravo.jsonl" ] && fail "bravo.jsonl: every line was a test line, got: $(cat "$dir/bravo.jsonl")"
	same "$tmp/charlie.want" "$dir/charlie.jsonl" "charlie.jsonl has nothing to remove"
	same "$tmp/notes.want" "$dir/notes.txt" "a file that is not a log is left alone"
	[ "$(cat "$dir/.read/session-one")" = 42 ] || fail ".read/ changed"
	[ "$(jq -r '[.[].id] | join(",")' "$dir/.open/1" 2>&1)" = k2 ] || fail ".open/1: want only k2, got: $(cat "$dir/.open/1")"
	[ "$(jq -r '.[0] | .ship + " " + .harness' "$dir/.open/1" 2>&1)" = "alpha claude" ] || fail ".open/1: the kept entry lost fields: $(cat "$dir/.open/1")"
	[ ! -e "$dir/.open/2" ] || fail ".open/2: want it deleted once empty, got: $(cat "$dir/.open/2")"
	same "$tmp/open3.want" "$dir/.open/3" ".open/3 has nothing to remove"

	# The counts, each on a line naming its file; the directory is cut so its random name cannot match.
	report=$(printf '%s\n' "$out" | sed "s|$tmp||g")
	printf '%s\n' "$report" | grep 'alpha\.jsonl' | grep -qw 4 || fail "output: want alpha.jsonl with 4 lines removed: $out"
	printf '%s\n' "$report" | grep 'bravo\.jsonl' | grep -qw 7 || fail "output: want bravo.jsonl with 7 lines removed: $out"

	bak=$(backups "$dir")
	if [ "$(printf '%s\n' "$bak" | grep -c .)" -ne 1 ]; then
		fail "backup: want one $dir.bak-<timestamp>, got: $bak"
	else
		case ${bak#"$dir.bak-"} in [0-9]*) ;; *) fail "backup: name has no timestamp: $bak" ;; esac
		same_tree "$tmp/pristine" "$bak" "backup differs from the directory before the run"
		case $out in *"$bak"*) ;; *) fail "output: want the backup path $bak: $out" ;; esac
	fi
	[ -z "$(find "$dir" -name '*bak*')" ] || fail "backup: the permissions directory holds a backup"

	# A second run finds nothing, so it makes no second backup.
	cp -R "$dir" "$tmp/cleaned"
	run "$dir"
	expect_pass "second run"
	same_tree "$tmp/cleaned" "$dir" "second run changed the directory"
	[ "$(backups "$dir")" = "$bak" ] || fail "second run: want no new backup, got: $(backups "$dir")"
fi

new_case nothing
ask k1 scout '{"tool":"Bash","kind":"shell","command":"ls"}' >"$dir/alpha.jsonl"
open k1 >"$dir/.open/1"
cp -R "$dir" "$tmp/nothing.want"
run "$dir"
if expect_pass "nothing to remove"; then
	same_tree "$tmp/nothing.want" "$dir" "nothing to remove, yet the directory changed"
	[ -z "$(backups "$dir")" ] || fail "nothing to remove: want no backup, got: $(backups "$dir")"
fi

# A trailing slash still puts the backup beside the directory, and a space in the path is no problem.
new_case "two words"
ask t1 mate "$bare" >"$dir/alpha.jsonl"
run "$dir/"
if expect_pass "trailing slash"; then
	[ ! -s "$dir/alpha.jsonl" ] || fail "trailing slash: the test ask is still there"
	[ -n "$(backups "$dir")" ] || fail "trailing slash: no backup beside the directory"
	[ -z "$(find "$dir" -name '*bak*')" ] || fail "trailing slash: the backup is inside the directory"
fi

# An id is data: its text must neither run as an edit nor delete another line.
new_case inject
{
	echo 'keep me'
	ask "x\\n1w$tmp/pwned" mate "$bare"
	ask 'y\n1,$' scout "$bare"
} >"$dir/alpha.jsonl"
run "$dir"
if expect_pass "hostile id"; then
	[ ! -e "$tmp/pwned" ] && [ ! -e "$tmp/pwnedd" ] || fail "hostile id: an id wrote a file"
	[ "$(cat "$dir/alpha.jsonl")" = 'keep me' ] || fail "hostile id: want only the other line, got: $(cat "$dir/alpha.jsonl")"
fi

# A link is left alone: the backup would not hold what it points at.
new_case links
ask t1 mate "$bare" >"$tmp/outside.jsonl"
open t1 >"$tmp/outside.open"
cp "$tmp/outside.jsonl" "$tmp/outside.jsonl.want"
cp "$tmp/outside.open" "$tmp/outside.open.want"
ask t1 mate "$bare" >"$dir/alpha.jsonl"
ln -s "$tmp/outside.jsonl" "$dir/linked.jsonl"
ln -s "$tmp/outside.open" "$dir/.open/1"
run "$dir"
if expect_pass "links"; then
	same "$tmp/outside.jsonl.want" "$tmp/outside.jsonl" "a linked log was rewritten"
	same "$tmp/outside.open.want" "$tmp/outside.open" "a linked .open entry was rewritten"
fi

# No argument, or one that is no directory, fails and creates nothing: it never picks a directory of its own.
new_case home/.admiral
ask t1 mate "$bare" >"$dir/alpha.jsonl"
cp "$dir/alpha.jsonl" "$tmp/default.want"
run
expect_fail "no argument"
same "$tmp/default.want" "$dir/alpha.jsonl" "no argument changed the home's log"
run "$tmp/nope"
if expect_fail "missing directory"; then
	[ -z "$(find "$tmp" -maxdepth 1 -name 'nope*')" ] || fail "missing directory: something was created"
fi

if [ "$fails" -ne 0 ]; then
	echo "$fails check(s) failed"
	exit 1
fi
echo "ok"
