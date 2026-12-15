"""Runs the array scripts on the real driver, in an emulated PC, and compares it
with the simulated driver. "record" also saves the transcripts in /rec."""
import sys
import time
sys.path.insert(0, "/t")
from vm import *

count = next((a for a in sys.argv[1:] if a.isdigit()), "150")
v = VM(new_stick("/out/arknas/arknas-stick.img", W + "/simulated.img"), name="simulated", mem=5120)
if not check(v.up(900, alone=True), "starts"):
    print(v.console()[-3000:]); v.kill(); finish()
v.put("/out/script.test", "/run/script.test")
if "hasty" in sys.argv:
    out = v.ssh("chmod +x /run/script.test; mkdir -p /run/w /run/d; mount -t tmpfs -o size=1G none /run/d; modprobe loop; cd /run/w && "
                "ARKNAS_ARRAY_TEST=/run/d ARKNAS_ARRAY_HASTY=1 setsid /run/script.test -test.run TestHastyStatus -test.v </dev/null 2>&1 | tail -20", timeout=1500)
    print(out)
    check("--- PASS: TestHastyStatus" in out, "reading the status never makes a check or rebuild do nothing")
    v.kill(); finish()
spoil = next((a for a in sys.argv[1:] if a.startswith("spoil-")), None)
if spoil:  # one per start, because the system is damaged afterwards
    v.ssh("chmod +x /run/script.test; mkdir -p /run/w /run/d; mount -t tmpfs -o size=1G none /run/d; modprobe loop; cd /run/w && "
          f"(ARKNAS_ARRAY_TEST=/run/d ARKNAS_ARRAY_SPOIL={spoil} setsid /run/script.test -test.run TestSpoil </dev/null &) > /dev/ttyS0 2>&1")
    for _ in range(90):
        if any(x in v.console() for x in ("RESULT", "Kernel panic", "goroutine 1 ")):
            break
        time.sleep(1)
    time.sleep(3)
    out = v.console()
    print("\n".join(l for l in out.splitlines() if "RESULT" in l or "panic" in l or "BUG" in l or "fatal error" in l or "fault" in l))
    check(any(x in out for x in (f"RESULT {spoil} before=true after=false", "Kernel panic", "fatal error")), "trusting parity with one parity disk damages the system, as the simulation says")
    v.kill(); finish()
routine = next((a[8:] for a in sys.argv[1:] if a.startswith("routine=")), None)
if routine:  # the driver times its parity routines when it loads and keeps the fastest
    got = v.ssh("for i in $(seq 300); do modprobe -r md-nonraid nonraid6_pq; dmesg -C; modprobe nonraid6_pq; "
                f"dmesg | grep -q 'using algorithm {routine} gen' && break; done; dmesg | grep 'using algorithm'", timeout=1500)
    check(f"algorithm {routine} gen" in got, "parity routine: " + got)
if "crash" in sys.argv:
    sys.argv.append("only=new-single$")
only = next((a for a in sys.argv[1:] if a.startswith("only=")), "only=")[5:]
times = next((a[6:] for a in sys.argv[1:] if a.startswith("times=")), "1")  # repeats, to find results that vary
v.ssh("chmod +x /run/script.test; mkdir -p /run/w/testdata /run/d; mount -t tmpfs -o size=3G none /run/d; modprobe loop dm-delay; dmesg -C; "
      "touch /run/arrays.log; (tail -f /run/arrays.log | grep --line-buffered RUN > /dev/ttyS0 &) >/dev/null 2>&1; "
      f"cd /run/w && ARKNAS_ARRAY_TEST=/run/d ARKNAS_ARRAY_RANDOM={count} setsid /run/script.test -test.run 'TestReal/{only}' -test.v -test.count={times} -test.timeout 5h -update > /run/arrays.log 2>&1 </dev/null; echo \"exit $?\" >> /run/arrays.log", timeout=18000)
if "crash" in sys.argv:
    print(v.ssh("grep -A25 differs /run/arrays.log | head -150; grep -- '--- ' /run/arrays.log"))
    v.ssh("cd /run/w && (ARKNAS_ARRAY_TEST=/run/d ARKNAS_ARRAY_CRASH=1 setsid /run/script.test -test.run TestCrash -test.v </dev/null &) > /dev/ttyS0 2>&1")
    check(v.wait_console("Kernel panic", 90), "missing disk, then stop, then start: the real driver crashes, as the simulation says")
    v.kill(); finish()
r = v.ssh("grep -v '^=== \\|--- PASS' /run/arrays.log | head -c 14000; echo; grep -c -- '    --- PASS' /run/arrays.log; grep -c -- '    --- FAIL' /run/arrays.log; tail -1 /run/arrays.log")
print(r)
if "log" in sys.argv:
    print(v.ssh("dmesg | grep -v 'import\\|running\\|stopping' | tail -400"))
check(r.endswith("exit 0"), "the simulation matches the real driver")
k = v.ssh("dmesg | grep -iE 'BUG|Oops|WARNING|Call Trace|stuck|hung' | head")
check(k == "", "no kernel faults " + k)
if "record" in sys.argv:
    with open("/rec/transcripts.tar", "wb") as f:
        subprocess.run(["ssh", "-i", KEY, "-p", "2222", "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-o", "LogLevel=ERROR", "root@127.0.0.1", "tar -C /run/w/testdata -cf - ."], stdout=f, check=True)
v.off()
finish()
