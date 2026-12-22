#!/bin/sh
set -u
name=$(basename "$0" .sh)
# A closed httptest.Server frees its port, and a parallel test's server can take it and answer.
raw=$(git grep -n -A1 'httptest\.NewServer(' -- '*_test.go' ':!scripts/checks/*')
status=$?
[ "$status" -le 1 ] || exit 2
hits=$(printf '%s\n' "$raw" | awk '
	/httptest\.NewServer\(/ { if (match($0, /[A-Za-z_][A-Za-z0-9_]* *:?= *httptest\.NewServer\(/)) { v = substr($0, RSTART, RLENGTH); sub(/ *:?=.*/, "", v); prev = $0 } else v = ""; next }
	v != "" && $0 ~ ("-[ \t]*" v "\\.Close\\(\\)[ \t]*$") { print prev }
	{ v = "" }')
[ -z "$hits" ] && exit 0
printf '%s: %s\n' "$name" "for an offline address use testnet.DroppedURL (internal/testnet), not a closed httptest.Server: another test can take its freed port" >&2
printf '%s\n' "$hits" >&2
exit 1
