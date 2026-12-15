"""Every server must make its own identity on first start, and keep it."""
import sys
sys.path.insert(0, "/t")
from vm import *

ids = []
for s in ("one", "two"):
    stick = new_stick("/out/arknas/arknas-stick.img", f"{W}/{s}.img")
    seen = []
    for boot in (1, 2):
        v = VM(stick, name=f"id-{s}{boot}")
        if not check(v.up(), f"stick {s}, start {boot}"):
            v.kill(); finish()
        seen.append(v.ssh("cat /etc/machine-id /etc/nvme/hostid /etc/ssh/ssh_host_*_key.pub /etc/arknas/ssh/ssh_host_ed25519_key.pub 2>/dev/null; od -An -tx1 /etc/hostid; hostid"))
        time.sleep(5); v.off()
    check(seen[0] == seen[1] and len(seen[0].splitlines()) >= 5, f"stick {s} keeps its identity after a restart")
    if seen[0] != seen[1]:
        print(seen)
    ids.append(seen[0].splitlines())
check(not set(ids[0]) & set(ids[1]), "two sticks made from the same image share nothing")
if not all(results):
    print(ids)
finish()
