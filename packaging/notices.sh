#!/bin/sh
# Prints THIRD_PARTY_NOTICES: the license text of the Go toolchain, every Go
# module the binaries link (not the whole module graph, which lists modules
# that are never downloaded), every production npm package in the UI (the whole
# tree, from the lockfile), the bundled fonts, the GitHub plugin icon and the
# code copied into internal/conpty. Run from the repo root after
# `npm --prefix web ci`; `make release` calls it. It fails when an entry has no
# license text.
set -eu

# licence_text <dir> prints the first license file in dir, or fails.
licence_text() {
	for f in "$1"/LICENSE "$1"/LICENSE.md "$1"/LICENSE.txt "$1"/LICENSE-MIT "$1"/LICENSE-MIT.txt "$1"/LICENCE "$1"/COPYING; do
		if [ -s "$f" ]; then cat "$f"; return 0; fi
	done
	echo "notices.sh: no license text in '$1'" >&2
	return 1
}

echo "Admiral bundles the following third-party software."

echo
echo "== Go standard library and runtime =="
echo
echo "-- go $(go env GOVERSION)"
licence_text "$(go env GOROOT)"

echo
echo "== Go modules =="
mods=$(go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/admiral ./cmd/admiralw | sort -u)
while read -r path version dir; do
	echo
	echo "-- $path $version"
	licence_text "$dir"
	# Apache-2.0, and MIT packages that ship one, ask for their NOTICE to travel with the license.
	if [ -s "$dir/NOTICE" ]; then echo; cat "$dir/NOTICE"; fi
done <<EOM
$mods
EOM

echo
echo "== npm runtime dependencies =="
pkgs=$(node -e '
const lock = require("./web/package-lock.json");
for (const [k, p] of Object.entries(lock.packages)) {
  if (k.startsWith("node_modules/") && !p.dev && !p.devOptional) console.log(k.slice("node_modules/".length) + " " + p.version);
}')
[ -n "$pkgs" ] || { echo "notices.sh: no production packages in web/package-lock.json" >&2; exit 1; }
while read -r name version; do
	echo
	echo "-- $name $version"
	licence_text "web/node_modules/$name"
done <<EOM
$pkgs
EOM

echo
echo "== Fonts (SIL Open Font License 1.1) =="
for f in web/public/licenses/OFL-*.txt; do
	echo
	echo "-- $f"
	cat "$f"
done

echo
echo "== Primer Octicons (the GitHub source's icon) =="
echo
echo "-- internal/sources/LICENSE-octicons"
cat internal/sources/LICENSE-octicons

echo
echo "== Code copied into this repository =="
echo
echo "-- internal/conpty/LICENSE-charmbracelet (from github.com/charmbracelet/x/conpty v0.2.0)"
cat internal/conpty/LICENSE-charmbracelet
echo
echo "-- internal/conpty/LICENSE-go (from the Go standard library)"
cat internal/conpty/LICENSE-go
