"""A pool full of recognizable data is encrypted. Then nothing old may be left on the drives, whatever
they are: SSDs that wipe themselves (begun by an older version, which is stopped while the first drive
is filled, and updated), a mirror of others, and a RAID-Z of others.

Run: run.sh storage-order storage-ordermirror storage-orderdisks. The older stick is in /old, otherwise the new version does all of it."""
import json, os, random, re, time
from vm import *

FAULTS = "dmesg | grep -vE 'WARNING: (Pool .* (has encountered|has been|was suspended)|See https://kernel.org/doc/html/latest/admin-guide/hw-vuln/)' | grep -E 'BUG:|kernel BUG|Oops|WARNING:|Call Trace|stuck for|hung task|read-only block' | head"
MARK = b"OLD-AND-NOT-ENCRYPTED-7391"


def must(r):
    if r: raise RuntimeError(r)


def left(f):
    """How many pieces of the old data are on a drive, and where the first ones are."""
    n, at, where, tail = 0, 0, [], b""
    with open(f, "rb") as x:
        while b := x.read(16 << 20):
            b = tail + b; n += b.count(MARK)
            if len(where) < 5 and (i := b.find(MARK)) >= 0: where.append((at - len(tail) + i) >> 20)
            at += len(b) - len(tail); tail = b[-len(MARK) + 1:]
    return n, where


def order(PC, _):
    """SSDs that wipe themselves, begun by an older version."""
    run(PC, "ABCD", "raidz1", True, os.path.exists("/old/arknas-stick.img"))


def ordermirror(PC, _): run(PC, "AB", "mirror", False, False)
def orderearly(PC, _): run(PC, "ABCD", "raidz1", True, True, True)
def orderdisks(PC, _): run(PC, "ABCD", "raidz1", False, False)


def run(PC, drives, kind, nvme, older, early=False):
    wait = kind == "mirror"  # the free space has to follow
    p = PC("03", "order", [(f"DRIVE{x}", 700) for x in drives]); p.nvme = nvme
    if older: p.stick = new_stick("/old/arknas-stick.img", f"{W}/order.img", True)
    p.slow = 25 << 20; p.on(); v = lambda c, t=300: p.v.ssh(c, timeout=t); print(v("grep ^VERSION= /etc/os-release"))
    look = lambda: next((x for x in json.loads(v("arknas pool list --json") or "[]") if x["name"] == "tank"), {})
    states = lambda: v("zpool status tank | grep -cE '(OFFLINE|DEGRADED|UNAVAIL|replacing)'")
    right = lambda: v("echo 3 > /proc/sys/vm/drop_caches; cd /mnt/tank; sha256sum -c --quiet /etc/arknas/sums 2>&1 | tail -3 && echo right", 900) == "right"
    vaults = lambda: v("for x in /sys/block/sd* /sys/block/nvme*n1; do n=${x##*/}; case $(lsblk -ndo SERIAL /dev/$n 2>/dev/null) in DRIVE*) blkid -p -s TYPE -o value /dev/$(ls /sys/block/$n | grep ^$n | head -1);; esac; done").count("crypto_LUKS")
    print("wipes itself:", v("for x in /sys/block/sd[a-z] /sys/block/nvme*n1; do echo ${x##*/} $(cat $x/queue/write_zeroes_unmap_max_hw_bytes 2>&1); done | tail -4 | tr '\\n' ' '"))
    must(p.do("settings set --check off --scrub never --trim never"))
    must(p.do("pool create tank " + " ".join(f"--disk DRIVE{x} --erase DRIVE{x}" for x in drives) + f" --fs zfs --profile {kind}"))
    v(f"""zfs set compression=off tank; cat > /run/fill.py <<'X'
import os
m = {MARK!r}
for i in range(40):
    try:
        with open("/mnt/tank/old%d" % i, "wb") as f:
            for _ in range(45): f.write(b"".join(m + os.urandom(512 - len(m)) for _ in range(2048)))
    except OSError: break
X
python3 /run/fill.py; sync; cd /mnt/tank; ls | wc -l; for i in $(seq 0 3 39); do rm -f old$i; done; for i in $(seq 1 3 39); do rm -f old$i; done; sync; zpool sync tank; sha256sum old* > /etc/arknas/sums; arknas-system settings save""", 900)
    print(v("zpool list tank; zpool status tank | grep -c ONLINE; wc -l < /etc/arknas/sums"))
    n, _ = left(p.files[-1][0]); check(n > 100000, f"before, a drive is full of old data: {n} pieces")
    p.sure("pool scrub tank"); time.sleep(1)
    while not look().get("scrub", {}).get("outcome"): time.sleep(1)
    v("printf 'a key for the pools' > /run/key"); must(p.do("pool encrypt tank --key-file /run/key"))
    if older:
        # Paused as it can be done on a real server: the daemon forgets the key while ZFS fills the first drive.
        for _ in range(900):
            if early and v("systemctl is-active arknas-pool-crypt-tank") == "active" or v("zpool status tank | grep -c 'resilver in progress'") == "1": break
            time.sleep(1)
        print("the service starts again while the drive is", "overwritten" if v("systemctl is-active arknas-pool-crypt-tank") == "active" else "filled")
        v("systemctl restart arknas-storage"); p.ready()
        if early:
            x = v("systemctl is-active arknas-pool-crypt-tank"); m = v("find /run/arknas -name tank.empty"); check(x == "active" or bool(m), f"the restart doesn't stop the overwriting: {x}, {'it has ended' if m else 'it goes on'}")
            for _ in range(600):
                if v("zpool status tank | grep -c 'resilver'") != "0" and v("systemctl is-active arknas-pool-crypt-tank") != "active": break
                time.sleep(1)
        for _ in range(600):
            if v("zpool status tank | grep -c 'resilver in progress'") == "0" and states() == "0": break
            time.sleep(1)
        time.sleep(45); a = look(); c = v("sed -n '/pool.change/,/^$/p' /etc/arknas/pools.toml")
        check(states() == "0" and vaults() == 1 and 'stage = "run"' in c and v("systemctl is-active 'arknas-pool-crypt*' | grep -c '^active'") == "0", "the older version waits between two drives, and the pool is whole: " + re.sub(r"\s+", " ", c))
        print(v("arknas pool list | sed -n '/^tank/,$p'")); check(right(), "every file is right while it waits")
        up = next(f for f in os.listdir("/out/arknas") if f.endswith(".update")); p.v.put("/out/arknas/" + up, "/run/new.update", 1200)
        r = v("arknas-system update install /run/new.update 2>&1", 1200); check("Installed" in r, "the update installs: " + r[-120:])
        v("systemctl reboot"); time.sleep(20)
        if p.v.up(900) is None: raise RuntimeError("it doesn't start after the update")
        p.ready(); print(v("grep ^VERSION= /etc/os-release")); a = look(); check(a.get("state") == "locked", "after the update and the restart the pool waits for its key: " + str(a.get("state")))
        v("printf 'a key for the pools' > /run/key"); must(p.do("pool open tank --key-file /run/key"))
    stages, worst, cut, end, full = [], 0, False, time.time() + 3000, False
    again = lambda: (p.v.kill(), p.on(), v("printf 'a key for the pools' > /run/key"), must(p.do("pool open tank --key-file /run/key")))
    while time.time() < end:
        a = look()
        if not a.get("work"): break
        c = v("sed -n '/pool.change/,/^$/p' /etc/arknas/pools.toml"); s = (re.search(r'stage = "(\w+)"', c) or [0, ""])[1]; z = v("zpool status -i tank")
        if s == "clear" and ("DEGRADED" in z or "OFFLINE" in z): worst += 1
        if not cut and (s == "clear" and re.search(r"\(\d+% initialized", z) or older and s == "fill" and "resilver in progress" in z):
            print(z[-900:], "\n", a["work"], a.get("work_percent"), "\n  a power cut"); again(); cut = True
        if s and (not stages or stages[-1] != s): stages.append(s)
        time.sleep(1)
    how = v("cat $(find /run/arknas -name tank.empty)"); a = look(); print("stages", stages, how)
    check(how == ("wipe" if nvme else "rest" if wait else "whole"), "what was on the drives is removed as these drives allow it: " + how)
    check(not a.get("work") and bool(a.get("encrypted")) and a["state"] == "open" and vaults() == len(drives) and worst == 0 and (stages[-1:] == ["clear"]) == wait, f"all drives are encrypted" + (", and the free space comes last, while the pool is whole" if wait else ", and nothing has to follow"))
    if older or wait: check(cut, "a power cut came in the middle, and it went on")
    z = v("zpool status -i tank"); print(z); check(z.count("100% initialized") == (len(drives) if wait else 0), "the free space was overwritten only where that is needed")
    check(right() and "errors: No known data errors" in z and "DEGRADED" not in z, "every file is right")
    k = v(FAULTS); check(k == "" and v("systemctl --failed --no-legend") == "", "nothing failed " + k)
    v("zpool sync tank; sync"); must(p.do("pool close tank")); p.v.kill()
    for f, serial in p.files:
        if serial.startswith("DRIVE"): n, w = left(f); check(n <= (8192 if cut and wait else 0), f"nothing of the old data is left on {serial}, except what ZFS leaves out after a cut, 4 MB at most: {n} pieces, at {w} MB")
