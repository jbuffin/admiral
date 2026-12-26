#!/bin/sh
# Writes the three WinGet manifests of one release: the templates next to this
# script with the version, the URLs and the zips' checksums filled in.
#
#   sh packaging/winget/render.sh <x.y.z> <folder with the zips' .sha256 files> <out folder> [base URL of the zips]
set -eu

[ $# -ge 3 ] && [ $# -le 4 ] || { echo "usage: render.sh <x.y.z> <folder with the .sha256 files> <out folder> [base URL]" >&2; exit 1; }
version=$1 sums=$2 out=$3

# matches <value> <pattern> holds when the whole value does; grep alone takes any one line of it.
matches() {
	case $1 in *'
'*) return 1 ;; esac
	printf '%s\n' "$1" | grep -Eq "$2"
}

matches "$version" '^[0-9]+\.[0-9]+\.[0-9]+$' || { echo "render.sh: the version must be x.y.z, not '$version'" >&2; exit 1; }
base=${4:-https://github.com/jbuffin/admiral/releases/download/v$version}
matches "$base" '^https?://[A-Za-z0-9._:/-]+$' || { echo "render.sh: '$base' is not a URL" >&2; exit 1; }

# checksum <arch> prints the hash in that zip's .sha256 file.
checksum() {
	file=$sums/admiral-$version-windows-$1.zip.sha256
	[ -f "$file" ] || { echo "render.sh: no $file" >&2; return 1; }
	read -r sum _ < "$file" || true
	matches "$sum" '^[0-9a-fA-F]{64}$' || { echo "render.sh: $file does not start with a SHA-256" >&2; return 1; }
	printf '%s\n' "$sum"
}
amd64=$(checksum amd64)
arm64=$(checksum arm64)

here=$(dirname "$0")
mkdir -p "$out"
for f in jbuffin.Admiral.yaml jbuffin.Admiral.installer.yaml jbuffin.Admiral.locale.en-US.yaml; do
	sed -e '/^## /d' -e "s|@VERSION@|$version|g" -e "s|@BASE_URL@|$base|g" \
		-e "s|@SHA256_AMD64@|$amd64|" -e "s|@SHA256_ARM64@|$arm64|" "$here/$f" > "$out/$f"
done
