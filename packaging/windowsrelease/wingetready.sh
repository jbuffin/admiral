#!/bin/sh
# Prints ready=true when windows-release.yml can open the winget-pkgs pull
# request itself: the package is already there and WINGET_FORK_USER is set. The
# token is in an environment that only the winget job can read.
#
#   FORK_USER=<account> sh wingetready.sh
set -eu

skip() {
	note="No WinGet pull request: $*. Submit this version by hand (docs/agents/releasing.md)."
	echo "::notice::$note" >&2
	[ -z "${GITHUB_STEP_SUMMARY:-}" ] || echo "$note" >> "$GITHUB_STEP_SUMMARY"
	echo "ready=false"
	exit 0
}

if ! out=$(gh api repos/microsoft/winget-pkgs/contents/manifests/j/jbuffin/Admiral --jq length 2>&1); then
	case $out in
	*"HTTP 404"*) skip "jbuffin.Admiral is not in winget-pkgs yet" ;;
	esac
	echo "::error::cannot ask winget-pkgs for the package: $out" >&2
	exit 1
fi
[ -n "${FORK_USER:-}" ] || skip "the WINGET_FORK_USER variable is not set"
echo "ready=true"
