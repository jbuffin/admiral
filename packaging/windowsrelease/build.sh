#!/bin/sh
# Builds the Windows release of a source tree into <source>/dist and smoke-checks
# it. windows-release.yml and the windows CI job both run this, under Git Bash.
#
#   sh packaging/windowsrelease/build.sh <source folder> <x.y.z>
set -eu
src=$1 version=$2

make -C "$src" release GOOS=windows VERSION="$version"
commit=$(git -C "$src" rev-parse --short HEAD)
pwsh -NoProfile -File "$(dirname "$0")/smoke.ps1" -Dist "$src/dist" -Version "$version" -Commit "$commit"
