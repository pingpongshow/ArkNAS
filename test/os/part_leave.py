"""A computer whose drives belong to another system. With one file on the stick ArkNAS only reads them, whatever somebody tries. In the end every drive is compared, bit for bit."""


def leave(S):
    sh, must, check, poll, PC, W, KEY, Browser, re, json, time, FAULTS = (S[k] for k in ("sh", "must", "check", "poll", "PC", "W", "KEY", "Browser", "re", "json", "time", "FAULTS"))
    p = PC("03", "leave", [("WINDOWS1", 900), ("STICKTWO", 700), ("EMPTY001", 500)]); f = {s: x for x, s in p.files}
    # A drive as Windows leaves it, an empty one, the five of an Unraid array, and one that may be used
    sh(f"printf 'label: gpt\\n2048,200M,U\\n,,ebd0a0a2-b9e5-4433-87c0-68b6b72699c7\\n' | sfdisk -q {f['WINDOWS1']}; MTOOLS_SKIP_CHECK=1 mformat -i {f['WINDOWS1']}@@1M -F -v EFI -T 409600 ::; MTOOLS_SKIP_CHECK=1 mcopy -i {f['WINDOWS1']}@@1M /etc/hostname ::/; dd if=/dev/urandom of={f['WINDOWS1']} bs=1M seek=300 count=20 conv=notrunc status=none")
    # Today's computers have NVMe drives. This one says that it can be reached on two ways, for which Linux has a layer of its own.
    sh(f"truncate -s 600M {W}/nv.img; dd if=/dev/urandom of={W}/nv.img bs=1M seek=100 count=20 conv=notrunc status=none; printf 'label: gpt\\n2048,200M,U\\n,,ebd0a0a2-b9e5-4433-87c0-68b6b72699c7\\n' | sfdisk -q {W}/nv.img"); f["WINNVME1"] = W + "/nv.img"
    p.more = ["-device", "nvme-subsys,id=ss0", "-device", "nvme,id=nv,serial=WINNVME1,subsys=ss0", "-drive", f"if=none,id=nvd,file={W}/nv.img,format=raw", "-device", "nvme-ns,drive=nvd,bus=nv,nsid=1,shared=on"]
    sums = lambda: {s: sh(f"sha256sum {x}").split()[0] for s, x in f.items() if s != "STICKTWO"}
    before = sums(); check(len(before) == 8, f"{len(before)} drives that nobody may change")
    open(W + "/leave.txt", "w").write("# may be used\r\nsticktwo\r\n"); sh(f"MTOOLS_SKIP_CHECK=1 mcopy -o -i {p.stick}@@1M {W}/leave.txt ::/setup/leave-drives.txt")
    p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); b = Browser(p); pw = "long enough"
    s, r = b("POST", "/auth/setup", {"name": "anna", "password": pw}); check(s == 200, f"it starts, and somebody signs in {s}")
    s, r = b("GET", "/trial"); check(s == 200 and r["left"] and r["but"] == ["STICKTWO"], f"the pages say so {s} {r}")
    dev = lambda x: v(f"lsblk -ndo NAME,SERIAL | awk '$2==\"{x}\" {{print $1}}'")
    ro = v("for d in /sys/block/sd*; do echo $(cat $d/ro); done | sort | uniq -c | xargs"); check(ro == "1 0 8 1", f"all are locked except the stick: {ro}")
    r = v("ls /sys/block | grep nvme | xargs; cat /sys/block/nvme0n1/ro; cat /sys/block/nvme0n1/nvme0n1p2/ro; readlink -f /sys/block/nvme0n1 | grep -c pci; cat /sys/module/nvme_core/parameters/multipath; dd if=/dev/zero of=/dev/nvme0n1p2 bs=4k count=1 oflag=direct 2>&1 | head -1; arknas-system disks release nvme0n1 2>&1").split("\n"); check(r[:5] == ["nvme0n1", "1", "1", "1", "N"] and "ermitted" in r[5] and "left alone" in r[6], f"an NVMe drive with two ways is one drive, and locked {r}")
    r = v("ls /dev/rtc0 2>&1; dmesg | grep -i 'rtc\\|blacklist' | head; cat /proc/cmdline"); off = int(v("date +%s")) - time.time(); check("No such" in r and abs(off) < 5, f"the computer's own clock is out of reach, and the time is right {off:.0f} {r}")
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar")
    no = lambda what, cmd: (lambda e: check(e != "" and ("left alone" in e or "can't" in e or "isn't possible" in e), f"{what}: {e[:170]!r}"))(p.do(cmd))
    for s in ("WINDOWS1", "EMPTY001", "T03S02", "WINNVME1"): no(f"no pool on {s}", f"pool create x{s.lower()} --disk {s} --erase {s} --fs btrfs")
    no("no clearing", "disk clear --disk EMPTY001 --erase EMPTY001"); no("no test of a drive", "disk test --disk WINDOWS1")
    e = p.do("array import --from /run/config") or p.do("array start"); check(e != "", "an array that is there isn't started: " + e[:200].replace("\n", " ")); p.do("array stop")
    e = p.do("array start --maintenance"); check(e != "", "nor without mounting: " + e[-160:].replace("\n", " ")); p.do("array stop")
    d = dev("WINDOWS1"); r = v(f"dd if=/dev/zero of=/dev/{d} bs=512 count=1 oflag=direct 2>&1 | head -1; dd if=/dev/zero of=/dev/{d}2 bs=512 count=1 2>&1 | head -1; arknas-system disks release {d} 2>&1; mkfs.ext4 -q -F /dev/{d}2 2>&1 | head -1; wipefs -a /dev/{d} 2>&1 | head -1; blkdiscard -f /dev/{d} 2>&1 | head -1")
    check(r.count("ermitted") + r.count("denied") + r.count("ead-only") >= 4 and "left alone" in r, "even the administrator's commands are refused: " + r.replace("\n", " | ")[:500])
    s, g = b("GET", "/guests"); ids = [y for x in g.get("drives", []) if x["serial"] == "WINDOWS1" for y in x["parts"]] or [y for x in g.get("drives", []) if x["serial"] == "T03S01" for y in x["parts"] if y.get("filesystem") == "xfs"]; check(len(ids) >= 1, f"a filesystem of the other system is seen {json.dumps(ids)[:200] or json.dumps(g)[:900]} {json.dumps(g)[:900] if not ids else ""}")
    for x in ids[:1]:
        for w in (False, True): s, r = b("POST", f"/guests/drives/{x['id']}/open", {"write": w}); check((s < 300) != w, f"it can be opened {'for writing, which is refused' if w else 'to read'} {s} {str(r)[:160]}"); b("POST", f"/guests/drives/{x['id']}/close")
    s, r = b("POST", "/guests/prepare", {"serial": "EMPTY001", "model": "QEMU HARDDISK", "label": "backup"}); check(s == 409, f"not for backups either {s} {str(r)[:160]}")
    # The controller of the drives isn't given to a machine
    s, ds = b("GET", "/vms/devices"); c = [x for x in (ds if isinstance(ds, list) else ds.get("devices", [])) if x["kind"] == "pci" and str(x.get("class", "")).startswith("01")]; check(s == 200 and all(x.get("busy") for x in c), f"nor the controllers for machines {s} {[(x['id'], x.get('busy', '')[:60]) for x in c]}")
    # The one that is named works
    must(p.do("pool create mine --disk STICKTWO --erase STICKTWO --fs xfs")); v("head -c 30000000 /dev/urandom > /mnt/mine/f; sync"); check(v("mountpoint -q /mnt/mine && echo yes") == "yes", "the drive that the file names can be used")
    v("systemctl kill -s KILL arknas-storage"); time.sleep(6); p.ready(); ro = v("for d in /sys/block/sd*; do echo $(cat $d/ro); done | sort | uniq -c | xargs"); check(ro in ("2 0 7 1", "1 0 8 1"), f"after a crash of the daemon the others are still locked: {ro}")
    v("systemctl reboot"); time.sleep(15); p.v.up(600); p.ready(); check("arknas.leave=1" in v("cat /proc/cmdline"), "it counts after a restart too"); k = v(FAULTS); check(k == "", f"no kernel faults {k}")
    p.v.kill(); p.on(); p.v.off()
    after = sums(); bad = [s for s in before if before[s] != after[s]]; check(not bad, f"all drives are the same, bit for bit {bad}")
    sh(f"MTOOLS_SKIP_CHECK=1 mdel -i {p.stick}@@1M ::/setup/leave-drives.txt"); p.on(); check("arknas.leave" not in v("cat /proc/cmdline") and v("ls /dev/rtc0") == "/dev/rtc0", "without the file it's a usual server"); p.v.off()
