"""A RAID-Z pool that another system made and scrubbed: taken over, encrypted in place without another
scrub, and its name used again for a new pool on the same drives.

Run: run.sh storage-adopted."""
import json, time
from vm import *

FAULTS = "dmesg | grep -vE 'WARNING: (Pool .* (has encountered|has been|was suspended)|See https://kernel.org/doc/html/latest/admin-guide/hw-vuln/)' | grep -E 'BUG:|kernel BUG|Oops|WARNING:|Call Trace|stuck for|hung task|read-only block' | head"


def must(r):
    if r: raise RuntimeError(r)


def adopted(PC, _):
    p = PC("03", "adopted", [(f"DRIVE{x}", 700) for x in "ABCD"]); p.on(); v = lambda c, t=300: p.v.ssh(c, timeout=t)
    must(p.do("settings set --check off --scrub never --trim never"))
    use = " ".join(f"--disk DRIVE{x} --erase DRIVE{x}" for x in "ABCD")
    look = lambda: next((x for x in json.loads(v("arknas pool list --json")) if x["name"] == "tank"), {})
    right = lambda: v("echo 3 > /proc/sys/vm/drop_caches; sha256sum -c --quiet /etc/arknas/sums 2>&1 | tail -3 && echo right", 600) == "right"
    kept = lambda what: v("sed -n '/name = \"tank\"/,/pool.drive/p' /etc/arknas/pools.toml | grep -c '" + what + "'")
    must(p.do(f"pool create tank {use} --fs zfs --profile raidz1"))
    v("for i in $(seq 12); do head -c 9000000 /dev/urandom > /mnt/tank/f$i; done; sync; sha256sum /mnt/tank/f* > /etc/arknas/sums")
    # From here on ArkNAS knows as little about it as about one that comes from elsewhere.
    v("zpool scrub -w tank"); must(p.do("pool close tank")); must(p.do("pool forget tank")); v("systemctl restart arknas-storage"); p.ready()
    must(p.do("pool import tank")); a = look(); print(json.dumps(a)[:600])
    check(a.get("state") == "open" and a.get("profile") == "raidz1" and right(), f"it's taken over, and known as {a.get('profile')}")
    # As the settings of 1.2.0 and older are: without the profile and the scrub.
    v("sed -i '/profile = \"raidz1\"/d' /etc/arknas/pools.toml; systemctl restart arknas-storage"); p.ready()
    for _ in range(40):
        if kept("pool.scrub") == "1": break
        time.sleep(1)
    a = look(); check(a.get("profile") == "raidz1" and a.get("scrub", {}).get("outcome") == "finished", f"so it is after an update, with its scrub: {a.get('scrub')}")
    v("printf 'a key for the pools' > /run/key"); e = p.do("pool encrypt tank --key-file /run/key"); check(e == "", "it's encrypted without another scrub " + e[:300])
    end = time.time() + 1500
    while time.time() < end and look().get("work"): time.sleep(3)
    a = look(); d = v("for x in /sys/block/sd*; do n=${x##*/}; case $(lsblk -ndo SERIAL /dev/$n) in DRIVE*) blkid -p -s TYPE -o value /dev/${n}1;; esac; done")
    check(not a.get("work") and bool(a.get("encrypted")) and a["state"] == "open" and d.count("crypto_LUKS") == 4 and right(), f"all four drives are encrypted, and every file is right: {d.split()}")
    check("errors: No known data errors" in v("zpool status tank") and "DEGRADED" not in v("zpool status tank"), "and the pool is whole")
    p.v.kill(); p.on(); v("printf 'a key for the pools' > /run/key"); e = p.do("pool open tank --key-file /run/key"); a = look()
    check(a.get("state") == "open" and right() and a.get("profile") == "raidz1", "after a power cut its key opens it, and every file is right " + e[:200])
    # The same name again, on the drives that the old pool is on.
    must(p.do("pool close tank")); must(p.do("pool forget tank"))
    must(p.do(f"pool create tank {use} --fs zfs --profile raidz1"))
    v("echo old > /mnt/tank/old; sync"); must(p.do("pool close tank")); must(p.do("pool forget tank"))
    few = " ".join(f"--disk DRIVE{x} --erase DRIVE{x}" for x in "ABC")
    e = p.do(f"pool create tank {few} --fs zfs --profile raidz1"); check("already" in e, "the name stays taken while a drive of the old pool isn't erased: " + e[-160:])
    e = p.do(f"pool create tank {use} --fs zfs --profile raidz1"); check(e == "" and v("ls /mnt/tank") == "" and look().get("state") == "open", "and it's free once all of them are " + e[-200:])
    k = v(FAULTS); check(k == "" and v("systemctl --failed --no-legend") == "", "nothing failed " + k)
    p.v.kill()
