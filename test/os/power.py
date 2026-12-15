"""Records every write to the stick while settings change and an update installs,
then replays them and cuts the power at many points."""
import sys, time, glob
sys.path.insert(0, "/t")
from vm import *

stick = new_stick("/out/arknas/arknas-stick.img", W + "/power.img")
parts = sys.argv[1:] or ["replay", "plug"]
if "replay" in parts:
    sh(f"cp --sparse=always {stick} {W}/before.img; rm -f {W}/writes.log; truncate -s 8G {W}/writes.log")
    v = VM(stick, name="power", log_writes=W + "/writes.log")
    if not check(v.up(900), "starts with every write recorded"):
        print(open(f"{W}/power.err").read(), v.console()[-3000:]); v.kill(); finish()
    v.put(glob.glob("/out/good/*.update")[0], "/run/u", 1800)
    v.ssh("""cat > /run/change.sh <<'X'
    for i in $(seq 1 100000); do printf 'counter=%d\\n' $i > /etc/arknas/counter; head -c $((RANDOM*8)) /dev/urandom > /etc/arknas/padding; arknas-system settings save >/dev/null; done
    X
    nohup bash /run/change.sh >/dev/null 2>&1 &""")
    time.sleep(240)
    print(v.ssh("arknas-system update install /run/u", timeout=3000))
    time.sleep(60)
    v.ssh("pkill -f change.sh; sleep 3; systemctl reboot"); time.sleep(30); v.up(900)
    v.ssh("nohup bash -c 'i=$(head -1 /etc/arknas/counter | cut -d= -f2); while :; do i=$((i+1)); echo counter=$i > /etc/arknas/counter; arknas-system settings save; done' >/dev/null 2>&1 &")
    for _ in range(40):
        if "good copy b" in v.ssh("arknas-system status"): break
        time.sleep(5)
    check("good copy b" in v.ssh("arknas-system status"), "the new version confirms itself while being recorded")
    time.sleep(30)
    print(v.ssh("arknas-system status; head -1 /etc/arknas/counter"))
    v.qmp("quit"); v.p.wait()
    r = subprocess.run(["/out/cutcheck", W + "/before.img", W + "/writes.log", "600", "7"], text=True, capture_output=True)
    print(r.stdout + r.stderr)
    check(r.returncode == 0, "simulated power cuts")

if "plug" in parts:
    # The same thing for real: pull the plug at random moments and start again.
    import random
    rnd = random.Random(3); last = 0; good = 0; N = 6
    for i in range(N):
        v = VM(stick, name=f"plug{i}")
        if not v.up(900):
            print(v.console()[-2000:]); v.kill(); break
        n = int((v.ssh("cat /etc/arknas/counter 2>/dev/null") or "=0").split("=")[1])
        if n < last:
            print(f"      went back from {last} to {n}"); v.kill(); break
        good += 1
        last = n
        v.ssh(f"nohup sh -c 'i={n}; while :; do i=$((i+1)); printf \"counter=%d\\n\" $i > /etc/arknas/counter; arknas-system settings save >/dev/null && echo $i > /run/saved; done' >/dev/null 2>&1 &")
        time.sleep(3 + rnd.random() * 15)
        last = int(v.ssh("cat /run/saved 2>/dev/null") or last)
        v.kill()
    check(good == N, f"{good} of {N} starts after the plug was pulled, newest saved setting always kept ({last})")
finish()
