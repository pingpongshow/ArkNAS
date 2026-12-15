#!/bin/bash
# Runs as the only program in a throwaway virtual machine.
export PATH=/usr/sbin:/usr/bin:/sbin:/bin HOME=/root
mount -t proc p /proc; mount -t sysfs s /sys; mount -t devtmpfs d /dev 2>/dev/null; mount -t tmpfs t /tmp; mount -t tmpfs t /run; mkdir -p /mnt/{b,x} /run/cryptsetup
echo 3 > /proc/sys/kernel/printk
modprobe -a dm-crypt zfs btrfs xfs algif_skcipher 2>&1
say(){ echo "@@ $*"; }
# A pool briefly stays degraded after copying ends. Never touch the next disk until it is healthy.
healthy(){ for i in $(seq 1 60); do [ "$(zpool list -H -o health $1)" = ONLINE ] && return; sleep 1; done; say "FAIL $1 did not become healthy"; }
K=/tmp/key; head -c 64 /dev/urandom > $K
F="--type luks2 --pbkdf pbkdf2 --pbkdf-force-iterations 1000 --key-file $K -q"
P="--pbkdf pbkdf2 --pbkdf-force-iterations 1000"
fill(){ mkdir -p $1; for i in $(seq 1 ${2:-6}); do head -c 30M /dev/urandom > $1/f$i; done; (cd $1 && sha256sum f* > /tmp/sum.$3); sync; }
ok(){ (cd $1 && sha256sum -c --quiet /tmp/sum.$2) && say "PASS $3" || say "FAIL $3"; }
for d in vdb vdc vdd vde vdh vdi; do printf 'start=2048\n' | sfdisk -q /dev/$d; done; sleep 1
lsblk -o NAME,SIZE | grep vd

say "--- Btrfs, one disk, in place"
mkfs.btrfs -q /dev/vdf && mount /dev/vdf /mnt/b && fill /mnt/b/d 6 b
btrfs filesystem resize -32M /mnt/b >/dev/null; umount /mnt/b
cryptsetup reencrypt --encrypt $F --reduce-device-size 32M --init-only /dev/vdf cb && say "started; disk offline only for this step"
mount /dev/mapper/cb /mnt/b && ok /mnt/b/d b "btrfs readable right after starting"
cryptsetup reencrypt --key-file $K -q $P /dev/vdf > /tmp/o 2>&1 & R=$!; sleep 1.2; kill -9 $R 2>/dev/null; wait $R 2>/dev/null
umount /mnt/b; cryptsetup close cb
say "interrupted: $(cryptsetup luksDump /dev/vdf | grep -i -m1 requirements)"
cryptsetup repair -q --key-file $K /dev/vdf 2>&1 | tail -1; cryptsetup open --key-file $K /dev/vdf cb && mount /dev/mapper/cb /mnt/b && ok /mnt/b/d b "btrfs intact after the job was killed partway"
( for i in 1 2 3 4 5; do head -c 5M /dev/urandom > /mnt/b/new$i; done; sync ) & cryptsetup reencrypt --key-file $K -q $P --resume-only /dev/vdf 2>&1 | tail -1; wait
ok /mnt/b/d b "btrfs intact, finished while mounted and being written"
say "left over: $(cryptsetup luksDump /dev/vdf | grep -i -c online-reencrypt) (0 means finished)"
umount /mnt/b; cryptsetup close cb; [ -z "$(blkid -p -s TYPE -o value /dev/vdf | grep btrfs)" ] && say "PASS no btrfs filesystem is visible while locked"
say "--- Btrfs, remove encryption in place"
cryptsetup reencrypt --decrypt --header /tmp/h.img --key-file $K -q /dev/vdf 2>&1 | tail -2
mount /dev/vdf /mnt/b && ok /mnt/b/d b "btrfs intact after decrypting in place"; btrfs filesystem resize max /mnt/b >/dev/null; umount /mnt/b; btrfs check /dev/vdf 2>&1 | tail -3 | head -1

say "--- XFS, one disk, in place"
mkfs.xfs -q /dev/vdg && mount /dev/vdg /mnt/x && fill /mnt/x/d 6 x
B=$(xfs_info /mnt/x | awk -F'blocks=' '/^data/{split($2,a,",");print a[1]}')
xfs_growfs -D $((B-8192)) /mnt/x 2>&1 | tail -2; N=$(xfs_info /mnt/x | awk -F'blocks=' '/^data/{split($2,a,",");print a[1]}')
[ "$N" -lt "$B" ] && say "XFS shrank from $B to $N blocks" || say "XFS refused to shrink"
umount /mnt/x
if [ "$N" -lt "$B" ]; then cryptsetup reencrypt --encrypt $F --reduce-device-size 32M /dev/vdg 2>&1 | tail -1; cryptsetup open --key-file $K /dev/vdg cx && mount /dev/mapper/cx /mnt/x && ok /mnt/x/d x "xfs intact after encrypting in place"; umount /mnt/x; xfs_repair -n /dev/mapper/cx >/dev/null 2>&1 && say "PASS xfs_repair finds nothing wrong"; cryptsetup close cx; fi

say "--- ZFS RAIDZ1, four disks, one at a time"
zpool create -o ashift=12 -O mountpoint=/tank tank raidz1 vdb1 vdc1 vdd1 vde1 && fill /tank/d 8 z
zdb -C tank | grep -E "asize|metaslab_shift" | tr -s ' ' | tr '\n' ' '; echo
for d in b c d e; do
  zpool offline tank vd${d}1; cryptsetup luksFormat $F /dev/vd${d}1 && cryptsetup open --key-file $K /dev/vd${d}1 z$d
  zpool replace -f tank vd${d}1 /dev/mapper/z$d 2>&1; zpool wait -t resilver tank; healthy tank; say "disk $d: $(zpool list -H -o health tank)"
done
zpool scrub -w tank; ok /tank/d z "raidz1 intact after encrypting every disk"; zpool status tank | grep -E "errors:|z[bcde] |scan"
zpool export tank; for d in b c d e; do cryptsetup close z$d; done
zpool import 2>&1 | head -1; for d in b c d e; do cryptsetup open --key-file $K /dev/vd${d}1 z$d; done
zpool import -d /dev/mapper tank && ok /tank/d z "raidz1 opens again after locking and unlocking"
say "--- ZFS RAIDZ1, remove encryption one disk at a time"
for d in b c d e; do zpool offline tank z$d; cryptsetup close z$d; wipefs -qa /dev/vd${d}1; zpool replace -f tank /dev/mapper/z$d /dev/vd${d}1 2>&1; zpool wait -t resilver tank; healthy tank; done
zpool scrub -w tank; ok /tank/d z "raidz1 intact after removing encryption"; say "$(zpool list -H -o health tank) $(zpool status tank | grep errors:)"
say "--- ZFS, single disk, using a temporary second disk"
zpool create -o ashift=12 -O mountpoint=/one one vdh1 && fill /one/d 5 o
cryptsetup luksFormat $F /dev/vdi1; cryptsetup open --key-file $K /dev/vdi1 oi
zpool attach one vdh1 /dev/mapper/oi 2>&1; zpool wait -t resilver one; zpool detach one vdh1
zpool scrub -w one; ok /one/d o "single-disk pool intact on the encrypted disk"
say "END"; sync; echo o > /proc/sysrq-trigger; sleep 9
