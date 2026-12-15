#!/bin/sh
# Builds the packages with the programs for graphics units of Intel and AMD. Usage, from the
# project folder, after os/image/build.sh, whose builder it uses:
#   os/graphics/build.sh intel|amd
# The drivers are in our kernel, and their firmware is in the system. These packages add what
# tells which videos a unit can work with, and what shows its load in the terminal. All of it
# comes from Debian, from the same day as the system (DEBIAN_SNAPSHOT in os/versions.env).
# The result is out/os/packages/NAME-VERSION.pkg, and the list of all its versions. Both
# belong into the folder "packages" at the address for updates.
set -eu
case "${1:-}" in intel|amd) ;; *) sed -n '2,10p' "$0"; exit 2;; esac
O=out/os/graphics-$1; rm -rf "$O"; mkdir -p "$O" out/os/packages
docker run --rm --pull never --platform linux/amd64 --env-file os/versions.env -e NAME="$1" -v "$PWD/os/graphics":/cfg:ro -v "$PWD/$O":/out arknas-image bash /cfg/inside.sh
go run ./cmd/arknas-release package "$O" "out/os/packages/$1-$(cat "$O/version").pkg"
go run ./cmd/arknas-release list out/os/packages
rm -rf "$O/root"; ls -l out/os/packages
