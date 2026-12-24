#!/bin/sh
set -u
name=$(basename "$0" .sh)
# Left out: the helper, tests, and files that only move things (a fake pane program writes its own).
lines=$(git grep -nE '\.Rename\(' -- '*.go' ':!*_test.go' ':!internal/savefile' \
	':!internal/chatlog/log.go' \
	':!internal/crewapi/members.go' \
	':!internal/crewapi/sharing.go' \
	':!internal/launcher/linkbinary.go' \
	':!internal/launcher/rename_other.go' \
	':!internal/sessionhost/conformance/internal/panebot' \
	':!internal/testexe/build.go')
status=$?
[ "$status" -le 1 ] || exit 2
# Moving a corrupt file aside to .bad is not a save.
hits=$(printf '%s\n' "$lines" | awk '{ line = $0; gsub(/savefile\.Rename\(/, "", line) } line ~ /\.Rename\(/ && line !~ /"\.bad"\)/')
[ -z "$hits" ] && exit 0
printf '%s: %s\n' "$name" "save with savefile.Write or savefile.Rename, which can replace an open file on Windows" >&2
printf '%s\n' "$hits" >&2
exit 1
