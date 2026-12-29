#!/bin/sh
set -u
name=$(basename "$0" .sh)
# macOS can leave a reader asleep in open after the writer has come and gone, and nothing wakes it.
raw=$(git grep -nE '[mM]kfifo(\(|", )|range \[\]string\{|os\.(ReadFile|Open)\([A-Za-z_][A-Za-z0-9_]*\)' -- '*_test.go' ':!scripts/checks/*')
status=$?
[ "$status" -le 1 ] || exit 2
hits=$(printf '%s\n' "$raw" | awk -F: '
	# A loop over names makes a FIFO at each of them when its body makes one at the loop variable.
	/range \[\]string\{/ && match($0, /[A-Za-z_][A-Za-z0-9_]* *:?= *range \[\]string\{[^}]*\}/) {
		s = substr($0, RSTART, RLENGTH); v = s; sub(/[ :=].*/, "", v); sub(/.*\{/, "", s); sub(/\}/, "", s); list[$1, v] = s
	}
	{
		s = $0
		while (match(s, /(mkfifo\(|syscall\.Mkfifo\(|exec\.Command\("mkfifo", )[A-Za-z_][A-Za-z0-9_]*[,)]/)) {
			v = substr(s, RSTART, RLENGTH - 1); sub(/.*[( ]/, "", v)
			s = substr(s, RSTART + RLENGTH)
			made[$1, v] = 1
			n = split(list[$1, v], each, /[ ,]+/)
			for (i = 1; i <= n; i++) made[$1, each[i]] = 1
		}
		s = $0
		while (match(s, /(^|[^A-Za-z0-9_.])os\.(ReadFile|Open)\([A-Za-z_][A-Za-z0-9_]*\)/)) {
			v = substr(s, RSTART, RLENGTH - 1); sub(/.*\(/, "", v)
			s = substr(s, RSTART + RLENGTH)
			reads[++r] = $0; key[r] = $1 SUBSEP v
		}
	}
	END { for (i = 1; i <= r; i++) if (key[i] in made) print reads[i] }')
[ -z "$hits" ] && exit 0
printf '%s: %s\n' "$name" "hold the FIFO with os.OpenFile(x, os.O_RDWR, 0) before its writer starts and read from that handle: macOS can leave a reader asleep in open" >&2
printf '%s\n' "$hits" >&2
exit 1
