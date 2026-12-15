# Runs inside the container: builds a small Linux system and starts it in an emulator.
set -eu
K=$(ls /lib/modules | head -1); W=/work/crypt; rm -rf $W; mkdir -p $W/r /w; cd $W
tar -C / --one-file-system --exclude=./proc --exclude=./sys --exclude=./dev --exclude=./work --exclude=./boot --exclude=./t --exclude=./usr/share/doc --exclude='./usr/bin/qemu*' --exclude=./usr/share/qemu --exclude='./usr/lib/firmware' -cf - . | tar -C r -xf -
mkdir -p r/proc r/sys r/dev r/tmp r/run; cp /t/vm-test.sh r/test.sh; chmod +x r/test.sh
truncate -s 4G root.img; mke2fs -q -t ext4 -d r root.img; rm -rf r
A=; for i in 1 2 3 4 5 6 7 8; do s=20G; case $i in 5|6) s=700M;; esac; truncate -s $s d$i.img; A="$A -drive file=d$i.img,format=raw,if=none,id=d$i,cache=unsafe -device virtio-blk-pci,drive=d$i"; done
zcat -f /boot/vmlinuz-$K > k 2>/dev/null || cp /boot/vmlinuz-$K k
timeout 1500 qemu-system-aarch64 -machine virt,gic-version=3 -cpu max -accel tcg,thread=multi -smp 6 -m 4096 -nic none -nographic -no-reboot -kernel k \
 -append "root=/dev/vda rw console=ttyAMA0 init=/test.sh quiet panic=-1" -drive file=root.img,format=raw,if=none,id=r,cache=unsafe -device virtio-blk-pci,drive=r $A
