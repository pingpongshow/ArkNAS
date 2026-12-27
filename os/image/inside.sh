#!/bin/bash
# Runs inside the builder: base system, our additions, then the stick.
set -euo pipefail; trap 'echo "FAILED at line $LINENO"' ERR
export LC_ALL=C TZ=UTC SOURCE_DATE_EPOCH MTOOLS_SKIP_CHECK=1
BUILD=${BUILD:-$SOURCE_DATE_EPOCH}; M=http://snapshot.debian.org/archive
# Source packages that stay as in the last release: their exact versions, from the days of the archive that it used
: > /tmp/held; OLD=; if [ -n "${HOLD:-}" ]; then
  OLD=$(sed -n 's/^\(Debian packages\|Held back\): .*\/\([0-9TZ]*\)$/\2/p' /out/before.txt | sort -u)
  for h in $HOLD; do
    awk -v h="$h" '$3=="(source:" && $4==h {printf "Package: %s\nPin: version %s\nPin-Priority: 1001\n\n", $1, $2; n++} END {exit !n}' /out/before.txt >> /tmp/held || { echo "The last release has nothing from $h"; exit 1; }
  done
  echo "Held back: $HOLD, as of" $OLD
fi
older() { local d; for d in $OLD; do echo "deb $M/debian/$d trixie $1"; echo "deb $M/debian/$d trixie-updates $1"; echo "deb $M/debian-security/$d trixie-security $1"; [ -z "${2:-}" ] || echo "deb $M/debian/$d trixie-backports $1"; done; }
BASE=/work/base-$DEBIAN_SNAPSHOT-$({ cat /os/image/packages.txt; sed -n "/^if \[ ! -f .BASE/,/^fi/p" /os/image/inside.sh; [ -z "$OLD" ] || { echo "$OLD"; cat /tmp/held; }; } | sha256sum | cut -c1-12).tar
if [ ! -f $BASE ]; then
  PK=$(grep -v '^#' /os/image/packages.txt | tr -s ' \n' ',,' | sed 's/,$//')
  cat > /tmp/sources <<S
deb $M/debian/$DEBIAN_SNAPSHOT trixie main contrib non-free-firmware
deb $M/debian/$DEBIAN_SNAPSHOT trixie-updates main contrib non-free-firmware
deb $M/debian-security/$DEBIAN_SNAPSHOT trixie-security main contrib non-free-firmware
deb $M/debian/$DEBIAN_SNAPSHOT trixie-backports main contrib non-free-firmware
S
  older "main contrib non-free-firmware" ports >> /tmp/sources
  # VM and ZFS tools must be at least as new as Unraid's, so they come from backports. So does
  # firmware, for newer hardware such as Realtek's RTL8127 and the profile of Intel's E810.
  # The first rule that fits counts, so what is held back comes first.
  cp /tmp/held /tmp/pins; printf 'Package: src:qemu src:libvirt src:zfs-linux src:edk2 src:seabios src:swtpm src:libtpms src:ipxe src:firmware-nonfree\nPin: release n=trixie-backports\nPin-Priority: 900\n' >> /tmp/pins
  # Debian's ZFS tools ask for a ZFS driver package. Ours is built with the kernel, so a
  # small empty package says it's there. Otherwise a compiler would be installed.
  P=/tmp/repo; mkdir -p $P/d/DEBIAN; printf 'Package: arknas-kernel\nVersion: %s\nArchitecture: all\nMaintainer: ArkNAS\nProvides: zfs-modules, linux-image\nDescription: ArkNAS kernel, installed with the image\n' $KERNEL_VERSION > $P/d/DEBIAN/control
  dpkg-deb -b --root-owner-group $P/d $P/k.deb >/dev/null; { cat $P/d/DEBIAN/control; echo "Filename: ./k.deb"; echo "Size: $(stat -c %s $P/k.deb)"; echo "SHA256: $(sha256sum < $P/k.deb | cut -d' ' -f1)"; } > $P/Packages; rm -r /tmp/repo/d
  echo "deb [trusted=yes] copy:$P ./" >> /tmp/sources
  mmdebstrap --mode=root --variant=minbase --format=tar --include="arknas-kernel,$PK" \
    --aptopt='Acquire::Check-Valid-Until "false"' --aptopt='Acquire::Retries "8"' --aptopt='APT::Install-Recommends "false"' \
    --setup-hook='mkdir -p "$1"/etc/apt/preferences.d; cp /tmp/pins "$1"/etc/apt/preferences.d/arknas' \
    --dpkgopt='path-exclude=/usr/share/man/*' --dpkgopt='path-exclude=/usr/share/locale/*' --dpkgopt='path-include=/usr/share/locale/locale.alias' \
    --dpkgopt='path-exclude=/usr/share/info/*' --dpkgopt='path-exclude=/usr/share/doc/*' --dpkgopt='path-include=/usr/share/doc/*/copyright' \
    trixie $BASE.part - < /tmp/sources
  mv $BASE.part $BASE
fi
[ -z "${BASE_ONLY:-}" ] || { echo "base ready: $(du -h $BASE | cut -f1)"; exit 0; }
R=/work/root; rm -rf /work/root; mkdir -p $R; tar -C $R -xpf $BASE
# A few packages on top of the base. Nothing but those that are named may come with them. They're kept, so it needs the network only once.
WANT=$(grep -v '^#' /os/image/packages-more.txt | tr -s ' \n' '  '); MORE=/work/more-$DEBIAN_SNAPSHOT-$({ cat /os/image/packages-more.txt; echo $BASE; } | sha256sum | cut -c1-12)
if [ ! -d $MORE ]; then
  L=/tmp/more; rm -rf $L $MORE.part; mkdir -p $L/lists/partial $L/cache/archives/partial $L/parts $MORE.part; cp $R/var/lib/dpkg/status $L/status; cp -r $R/etc/apt/preferences.d $L/pins
  { echo "deb $M/debian/$DEBIAN_SNAPSHOT trixie main"; echo "deb $M/debian/$DEBIAN_SNAPSHOT trixie-updates main"; echo "deb $M/debian-security/$DEBIAN_SNAPSHOT trixie-security main"; older main; } > $L/sources.list
  A="apt-get -q -o APT::Architecture=amd64 -o APT::Install-Recommends=false -o APT::Install-Suggests=false -o Dir::State::status=$L/status -o Dir::State::extended_states=$L/extended -o Dir::State::lists=$L/lists -o Dir::Cache=$L/cache -o Dir::Etc::sourcelist=$L/sources.list -o Dir::Etc::sourceparts=$L/parts -o Dir::Etc::preferencesparts=$L/pins -o Acquire::Check-Valid-Until=false -o Acquire::Retries=8 -o APT::Sandbox::User=root"
  $A update
  $A -s install $WANT > $L/plan; NEW=$(sed -n 's/^Inst \([^ ]*\) .*/\1/p' $L/plan | sort)
  if grep -q '^Remv' $L/plan || grep -q '^Inst [^ ]* \[' $L/plan; then echo "These packages would change others:"; cat $L/plan; exit 1; fi
  for n in $NEW; do case " $WANT " in *" $n "*) ;; *) echo "The package $n would come too, but packages-more.txt doesn't name it"; exit 1;; esac; done
  [ -z "$NEW" ] || (cd $MORE.part && $A download $NEW)
  mkdir $MORE.part/files; ONLY=$(sed -n 's/^#\(files\|boot\) //p' /os/image/packages-more.txt | tr '\n' ' '); [ -z "$ONLY" ] || (cd $MORE.part/files && $A download $ONLY)
  rm -rf $L; mv $MORE.part $MORE
fi
if ls $MORE/*.deb >/dev/null 2>&1; then
  mkdir $R/tmp/more; cp $MORE/*.deb $R/tmp/more/; chroot $R sh -c "dpkg --path-exclude='/usr/share/man/*' --path-exclude='/usr/share/doc/*' --path-include='/usr/share/doc/*/copyright' -i /tmp/more/*.deb" >/dev/null; rm -r $R/tmp/more
fi
FILES=/tmp/files; rm -rf $FILES; mkdir $FILES; for f in $MORE/files/memtest*.deb; do dpkg-deb -x "$f" $FILES; done
for f in $MORE/files/python3*.deb; do dpkg-deb --fsys-tarfile "$f" | tar -x -C $R --keep-directory-symlink --no-overwrite-dir; done
# That scripts can have libraries of their own, without the internet
chroot $R sh -c 'python3 -m venv /tmp/try && /tmp/try/bin/pip --version && rm -r /tmp/try' || { echo "Python can't make a folder for libraries"; exit 1; }
for p in $WANT; do [ "$(chroot $R dpkg-query -W -f '${db:Status-Status}' $p)" = installed ] || { echo "The package $p is missing"; exit 1; }; done
chroot $R python3 -c 'import ensurepip, venv; print("Python", ensurepip.version())'
# Kernel, NonRAID and, unless left out, ZFS
K=/work/kernel; rm -rf /work/kernel; mkdir $K; tar -C $K -xf /out/kernel.tar; KV=$(cat $K/version)
mkdir -p $R/usr/lib/modules $R/usr/share/arknas/licences; cp -a $K/lib/modules/$KV $R/usr/lib/modules/; cp -a $K/usr/. $R/usr/
rm -f $R/usr/lib/modules/$KV/{build,source}; cp $K/licences/* $R/usr/share/arknas/licences/; cp $K/sources/*.patch $R/usr/share/arknas/licences/; cp /LICENSE $R/usr/share/arknas/licences/arknas-AGPL-3.0.txt; cp /out/bin/licences/* $R/usr/share/arknas/licences/
tar -C $R/usr/bin --strip-components=3 -xf /out/mergerfs.tar ./usr/bin/mergerfs; for d in licences sources; do tar -C $R/usr/share/arknas/licences --strip-components=2 -xf /out/mergerfs.tar ./$d; done; chroot $R /usr/bin/mergerfs --version >/dev/null
if [ "$ZFS" = 1 ]; then cp -a $K/zfs/lib/modules/$KV/updates/. $R/usr/lib/modules/$KV/updates/
else chroot $R apt-get purge -y -qq zfsutils-linux zfs-zed >/dev/null; rm -f $R/usr/share/arknas/licences/zfs*; fi
depmod -b $R $KV
# Not with their owner: on Linux that is whoever builds, and then even / would be that user's.
cp -a --no-preserve=ownership /os/image/root/. $R/
install -m755 /out/bin/arknas-system /out/bin/arknas-storage /out/bin/arknas-manager /out/bin/arknas-web /out/bin/arknas $R/usr/bin/; install -m755 /out/bin/arknas-runc $R/usr/lib/arknas/runc; ln -s runc $R/usr/lib/arknas/runc-nvidia; ln -s ../lib/arknas/runc $R/usr/bin/nvidia-container-runtime-hook; cp /out/trust.json $R/usr/share/arknas/trust.json
# Tailscale is a package of its own, which is opened there.
cat > $R/usr/bin/tailscale <<'X'
#!/bin/sh
# Tailscale's program for the terminal, when its package is installed.
P=/run/arknas/extra/tailscale/usr/bin/tailscale
[ -x $P ] || { echo "Tailscale isn't installed. That's possible on the page Settings, Tailscale." >&2; exit 127; }
case "$1" in --socket*) exec $P "$@";; esac # it may only be there once
exec $P --socket=/run/arknas/tailscale/tailscaled.sock "$@"
X
chmod 755 $R/usr/bin/tailscale
# nvidia-smi comes with the Nvidia driver plugin, in a folder of its own.
printf '#!/bin/sh\n# From the Nvidia driver plugin, when it is installed.\nN=/run/arknas/extra/nvidia/usr\n[ ! -x $N/bin/nvidia-smi ] || LD_LIBRARY_PATH=$N/lib/x86_64-linux-gnu exec $N/bin/nvidia-smi "$@"\necho "The Nvidia driver plugin is not installed. It is on the page Plugins, under Available." >&2; exit 127\n' > $R/usr/bin/nvidia-smi; chmod 755 $R/usr/bin/nvidia-smi
# The same for the programs of the packages with graphics tools.
for p in vainfo intel_gpu_top radeontop; do
  printf '#!/bin/sh\n# From the plugin for Intel or AMD graphics, when it is installed.\nfor d in intel amd; do [ ! -x /run/arknas/extra/$d/bin/%s ] || exec /run/arknas/extra/$d/bin/%s "$@"; done\necho "The plugin with %s is not installed. It is on the page Plugins, under Available." >&2; exit 127\n' $p $p $p > $R/usr/bin/$p; chmod 755 $R/usr/bin/$p
done
# Where to get the source of everything in the image.
{ echo "ArkNAS $VERSION (build $BUILD)"; sed "s/^DEBIAN_SNAPSHOT=.*/DEBIAN_SNAPSHOT=$DEBIAN_SNAPSHOT/" /os/versions.env; echo "Debian packages: $M/debian/$DEBIAN_SNAPSHOT"; for d in $OLD; do echo "Held back: $M/debian/$d"; done; chroot $R dpkg-query -W -f '${Package} ${Version} (source: ${source:Package} ${source:Version})\n'; for f in $MORE/files/*.deb; do dpkg-deb -W --showformat='${Package} ${Version} (source: ${source:Package} ${source:Version}; only its files)\n' "$f"; done; } > $R/usr/share/arknas/sources.txt
# Files on Unraid disks belong to nobody:users, numbered 99:100. Keep those numbers free.
chroot $R useradd -r -u 99 -g 100 -d /nonexistent -s /usr/sbin/nologin -c "Files from Unraid" unraid
# The part that talks to browsers. It hasn't any rights.
chroot $R useradd -r -U -d /nonexistent -s /usr/sbin/nologin -c "ArkNAS pages" arknas-web
printf 'PRETTY_NAME="ArkNAS %s"\nNAME="ArkNAS"\nID=arknas\nID_LIKE=debian\nVERSION_ID="%s"\nBUILD_ID="%s"\n' $VERSION $VERSION $BUILD > $R/usr/lib/os-release
printf 'ArkNAS %s  \\n\nAddress: \\4\n\n' $VERSION > $R/etc/issue
# Keyboards for the server's own screen, made from the same descriptions that desktops use.
mkdir -p $R/usr/share/arknas/keyboards; while read -r k l v n; do ckbcomp -model pc105 -layout $l $([ $v = - ] || echo -variant $v) > $R/usr/share/arknas/keyboards/$k 2>/dev/null; [ $(wc -l < $R/usr/share/arknas/keyboards/$k) -gt 100 ]; printf '%s\t%s\n' "$k" "$n"; done < /os/image/keyboards > $R/usr/share/arknas/keyboards/list
# Standard rules and services that would open pools or arrays by themselves.
mkdir -p $R/etc/udev/rules.d $R/etc/systemd/system
for f in 64-btrfs.rules 64-btrfs-dm.rules 64-btrfs-zoned.rules 90-zfs.rules; do ln -sf /dev/null $R/etc/udev/rules.d/$f; done
for u in zfs-import-cache zfs-import-scan zfs-import zfs-mount zfs-share zfs-volume-wait zfs-zed zfs-load-module; do ln -sf /dev/null $R/etc/systemd/system/$u.service; done
rm -f $R/usr/lib/modules-load.d/zfs.conf $R/etc/modules-load.d/zfs.conf
# systemd would otherwise open SSH by itself inside virtual machines.
mkdir -p $R/etc/systemd/system-generators; ln -sf /dev/null $R/etc/systemd/system-generators/systemd-ssh-generator; touch $R/etc/default/locale
# These start once storage is ready, not at startup.
for u in docker.service docker.socket containerd.service smbd nmbd winbind samba-ad-dc nfs-server nfs-kernel-server nfs-blkmap rpcbind.service rpcbind.socket avahi-daemon.service avahi-daemon.socket wsdd2 smartmontools smartd nut-server.service nut-client.service nut-monitor.service nut-driver.target nut.target nut-driver-enumerator.service nut-driver-enumerator.path ssh.service ssh.socket rsync.service \
  libvirtd.service libvirtd.socket libvirtd-ro.socket libvirtd-admin.socket virtlogd.socket virtlockd.socket virtlogd-admin.socket virtlockd-admin.socket libvirt-guests fstrim.timer e2scrub_all.timer e2scrub_reap apt-daily.timer apt-daily-upgrade.timer \
  dpkg-db-backup.timer xfs_scrub_all.timer nvmefc-boot-connections nvmf-autoconnect; do chroot $R systemctl disable $u >/dev/null 2>&1 || true; done
chroot $R systemctl enable arknas-apply arknas-settings arknas-storage arknas-manager arknas-web arknas-health arknas-log systemd-networkd systemd-resolved systemd-timesyncd >/dev/null 2>&1
chroot $R systemctl set-default multi-user.target >/dev/null 2>&1
mkdir -p $R/etc/systemd/system.conf.d $R/etc/systemd/journald.conf.d
printf '[Manager]\nRuntimeWatchdogSec=60\nRebootWatchdogSec=5min\n' > $R/etc/systemd/system.conf.d/arknas.conf
printf '[Journal]\nStorage=volatile\nRuntimeMaxUse=64M\n' > $R/etc/systemd/journald.conf.d/arknas.conf
if [ "$BREAK" = pages ]; then printf '#!/bin/sh\nexec sleep infinity\n' > $R/usr/bin/arknas-web; BREAK=; fi # the service runs, but there are no pages
[ -z "$BREAK" ] || { mkdir -p $R/usr/lib/arknas/health.d; printf '#!/bin/sh\necho "broken on purpose"; exit 1\n' > $R/usr/lib/arknas/health.d/broken; chmod +x $R/usr/lib/arknas/health.d/broken; }
# No passwords, keys or identities in the image, and nothing that differs between builds.
chroot $R passwd -l root >/dev/null 2>&1 || true
find /work/root/tmp /work/root/var/log /work/root/var/cache /work/root/var/lib/apt/lists -mindepth 1 -delete
rm -f /work/root/etc/ssh/ssh_host_* /work/root/var/lib/dbus/machine-id /work/root/etc/*- /work/root/etc/.pwd.lock /work/root/etc/hostid /work/root/etc/nvme/hostid /work/root/etc/nvme/hostnqn /work/root/var/lib/systemd/random-seed /work/root/var/lib/systemd/credential.secret
sed -i "/copy:/d" $R/etc/apt/sources.list; mkdir -p $R/var/cache/apt/archives/partial; : > $R/etc/machine-id; ln -sf /run/systemd/resolve/stub-resolv.conf $R/etc/resolv.conf
rm -f /work/root/etc/hostname; echo arknas > $R/etc/hostname; printf '127.0.0.1 localhost\n127.0.1.1 arknas\n::1 localhost\n' > $R/etc/hosts
find /work/root/usr -depth -path '*/__pycache__*' -delete

# Files the boot menu loads
S=/work/slot; rm -rf /work/slot; mkdir $S
THEIRS=$(find $R -xdev \( -uid +999 -uid -60000 -o -gid +999 -gid -60000 \) -printf '%u:%g %P\n' | head); [ -z "$THEIRS" ] || { echo "Not everything belongs to the system: $THEIRS"; exit 1; }
mksquashfs $R $S/system.squashfs -comp zstd -Xcompression-level 15 -b 1M -noappend -no-progress -quiet -reproducible >/dev/null
cp $K/boot/vmlinuz-$KV $S/vmlinuz
I=/work/initrd; rm -rf /work/initrd; mkdir -p $I/{bin,sbin,proc,sys,dev,run,slot,boot,root,usr/share/arknas,usr/lib/modules/$KV}; ln -s usr/lib $I/lib
install -m755 /os/image/initramfs/init $I/init; cp $R/usr/bin/arknas-system $I/bin/; cp /bin/busybox $I/bin/; cp /out/trust.json $I/usr/share/arknas/
for m in xhci_pci ehci_pci uhci_hcd ohci_pci usb_storage uas sd_mod vfat nls_ascii nls_cp437 squashfs overlay loop $(sed -n "s/^var Drivers = .*{\(.*\)}$/\1/p" /start-drivers | tr -d '",'); do modprobe -d $R -S $KV --show-depends $m 2>/dev/null | awk '/^insmod/{print $2}'; done | sort -u | while read -r f; do
  d=$I/usr/lib/modules/$KV/${f#*/modules/$KV/}; mkdir -p $(dirname $d)
  case $f in *.xz) xz -dc $f > ${d%.xz};; *.zst) zstd -qdc $f > ${d%.zst};; *) cp $f $d;; esac; done
cp $R/usr/lib/modules/$KV/modules.{order,builtin,builtin.modinfo} $I/usr/lib/modules/$KV/; depmod -b $I $KV
cpio_() { (cd $1; find . -exec touch -h -d @$SOURCE_DATE_EPOCH {} +; find . | sort | cpio -o -H newc --quiet --reproducible -R 0:0); }
# Processor fixes are applied first, so they come in front, uncompressed.
U=/work/ucode; rm -rf /work/ucode; mkdir -p $U/kernel/x86/microcode
cat $R/usr/lib/firmware/amd-ucode/*.bin > $U/kernel/x86/microcode/AuthenticAMD.bin; cat $R/usr/lib/firmware/intel-ucode/* > $U/kernel/x86/microcode/GenuineIntel.bin
{ cpio_ $U; cpio_ $I | zstd -q -19 -T0; } > $S/initrd
echo 'set arknas_args="console=ttyS0,115200 console=tty0 quiet loglevel=4 panic=10 oops=panic raid=noautodetect nvme_core.multipath=N systemd.gpt_auto=0 net.ifnames=1'"${EXTRA_ARGS:+ $EXTRA_ARGS}"'"' > $S/boot.cfg
SIGNED="manifest.json manifest.sig"; if [ -n "${UNSIGNED:-}" ]; then SIGNED=; else
/out/bin/arknas-release -keys /keys -version $VERSION -build $BUILD -kernel $KV sign $S
/out/bin/arknas-release pack $S /out/$NAME/arknas-$VERSION-$BUILD.update; fi

# The stick: boot menu and settings, then two copies of the system
ID=$(printf '%s' "arknas stick $BUILD" | sha256sum | cut -c1-8); O=/out/$NAME/arknas-stick.img; T=/work/stick.img; rm -f /work/stick.img
BOOT=256; SLOT=${SLOT_MB:-1600}; truncate -s $((1+BOOT+2*SLOT))M $T
printf 'label: dos\nlabel-id: 0x%s\nstart=2048,size=%d,type=c,bootable\nsize=%d,type=c\nsize=%d,type=c\n' $ID $((BOOT*2048)) $((SLOT*2048)) $((SLOT*2048)) | sfdisk -q $T
fmt() { mkfs.vfat --invariant -F 32 -n $1 -s $4 --offset $(($2*2048)) $T $(($3*1024)) >/dev/null; }
fmt ARKNAS 1 $BOOT 2; fmt ARKNAS_A $((1+BOOT)) $SLOT 8; fmt ARKNAS_B $((1+BOOT+SLOT)) $SLOT 8
B=/work/bootpart; rm -rf /work/bootpart; mkdir -p $B/{EFI/BOOT,boot/grub,config,setup,licences}
G="part_msdos fat normal linux echo configfile search search_label regexp loadenv all_video test serial terminal sleep reboot halt"
# This runs in GRUB's simplest language, which knows no "if" and takes \\ in quotes as it is. The drive from
# which it was started is looked at first, because a stick and an internal drive can both be there.
cat > /work/early.cfg <<'X'
regexp --set=1:d '^\(([^,)]+)' "$cmdpath"
search --no-floppy --set=root --hint "$d,msdos1" --label ARKNAS
set prefix=($root)/boot/grub
configfile $prefix/grub.cfg
X
grub-mkimage -O x86_64-efi -p /boot/grub -c /work/early.cfg -o $B/EFI/BOOT/BOOTX64.EFI $G efi_gop efi_uga
mkdir -p /tmp/g; grub-mkimage -O i386-pc -p /boot/grub -c /work/early.cfg -o /tmp/g/core.img $G biosdisk vbe vga
sed "s/@ID@/$ID/" /os/image/grub.cfg > $B/boot/grub/grub.cfg
{ printf '# GRUB Environment Block\ngood=a\n'; head -c 1024 /dev/zero | tr '\0' '#'; } > /work/env; head -c 1024 /work/env > $B/boot/grub/grubenv
{ printf '# GRUB Environment Block\nline=\n'; head -c 1024 /dev/zero | tr '\0' '#'; } > /work/opts; for x in a b; do head -c 1024 /work/opts > $B/boot/grub/opts-$x; done
# The memory test of the start menu
cp $FILES/boot/memtest86+x64.bin $B/boot/mtest.bin; cp $FILES/boot/memtest86+x64.efi $B/boot/mtest.efi; cp $FILES/usr/share/doc/memtest86+/copyright $R/usr/share/arknas/licences/memtest86.txt
cp $R/usr/share/arknas/licences/* $B/licences/; cp $R/usr/share/arknas/sources.txt $B/licences/; cp /usr/share/doc/grub-common/copyright $B/licences/grub.txt
printf 'To reach the server over SSH, put your public key in this folder, in a file named authorized_keys.\r\nFor pages that are encrypted with https:// from the very first start, put an empty file named https.txt here. Otherwise they use http://, and you can switch https:// on later under Settings, Management access.\r\nFor a server without the internet, put the list of apps here as apps.tar.gz. It is at https://codeload.github.com/pingpongshow/arknas-apps/tar.gz/HEAD.\r\n' > $B/setup/README.txt
# Reserved places for the settings, the journal of storage changes and the logs of the last runs, 4 MB apart from everything else,
# and for a package that has to work while storage is closed
z() { head -c $1 /dev/zero > $B/config/$2; }
z 4M reserved-1.bin; z 8M settings-a.tar; z 4M reserved-2.bin; z 8M settings-b.tar; z 4M reserved-3.bin; z 6M journal.bin; z 4M reserved-4.bin; z 48M packages.bin; z 20M logs.bin; z 4M reserved-5.bin
find $B $S -exec touch -h -d @$SOURCE_DATE_EPOCH {} +
D=$T@@1M
(cd $B; find . -mindepth 1 -type d | sort | while read -r d; do mmd -i $D ::${d#.}; done
 for f in config/reserved-1.bin config/settings-a.tar config/reserved-2.bin config/settings-b.tar config/reserved-3.bin config/journal.bin config/reserved-4.bin config/packages.bin config/logs.bin config/reserved-5.bin $(find * -type f -not -path 'config/*' | sort); do mcopy -m -i $D "$f" "::/$f"; done)
for f in $SIGNED boot.cfg initrd vmlinuz system.squashfs; do mcopy -m -i $T@@$((1+BOOT))M $S/$f ::; done
# Boot code for older BIOS machines, placed in the gap before the first partition
C=/tmp/g/core.img; [ $(stat -c %s $C) -lt $((2047*512)) ]
w() { dd of=$T conv=notrunc status=none bs=1 "$@"; }
w if=/usr/lib/grub/i386-pc/boot.img count=440; printf '\x90\x90' | w seek=$((0x66))  # what grub-install does for hard disks
dd if=$C of=$T conv=notrunc status=none bs=512 seek=1
# What is in it, for the notes of the release and to see which corrections it doesn't have yet
{ printf '{\n "version": "%s",\n "build": %s,\n "kernel": "%s",\n "snapshot": "%s",\n "settings": %s,\n "packages": [' $VERSION $BUILD $KV $DEBIAN_SNAPSHOT "$(/out/bin/arknas-release settings)"
  { chroot $R dpkg-query -W -f '${Package} ${Version} ${source:Package} ${source:Version}\n'; for f in $MORE/files/*.deb; do dpkg-deb -W --showformat='${Package} ${Version} ${source:Package} ${source:Version}\n' "$f"; done; } | grep -v '^arknas-kernel ' | sort -u | awk '{printf "%s\n  [\"%s\", \"%s\", \"%s\", \"%s\"]", (NR>1?",":""), $1, $2, $3, $4}'
  printf '\n ]\n}\n'; } > /out/$NAME/build.json
if [ -n "${UNSIGNED:-}" ]; then mv $T /out/$NAME/stick.img; echo "ArkNAS $VERSION build $BUILD, kernel $KV, not signed"; exit; fi
mv $T $O; /out/bin/arknas-release -keys /keys -version $VERSION -build $BUILD stick $O; cp $S/manifest.json /out/$NAME/manifest.json
echo "ArkNAS $VERSION build $BUILD, kernel $KV"; ls -l $S | awk 'NR>1{printf "  %-18s %6.1f MB\n",$9,$5/1048576}'; echo "packages: $(chroot $R dpkg-query -W | wc -l)"
