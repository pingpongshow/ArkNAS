"""Runs the NonRAID project's own driver tests inside the system image, and checks
that the array driver and ZFS were built and signed for its kernel."""
import sys
sys.path.insert(0, "/t")
from vm import *

# The test disks need about 10 GB, so they go on a scratch drive, not in memory.
sh(f"rm -f {W}/scratch.img; truncate -s 24G {W}/scratch.img")
v = VM(new_stick("/out/arknas/arknas-stick.img", W + "/arrays.img"), [W + "/scratch.img"], name="arrays", mem=4096)
if not check(v.up(900, alone=True), "starts"):
    print(v.console()[-3000:]); v.kill(); finish()
kv = v.ssh("uname -r")
for m in ("md-nonraid", "nonraid6_pq", "zfs", "spl"):
    r = v.ssh(f"modinfo -F signer {m}; modinfo -F vermagic {m}")
    check("ArkNAS" in r and kv in r, f"{m} is signed and built for {kv}")
v.ssh("cp $(modinfo -n nonraid6_pq) /run/m.ko; strip -g /run/m.ko 2>/dev/null; truncate -s -100 /run/m.ko")
check("rejected" in v.ssh("insmod /run/m.ko 2>&1") or "Key" in v.ssh("insmod /run/m.ko 2>&1"), "a driver without a valid signature is refused")
check(v.ssh("lsmod | grep -c nonraid") == "0", "the array driver isn't loaded until it's asked for")
print("--- NonRAID's own tests")
v.ssh("D=$(arknas-system disks list | awk '$2==\"locked\"{print $1}'); arknas-system disks release $D && mkfs.ext4 -q /dev/$D && mount /dev/$D /var/tmp", ok=True)
v.ssh("cp -r /usr/share/nonraid /run/nr; modprobe md-nonraid 2>/dev/null; rmmod md-nonraid 2>/dev/null; cd /run/nr && setsid bash tests/integration/run.sh " + " ".join(sys.argv[1:]) + " > /run/nr.log 2>&1 < /dev/null; echo \"exit $?\" >> /run/nr.log", timeout=5400)
r = v.ssh("grep -v '^$' /run/nr.log | grep -v 'nmd: disk' | tail -25; grep -E '✅|❌|=== (PASS|FAIL)' /run/nr.log; tail -1 /run/nr.log"); print(r)
check(r.endswith("exit 0"), "NonRAID's tests pass inside the image")
v.off()
finish()
