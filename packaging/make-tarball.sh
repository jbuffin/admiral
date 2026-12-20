#!/bin/sh
# Packs <dist>/<name> into <dist>/<name>.tar.gz, owned by root, with no extended attributes (bsdtar writes a Mac's by default; GNU tar warns about them). --no-xattrs is in both.
set -eu
dist=$1 name=$2
COPYFILE_DISABLE=1 tar --no-xattrs --owner 0 --group 0 --numeric-owner -czf "$dist/$name.tar.gz" -C "$dist" "$name"
