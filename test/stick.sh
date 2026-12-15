#!/bin/sh
# Boots the stick in an emulated PC, in BIOS and UEFI mode, with a test array
# and a stand-in Unraid stick attached. Every disk must be unchanged afterwards.
# Usage, from the project folder: test/run.sh, then test/stick.sh
set -eu
EXTRA=inspector.test NAME=test-stick.img stick/build.sh
docker build -q -t arrayinspect-test test >/dev/null
docker run --rm -v "$PWD/out":/out:ro -v arrayinspect-work:/work -e ARRAY="${ARRAY:-03-two-parity-gpt}" arrayinspect-test bash -euo pipefail -c '
A=/work/arrays/$ARRAY; W=/work/stick; rm -rf $W; mkdir -p $W/c; export MTOOLS_SKIP_CHECK=1
cp -r $A/config $W/c/; echo "root:FAKE-SECRET" > $W/c/config/shadow
echo "security=\"user\"" > $W/c/config/ident.cfg
U=$W/unraid.img; truncate -s 64M $U; printf "start=2048,type=c\n" | sfdisk -q $U
mkfs.vfat -F 32 -n UNRAID --offset 2048 $U $(((64*2048-2048)/2)) >/dev/null
mcopy -s -i $U@@1M $W/c/config ::/
sha256sum $A/*.img $U > $W/before
D=; n=0
for i in $A/slot*.img; do
  s=T${ARRAY:0:2}S$(basename $i .img | tail -c 3)
  D="$D -drive if=none,id=d$n,file=$i,format=raw -device ide-hd,drive=d$n,bus=ahci.$n,serial=$s"; n=$((n+1))
done
fail=0
for mode in bios uefi; do
  cp /out/test-stick.img $W/own.img
  F=; if [ $mode = uefi ]; then cp /usr/share/OVMF/OVMF_VARS_4M.fd $W/vars.fd
    F="-drive if=pflash,format=raw,readonly=on,file=/usr/share/OVMF/OVMF_CODE_4M.fd -drive if=pflash,format=raw,file=$W/vars.fd"; fi
  timeout 420 qemu-system-x86_64 -machine q35 -cpu max -m 2048 -smp 4 -display none -monitor none -serial file:$W/$mode.log -no-reboot $F \
    -device ich9-ahci,id=ahci $D -device qemu-xhci,id=x \
    -drive if=none,id=own,file=$W/own.img,format=raw -device usb-storage,bus=x.0,drive=own,bootindex=1 \
    -drive if=none,id=u,file=$U,format=raw -device usb-storage,bus=x.0,drive=u || echo "emulator ended with $?"
  echo "===== $mode"; tr -d "\r" < $W/$mode.log | grep -a -A60 "Starting the server inspector" | cut -c1-200 || tail -c 600 $W/$mode.log
  sha256sum -c --quiet $W/before && echo "PASS $mode: every disk and the Unraid stick are unchanged" || { echo "FAIL $mode: a disk changed"; fail=1; }
  rm -rf $W/rep; mkdir $W/rep
  if mcopy -s -i $W/own.img@@1M ::/reports $W/rep 2>/dev/null && grep -q "\"Verdict\": \"ready\"" $W/rep/reports/report-to-share.json; then
    echo "PASS $mode: verdict is ready and the reports were saved"; else echo "FAIL $mode: no report, or the wrong verdict"; fail=1; fi
  if grep -rq FAKE-SECRET $W/rep; then echo "FAIL $mode: a password reached the report"; fail=1; fi
done
exit $fail'
