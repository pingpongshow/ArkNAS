#!/bin/sh
# Builds the system image and the USB stick. Usage, from the project folder:
#   os/kernel/build.sh && os/mergerfs/build.sh && os/image/build.sh
# Settings: VERSION, BUILD (a number that only goes up), ZFS=0 for an image
# without ZFS, NAME for the output folder, BREAK for test images that must fail.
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
(umask 077; go run ./cmd/arknas-release keys)
go run ./cmd/arknas-release trust > out/os/trust.json
# The builder stays as it is as long as its recipe does, so that this also works without the internet.
R=$(shasum -a 256 os/image/Dockerfile | cut -c1-16)
[ "$(docker image inspect -f '{{index .Config.Labels "recipe"}}' arknas-image 2>/dev/null)" = "$R" ] || docker build --platform linux/amd64 -q --label "recipe=$R" -t arknas-image os/image >/dev/null
docker run --rm --privileged --platform linux/amd64 --env-file os/versions.env -e VERSION="${VERSION:-1.0.8}" -e BUILD="${BUILD:-}" \
  -e ZFS="${ZFS:-1}" -e BREAK="${BREAK:-}" -e NAME="$NAME" -e EXTRA_ARGS="${EXTRA_ARGS:-}" -v "${WORK:-arknas-image}":/work -v "$PWD/out/os":/out -v "$PWD/os":/os:ro \
  -v "$PWD/private/keys":/keys:ro -v "$PWD/LICENSE":/LICENSE:ro -v "$PWD/internal/stick/copy_linux.go":/start-drivers:ro arknas-image bash /os/image/inside.sh
