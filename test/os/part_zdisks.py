"""Disks of the array with ZFS, beside XFS and Btrfs: taken over with datasets in them, used, moved to another place, rebuilt, checked, after power cuts, and given back."""


def zdisks(S):
    sh, must, check, PC, W, json, time, FAULTS = S["sh"], S["must"], S["check"], S["PC"], S["W"], S["json"], S["time"], S["FAULTS"]
    p = PC("03", "zdisks", [("SPAREA", 400), ("SPAREB", 400)]); p.on(); v = lambda c, t=300: p.v.ssh(c, timeout=t)
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar; printf 'a key for the disks' > /run/key; mkdir -p /etc/arknas/sums")
    must(p.do("settings set --check off --scrub never --trim never --sleep never --mover-every never")); must(p.do("array import --from /run/config"))
    # What Unraid would have left: disk 2 with ZFS under the name of another place, with shares as
    # datasets, one that belongs elsewhere, and newer features switched off. Parity stays right, as it's made on the array.
    must(p.do("array start --maintenance")); dev = v("ls /dev/nmd2p1 /dev/md2p1 2>/dev/null | head -1"); print("device", dev)
    r = v(f"""set -e; modprobe zfs; zpool create -f -R /run/z -o ashift=12 -o compatibility=openzfs-2.1-linux -O compression=lz4 -O atime=off -m /mnt/disk7 disk7 {dev}
zfs create disk7/Films; zfs create 'disk7/Films/a b'; zfs create -o mountpoint=/etc/evil disk7/evil; zfs create disk7/Music; zfs snapshot disk7/Films@before
cd /run/z/mnt/disk7; for d in . Films 'Films/a b' Music; do for i in 1 2 3; do head -c 1500000 /dev/urandom > "$d/f$i"; done; done
find . -type f -print0 | sort -z | xargs -0 sha256sum > /etc/arknas/sums/z; cd /; zpool export disk7; arknas-system settings save; echo made""")
    if not r.endswith("made"): raise RuntimeError(r)
    must(p.do("array stop")); must(p.do("array start"))
    right = lambda: v("echo 3 > /proc/sys/vm/drop_caches; cd /mnt/disk2 && sha256sum -c --quiet /etc/arknas/sums/z 2>&1 | tail -3 && echo right", 600) == "right"
    slot = lambda n: next(s for s in p.look()["slots"] if s["name"] == n)
    errors = lambda: (p.sure("parity check"), time.sleep(1), p.ended()["errors"])[2]
    feats = lambda: v("zpool get -H -o property,value all disk2 | grep feature@ | sort")
    s = slot("disk 2"); check(s.get("filesystem") == "zfs" and s.get("mounted") == "/mnt/disk2" and right(), f"a disk with ZFS is taken over, with its datasets: {s.get('filesystem')} at {s.get('mounted')}")
    check(v("mount -t zfs | wc -l") == "4" and v("ls -d /etc/evil 2>&1 | grep -c 'No such'") == "1", "a dataset that belongs elsewhere stays closed: " + v("journalctl -b -u arknas-storage -o cat | grep evil"))
    was = feats(); size = slot("disk 2"); print({k: size.get(k) for k in ("bytes", "room_bytes", "used_bytes")})
    v("cd /mnt/user/Films && head -c 3000000 /dev/urandom > new && sync; cd /mnt/disk2; [ -f Films/new ] || mv /mnt/disk*/Films/new Films/; find . -type f -print0 | sort -z | xargs -0 sha256sum > /etc/arknas/sums/z; arknas-system settings save")
    v("nohup sh -c 'exec sleep 100000 < /mnt/disk2/Music/f1' >/dev/null 2>&1 &"); e = p.do("array stop"); check("in use by" in e.lower() and "sleep" in e, "says what keeps it open: " + e[:150].replace("\n", " ")); v("pkill sleep")
    check(right(), "and everything is open as before")
    v("systemctl kill -s KILL arknas-storage"); time.sleep(6); p.ready(); check(p.look()["state"] == "started" and right(), "goes on after the daemon crashed")
    check(errors() == 0, "parity is right")
    check(v("zfs create disk2/Later; echo hi > /mnt/disk2/Later/f; findmnt -no SOURCE /mnt/disk2/Later") == "disk2/Later", "a new dataset appears at the disk's place")
    e = p.do("disk check disk 2"); time.sleep(2); p.wait(lambda a: not a.get("work")); print(v("arknas array journal | tail -3")); check(e == "" and "DEGRADED" not in v("zpool status disk2"), "its files are checked while it's in use " + e[:200])
    for i in range(3):
        v("cd /mnt/disk2/Music; (for i in $(seq 400); do head -c 900000 /dev/urandom > run$((i % 20)); done) >/dev/null 2>&1 &"); time.sleep(2 + i); p.v.kill(); p.on(); a = p.wait(lambda a: a["state"] != "stopped", 120)
        p.wait(lambda a: not a.get("work")); v("rm -f /mnt/disk2/Music/run*"); h = p.ended(); check(right() and slot("disk 2").get("mounted") == "/mnt/disk2", f"power cut {i + 1}: every file is there; parity had {h['errors']} errors"); p.sure("parity check --correct"); time.sleep(1); p.ended()
    # A new disk, encrypted, with ZFS
    v("printf 'a key for the disks' > /run/key")
    must(p.do("array stop")); must(p.do("disk add --slot 4 --disk SPAREA --erase SPAREA") and p.do("disk add disk 4 --disk SPAREA --erase SPAREA")); p.do("array start"); p.wait(lambda a: not a.get("work") and a["state"] == "started", 600)
    must(p.do("disk format disk 4 --fs luks:zfs --key-file /run/key")); s = slot("disk 4"); check(s.get("mounted") == "/mnt/disk4" and "zfs" in str(s.get("filesystem")), f"a new disk gets ZFS, encrypted: {s.get('filesystem')}")
    v("mkdir /mnt/disk4/New; head -c 20000000 /dev/urandom > /mnt/disk4/New/f; sync; sha256sum /mnt/disk4/New/f > /etc/arknas/sums/n"); new = lambda: "OK" in v("echo 3 > /proc/sys/vm/drop_caches; sha256sum -c /etc/arknas/sums/n 2>&1")
    check(v("zpool status -P disk4 | grep -c /dev/mapper") == "1" and errors() == 0, "parity is right with it too")
    # The disk with the datasets fails and is rebuilt on a larger one
    must(p.do("array stop")); must(p.do("disk replace disk 2 --disk SPAREB --erase SPAREB")); p.do("array start"); p.do("unlock --key-file /run/key"); p.wait(lambda a: not a.get("work") and a["state"] == "started", 900)
    size = lambda: int(v("zpool get -Hp -o value size disk2"))
    for _ in range(40):
        if size() > 380e6: break
        time.sleep(1)
    s = slot("disk 2"); n = size(); n > 380e6 or print(json.dumps(s), v("arknas array journal | tail -25; arknas notices 2>&1 | tail -5; zpool list -v disk2; lsblk -b -o NAME,SIZE,SERIAL; zpool get expandsize disk2; zpool online -e disk2 $(zpool status -P disk2 | awk '$1 ~ \"^/dev\" {print $1}') 2>&1; zpool list -v disk2"), p.log()[-1500:]); check(right() and new() and n > 380e6, f"rebuilt on a larger disk, with every file, and it has grown: {n / 1e6:.0f} MB")
    check(errors() == 0, "and parity is right")
    now = feats(); check(now == was, "no feature was switched on: " + str(sorted(set(now.split("\n")) ^ set(was.split("\n")))[:4]))
    dev = v("zpool status -P disk2 | awk '$1 ~ \"^/dev\" {print $1}'"); must(p.do("array stop")); check(v("zpool list -H | wc -l") == "0", "all are closed with the array")
    must(p.do("array start --maintenance")); r = v(f"zpool import -o readonly=on -R /run/z -d {dev} disk7 && cd /run/z/mnt/disk2 && sha256sum -c --quiet /etc/arknas/sums/z && echo right; cd /; zpool export disk7"); check(r == "right", "given back, it has its old name, and all is at its place " + r[:300])
    e = p.do("disk check disk 2"); time.sleep(2); p.wait(lambda a: not a.get("work")); check(e == "", "it's checked too while the array is closed " + e[:200]); print(v("arknas array journal | tail -3"))
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); print(p.log()); p.v.off()
