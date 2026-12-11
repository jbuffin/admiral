#!/bin/sh
set -u
name=$(basename "$0" .sh)
# The mode is the last argument of all three calls, so only that one is read.
x='(0[oO]?([1357][0-7]{2}|[0-7][1357][0-7]|[0-7]{2}[1357])|(os|fs)\.ModePerm)'
hits=$(git grep -nE "os\.(WriteFile|OpenFile|Chmod)\(.*, *((os|fs)\.FileMode\()?${x}\)" -- '*_test.go')
status=$?
[ "$status" -le 1 ] || exit 2
[ -z "$hits" ] && exit 0
printf '%s: %s\n' "$name" "write an executable fake with testexe.Write (internal/testexe) and chmod a directory with testexe.ChmodDir; an in-process write fd makes the exec fail with text file busy on Linux" >&2
printf '%s\n' "$hits" >&2
exit 1
