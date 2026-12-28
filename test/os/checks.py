"""Parity checks on the real driver: finds planted errors, continues after a restart of
the computer, and notices when the power was cut."""
import os, sys
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from vm import *

SRC = "/arrays" if os.path.isdir("/arrays") else "/out/arrays"
A = SRC + "/03-two-parity-gpt"
D = W + "/checks"
START = 64  # sectors before the data on these disks
sh(f"rm -rf {D}; mkdir -p {D}; cp --sparse=always {A}/slot*.img {D}/")
# One place where both parity disks are wrong, then each alone. The last is near the end.
bad = {80: (0, 29), 400000: (0,), 840000: (29,)}
for sector, slots in bad.items():
    for s in slots:
        with open(f"{D}/slot{s:02d}.img", "r+b") as f:
            f.seek((START + sector) * 512 + 100)
            old = f.read(4)
            f.seek(-4, 1)
            f.write(bytes(b ^ 0x5A for b in old))
disks = []
for i, f in enumerate(sorted(os.listdir(D))):  # slowed down, so that a check can be interrupted
    disks += ["-drive", f"if=none,id=a{i},file={D}/{f},format=raw,throttling.bps-read=10485760",
              "-device", f"ide-hd,drive=a{i},bus=ahci.{i},serial=T03S{f[4:6]}"]
stick = new_stick("/out/arknas/arknas-stick.img", W + "/checks-stick.img")


def part(name):
    v = VM(stick, name="checks", mem=5120, extra=disks)
    if not check(v.up(900, alone=True), name + ": starts"):
        print(v.console()[-3000:]); v.kill(); finish()
    # The system itself mustn't start the array and go on with the check before the test looks.
    sh(f"rm -rf {W}/cfg; mkdir {W}/cfg; cp -r {A}/config {W}/cfg/; sed -i 's/^startArray=.*/startArray=\"no\"/' {W}/cfg/config/disk.cfg; tar -C {W}/cfg -cf {W}/config.tar config")
    for a, b in ((W + "/config.tar", "/run/config.tar"), (OUT + "/array.test", "/run/array.test"), (OUT + "/bin/arknas-system", "/run/arknas-system")):
        v.put(a, b)
    r = v.ssh("systemctl is-system-running --wait >/dev/null; chmod +x /run/array.test /run/arknas-system; tar -C /run -xf /run/config.tar; mkdir -p /run/w; cd /run/w && "
              f"ARKNAS_PART={name} ARKNAS_PLACES='{json.dumps(sorted(bad))}' ARKNAS_REAL_ARRAY=/run/config setsid /run/array.test "
              "-test.run 'TestRealCheck$' -test.v -test.timeout 20m </dev/null >/run/check.log 2>&1; grep -v '^===' /run/check.log | head -60", timeout=1500)
    print(r)
    check("--- PASS: TestRealCheck" in r, name)
    k = v.ssh("dmesg | grep -E 'BUG:|kernel BUG|Oops|WARNING:|Call Trace|stuck for|hung task|blocked for more|read-only block' | head")
    check(k == "", f"{name}: no kernel faults {k}")
    return v


part("begin").off()
v = part("continue")
check(v.ssh("awk '/^mdState|^mdResync=/' /proc/nmdstat").count("STARTED") == 1, "the array is running when the power is cut")
v.kill()
part("after-cut").off()
finish()
