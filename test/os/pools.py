"""Makes storage pools of every kind the way Unraid does, some of them cut off by a pulled
plug. Then a fresh start of the system opens each one to look into it. Every file has to
be right, and afterwards no drive may have changed by a single byte."""
import hashlib, os, sys
from concurrent.futures import ThreadPoolExecutor
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from vm import *

MB = 320
KEYTEXT = "a key for testing pools"
Z = "zpool create -f -o ashift=12 -o autotrim=off -O compression=lz4 -O atime=off -O xattr=sa -O acltype=posixacl -m /mnt/{n} {n} "
B = "mkfs.btrfs -q -f "
# name: (filesystem, profile, command, drives, what to do at the end). {0} is the first partition.
POOLS = {
    "one-xfs": ("xfs", "", "mkfs.xfs -q -f {0}", 1, ""),
    "one-btrfs": ("btrfs", "single", B + "{0}", 1, ""),
    "mirror-btrfs": ("btrfs", "raid1", B + "-d raid1 -m raid1 {0} {1}", 2, ""),
    "three-copies": ("btrfs", "raid1c3", B + "-d raid1c3 -m raid1c3 {0} {1} {2}", 3, ""),
    "ten-btrfs": ("btrfs", "raid10", B + "-d raid10 -m raid10 {0} {1} {2} {3}", 4, ""),
    "five-btrfs": ("btrfs", "raid5", B + "-d raid5 -m raid1 {0} {1} {2}", 3, ""),
    "one-zfs": ("zfs", "", Z + "{0}", 1, ""),
    "twin-zfs": ("zfs", "mirror", Z + "mirror {0} {1}", 2, ""),
    "z1": ("zfs", "raidz1", Z + "raidz1 {0} {1} {2}", 3, ""),
    "z2": ("zfs", "raidz2", Z + "raidz2 {0} {1} {2} {3}", 4, ""),
    "extras": ("zfs", "mirror", Z + "mirror {0} {1} special mirror {2} {3} log {4} cache {5}", 6, ""),
    "vault-xfs": ("luks:xfs", "", "mkfs.xfs -q -f {0}", 1, ""),
    "vault-btrfs": ("luks:btrfs", "raid1", B + "-d raid1 -m raid1 {0} {1}", 2, ""),
    "vault-zfs": ("luks:zfs", "mirror", Z + "mirror {0} {1}", 2, ""),
    "cut-xfs": ("xfs", "", "mkfs.xfs -q -f {0}", 1, "cut"),
    "cut-btrfs": ("btrfs", "raid1", B + "-d raid1 -m raid1 {0} {1}", 2, "cut"),
    "cut-zfs": ("zfs", "mirror", Z + "mirror {0} {1}", 2, "cut"),
    "lost-btrfs": ("btrfs", "raid1", B + "-d raid1 -m raid1 {0} {1}", 2, "lost"),
    "lost-zfs": ("zfs", "raidz1", Z + "raidz1 {0} {1} {2}", 3, "lost"),
    "gone-zfs": ("zfs", "", Z + "{0} {1}", 2, "lost"),
}
sh(f"rm -rf {W}/pooldisks; mkdir -p {W}/pooldisks")
drives, lost, cfg, work = [], [], {}, []
for k, (name, (fs, profile, make, n, end)) in enumerate(POOLS.items()):
    mine = [f"P{k:02d}D{i}" for i in range(n)]
    for s in mine:
        sh(f"truncate -s {MB}M {W}/pooldisks/{s}.img")
    drives += mine
    if end == "lost":
        lost.append(mine[-1])
    ids = [f"QEMU_HARDDISK_{s}" for s in mine]
    parts = {name: ids}
    if name == "extras":  # Unraid keeps these in settings of their own
        parts = {name: ids[:2], name + "~special": ids[2:4], name + "~logs": ids[4:5], name + "~cache": ids[5:]}
    for f, x in parts.items():
        cfg[f] = "".join([f'diskFsType="{fs}"\n', f'diskFsProfile="{profile}"\n'] + [f'diskId{"." + str(i) if i else ""}="{d}"\n' for i, d in enumerate(x)])
    work.append((name, fs, make, mine, end))


def start(which):
    extra = []
    for i, s in enumerate(which):
        if i % 6 == 0:
            extra += ["-device", f"ich9-ahci,id=c{i // 6}"]
        extra += ["-drive", f"if=none,id=a{i},file={W}/pooldisks/{s}.img,format=raw,cache=unsafe", "-device", f"ide-hd,drive=a{i},bus=c{i // 6}.{i % 6},serial={s}"]
    v = VM(new_stick("/out/arknas/arknas-stick.img", W + "/pools.img"), name="pools", firmware="uefi", mem=3500, extra=extra)
    if v.up(900) is None:
        print(v.console()[-3000:]); check(False, "starts"); finish()
    return v


v = start(drives)
script = ["set -e", "modprobe zfs; systemctl stop arknas-storage; mount -o remount,bind,rw /mnt",  # like a system that isn't ours
          "true", "mkdir -p /run/sums", f"printf %s '{KEYTEXT}' > /run/key",
          "dev() { lsblk -ndo NAME,SERIAL | awk -v s=$1 '$2==s {print $1}'; }",
          "fill() { mkdir -p $1/appdata/app $1/system; for i in $(seq 1 40); do head -c $((RANDOM * 8)) /dev/urandom > $1/appdata/app/f$i; done; cp -r /etc/ssh $1/system/; ln -s app $1/appdata/link; sync -f $1/system; }",
          "sums() { (cd $1 && find . -type f | sort | xargs sha256sum) > /run/sums/$2; }"]
for name, fs, make, mine, end in work:
    script.append(f"echo == {name}")
    paths = []
    for i, s in enumerate(mine):
        script += [f"d=$(dev {s}); [ -n \"$d\" ]; blockdev --setrw /dev/$d",
                   f"echo 'start={64 if i % 2 and not fs.endswith('zfs') else 2048}, type=83' | sfdisk -q --label dos /dev/$d; udevadm settle; blockdev --setrw /dev/${{d}}1"]
        if fs.startswith("luks:"):
            script += [f"cryptsetup luksFormat -q --type luks{1 + i % 2} --iter-time 50 --key-file /run/key /dev/${{d}}1", f"cryptsetup open --key-file /run/key /dev/${{d}}1 {s}", f"{s}=/dev/mapper/{s}"]
        else:
            script.append(f"{s}=/dev/${{d}}1")
        paths.append("$" + s)
    script += [make.format(*paths, n=name), "udevadm settle"]
    if not fs.endswith("zfs"):
        script.append(f"mkdir -p /mnt/{name}; btrfs device scan >/dev/null 2>&1 || true; mount -t {fs.split(':')[-1]} {paths[0]} /mnt/{name}")
    else:
        script += [f"zfs create {name}/appdata", f"zfs create {name}/system"]
    script += [f"fill /mnt/{name}"]
    if end == "cut":
        script += [f"(while :; do echo $RANDOM >> /mnt/{name}/appdata/busy; sync /mnt/{name}/appdata/busy; mv /mnt/{name}/appdata/busy /mnt/{name}/appdata/busy; done) >/dev/null 2>&1 &"]
    script += [f"sums /mnt/{name} {name}"]
    if end != "cut":
        script.append(f"zpool export {name}" if fs.endswith("zfs") else f"umount /mnt/{name}")
        if fs.startswith("luks:"):
            script += [f"cryptsetup close {s}" for s in mine]
script.append("sync; sleep 6; echo made")
open(W + "/make.sh", "w").write("\n".join(script) + "\n")
v.put(W + "/make.sh", "/run/make.sh")
r = v.ssh("setsid bash /run/make.sh 2>&1", timeout=1800)
if not check(r.endswith("made"), f"{len(POOLS)} pools on {len(drives)} drives were made"):
    print(r[-3000:]); v.kill(); finish()
sums = {n: v.ssh(f"cat /run/sums/{n}") for n in POOLS}
v.kill()  # the plug is pulled, with some pools in use


def fingerprint(s):
    h = hashlib.sha256()
    with open(f"{W}/pooldisks/{s}.img", "rb") as f:
        while b := f.read(1 << 22):
            h.update(b)
    return h.hexdigest()


def fingerprints():
    with ThreadPoolExecutor(8) as x:
        return dict(zip(drives, x.map(fingerprint, drives)))


before = fingerprints()
here = [s for s in drives if s not in lost]
v = start(here[::-1])  # in another order, so every drive has another name
for a, b in ((OUT + "/pool.test", "/run/pool.test"),):
    v.put(a, b)
v.ssh("systemctl stop arknas-storage arknas-shares; mount -o remount,bind,rw /mnt; mkdir -p /run/config/pools /run/sums; chmod +x /run/pool.test", ok=True)
for n, t in cfg.items():
    v.ssh(f"cat > '/run/config/pools/{n}.cfg' <<'X'\n{t}X", ok=True)
for n, t in sums.items():
    t = "\n".join(l for l in t.splitlines() if "/busy" not in l)
    v.ssh(f"cat > /run/sums/{n} <<'X'\n{t}\nX", ok=True)
r = v.ssh(f"cd /run && ARKNAS_REAL_POOLS=/run/config ARKNAS_POOL_KEY='{KEYTEXT}' ./pool.test -test.run TestRealPeek -test.v 2>&1", timeout=1800)
print(r)
check("\n--- PASS: TestRealPeek (" in r, "every pool was opened, and its files are right")
k = v.ssh("dmesg | grep -E 'BUG:|kernel BUG|Oops|WARNING:|Call Trace|stuck for|hung task|read-only block' | head")
check(k == "", f"no kernel faults {k}")
v.off()
after = fingerprints()
changed = [s for s in drives if before[s] != after[s]]
check(not changed, f"no byte changed on {len(drives)} drives {changed}")

# Now they're used, and closed.
v = start(here)
v.put(OUT + "/pool.test", "/run/pool.test")
v.ssh("systemctl stop arknas-storage arknas-shares; mount -o remount,bind,rw /mnt; mkdir -p /run/config/pools /run/sums; chmod +x /run/pool.test", ok=True)
for n, t in cfg.items():
    v.ssh(f"cat > '/run/config/pools/{n}.cfg' <<'X'\n{t}X", ok=True)
for n, t in sums.items():
    t = "\n".join(l for l in t.splitlines() if "/busy" not in l)
    v.ssh(f"cat > /run/sums/{n} <<'X'\n{t}\nX", ok=True)
r = v.ssh(f"cd /run && ARKNAS_REAL_POOLS=/run/config ARKNAS_POOL_KEY='{KEYTEXT}' ./pool.test -test.run TestRealUse -test.v 2>&1", timeout=1800)
print(r)
check("\n--- PASS: TestRealUse (" in r, "every pool was imported, used and closed")
k = v.ssh("dmesg | grep -E 'BUG:|kernel BUG|Oops|WARNING:|Call Trace|stuck for|hung task|read-only block' | head")
check(k == "", f"no kernel faults {k}")
v.off()

# Another system, with another machine ID and only the usual commands, as Unraid would.
v = start(here[::-1])
script = script[:7] + ["printf '\\0\\0\\0\\0' > /etc/hostid; rmmod zfs; modprobe zfs; systemctl stop arknas-storage"]
for name, fs, make, mine, end in work:
    if name == "gone-zfs":
        continue
    script.append(f"echo == {name}")
    paths = []
    for s in mine:
        if s in lost:
            continue
        script += [f"d=$(dev {s}); blockdev --setrw /dev/$d /dev/${{d}}1"]
        if fs.startswith("luks:"):
            script.append(f"cryptsetup open --key-file /run/key /dev/${{d}}1 {s}; {s}=/dev/mapper/{s}")
        else:
            script.append(f"{s}=/dev/${{d}}1")
        paths.append("$" + s)
    if fs.endswith("xfs"):  # -n refuses if the journal isn't empty
        script.append(f"xfs_repair -n {paths[0]} >/dev/null 2>&1 || echo BAD {name}")
    if fs.endswith("btrfs"):
        script.append(f"btrfs check --readonly {'--force ' if end == 'lost' else ''}{paths[0]} >/run/said 2>&1 || {{ echo BAD {name}; tail -5 /run/said; }}")
    if fs.endswith("zfs"):
        script.append(f"zpool import {' '.join('-d ' + x for x in paths)} {name}; zpool get -H -o property,value all {name} | grep feature@ | sort | sha256sum | cut -c1-12")
    else:
        script.append(f"mkdir -p /mnt/{name}; btrfs device scan >/dev/null 2>&1; mount -o {'degraded,' if end == 'lost' else ''}noatime {paths[0]} /mnt/{name}")
    script.append(f"(cd /mnt/{name} && grep -v busy /run/sums/{name} | sha256sum --quiet -c && [ $(sort -u appdata/ours) = {name} ]) || echo BAD files {name}")
    script.append(f"zpool export {name}" if fs.endswith("zfs") else f"umount /mnt/{name}")
script.append("echo opened")
open(W + "/unraid.sh", "w").write("\n".join(script).replace("set -e", "true") + "\n")
v.put(W + "/unraid.sh", "/run/unraid.sh")
v.ssh("mkdir -p /run/sums", ok=True)
for n, t in sums.items():
    v.ssh(f"cat > /run/sums/{n} <<'X'\n{t}\nX", ok=True)
r = v.ssh("setsid bash /run/unraid.sh 2>&1", timeout=1800)
check(r.endswith("opened") and "BAD" not in r and "cannot" not in r, "another system opens every one of them without force")
print(r)
v.off()
finish()
