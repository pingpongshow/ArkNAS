"""Takes over each of the 12 standard test arrays with the storage daemon's code and
the real driver. Every array gets its own emulated PC, with its disks connected like
real drives. Give names such as 03 to run only those."""
import glob, os, sys
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from vm import *

SRC = "/arrays" if os.path.isdir("/arrays") else "/out/arrays"
only = [a for a in sys.argv[1:] if a]
dirs = [d for d in sorted(glob.glob(SRC + "/[0-9][0-9]-*")) if not only or os.path.basename(d)[:2] in only]
check(len(dirs) == (len(only) or 12), f"{len(dirs)} arrays")
for d in dirs:
    n = os.path.basename(d)
    print("=== " + n, flush=True)
    t = time.time()
    sh(f"rm -rf {W}/disks; mkdir -p {W}/disks; cp --sparse=always {d}/slot*.img {W}/disks/")
    extra = []
    for i, f in enumerate(sorted(glob.glob(W + "/disks/*.img"))):
        if i % 6 == 0:
            extra += ["-device", f"ich9-ahci,id=c{i // 6}"]
        serial = f"T{n[:2]}S{os.path.basename(f)[4:6]}"
        extra += ["-drive", f"if=none,id=a{i},file={f},format=raw,cache=unsafe", "-device", f"ide-hd,drive=a{i},bus=c{i // 6}.{i % 6},serial={serial}"]
    v = VM(new_stick("/out/arknas/arknas-stick.img", W + "/daemon.img"), name="daemon", mem=5120, extra=extra,
           firmware="uefi" if len(extra) > 48 else "bios")  # the emulator's BIOS can't handle 30 drives
    if not check(v.up(900, alone=True), n + ": starts"):
        print(v.console()[-3000:]); v.kill(); continue
    sh(f"tar -C {d} -cf {W}/config.tar config")
    for a, b in ((W + "/config.tar", "/run/config.tar"), (OUT + "/array.test", "/run/array.test"), (OUT + "/bin/arknas-system", "/run/arknas-system")):
        v.put(a, b)
    want = json.load(open(d + "/expect.json"))
    v.ssh("chmod +x /run/array.test /run/arknas-system; tar -C /run -xf /run/config.tar; mkdir /run/w; dmesg -C", ok=True)
    r = v.ssh(f"cd /run/w && ARKNAS_REAL_ARRAY=/run/config ARKNAS_WANT={want} ARKNAS_MISSING={'1' if n[:2] in ('03', '05') else ''} "
              "setsid /run/array.test -test.run 'TestRealArray$' -test.v -test.timeout 40m </dev/null >/run/array.log 2>&1; grep -v '^===' /run/array.log | head -60", timeout=2700)
    ok = "--- PASS: TestRealArray" in r
    if not ok or "log" in os.environ.get("SHOW", "") or len(dirs) < 3:
        print(r)
        print(v.ssh("dmesg | tail -60"))
    check(ok, f"{n}: " + ("refused, and nothing was changed" if want == "not-ready" else "imported, used, checked and stopped") + f" ({int(time.time() - t)} s)")
    k = v.ssh("dmesg | grep -E 'BUG:|kernel BUG|Oops|WARNING:|Call Trace|stuck for|hung task|blocked for more|read-only block' | head")
    check(k == "", f"{n}: no kernel faults {k}")
    v.off()
finish()
