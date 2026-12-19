#!/bin/sh
# Prints the tap's formula for one release: the template next to this script
# with VERSION and the three tarballs' checksums filled in.
#
#   sh packaging/homebrew/render.sh <x.y.z> <darwin-arm64 sha256> <linux-amd64 sha256> <linux-arm64 sha256> > Formula/admiral.rb
set -eu

[ $# -eq 4 ] || { echo "usage: render.sh <x.y.z> <darwin-arm64 sha256> <linux-amd64 sha256> <linux-arm64 sha256>" >&2; exit 1; }
for sum in "$2" "$3" "$4"; do
	echo "$sum" | grep -Eq '^[0-9a-f]{64}$' || { echo "render.sh: '$sum' is not a SHA-256" >&2; exit 1; }
done
sed -e '/^# /d' -e "s/VERSION/$1/g" -e "s/SHA256_DARWIN_ARM64/$2/" -e "s/SHA256_LINUX_AMD64/$3/" -e "s/SHA256_LINUX_ARM64/$4/" "$(dirname "$0")/admiral.rb"
