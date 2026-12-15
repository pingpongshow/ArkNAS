"""Lets disks of the standard test arrays fail while the real driver uses them, and
damages filesystems. The emulated drives really report errors: the test in the PC asks
for that with a file, and this script changes the drive.
Give some of one, gone, two, beyond, xfs, btrfs, luks to run only those."""
import glob, os, sys, threading
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from vm import *

SRC = "/arrays" if os.path.isdir("/arrays") else "/out/arrays"
# The array, and the new disks with their sizes in MB. NEWB isn't empty.
RUNS = {"one": ("03", {"NEWA": 400, "NEWB": 400, "NEWC": 352}),
        "gone": ("03", {"NEWA": 400}),
        "two": ("03", {"NEWA": 400, "NEWB": 352, "NEWC": 320, "NEWD": 400, "NEWE": 416, "NEWQ": 416}),
        "beyond": ("03", {"NEWA": 400, "NEWB": 352}),
        "xfs": ("03", {"NEWA": 400}),
        "btrfs": ("05", {}),
        "luks": ("06", {})}
names = [a for a in sys.argv[1:] if a in RUNS] or list(RUNS)


class Drives:
    """Drives that can be told to fail. Each is a file, with a layer on top that
    QEMU can exchange while it's running."""
    def __init__(self, files):
        self.args, self.nr, self.count, self.bad = [], {}, 0, {}
        for i, (f, serial, slow) in enumerate(files):
            self.nr[serial] = i
            if i % 6 == 0:
                self.args += ["-device", f"ich9-ahci,id=c{i // 6}"]
            self.args += ["-blockdev", f"driver=file,node-name=f{i},filename={f},cache.no-flush=on", "-blockdev", f"driver=raw,node-name=r{i},file=f{i}"]
            if slow:
                self.args += ["-object", f"throttle-group,id=t{i},x-bps-write={slow}", "-blockdev", f"driver=throttle,node-name=s{i},throttle-group=t{i},file=r{i}"]
            self.args += ["-device", f"ide-hd,drive={'s' if slow else 'r'}{i},bus=c{i // 6}.{i % 6},serial={serial}"]

    def change(self, v, line):
        """Returns "ok" or what went wrong."""
        what, serial, *at = line.split()
        i = self.nr[serial]
        new = f"f{i}"
        if what != "good":
            self.count += 1
            new = f"x{self.count}"
            rule = {"event": "none", "errno": 5, "once": False}
            rules = [{**rule, "iotype": "read"}, {**rule, "iotype": "write"}, {**rule, "iotype": "flush"}]
            if what == "bad":
                rules = [{**rule, "iotype": "read", "sector": int(at[0])}]
            r = v.qmp("blockdev-add", **{"driver": "blkdebug", "node-name": new, "image": f"f{i}", "inject-error": rules})
            if "error" in r:
                return str(r)
        r = v.qmp("blockdev-reopen", options=[{"driver": "raw", "node-name": f"r{i}", "file": new}])
        if "error" in r:
            return str(r)
        if i in self.bad:
            v.qmp("blockdev-del", **{"node-name": self.bad.pop(i)})
        if what != "good":
            self.bad[i] = new
        return "ok"


for name in names:
    nr, new = RUNS[name]
    d = glob.glob(f"{SRC}/{nr}-*")[0]
    print("=== " + name, flush=True)
    t = time.time()
    sh(f"rm -rf {W}/disks; mkdir -p {W}/disks; cp --sparse=always {d}/slot*.img {W}/disks/")
    files = [(f, f"T{nr}S{os.path.basename(f)[4:6]}", 0) for f in sorted(glob.glob(W + "/disks/*.img"))]
    for serial, mb in new.items():
        f = f"{W}/disks/{serial}.img"
        sh(f"truncate -s {mb}M {f}")
        if serial == "NEWB":
            sh(f"mkfs.xfs -q -L photos {f}")
        files.append((f, serial, 30000000))  # slow enough to catch a rebuild in the middle
    drives = Drives(files)
    v = VM(new_stick("/out/arknas/arknas-stick.img", W + "/failures.img"), name="failures", mem=5120, extra=drives.args)
    if not check(v.up(900, alone=True), name + ": starts"):
        print(v.console()[-3000:], open(f"{W}/failures.err").read()); v.kill(); continue
    sh(f"tar -C {d} -cf {W}/config.tar config")
    for a, b in ((W + "/config.tar", "/run/config.tar"), (OUT + "/array.test", "/run/array.test")):
        v.put(a, b)
    v.ssh("chmod +x /run/array.test; tar -C /run -xf /run/config.tar; mkdir /run/w; dmesg -C; rm -f /run/ask /run/answer", ok=True)
    over = threading.Event()

    def listen():
        while not over.wait(0.3):
            try:
                ask = v.ssh("cat /run/ask 2>/dev/null && rm /run/ask", timeout=30)
                if ask:
                    a = drives.change(v, ask)
                    print(f"{ask}: {a}", flush=True)
                    v.ssh(f"cat > /run/answer.new <<'X'\n{a}\nX\nmv /run/answer.new /run/answer", timeout=30)
            except (subprocess.TimeoutExpired, KeyError) as e:
                print("listen:", e, flush=True)
    th = threading.Thread(target=listen); th.start()
    try:
        r = v.ssh(f"cd /run/w && ARKNAS_REAL_ARRAY=/run/config ARKNAS_FAILURES={name} "
                  "setsid /run/array.test -test.run 'TestRealFailures$' -test.v -test.timeout 30m </dev/null >/run/array.log 2>&1; cat /run/array.log", timeout=2000)
    finally:
        over.set(); th.join()
    ok = "--- PASS: TestRealFailures" in r
    if not ok or "log" in sys.argv:
        print(r)
        print(v.ssh("dmesg | tail -60"))
    else:
        print("\n".join(l.strip() for l in r.splitlines() if any(x in l for x in (
            "===", "IDENTICAL", "INTACT", "STOPPED", "EXAM", "REPAIR", "SHOWN", " can be read", " are right", "differences", "FAULT"))))
    check(ok, f"{name} ({int(time.time() - t)} s)")
    k = v.ssh("dmesg | grep -E 'BUG:|kernel BUG|Oops|WARNING:|Call Trace|stuck for|hung task|blocked for more|read-only block' | head")
    check(k == "", f"{name}: no kernel faults {k}")
    v.off()
finish()
