#!/bin/sh
# Attaches a dry run's files to the tag's published release. It checks them all
# before it uploads any, never creates a release and never replaces a file.
#
#   sh attach.sh <tag> <commit the tag names now> <folder with the dry run's files>
set -eu
tag=$1 commit=$2 dir=$3
version=${tag#v}

refuse() { echo "::error::$*" >&2; exit 1; }

hash() {
	if command -v sha256sum >/dev/null; then sha256sum < "$1"; else shasum -a 256 < "$1"; fi | cut -d' ' -f1
}

amd64=admiral-$version-windows-amd64.zip
arm64=admiral-$version-windows-arm64.zip
# In upload order: a zip is downloadable only after its checksum and install.ps1.
files="$amd64.sha256 $arm64.sha256 install.ps1 $amd64 $arm64"

for f in $files dryrun.txt; do
	[ -f "$dir/$f" ] || refuse "the dry run's files have no $f"
done
for f in "$dir"/* "$dir"/.[!.]*; do
	[ -e "$f" ] || continue
	case " $files dryrun.txt " in
	*" ${f##*/} "*) ;;
	*) refuse "the dry run's files hold ${f##*/}, which does not belong there" ;;
	esac
done

grep -qx "tag=$tag" "$dir/dryrun.txt" || refuse "the dry run built another tag"
grep -qx "commit=$commit" "$dir/dryrun.txt" || refuse "the dry run built another commit than $tag names now"
for zip in $amd64 $arm64; do
	read -r want _ < "$dir/$zip.sha256" || true
	[ "$(hash "$dir/$zip")" = "$want" ] || refuse "$zip does not match its checksum"
done

# This endpoint answers 404 for a draft too, so a draft is never attached to.
release=$(gh api "repos/$GITHUB_REPOSITORY/releases/tags/$tag" \
	--jq '"draft=\(.draft)", (.assets[] | "\(.name) \(.state) \(.digest // "none")")' 2>&1) ||
	refuse "cannot read the published release $tag: $release"
case $release in draft=false*) ;; *) refuse "release $tag is a draft" ;; esac

todo=
for f in $files; do
	there=$(printf '%s\n' "$release" | awk -v name="$f" '$1 == name { print $2, $3 }')
	delete="gh release delete-asset $tag $f -R $GITHUB_REPOSITORY"
	case $there in
	"") todo="$todo $f" ;;
	"uploaded sha256:$(hash "$dir/$f")") ;;
	"uploaded none") refuse "cannot compare $f on release $tag, GitHub gives no digest for it: check it, or delete it and run again: $delete" ;;
	"uploaded "*) refuse "release $tag already has another $f" ;;
	# A failed upload leaves an asset that no upload can overwrite.
	*) refuse "release $tag holds a half-uploaded $f: delete it and run again: $delete" ;;
	esac
done
for f in $todo; do
	gh release upload "$tag" "$dir/$f"
done
