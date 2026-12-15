#!/bin/bash
# Runs inside the builder.
set -euo pipefail; trap 'echo "FAILED at line $LINENO"' ERR
export LC_ALL=C TZ=UTC SOURCE_DATE_EPOCH; git config --global --add safe.directory '*'
[ -d /src/mergerfs ] || git clone -q https://github.com/trapexit/mergerfs /src/mergerfs
git -C /src/mergerfs cat-file -e $MERGERFS_COMMIT || git -C /src/mergerfs fetch -q
git clone -q /src/mergerfs /build; cd /build; git checkout -q $MERGERFS_COMMIT; V=$(git describe --tags)
git apply /cfg/patches/*.patch  # our changes; the files say why
rm -rf .git  # or the version would say "dirty"
printf '%s-arknas\n' "$V" > VERSION
make -j$(nproc) NDEBUG=1 > /tmp/log 2>&1 || { grep -v '^g++' /tmp/log | tail -40; exit 1; }
R=/r; mkdir -p $R/usr/bin $R/licences $R/sources; install -s -m755 build/mergerfs $R/usr/bin/mergerfs
cp LICENSE $R/licences/mergerfs-ISC.txt; cp /cfg/patches/*.patch $R/sources/
find $R -exec touch -h -d @$SOURCE_DATE_EPOCH {} +
tar -C $R --sort=name --owner=0 --group=0 --numeric-owner -cf /out/$OUT .
echo "$($R/usr/bin/mergerfs --version 2>&1 | head -1), sha256 $(sha256sum < /out/$OUT | cut -c1-16)"
