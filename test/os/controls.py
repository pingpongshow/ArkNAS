"""Proves the drive protection test can fail: the same drives are opened when a
person asks for it, so finding nothing open at startup means something. Also
starts an image built without ZFS. Needs the drives that drives.py prepared."""
import sys
sys.path.insert(0, "/t")
from vm import *

D = [f"{W}/disk{i}.img" for i in range(6)]
if all(map(os.path.exists, D)):
    before = [sha(d) for d in D]
    v = VM(new_stick("/out/arknas/arknas-stick.img", W + "/control.img"), D, name="control")
    check(v.up(alone=True), "starts beside the prepared drives")
    check("tank" in v.ssh("modprobe zfs; zpool import 2>&1"), "the ZFS pool is there to be found")
    check("BTRFS: device" in v.ssh("btrfs device scan 2>&1; dmesg"), "the Btrfs pair is there to be found")
    check(v.ssh("blkid -o value -s TYPE /dev/sd? /dev/sd?? | sort | uniq -c").count("\n") >= 3, "LVM and RAID signatures are there")
    r = v.ssh("zpool import -o readonly=off -f tank 2>&1; zpool list -H tank 2>&1; mdadm --version 2>&1 | head -1")
    print(r)
    v.off()
    check([sha(d) for d in D] == before, "even when asked to open a pool for writing, locked drives don't change")
if os.path.exists("/out/nozfs"):
    v = VM(new_stick("/out/nozfs/arknas-stick.img", W + "/nozfs.img"), name="nozfs")
    check(v.up(alone=True), "the image without ZFS starts")
    r = v.ssh("modprobe zfs 2>&1; which zpool; find / -xdev -name 'zfs.ko*' 2>/dev/null; arknas-system status; systemctl --failed --no-legend; modprobe -n md-nonraid && echo driver-ok")
    print(r)
    check("not found" in r and "zpool" not in r.replace("zfs", "") and "driver-ok" in r, "it has no ZFS, and the array driver is there")
    v.off()
finish()
