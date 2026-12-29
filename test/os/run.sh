#!/bin/sh
# Tests the system image in an emulated PC. Usage, from the project folder:
#   test/os/run.sh          # every check whose subject has changed since it last passed
#   test/os/run.sh CHECK    # one check
# Passed checks are listed in test/os/passed.txt with a fingerprint of the files
# they cover. Delete a line to run that check again.
set -eu
P=test/os/passed.txt; touch $P
BOOT="os/image/grub.cfg os/image/initramfs internal/stick internal/bundle"
LOCK="os/image/initramfs os/image/root/etc/udev/rules.d/00-arknas-lock.rules os/image/root/etc/modprobe.d internal/guard os/image/packages.txt"
covers() { case $1 in
  drives)         echo "$LOCK os/kernel/arknas.config test/os/drives.py";;
  power-replay)   echo "internal/settings internal/stick test/os/cutcheck";;
  power-plug)     echo "internal/settings internal/stick";;
  update-bios|update-uefi) echo "$BOOT cmd/arknas-system internal/manage/config.go test/os/update.py";;
  arrays)         echo "os/versions.env os/kernel test/os/arrays.py";;
  zfs)            echo "os/versions.env os/kernel os/image/root/etc/udev/rules.d/60-arknas-zfs.rules test/os/zfs.py";;
  format)         echo "internal/disk/format.go internal/array/format_linux.go test/os/format.py";;
  controls)       echo "$LOCK test/os/controls.py";;
  identity)       echo "os/image/root/usr/lib/arknas/apply test/os/identity.py";;
  simulated)      echo "os/versions.env os/kernel internal/driver test/os/simulated.py";;
  daemon)         echo "os/versions.env os/kernel internal/array internal/driver/driver.go internal/match internal/parttable internal/superblock internal/guard internal/disk test/os/daemon.py";;
  checks)         echo "os/versions.env os/kernel internal/array internal/driver/driver.go internal/settings test/os/checks.py";;
  replace)        echo "os/versions.env os/kernel internal/array internal/driver/driver.go internal/match internal/parttable internal/superblock internal/guard internal/disk test/os/replace.py";;
  failures)       echo "os/versions.env os/kernel internal/array internal/driver/driver.go internal/match internal/parttable internal/superblock internal/guard internal/disk internal/fsprobe test/os/failures.py";;
  storage-browse) echo "os/mergerfs internal/share/host_linux.go test/os/storage.py";;
  storage)        echo "os/versions.env os/kernel os/mergerfs os/image/root internal cmd/arknas-storage cmd/arknas test/os/storage.py";;
  health)         echo "os/versions.env os/kernel os/image/packages.txt internal/health internal/array internal/driver/driver.go internal/disk test/os/health.py";;
  pools)          echo "os/versions.env os/kernel os/image/packages.txt internal/pool internal/luks internal/mnt internal/guard internal/disk internal/fsprobe internal/recrypt internal/unraidcfg test/os/pools.py";;
  update-services) echo "cmd/arknas-system cmd/arknas-web cmd/arknas-manager internal/web internal/manage/config.go test/os/update.py";;
  storage-pages)  echo "cmd/arknas-web cmd/arknas-manager internal/web internal/access internal/rest internal/manage test/os/storage.py";;
  storage-config) echo "internal/settings internal/manage/backup.go internal/manage/cert.go internal/manage/config.go test/os/storage.py";;
  storage-shares|storage-network) echo "os/mergerfs internal/share internal/users test/os/storage.py";;
  storage-mover)  echo "os/mergerfs internal/mover internal/share test/os/storage.py";;
  storage-docker) echo "internal/docker cmd/arknas-runc os/image/packages.txt test/os/storage.py";;
  storage-vms)    echo "internal/vm os/image/packages.txt test/os/storage.py";;
  storage-nets)   echo "internal/network os/image/root/usr/lib/arknas/apply test/os/storage.py";;
  storage-notices) echo "internal/notify internal/manage/notices.go internal/manage/logs.go test/os/storage.py";;
  storage-guard)  echo "internal/docker internal/vm internal/mnt internal/mover internal/access internal/manage cmd/arknas-runc test/os/storage.py";;
  storage-stranger) echo "internal/access internal/web internal/manage internal/home test/os/part_attack.py";;
  storage-fuzz:3) echo "internal/manage internal/api internal/docker internal/vm internal/files test/os/part_attack.py";;
  storage-boxin)  echo "internal/docker cmd/arknas-runc internal/outgoing test/os/part_attack.py";;
  storage-online) echo "internal/plugin internal/appstore internal/docker internal/python test/os/part_attack.py";;
  storage-endure) echo "os/versions.env internal/docker internal/mover internal/manage internal/pool test/os/part_attack.py";;
  storage-opened) echo "internal/api/client.go internal/web cmd/arknas-manager cmd/arknas-storage test/os/part_attack.py";;
  storage-sources) echo "internal/appstore internal/manage/store.go internal/manage/plugins.go internal/plugin internal/docker/seen.go internal/docker/pictures.go cmd/arknas-manager os/image/initramfs/init test/os/vm.py test/os/part_attack.py";;
  storage-plain) echo "internal/web internal/manage/config.go internal/manage/keys.go internal/manage/manage.go internal/cli/server.go cmd/arknas-web os/image/initramfs/init test/os/part_attack.py test/os/vm.py";;
  storage-tongues) echo "internal/speech internal/notify internal/theme test/os/part_attack.py";;
  storage-back) echo "internal/takeover/back.go internal/array/marks.go internal/array/marks_linux.go test/os/storage.py";;
  storage-ups) echo "internal/ups internal/manage/ups.go os/image/root/etc/systemd/system/arknas-ups.service os/image/root/etc/systemd/system/arknas-ups-driver.service os/image/root/usr/lib/systemd/system-shutdown/arknas-ups test/os/storage.py";;
  storage-guests) echo "internal/guest internal/api/guest.go internal/lan/lan.go cmd/arknas-storage/letgo.go test/os/storage.py";;
  storage-wall) echo "internal/firewall internal/manage/firewall.go os/image/root/etc/systemd/system/docker.slice test/os/mcast test/os/storage.py";;
  storage-tail) echo "internal/tailnet internal/manage/tailnet.go os/tailscale os/image/root/etc/systemd/system/arknas-tailscale.service test/os/storage.py test/os/part_plug.py";; # os/tailscale/build.sh first
  storage-added) echo "internal/extra internal/stick/package.go internal/manage/packages.go internal/tailnet os/tailscale test/os/part_plug.py";; # ALSO=999.0.0 os/tailscale/build.sh first
  storage-python) echo "internal/python internal/script internal/manage/python.go internal/manage/scripts.go os/image/packages-more.txt test/os/part_plug.py";;
  storage-afar) echo "internal/manage/started.go internal/unlock internal/api/unlock.go internal/vpn internal/notify test/os/storage.py";;
  storage-doors) echo "internal/vm/outside.go internal/firewall test/os/storage.py";;
  storage-homes) echo "internal/home internal/web/home.go internal/manage/home.go internal/docker test/os/storage.py";;
  storage-chips) echo "internal/vm/chips.go internal/manage/backup.go test/os/storage.py";;
  storage-terminal) echo "internal/terminal internal/sshd internal/manage/terminals.go internal/docker/console.go os/image/root/etc/ssh test/os/storage.py";;
  storage-spin) echo "internal/health internal/share/size.go internal/lan/direct.go test/os/storage.py";;
  storage-zfs) echo "internal/zfs internal/programs internal/share internal/files internal/manage/tools.go test/os/storage.py";;
  storage-inner) echo "internal/programs internal/manage/tools.go internal/files internal/lan test/os/storage.py";;
  storage-cores) echo "internal/manage/boot.go internal/vm test/os/storage.py";;
  storage-badstart) echo "internal/bootopt cmd/arknas-system os/image/grub.cfg os/image/initramfs test/os/storage.py";;
  storage-reach) echo "internal/network internal/outgoing internal/lan internal/manage/config.go os/image/keyboards os/image/root test/os/storage.py";;
  storage-realm) echo "internal/lan internal/api/domain.go cmd/arknas-storage/realm.go os/image/root test/os/storage.py";;
  storage-inside) echo "internal/stick internal/manage/start.go cmd/arknas-system os/image/inside.sh os/image/initramfs test/os/storage.py test/os/vm.py";;
  storage-boot) echo "internal/bootopt internal/stick internal/vm internal/manage/boot.go os/image/grub.cfg os/image/initramfs cmd/arknas-system test/os/storage.py";;
  storage-files) echo "internal/files internal/appstore internal/manage/files.go internal/manage/store.go test/os/storage.py";;
  storage-fine) echo "internal/journal internal/sysdir internal/manage/sysfolder.go internal/manage/history.go internal/manage/runs.go internal/manage/power.go internal/lan/lan.go cmd/arknas-system os/image/root/etc/systemd/system/arknas-log.service test/os/storage.py";;
  storage-catalogue) echo "internal/appstore internal/manage/store.go internal/manage/compose.go internal/manage/docker.go internal/firewall internal/docker/app.go test/os/storage.py";;
  storage-bundle) echo "internal/docker/seen.go internal/manage/docker.go test/os/storage.py";;
  storage-hole) echo "internal/names/pihole.go test/os/storage.py";;
  storage-trial|storage-trialzfs) echo "internal/trial/trial.go internal/docker/layer.go internal/manage/trial.go test/os/storage.py";;
  storage-names) echo "internal/names internal/web/names.go internal/manage/cert.go test/os/storage.py";;
  storage-renew) echo "internal/update internal/bundle cmd/arknas-system test/os/storage.py";;
  storage-boxsave) echo "internal/appsave internal/docker/renew.go internal/manage/appsave.go test/os/storage.py";;
  storage-copies) echo "internal/backup internal/keep internal/manage/backups.go internal/manage/host.go internal/manage/host_linux.go test/os/storage.py";;
  storage-nvidia) echo "internal/extra os/nvidia cmd/arknas-runc test/os/storage.py";;
  storage-datasets) echo "internal/zfs internal/manage/datasets.go internal/mover/tree_linux.go test/os/storage.py";;
  storage-faces) echo "internal/manage/faces.go internal/takeover/copy.go test/os/storage.py";;
  storage-review) echo "internal/manage/safe.go internal/manage/going.go internal/manage/faces.go internal/manage/host_linux.go test/os/storage.py";;
  storage-header) echo "internal/about internal/notify/manager.go internal/manage/terminals.go internal/ups/find.go test/os/storage.py";;
  storage-warm) echo "internal/cooling internal/idle os/image/root/etc/systemd/logind.conf.d os/image/root/etc/systemd/system/arknas-fans.service test/os/storage.py";;
  storage-around) echo "internal/share/shift.go internal/mover internal/array/writes.go internal/bays internal/tune test/os/storage.py";;
  storage-plug) echo "internal/plugin internal/extra internal/manage/plugins.go cmd/arknas-runc test/os/storage.py";; # test/os/fakepkg.sh first
  storage-maker) echo "internal/stickmaker internal/bundle cmd/arknas-stick test/os/storage.py";;
  storage-vpn) echo "internal/vpn internal/manage/vpn.go internal/docker/stack.go test/os/storage.py";;
  storage-mine) echo "internal/notify internal/manage/notices.go test/os/part_mine.py";;
  storage-net) echo "internal/network internal/logview internal/gear internal/programs internal/manage/config.go test/os/part_net.py";;
  storage-wayin) echo "internal/manage/wayin.go os/image/grub.cfg test/os/part_vms.py";;
  storage-care) echo "internal/tune internal/idle internal/keep test/os/storage.py";;
  storage-tailbox) echo "internal/tailnet/boxes.go internal/tailnet/boxes_linux.go internal/docker/tail.go test/os/part_tailbox.py";;
  storage-vpntail) echo "internal/vpn internal/tailnet internal/firewall internal/manage/vpn.go internal/manage/tailnet.go internal/manage/firewall.go os/tailscale os/image/root/etc/systemd/system/arknas-tailscale.service test/os/part_vpntail.py";; # os/tailscale/build.sh first
  storage-next) echo "internal/takeover/next.go internal/takeover/next_linux.go test/os/part_next.py";;
  storage-leave) echo "internal/guard os/image/initramfs/init os/image/grub.cfg test/os/part_leave.py";;
  storage-zdisks) echo "internal/array/fs_linux.go internal/array/system_linux.go test/os/part_zdisks.py";;
  send)           echo "internal/backup/pool.go internal/backup/run.go test/os/send.py";; # test/os/send.sh test/os/backup.test first
  storage-fetch) echo "internal/extra cmd/arknas-manager test/os/part_fetch.py";; # needs the internet, and the packages published
  storage-looks) echo "internal/docker/recipe.go internal/home internal/manage/home.go internal/manage/backdrop.go internal/manage/units.go internal/extra/formats.go os/graphics test/os/part_looks.py";;
  storage-icons) echo "internal/docker/pictures.go internal/manage/signs.go internal/appstore test/os/part_icons.py";;
  storage-links) echo "internal/mover test/os/part_links.py";;
  storage-dockerparts) echo "internal/docker test/os/part_docker.py";;
  storage-gpus) echo "internal/docker/gpu.go internal/docker/app.go internal/docker/stack.go internal/appstore/gpu.go test/os/part_gpu.py";;
  storage-adopted) echo "internal/pool internal/recrypt test/os/part_adopted.py";;
  storage-order|storage-ordermirror|storage-orderdisks) echo "internal/pool internal/recrypt test/os/part_order.py";;
  storage-tange) echo "internal/unlock internal/api/unlock.go cmd/arknas-storage/unlock.go test/os/part_tange.py";;
  storage-alone) echo "cmd/arknas-manager test/os/part_alone.py";;
  storage-appformat) echo "internal/docker internal/appstore internal/manage/steps.go internal/manage/terminals.go test/os/part_docker.py";;
  storage-vmmore|storage-startmenu) echo "internal/vm internal/bootopt os/image/grub.cfg test/os/part_vms.py";;
  storage-scripts) echo "internal/script internal/manage/scripts.go test/os/storage.py";;
  storage-takeover) echo "internal/takeover internal/unraidcfg internal/manage/takeover.go internal/vm/adopt.go internal/vm/nvram.go internal/docker/unraid.go internal/docker/bring.go test/os/storage.py";;
  storage-recrypt) echo "internal/recrypt internal/luks internal/pool test/os/storage.py";;
  *) echo "Unknown check: $1" >&2; exit 2;; esac; }
print_() { c=$(covers "$1"); find $c -type f ! -name '*_test.go' ! -name .DS_Store | LC_ALL=C sort | while read -r f; do shasum -a 256 "$f"; done | shasum -a 256 | cut -c1-12; }
if [ "${1:-}" = --mark ]; then shift; for n; do f=$(print_ "$n"); grep -v "^$n " $P > $P.new || true; echo "$n $f $(date +%F)" >> $P.new; mv $P.new $P; done; exit; fi
ready=
for n in ${*:-drives power-replay power-plug update-bios update-uefi arrays zfs format controls identity simulated daemon checks replace failures storage health pools update-services storage-pages storage-config storage-shares storage-network storage-mover storage-docker storage-vms storage-nets storage-notices storage-browse storage-guard storage-scripts storage-ups storage-vpn storage-guests storage-wall storage-tail storage-afar storage-maker storage-doors storage-homes storage-chips storage-terminal storage-spin storage-names storage-catalogue storage-gpus storage-alone storage-tange storage-adopted storage-order storage-ordermirror storage-orderdisks storage-bundle storage-hole storage-trial storage-trialzfs storage-renew storage-faces storage-datasets storage-review storage-header storage-boxsave storage-warm storage-around storage-plug storage-fine storage-files storage-zfs storage-boot storage-inner storage-cores storage-badstart storage-reach storage-realm storage-inside storage-back storage-takeover storage-recrypt storage-zdisks storage-leave storage-next storage-tailbox storage-vpntail storage-stranger storage-fuzz:3 storage-boxin storage-online storage-endure storage-tongues storage-opened storage-plain send}; do
  f=$(print_ "$n"); if grep -q "^$n $f " $P; then echo "SKIP  $n: passed before, nothing it covers has changed"; continue; fi
  if [ -z "$ready" ]; then docker build -q -t arknas-test test/os >/dev/null; CGO_ENABLED=0 GOOS=linux go build -o out/os/cutcheck ./test/os/cutcheck; CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go test -c -o out/os/script.test ./internal/driver/script; CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go test -c -o out/os/array.test ./internal/array; CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go test -c -o out/os/pool.test ./internal/pool; ready=1; fi
  K=; [ ! -e /dev/kvm ] || K="--device /dev/kvm"
  s=${n%%-*}; a=; [ "$s" = "$n" ] || a=${n#*-}; echo "=== $n"
  [ "$n" != update-services ] || a=bios-services # with NAME=good and NAME=broken BREAK=pages from os/image/build.sh
  # Its other parts are checks of their own.
  [ "$n" != storage ] || a="use stick pools changes broken care keys internal vault cuts"
  [ "$n" != send ] || a="first odd kills power locked marks keep brake full damage hands"
  # These also need the 12 arrays that test/run.sh builds.
  A=; case $s in daemon|checks|replace|failures|storage|health) A="--mount type=volume,src=arrayinspect-work,dst=/arrays,volume-subpath=arrays,readonly";; esac
  docker run --rm $K $A -v "$PWD/out/os":/out:ro -v "$PWD/test/os":/t:ro -v "$PWD/internal":/src/internal:ro -v arknas-vm:/work arknas-test python3 -B "/t/$s.py" $a && "$0" --mark "$n"
done
