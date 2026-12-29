#!/bin/sh
# Builds the system image and the USB stick. Usage, from the project folder:
#   os/kernel/build.sh && os/mergerfs/build.sh && os/image/build.sh
# Settings: VERSION, BUILD (a number that only goes up), ZFS=0 for an image
# without ZFS, NAME for the output folder, BREAK for test images that must fail.
# UNSIGNED=1 needs no keys: it makes only stick.img without its signatures, and build.json.
# "arknas-release finish" makes a release of these two. DEBIAN_SNAPSHOT is taken instead of the
# one in os/versions.env. HOLD names source packages that stay as in the last release, which
# os/reuse.sh has left in out/os/before.txt.
set -eu
NAME=${NAME:-arknas}; mkdir -p "out/os/$NAME"
for f in kernel mergerfs; do [ -f out/os/$f.tar ] || { echo "Run os/$f/build.sh first"; exit 1; }; done
for p in arknas-system arknas-storage arknas-manager arknas-web arknas-runc arknas arknas-release; do
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w -buildid=" -o out/os/bin/$p ./cmd/$p
done
# Licences of what is compiled into our programs
mkdir -p out/os/bin/licences; cp "$(ls "$(go env GOROOT)/LICENSE" "$(go env GOROOT)/../LICENSE" 2>/dev/null | head -1)" out/os/bin/licences/go-BSD-3-Clause.txt
dir() { go list -m -f '{{.Dir}}' "$1"; }
cp "$(dir github.com/BurntSushi/toml)/COPYING" out/os/bin/licences/go-toml-MIT.txt
for m in $(GOOS=linux go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}{{end}}{{end}}' ./cmd/... | sort -u); do
  [ "$m" = github.com/BurntSushi/toml ] || cp "$(ls "$(dir "$m")"/LICENSE* | head -1)" "out/os/bin/licences/go-$(echo "$m" | tr / -).txt"
done
cp web/vendor/node_modules/preact/LICENSE out/os/bin/licences/preact-MIT.txt; cp web/vendor/node_modules/@novnc/novnc/LICENSE.txt out/os/bin/licences/novnc-MPL-2.0.txt; cp web/vendor/node_modules/@novnc/novnc/vendor/pako/LICENSE out/os/bin/licences/pako-MIT.txt; cp web/vendor/node_modules/@xterm/xterm/LICENSE out/os/bin/licences/xterm-MIT.txt; cp web/vendor/node_modules/@xterm/addon-fit/LICENSE out/os/bin/licences/xterm-addon-fit-MIT.txt; chmod u+w out/os/bin/licences/*
# A version made by hand must not bring back older packages than the last release has, which may
# have been made only for Debian's fixes. Its build.json says which day of the archive it used.
if [ -z "${UNSIGNED:-}" ]; then
  L=$(curl -sfL -m 20 https://github.com/pingpongshow/ArkNAS/releases/latest/download/build.json | sed -n 's/^ "snapshot": "\(.*\)",$/\1/p') || true; D=${DEBIAN_SNAPSHOT:-$(sed -n 's/^DEBIAN_SNAPSHOT=//p' os/versions.env)}
  [ -n "$L" ] || echo "Couldn't look up the packages of the last release"
  [ "$(printf '%s\n' "$L" "$D" | LC_ALL=C sort | tail -1)" = "$D" ] || { echo "The last release has Debian's packages of $L, newer than $D. Change DEBIAN_SNAPSHOT in os/versions.env"; exit 1; }
fi
set --
if [ -n "${UNSIGNED:-}" ]; then cp os/trust.json out/os/trust.json
else
  (umask 077; go run ./cmd/arknas-release keys); set -- -v "$PWD/private/keys":/keys:ro
  go run ./cmd/arknas-release trust > out/os/trust.json
fi
# The builder stays as it is as long as its recipe does, so that this also works without the internet.
R=$(shasum -a 256 os/image/Dockerfile | cut -c1-16)
[ "$(docker image inspect -f '{{index .Config.Labels "recipe"}}' arknas-image 2>/dev/null)" = "$R" ] || docker build --platform linux/amd64 -q --label "recipe=$R" -t arknas-image os/image >/dev/null
docker run --rm --privileged --platform linux/amd64 --env-file os/versions.env ${DEBIAN_SNAPSHOT:+-e DEBIAN_SNAPSHOT="$DEBIAN_SNAPSHOT"} -e UNSIGNED="${UNSIGNED:-}" -e HOLD="${HOLD:-}" -e VERSION="${VERSION:-1.4.3}" -e BUILD="${BUILD:-1801460000}" \
  -e ZFS="${ZFS:-1}" -e BREAK="${BREAK:-}" -e NAME="$NAME" -e EXTRA_ARGS="${EXTRA_ARGS:-}" -v "${WORK:-arknas-image}":/work -v "$PWD/out/os":/out -v "$PWD/os":/os:ro \
  "$@" -v "$PWD/LICENSE":/LICENSE:ro -v "$PWD/internal/stick/copy_linux.go":/start-drivers:ro arknas-image bash /os/image/inside.sh
