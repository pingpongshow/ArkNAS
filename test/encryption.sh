#!/bin/sh
# Adds and removes encryption on Btrfs, XFS and ZFS disks that already hold
# files, inside an emulated machine. No real disks are used. Takes about 10 minutes.
set -eu
docker build -q -t arrayinspect-encryption test/encryption >/dev/null
OUT=$(docker run --rm -v "$PWD/test/encryption":/t:ro -v arrayinspect-encryption:/work arrayinspect-encryption bash /t/start-vm.sh | tr -d '\r' | tee /dev/stderr)
echo "$OUT" | grep -q "@@ END" && ! echo "$OUT" | grep -q "@@ FAIL" && [ "$(echo "$OUT" | grep -c "@@ PASS")" = 11 ]
