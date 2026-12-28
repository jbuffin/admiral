#!/bin/sh
# Signs and notarizes the admiral binary of a darwin tarball that `make release` built, then replaces the tarball and its .sha256.
#
#   sh packaging/sign-macos.sh <tarball>
#
# SIGN_IDENTITY     the Developer ID Application identity, its SHA-1 or its name
# APPLE_TEAM_ID     the team id of that certificate
# NOTARY_KEY_FILE   the App Store Connect API key (.p8)
# NOTARY_KEY_ID     that key's id
# NOTARY_ISSUER_ID  the issuer id of the team's keys
set -eu

fail() { echo "sign-macos.sh: $*" >&2; exit 1; }

missing=
for var in SIGN_IDENTITY APPLE_TEAM_ID NOTARY_KEY_FILE NOTARY_KEY_ID NOTARY_ISSUER_ID; do
	eval "[ -n \"\${$var:-}\" ]" || missing="$missing $var"
done
[ -z "$missing" ] || fail "set$missing"
[ $# -eq 1 ] || fail "usage: sign-macos.sh <tarball>"

packaging=$(cd "$(dirname "$0")" && pwd)
dist=$(cd "$(dirname "$1")" && pwd)
file=$(basename "$1")
name=${file%.tar.gz}
tarball=$dist/$file
[ "$name" != "$file" ] && [ -f "$tarball" ] || fail "$1 is not a tarball"
[ -f "$tarball.sha256" ] || fail "$tarball.sha256 not found"
want=$(awk '{print $1}' "$tarball.sha256")
got=$(shasum -a 256 "$tarball" | awk '{print $1}')
[ -n "$want" ] && [ "$want" = "$got" ] || fail "checksum mismatch for $tarball: expected '$want', got '$got'"

# Beside the tarball, so the two moves at the end are renames on one filesystem.
work=$(mktemp -d "$dist/.sign-macos.XXXXXX")
trap 'rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM

tar -xzf "$tarball" -C "$work"
binary=$work/$name/admiral
[ -f "$binary" ] || fail "$tarball has no $name/admiral"

# Notarization asks for the hardened runtime and a timestamp; without the one entitlement, a ship's Apple Events could be refused unprompted.
codesign --force --options runtime --timestamp --identifier dev.jasonbuffin.admiral \
	--entitlements "$packaging/admiral.entitlements" --sign "$SIGN_IDENTITY" "$binary" ||
	fail "could not sign $binary"

# notarytool takes a zip, not a tar.gz.
ditto -c -k "$binary" "$work/admiral.zip"

notary() {
	xcrun notarytool "$@" --key "$NOTARY_KEY_FILE" --key-id "$NOTARY_KEY_ID" --issuer "$NOTARY_ISSUER_ID"
}
answer() {
	plutil -extract "$1" raw -o - "$work/submit.json" 2>/dev/null
}

rc=0
notary submit "$work/admiral.zip" --wait --timeout 30m --output-format json >"$work/submit.json" || rc=$?
status=$(answer status) || status=
# A rejected submission's exit code is undocumented, so the answer has to say Accepted too.
if [ "$rc" -ne 0 ] || [ "$status" != Accepted ]; then
	cat "$work/submit.json" >&2
	id=$(answer id) || id=
	[ -z "$id" ] || notary log "$id" >&2 || echo "sign-macos.sh: could not read Apple's log for $id" >&2
	fail "notarization failed: notarytool exited $rc with status '$status'"
fi

# Apple's ticket can lag behind its answer.
tries=1
until sh "$packaging/verify-macos.sh" "$binary" "$APPLE_TEAM_ID"; do
	[ "$tries" -lt 10 ] || fail "Apple's notarization check still refuses the binary after $tries tries"
	tries=$((tries + 1))
	sleep 30
done

rm "$work/admiral.zip" "$work/submit.json"
sh "$packaging/make-tarball.sh" "$work" "$name"
(cd "$work" && shasum -a 256 "$file" >"$file.sha256")
mv "$work/$file" "$tarball"
mv "$work/$file.sha256" "$tarball.sha256"
echo "Signed and notarized $tarball"
