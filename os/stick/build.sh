#!/bin/sh
# Builds the program that writes the stick, for Windows, Macs and Linux, after the image was
# built. Usage, from the project folder: os/stick/build.sh
set -eu
O=out/os/stick; rm -rf $O; mkdir -p $O; T=$(tr -d '\n' < out/os/trust.json)
for x in windows/amd64/.exe darwin/arm64/-mac-apple darwin/amd64/-mac-intel linux/amd64/-linux-x86_64 linux/arm64/-linux-arm64; do
  o=${x%%/*}; r=${x#*/}; a=${r%%/*}; n=arknas-stick${r#*/}
  CGO_ENABLED=0 GOOS=$o GOARCH=$a go build -trimpath -ldflags="-s -w -buildid= -X 'main.trust=$T'" -o "$O/$n" ./cmd/arknas-stick
done
ls -l $O | awk 'NR>1{printf "  %-28s %5.1f MB\n",$9,$5/1048576}'
