#!/bin/sh
# Builds mergerfs with our changes. Usage, from the project folder:
#   os/mergerfs/build.sh [PLATFORM]
# The result is out/os/mergerfs.tar, or mergerfs-PLATFORM.tar for tests on this computer.
set -eu
P=${1:-}; mkdir -p out/os
docker build --platform linux/${P:-amd64} -q -t arknas-mergerfs:${P:-amd64} os/mergerfs >/dev/null
docker run --rm --platform linux/${P:-amd64} --env-file os/versions.env -v arknas-src:/src -v "$PWD/os/mergerfs":/cfg:ro -v "$PWD/out/os":/out \
  -e OUT="mergerfs${P:+-$P}.tar" arknas-mergerfs:${P:-amd64} bash /cfg/inside.sh
