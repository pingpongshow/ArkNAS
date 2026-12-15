#!/bin/sh
# Builds out/inspector-stick.img. Usage, from the project folder: stick/build.sh
set -eu
mkdir -p out
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w -buildid=" -o out/inspect-linux-amd64 ./cmd/inspect
docker build --platform linux/amd64 -q -t arrayinspect-stick stick >/dev/null
docker run --rm -e EXTRA -e NAME --platform linux/amd64 -v "$PWD/out":/out -v "$PWD/stick":/stick:ro -v "$PWD":/src:ro arrayinspect-stick bash -euo pipefail -c '
K=$(ls /lib/modules); R=/tmp/root; mkdir -p $R/{bin,sbin,lib64,proc,sys,dev,tmp,mnt,etc} $R/usr/lib
cp /bin/busybox $R/bin/; cp /out/inspect-linux-amd64 $R/bin/inspect; install -m755 /stick/init $R/init
cp /usr/sbin/xfs_logprint $R/bin/; cp /usr/sbin/blkid $R/sbin/; cp /bin/kmod $R/sbin/modprobe
ldd /usr/sbin/xfs_logprint /usr/sbin/blkid /bin/kmod | grep -o "/[^ ]*\.so[^ ]*" | sort -u | while read l; do mkdir -p $R$(dirname $l); cp -L $l $R$l; done
# Disk, USB, keyboard and FAT drivers, and whatever they depend on. Nothing else.
M=/lib/modules/$K
find $M/kernel/drivers/{ata,scsi,nvme,message,usb/host,usb/storage,hid,block,virtio} $M/kernel/drivers/pci/controller $M/kernel/fs/{fat,nls} -name "*.ko*" \
  | grep -vE "/(drbd|nbd|rbd|zram|loop|pktcdvd|rnbd|iscsi|target|dm-)" | sed "s#.*/##; s#\.ko.*##" > /tmp/want
while read m; do modprobe -S $K --show-depends $m 2>/dev/null | awk "/^insmod/{print \$2}"; done < /tmp/want | sort -u > /tmp/mods
if grep -E "/(zfs|btrfs|xfs|md-mod|raid[0-9]+|dm-mod)\.ko" /tmp/mods; then echo "a driver that can assemble arrays got in"; exit 1; fi
while read f; do mkdir -p $R$(dirname $f); cp $f $R$f; done < /tmp/mods
cp $M/modules.{order,builtin,builtin.modinfo} $R$M/; depmod -b $R $K
(cd $R && find . | LC_ALL=C sort | cpio -o -H newc --quiet | xz -9 --check=crc32 -T0) > /tmp/initrd
I=/tmp/stick.img; rm -f $I; truncate -s 512M $I
printf "label: dos\nstart=2048,type=c,bootable\n" | sfdisk -q $I
mkfs.vfat -F 32 -n INSPECTOR --offset 2048 $I $(((512*2048-2048)/2)) >/dev/null
export MTOOLS_SKIP_CHECK=1; D=$I@@1M
cp /usr/lib/syslinux/mbr/mbr.bin /tmp/; dd if=/tmp/mbr.bin of=$I conv=notrunc bs=440 count=1 status=none
mmd -i $D ::/EFI ::/EFI/BOOT ::/licences
mcopy -i $D /usr/lib/SYSLINUX.EFI/efi64/syslinux.efi ::/EFI/BOOT/BOOTX64.EFI
mcopy -i $D /usr/lib/syslinux/modules/efi64/ldlinux.e64 ::/EFI/BOOT/
mcopy -i $D /boot/vmlinuz-$K ::/vmlinuz; mcopy -i $D /tmp/initrd ::/initrd
printf "DEFAULT i\nPROMPT 0\nTIMEOUT 0\nLABEL i\n  LINUX /vmlinuz\n  INITRD /initrd\n  APPEND console=ttyS0,115200 console=tty0 quiet panic=0 ${EXTRA:-}\n" > /tmp/syslinux.cfg
mcopy -i $D /tmp/syslinux.cfg ::/syslinux.cfg; mcopy -i $D /tmp/syslinux.cfg ::/EFI/BOOT/syslinux.cfg
mcopy -i $D /src/LICENSE ::/licences/inspector.txt
for p in linux-image-$K busybox-static xfsprogs util-linux kmod syslinux-common; do [ -f /usr/share/doc/$p/copyright ] && mcopy -i $D /usr/share/doc/$p/copyright ::/licences/$p.txt; done
syslinux --install --offset 1048576 $I
cp $I /out/${NAME:-inspector-stick.img}; echo "kernel $K, $(wc -l < /tmp/mods) drivers, initrd $(du -h /tmp/initrd | cut -f1)"'
