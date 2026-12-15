#!/bin/bash
# Runs inside the builder. Every step is skipped if its result already exists.
set -euo pipefail; trap 'echo "FAILED at line $LINENO"' ERR
J=$(nproc); export ARCH=x86_64 CROSS_COMPILE=x86_64-linux-gnu- LC_ALL=C TZ=UTC
export KBUILD_BUILD_TIMESTAMP="@$SOURCE_DATE_EPOCH" KBUILD_BUILD_USER=arknas KBUILD_BUILD_HOST=arknas KBUILD_BUILD_VERSION=1 SOURCE_DATE_EPOCH
export KCFLAGS="-ffile-prefix-map=/build=."
cd /src
get() { [ -f "$2" ] || curl -sfL -o "$2" "$1"; echo "$3  $2" | sha256sum -c --quiet; }
get https://cdn.kernel.org/pub/linux/kernel/v6.x/linux-$KERNEL_VERSION.tar.xz linux-$KERNEL_VERSION.tar.xz $KERNEL_SHA256
get https://github.com/openzfs/zfs/releases/download/zfs-$ZFS_VERSION/zfs-$ZFS_VERSION.tar.gz zfs-$ZFS_VERSION.tar.gz $ZFS_SHA256
[ -d nonraid ] || git clone -q https://github.com/qvr/nonraid nonraid
git config --global --add safe.directory '*'; git -C nonraid cat-file -e $NONRAID_COMMIT || git -C nonraid fetch -q
if [ ! -f debian.config ]; then
  echo "deb http://deb.debian.org/debian trixie-backports main" > /etc/apt/sources.list.d/b.list
  dpkg --add-architecture amd64; apt-get update -qq
  (cd /tmp && apt-get download -qq $CONFIG_PACKAGE:amd64 && dpkg-deb --fsys-tarfile linux-image-*.deb | tar -xO --wildcards './boot/config-*' > /src/debian.config)
fi
S=/build/linux-$KERNEL_VERSION
if [ ! -f /build/kernel.done ]; then
  # KEEP=1 continues an interrupted build
  if [ -z "${KEEP:-}" ]; then rm -rf /build/linux-$KERNEL_VERSION; tar -C /build -xf linux-$KERNEL_VERSION.tar.xz; fi; cd $S
  cp /src/debian.config .config; scripts/kconfig/merge_config.sh -m .config /cfg/arknas.config >/dev/null
  make -s olddefconfig
  grep -vE '^# [A-Z][a-z]|^$' /cfg/arknas.config | while read -r l; do
    case "$l" in *=\"\"|"# "*) ;; *) grep -qxF "$l" .config || echo "NOTE not applied: $l";; esac; done
  make -s -j$J bzImage modules > /build/kernel.log 2>&1 || { grep -vE "warning: |note: " /build/kernel.log | tail -40; exit 1; }
  touch /build/kernel.done
fi
cd $S; KV=$(make -s kernelrelease); R=/build/root; rm -rf $R; mkdir -p $R/boot $R/licences $R/sources
make -s modules_install INSTALL_MOD_PATH=$R INSTALL_MOD_STRIP=1 DEPMOD=true
cp arch/x86/boot/bzImage $R/boot/vmlinuz-$KV; cp System.map $R/boot/System.map-$KV; cp .config $R/boot/config-$KV
cp COPYING $R/licences/linux.txt; cp LICENSES/preferred/GPL-2.0 $R/licences/GPL-2.0.txt

# NonRAID, with our fixes
rm -rf /build/nonraid; git -C /src/nonraid worktree prune; git clone -q /src/nonraid /build/nonraid; cd /build/nonraid; git checkout -q $NONRAID_COMMIT
git apply /cfg/patches/nonraid-*.patch  # our changes; the files say why
mkdir -p $R/sources; cp /cfg/patches/nonraid-*.patch $R/sources/
make -s -C $S M=$PWD KVERSION=$KV CONFIG_UBSAN=n modules 2>&1 | grep -vE "warning|^  " | tail -5 || true
mkdir -p $R/lib/modules/$KV/updates; cp md_nonraid/md-nonraid.ko raid6/nonraid6_pq.ko $R/lib/modules/$KV/updates/
mkdir -p $R/usr/bin $R/usr/share/nonraid; install -m755 tools/nmdctl $R/usr/bin/nmdctl; cp -r tests tools $R/usr/share/nonraid/; cp LICENSE $R/licences/nonraid.txt

# ZFS stays separate and unmodified. It can be left out of an image.
Z=/build/zfs-$ZFS_VERSION
if [ ! -f /build/zfs.done ]; then
  rm -rf $Z; tar -C /build -xf /src/zfs-$ZFS_VERSION.tar.gz; cd $Z
  ./configure -q --host=x86_64-linux-gnu --with-config=kernel --with-linux=$S --with-linux-obj=$S \
    KERNEL_ARCH=x86_64 KERNEL_CROSS_COMPILE=x86_64-linux-gnu- > /build/zfs-configure.log 2>&1 || { tail -20 /build/zfs-configure.log; exit 1; }
  make -s -j$J > /build/zfs-make.log 2>&1 || { tail -30 /build/zfs-make.log; exit 1; }
  touch /build/zfs.done
fi
mkdir -p $R/zfs/lib/modules/$KV/updates; cp $Z/module/zfs.ko $Z/module/spl.ko $R/zfs/lib/modules/$KV/updates/
cp $Z/LICENSE $R/licences/zfs-CDDL.txt; cat $Z/COPYRIGHT $Z/NOTICE > $R/licences/zfs.txt

find $R -name "md-nonraid.ko" -o -name nonraid6_pq.ko -o -name zfs.ko -o -name spl.ko | while read f; do
  x86_64-linux-gnu-strip --strip-debug $f; $S/scripts/sign-file sha512 /keys/module.pem $S/certs/signing_key.x509 $f; done
cp /cfg/arknas.config $R/sources/; echo "$KV" > $R/version
find $R -exec touch -h -d @$SOURCE_DATE_EPOCH {} +
tar -C $R --sort=name --owner=0 --group=0 --numeric-owner --mtime=@$SOURCE_DATE_EPOCH -cf /out/$OUT .
echo "kernel $KV, $(find $R -name '*.ko*' | wc -l) drivers, $(du -h /out/$OUT | cut -f1), sha256 $(sha256sum < /out/$OUT | cut -c1-16)"
