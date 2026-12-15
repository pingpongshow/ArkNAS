#!/bin/sh
# Builds the kernel with NonRAID and ZFS. Usage, from the project folder:
#   os/kernel/build.sh [VOLUME]
# The result is out/os/kernel.tar. VOLUME names the working copy, so a second,
# independent build can be compared with the first.
set -eu
V=${1:-arknas-build}; OUT=${2:-kernel.tar}
mkdir -p out/os; umask 077; mkdir -p private/keys
# Development key. Releases will use a key kept offline.
[ -f private/keys/module.pem ] || openssl req -new -x509 -newkey rsa:4096 -nodes -sha512 -days 36500 -batch \
  -subj "/CN=ArkNAS development module key/" -keyout private/keys/module.pem -out private/keys/module.crt 2>/dev/null
grep -q CERTIFICATE private/keys/module.pem || cat private/keys/module.crt >> private/keys/module.pem
docker build -q -t arknas-kernel os/kernel >/dev/null
docker run --rm ${CPUS:+--cpus $CPUS} --env-file os/versions.env -v arknas-src:/src -v "$V":/build -v "$PWD/os/kernel":/cfg:ro \
  -v "$PWD/private/keys":/keys:ro -v "$PWD/out/os":/out -e OUT="$OUT" arknas-kernel bash /cfg/inside.sh
