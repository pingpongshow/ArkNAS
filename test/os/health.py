"""Shows that nothing wakes the disks of an array that nobody uses: neither the daemon
nor the filesystems nor the share layer. What the kernel counted is compared, and what
QEMU's own drives counted too. Give the length of the real idle time, such as 35m, or
"stuck" for only the drive that never answers."""
import glob, os, sys, threading
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from vm import *

SRC = "/arrays" if os.path.isdir("/arrays") else "/out/arrays"
long = next((a for a in sys.argv[1:] if a[:1].isdigit()), "35m")
d = glob.glob(f"{SRC}/03-*")[0]
t = time.time()
sh(f"rm -rf {W}/disks; mkdir -p {W}/disks; cp --sparse=always {d}/slot*.img {W}/disks/")
args = ["-device", "ich9-ahci,id=c0"]
for i, f in enumerate(sorted(glob.glob(W + "/disks/*.img"))):
    args += ["-blockdev", f"driver=file,node-name=f{i},filename={f},cache.no-flush=on", "-blockdev", f"driver=raw,node-name=r{i},file=f{i}",
             "-device", f"ide-hd,drive=r{i},bus=c0.{i},serial=T03S{os.path.basename(f)[4:6]},id=disk{i}"]
v = VM(new_stick("/out/arknas/arknas-stick.img", W + "/health.img"), name="health", mem=5120, extra=args)
if not check(v.up(900, alone=True), "starts"):
    print(v.console()[-3000:], open(f"{W}/health.err").read()); v.kill(); finish()
sh(f"tar -C {d} -cf {W}/config.tar config")
for a, b in ((W + "/config.tar", "/run/config.tar"), (OUT + "/array.test", "/run/array.test")):
    v.put(a, b)
v.ssh("mount -o remount,rw /mnt; chmod +x /run/array.test; tar -C /run -xf /run/config.tar; mkdir /run/w; dmesg -C; rm -f /run/ask /run/answer", ok=True)
marked = {}
over = threading.Event()


def counted():
    out = {}
    for x in v.qmp("query-blockstats")["return"]:
        if "disk" in x.get("qdev", ""):
            out[x["qdev"]] = {k: x["stats"][k] for k in ("rd_operations", "wr_operations", "flush_operations", "unmap_operations")}
    return out


def listen():
    while not over.wait(0.3):
        try:
            ask = v.ssh("cat /run/ask 2>/dev/null && rm /run/ask", timeout=30)
            if not ask:
                continue
            now = counted()
            a = "ok"
            if ask == "mark":
                marked.clear(); marked.update(now)
            elif now != marked or len(now) != 5:
                a = f"QEMU's drives counted requests: {marked} became {now}"
            print(f"{ask}: {a if a != 'ok' else now}", flush=True)
            v.ssh(f"cat > /run/answer.new <<'X'\n{a}\nX\nmv /run/answer.new /run/answer", timeout=30)
        except subprocess.TimeoutExpired as e:
            print("listen:", e, flush=True)


which = "TestRealStuck$" if "stuck" in sys.argv else "TestReal(Idle|Stuck)$"
th = threading.Thread(target=listen); th.start()
try:
    r = v.ssh(f"cd /run/w && ARKNAS_REAL_ARRAY=/run/config ARKNAS_IDLE={long} "
              f"setsid /run/array.test -test.run '{which}' -test.v -test.timeout 5h </dev/null >/run/array.log 2>&1; cat /run/array.log", timeout=18000)
finally:
    over.set(); th.join()
ok = "--- PASS: TestRealStuck" in r and "--- FAIL" not in r
if not ok or "log" in sys.argv:
    print(r)
    print(v.ssh("dmesg | tail -60"))
else:
    print("\n".join(l.strip() for l in r.splitlines() if any(x in l for x in ("READING", "TESTED", "SAMPLED", "AFTER", "TIDY", "QUIET", "WOKEN"))))
check(ok, f"{'a drive that never answers holds nothing up' if 'stuck' in sys.argv else 'nothing wakes the disks'} ({int(time.time() - t)} s)")
k = v.ssh("dmesg | grep -E 'BUG:|kernel BUG|Oops|WARNING:|Call Trace|stuck for|hung task|blocked for more|read-only block' | head")
check(k == "", f"no kernel faults {k}")
v.off()
finish()
