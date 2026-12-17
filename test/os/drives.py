"""Starts ArkNAS beside drives that other tools would like to open, and checks that
nothing touches them. Also pulls the stick out while the system runs."""
import sys, time
sys.path.insert(0, "/t")
from vm import *

IMG = "/out/arknas/arknas-stick.img"
D = [f"{W}/disk{i}.img" for i in range(6)]
HOT = f"{W}/hot.img"
stick = new_stick(IMG)
for d in D + [HOT]:
    sh(f"rm -f {d}; truncate -s 1G {d}")

print("--- Preparing: a ZFS mirror, a Btrfs mirror, an LVM group and a RAID array")
v = VM(stick, D, name="prepare")
t = v.up()
check(t, f"starts in BIOS mode and answers over SSH ({t} s in slow emulation)")
if not t:
    print(v.console()[-3000:]); v.kill(); finish()
print(v.ssh("uname -r; arknas-system status; arknas-system disks list; free -m | sed -n 2p; df -h / | tail -1; systemctl --failed --no-legend"))
L = v.ssh("arknas-system disks list | awk '$2==\"locked\"{print $1; exit}'")
r = v.ssh(f"dd if=/dev/urandom of=/dev/{L} bs=4k count=1 oflag=direct 2>&1; dd if=/dev/{L} bs=4k count=1 2>/dev/null | od -An -v -tx1 | tr -d ' \\n'")
check("not permitted" in r and r.endswith("0" * 8192), f"a locked drive ({L}) can't be written")
names = v.ssh("for i in 00 01 02 03 04 05; do basename $(readlink -f /dev/disk/by-id/ata-QEMU_HARDDISK_TEST$i); done").split()
check(len(set(names)) == 6, f"six drives found: {' '.join(names)}")
v.ssh("arknas-system disks release " + " ".join(names), ok=True)
z0, z1, b0, b1, l0, m0 = names
v.ssh("mkdir -p /run/debs")
for f in sh("ls /debs").split():
    v.put("/debs/" + f, "/run/debs/" + f)
v.ssh("for f in /run/debs/*.deb; do dpkg -x $f /run/x; done", ok=True)
env = "export PATH=$PATH:/run/x/usr/sbin:/run/x/sbin:/run/x/usr/bin LD_LIBRARY_PATH=/run/x/usr/lib/x86_64-linux-gnu; "
print(v.ssh(f"modprobe zfs && zpool create -f -O mountpoint=/run/tank tank mirror {z0} {z1} && echo hello > /run/tank/f && zpool export tank && echo zfs ok", timeout=300))
print(v.ssh(f"mkfs.btrfs -q -f -L pair -d raid1 -m raid1 /dev/{b0} /dev/{b1} && echo btrfs ok", timeout=300))
print(v.ssh(env + f"modprobe dm-mod; pvcreate -qq -y /dev/{l0} && vgcreate -qq vg0 /dev/{l0} && lvcreate -qq -y -an -Zn -L 100M -n vol vg0 && echo lvm ok", timeout=300))
print(v.ssh(env + f"printf 'label: gpt\\nsize=400M,type=raid\\nsize=400M,type=raid\\n' | sfdisk -q /dev/{m0}; sleep 2; modprobe raid1; "
            f"mdadm --create /dev/md7 --run --assume-clean --metadata=1.2 --level=1 -n2 /dev/{m0}1 /dev/{m0}2 2>&1 | tail -1; sleep 3; mdadm --stop /dev/md7 2>&1 | tail -1", timeout=300))
v.off()
sh(f"mkfs.btrfs -q -f -L hot {HOT}")
before = {d: sha(d) for d in D + [HOT]}
check(len(set(before.values())) == 7, "every prepared drive has different contents")

for fw in ("bios", "uefi"):
    print(f"--- Starting beside those drives, {fw.upper()}")
    v = VM(stick, D, firmware=fw, name=fw)
    t = v.up()
    if not check(t, f"{fw}: starts ({t} s)"):
        print(v.console()[-3000:]); v.kill(); continue
    v.ssh("udevadm settle; systemctl is-system-running --wait", timeout=300)
    r = v.ssh("arknas-system disks list")
    check(r.count("locked") == 6, f"{fw}: all six drives are locked")
    check(v.ssh("modprobe zfs; zpool list -H 2>/dev/null | wc -l") == "0", f"{fw}: no ZFS pool was opened")
    check(v.ssh("ls /sys/fs/btrfs 2>/dev/null | grep -vc features") == "0" and "BTRFS: device" not in v.ssh("dmesg"), f"{fw}: Btrfs didn't register any drive")
    check("active" not in v.ssh("cat /proc/mdstat 2>/dev/null"), f"{fw}: no RAID array was started")
    check(v.ssh("ls /dev/mapper | grep -v control | wc -l") == "0", f"{fw}: no LVM volume was started")
    v.qmp("blockdev-add", **{"driver": "raw", "node-name": "hot", "file": {"driver": "file", "filename": HOT}})
    v.qmp("device_add", driver="usb-storage", bus="x.0", port="2", drive="hot", id="hotdev", serial="HOTPLUG1")
    time.sleep(15)
    r = v.ssh("arknas-system disks list; dmesg | grep -c 'BTRFS: device'")
    check(r.count("locked") == 7 and r.endswith("0"), f"{fw}: a drive plugged in while running is locked at once")
    if fw == "bios":
        print("--- Pulling the stick out while running")
        v.ssh("echo before > /etc/arknas/hostname; sleep 20")
        v.qmp("device_del", id="stickdev"); time.sleep(5)
        check("isn't plugged in" in v.ssh("arknas-system status"), "the system notices that the stick is gone")
        r = v.ssh("docker --version && smbd --version && qemu-system-x86_64 --version | head -1 && zpool version | head -1 && btrfs --version | head -1 && "
                  "find /usr -type f -newermt 2000-01-01 -size -200k -print0 | xargs -0 cat | wc -c", timeout=900)
        print(r)
        check("Docker" in r and "QEMU" in r and "error" not in r.lower(), "programs never used before still start, and every system file can be read")
        v.ssh("echo while-out > /etc/arknas/hostname; sleep 20")
        check('"saved":false' in v.ssh("cat /run/arknas/settings.json"), "it says that settings aren't saved")
        v.qmp("device_add", driver="usb-storage", bus="x.0", port="1", drive="stick", id="stickdev", removable=True)
        time.sleep(20)
        check('"saved":true' in v.ssh("cat /run/arknas/settings.json"), "after plugging it back in, settings are saved by themselves")
    else:
        check(v.ssh("hostname") == "while-out", "the setting changed while the stick was out survived a restart")
    v.off()
    bad = [d for d in before if sha(d) != before[d]]
    check(not bad, f"{fw}: every drive is unchanged, byte for byte" + (f" (changed: {bad})" if bad else ""))
finish()
