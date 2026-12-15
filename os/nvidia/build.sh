#!/bin/sh
# Builds the package with Nvidia's driver for our present kernel. Usage, from the project folder,
# after os/kernel/build.sh:
#   os/nvidia/build.sh [--closed] [--stable] NVIDIA-Linux-x86_64-VERSION.run
# That file comes from Nvidia. Read its licence before you give the package to others. The
# kernel modules are Nvidia's open ones, which know cards from the year 2018 on (Turing).
# --stable marks what Nvidia calls its production branch, which is recommended to everybody.
# --closed takes the others, for older cards. Version 580 is the last that knows those.
# The result is out/os/packages/nvidia-KERNEL-VERSION-KIND.pkg, and the list of all packages
# for that kernel. Both belong into the folder "packages" at the address for updates.
set -eu
KIND=open; STABLE=; [ "${1:-}" != --closed ] || { KIND=closed; shift; }; [ "${1:-}" != --stable ] || { STABLE=1; shift; }
[ -f "${1:-}" ] || { sed -n '2,10p' "$0"; exit 2; }
F=$(cd "$(dirname "$1")" && pwd)/$(basename "$1"); O=out/os/nvidia; rm -rf $O; mkdir -p $O out/os/packages
docker run --rm --pull never --network none --env-file os/versions.env -e KIND=$KIND -e STABLE=$STABLE -v "${VOLUME:-arknas-build}":/build -v "$PWD/os/nvidia":/cfg:ro -v "$PWD/private/keys":/keys:ro \
  -v "$F":/driver.run:ro -v "$PWD/$O":/out arknas-kernel bash /cfg/inside.sh
# The image's builder has the program for the filesystem.
docker run --rm --pull never --network none -v "$PWD/$O":/out arknas-image mksquashfs /out/root /out/content.squashfs -comp zstd -b 1M -all-root -noappend -no-progress -quiet
go run ./cmd/arknas-release package $O "out/os/packages/nvidia-$(cat $O/kernel)-$(cat $O/version)-$KIND.pkg"
go run ./cmd/arknas-release list out/os/packages
rm -rf $O/root; ls -l out/os/packages
