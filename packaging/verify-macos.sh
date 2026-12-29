#!/bin/sh
# Exits 0 only if <binary> is Admiral, signed with <team-id>'s Developer ID and notarized by Apple.
#
#   sh packaging/verify-macos.sh <binary> <team-id>
set -eu

fail() { echo "verify-macos.sh: $*" >&2; exit 1; }

[ $# -eq 2 ] || fail "usage: verify-macos.sh <binary> <team-id>"
binary=$1 team=$2

# The team id goes into the requirement below, so nothing but an id may get in.
case $team in
*[!ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789]*) fail "not a team id: '$team'" ;;
??????????) ;;
*) fail "not a team id: '$team'" ;;
esac

# 1.2.840.113635.100.6.1.13 marks a Developer ID Application leaf. spctl rejects a bare executable, so codesign is the check.
codesign --verify --strict --verbose=4 --check-notarization \
	-R="notarized and anchor apple generic and certificate leaf[field.1.2.840.113635.100.6.1.13] and certificate leaf[subject.OU] = \"$team\" and identifier \"dev.jasonbuffin.admiral\"" \
	"$binary" ||
	fail "$binary is not Admiral signed by team $team and notarized by Apple (codesign says why above)"
