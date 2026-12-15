"""Replaces and adds disks, and changes the layout, of the standard test arrays, with the storage daemon's code
and the real driver, and compares the rebuilt disks with the originals bit for bit.
Give "one", "two", "add", "layout", "layout2", "luks1", "luks2" or "btrfs" to run only those."""
import glob, os, sys
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from vm import *

SRC = "/arrays" if os.path.isdir("/arrays") else "/out/arrays"
# The array, and the new disks with their sizes in MB. NEWB in the first one isn't empty.
RUNS = {"one": ("01", {"NEWA": 400, "NEWB": 400, "NEWA2": 400}),
        "two": ("03", {"NEWL": 416, "NEWX": 440, "NEWS": 200, "NEWP": 416, "NEWQ": 420}),
        "add": ("01", {"NEWA": 400, "NEWB": 400, "NEWC": 300, "NEWD": 200, "NEWQ": 410}),
        "layout": ("01", {"NEWA": 330, "BIGX": 440}),
        "layout2": ("03", {"NEWA": 330, "NEWQ": 416, "BIGX": 460}),
        "luks2": ("06", {"NEWA": 400, "NEWB": 330}),
        "luks1": ("07", {"NEWA": 376, "NEWB": 330}),
        "btrfs": ("05", {"NEWB": 290, "NEWC": 300})}
names = [a for a in sys.argv[1:] if a in RUNS] or list(RUNS)
for name in names:
    nr, new = RUNS[name]
    d = glob.glob(f"{SRC}/{nr}-*")[0]
    print("=== " + name, flush=True)
    t = time.time()
    sh(f"rm -rf {W}/disks; mkdir -p {W}/disks; cp --sparse=always {d}/slot*.img {W}/disks/")
    drives = [(f, f"T{nr}S{os.path.basename(f)[4:6]}", "") for f in sorted(glob.glob(W + "/disks/*.img"))]
    for serial, mb in new.items():
        f = f"{W}/disks/{serial}.img"
        sh(f"truncate -s {mb}M {f}")
        if name == "one" and serial != "NEWA" or name in ("add", "layout", "layout2") and serial == "NEWA":
            sh(f"mkfs.xfs -q -L photos {f}")
        # Slow enough that a rebuild can be caught in the middle.
        drives.append((f, serial, ",throttling.bps-write=60000000"))
    extra = []
    for i, (f, serial, slow) in enumerate(drives):
        if i % 6 == 0:
            extra += ["-device", f"ich9-ahci,id=c{i // 6}"]
        extra += ["-drive", f"if=none,id=a{i},file={f},format=raw,cache=unsafe{slow}", "-device", f"ide-hd,drive=a{i},bus=c{i // 6}.{i % 6},serial={serial}"]
    v = VM(new_stick("/out/arknas/arknas-stick.img", W + "/replace.img"), name="replace", mem=5120, extra=extra)
    if not check(v.up(900, alone=True), name + ": starts"):
        print(v.console()[-3000:]); v.kill(); continue
    sh(f"tar -C {d} -cf {W}/config.tar config")
    for a, b in ((W + "/config.tar", "/run/config.tar"), (OUT + "/array.test", "/run/array.test")):
        v.put(a, b)
    v.ssh("chmod +x /run/array.test; tar -C /run -xf /run/config.tar; mkdir /run/w; dmesg -C", ok=True)
    r = v.ssh(f"cd /run/w && ARKNAS_REAL_ARRAY=/run/config ARKNAS_REPLACE={name} "
              "setsid /run/array.test -test.run 'TestRealReplace$' -test.v -test.timeout 40m </dev/null >/run/array.log 2>&1; cat /run/array.log", timeout=2700)
    ok = "--- PASS: TestRealReplace" in r
    if not ok or "log" in sys.argv:
        print(r)
        print(v.ssh("dmesg | tail -60"))
    else:
        print("\n".join(l.strip() for l in r.splitlines() if any(w in l for w in ("IDENTICAL", "UNLOCKED", "RESTORED", "SILENT")) or "ADDED" in l or "rebuilt " in l or "grew" in l or "the driver:" in l))
    check(ok, f"{name}: disks replaced and rebuilt ({int(time.time() - t)} s)")
    if "luks" in name:
        check("staple-and-some-more-0815" not in r, f"{name}: the key isn't in the program's output")
    k = v.ssh("dmesg | grep -E 'BUG:|kernel BUG|Oops|WARNING:|Call Trace|stuck for|hung task|blocked for more|read-only block' | head")
    check(k == "", f"{name}: no kernel faults {k}")
    v.off()
finish()
