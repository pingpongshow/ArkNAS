#!/bin/sh
# Takes the kernel, NonRAID, ZFS and mergerfs out of a signed update, instead of building them.
# So a version that only brings Debian's corrections has exactly the ones that were tested, and
# the packages for that kernel, such as Nvidia's driver, still fit. Usage, from the project folder:
#   os/reuse.sh arknas-VERSION-BUILD.update
# The results are out/os/kernel.tar and out/os/mergerfs.tar.
set -eu
[ -f "${1:-}" ] || { sed -n '2,7p' "$0"; exit 2; }
O=out/os/reused; rm -rf $O; mkdir -p $O out/os/patches out/os/nonraid-patches; cp os/kernel/patches/nonraid-*.patch out/os/nonraid-patches/; cp os/mergerfs/patches/*.patch out/os/patches/; go run ./cmd/arknas-release open "$1" $O
R=$(shasum -a 256 os/image/Dockerfile | cut -c1-16)
[ "$(docker image inspect -f '{{index .Config.Labels "recipe"}}' arknas-image 2>/dev/null)" = "$R" ] || docker build --platform linux/amd64 -q --label "recipe=$R" -t arknas-image os/image >/dev/null
docker run --rm --platform linux/amd64 --network none --env-file os/versions.env -v "$PWD/out/os":/out arknas-image bash -c '
set -euo pipefail; S=/tmp/s; K=/tmp/k; G=/tmp/m; cd /out/reused
unsquashfs -q -n -d $S system.squashfs usr/lib/modules usr/bin/nmdctl usr/bin/mergerfs usr/share/nonraid usr/share/arknas/licences usr/share/arknas/sources.txt
# Only if this is the version of everything that the project asks for now
for v in KERNEL_VERSION ZFS_VERSION NONRAID_COMMIT MERGERFS_COMMIT; do grep -qx "$v=${!v}" $S/usr/share/arknas/sources.txt || { echo "The update has another $v than os/versions.env"; exit 1; }; done
KV=$(ls $S/usr/lib/modules); [ -d "$S/usr/lib/modules/$KV" ]; L=$S/usr/share/arknas/licences
mkdir -p $K/{boot,lib/modules,licences,sources,usr/bin,usr/share} $K/zfs/lib/modules/$KV/updates $G/{licences,sources,usr/bin}
cp vmlinuz $K/boot/vmlinuz-$KV; echo $KV > $K/version
cp -a $S/usr/lib/modules/$KV $K/lib/modules/; mv $K/lib/modules/$KV/updates/{zfs,spl}.ko $K/zfs/lib/modules/$KV/updates/
# depmod writes these again. The three others come from the kernel.
find $K/lib/modules/$KV -maxdepth 1 -name "modules.*" ! -name modules.order ! -name modules.builtin ! -name modules.builtin.modinfo -delete
cp -a $S/usr/bin/nmdctl $K/usr/bin/; cp -a $S/usr/share/nonraid $K/usr/share/
cp $L/{linux,GPL-2.0,nonraid,zfs-CDDL,zfs}.txt $K/licences/; for p in /out/nonraid-patches/*.patch; do cmp -s "$p" "$L/${p##*/}" || { echo "The update has other changes to NonRAID: ${p##*/}"; exit 1; }; cp "$L/${p##*/}" $K/sources/; done
cp -a $S/usr/bin/mergerfs $G/usr/bin/; cp $L/mergerfs-ISC.txt $G/licences/
for p in /out/patches/*.patch; do cmp -s "$p" "$L/${p##*/}" || { echo "The update has other changes to mergerfs: ${p##*/}"; exit 1; }; cp "$L/${p##*/}" $G/sources/; done
for x in $K:kernel $G:mergerfs; do find ${x%:*} -exec touch -h -d @$SOURCE_DATE_EPOCH {} +; tar -C ${x%:*} --sort=name --owner=0 --group=0 --numeric-owner -cf /out/${x#*:}.tar .; done
cp $S/usr/share/arknas/sources.txt /out/reused/
echo "kernel $KV with $(find $K -name "*.ko*" | wc -l) drivers, and mergerfs, as in $(head -1 $S/usr/share/arknas/sources.txt)"'
cp $O/sources.txt out/os/before.txt
rm -rf $O out/os/patches out/os/nonraid-patches
