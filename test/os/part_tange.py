"""Check-ins with TangE, and the lock when it's silent. Tang itself is Debian's tangd. This file
answers the check-ins, as docs/heartbeat.md of TangE says.

Run: run.sh storage-tange."""
import hashlib, hmac, http.server, json, os, secrets, subprocess, threading, time, urllib.request
from vm import *

def must(r):
    if r: raise RuntimeError(r)


FAULTS = "dmesg | grep -vE 'WARNING: (Pool .* (has encountered|has been|was suspended)|See https://kernel.org/doc/html/latest/admin-guide/hw-vuln/)' | grep -E 'BUG:|kernel BUG|Oops|WARNING:|Call Trace|stuck for|hung task|read-only block' | head"
ID, PHRASE = "abcd2345", "correct horse battery"


class TangE:
    """on: it answers. approved: it helps to unlock."""
    def __init__(self, port):
        self.on = self.approved = True; self.secret = secrets.token_bytes(32); self.nonce = ""; self.beats = []; self.port = port
        d = W + "/tange"; sh(f"rm -rf {d}; mkdir -p {d}; jose jwk gen -i '{{\"alg\":\"ES512\"}}' -o {d}/sig.jwk; jose jwk gen -i '{{\"alg\":\"ECMR\"}}' -o {d}/exc.jwk")
        self.print = sh(f"jose jwk thp -a S256 -i {d}/sig.jwk").strip()
        self.tang = subprocess.Popen(["/usr/libexec/tangd", "-p", str(port + 100), "-l", d], stderr=subprocess.DEVNULL)
        me = self

        class Answer(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_): pass

            def say(self, code, b=b"{}"):
                self.send_response(code); self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b)

            def do_GET(self): self.go(None)
            def do_POST(self): self.go(self.rfile.read(int(self.headers.get("Content-Length", 0))))

            def go(self, body):
                if not me.on: self.close_connection = True; return
                path = self.path.removeprefix("/s/" + ID)
                if path == self.path: return self.say(404)
                if path == "/hello": me.nonce = secrets.token_hex(24); return self.say(200, json.dumps({"nonce": me.nonce}).encode())
                if path == "/beat":
                    x, n, me.nonce = json.loads(body), me.nonce, ""
                    if x["nonce"] != n or x["mac"] != me.mac("tange-here-1", ID, n, x["mine"]): return self.say(403)
                    me.beats.append(time.time()); state = "open" if me.approved else "closed"
                    return self.say(200, json.dumps({"state": state, "mac": me.mac("tange-ok-1", ID, n, x["mine"], state)}).encode())
                if not me.approved: return self.say(403)
                try:
                    r = urllib.request.urlopen(urllib.request.Request(f"http://127.0.0.1:{me.port + 100}{path}", data=body, headers={"Content-Type": "application/jose+json"}), timeout=10); self.say(200, r.read())
                except Exception: self.say(500)
        self.web = http.server.ThreadingHTTPServer(("0.0.0.0", port), Answer); threading.Thread(target=self.web.serve_forever, daemon=True).start()

    def mac(self, *lines): return hmac.new(self.secret, "\n".join(lines).encode(), hashlib.sha256).hexdigest()


def tange(PC, Browser):
    g = TangE(7600 + int(os.environ.get("ARKNAS_PORT", "2222")) % 10)
    p = PC("03", "tange", [(f"DRIVE{x}", 600) for x in "AB"]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); b = Browser(p)
    v(f"printf '{PHRASE}' > /run/key"); sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar")
    must(p.do("settings set --check off")); must(p.do("array import --from /run/config")); must(p.do("array start"))
    must(p.do("pool create tank --disk DRIVEA --erase DRIVEA --disk DRIVEB --erase DRIVEB --fs btrfs --encrypt --key-file /run/key"))
    disk = sorted(s["name"] for s in p.look()["slots"] if s["name"].startswith("disk") and s.get("mounted"))[0]; at1 = "/mnt/" + disk.replace(" ", "")  # one of the array too
    must(p.do(f"disk encrypt {disk} --key-file /run/key"))
    for _ in range(120):
        time.sleep(3)
        a = p.ready(); s = next(s for s in a["slots"] if s["name"] == disk)
        if all(j.get("ended") for j in a.get("jobs", [])) and s.get("encrypted") and s.get("mounted"): break
    check(s.get("encrypted") and s.get("mounted"), f"{disk} is encrypted")
    v(f"for d in /mnt/tank {at1}; do head -c 1000000 /dev/urandom > $d/f; done; sha256sum /mnt/tank/f {at1}/f > /etc/arknas/sums; sync")
    s, r = b("POST", "/auth/setup", {"name": "anna", "password": "long enough"}); check(s == 200, f"the first administrator {s} {r}")
    right = lambda: v("sha256sum -c --quiet /etc/arknas/sums 2>&1 | tail -3 && echo right") == "right"
    keys = lambda: json.loads(v("arknas key list --json")); way = lambda: keys()["ways"][0]["check_in"]; boot = lambda: v("cat /proc/sys/kernel/random/boot_id")
    at = f"http://10.0.2.2:{g.port}/s/{ID}"

    def until(f, seconds, step=3):
        end = time.time() + seconds
        while time.time() < end:
            try:
                if f(): return True
            except Exception: pass
            time.sleep(step)
        return False

    # As on the page: ask for the fingerprint, confirm it, and give the secret.
    s, r = b("POST", "/unlock/helper", {"url": at}); check(s == 200 and r["fingerprint"] == g.print, f"the page shows its fingerprint {s} {r}")
    new = {"name": "tange", "url": at, "fingerprint": g.print, "key": PHRASE, "again": PHRASE}
    s, r = b("POST", "/unlock/ways", new); check(s >= 400 and "heartbeat secret" in str(r), f"it needs the secret {s} {r}")
    s, r = b("POST", "/unlock/ways", {**new, "secret": "0" * 64}); check(s >= 400 and "check-in" in str(r) and not keys()["ways"], f"a wrong secret is refused, and nothing is saved {s} {r}")
    s, r = b("POST", "/unlock/ways", {**new, "secret": g.secret.hex()}); check(s == 200 and r["ways"][0]["check_in"]["lock"] == 0, f"it's set up, and never locks {s} {r}")
    n = len(g.beats); check(until(lambda: len(g.beats) >= n + 3, 200), f"it checks in every minute {[round(y - x) for x, y in zip(g.beats, g.beats[1:])]}")
    check(way()["state"] == "open", f"and knows that TangE answers {way()}")
    key = g.secret.hex(); f = v("cat /etc/arknas/*.toml; journalctl -b; arknas diagnostics", 300); r = v(f"find /run/arknas /etc/arknas -path '*/lower' -prune -o -type f -size -9M -print0 | xargs -0 grep -li {key}"); check(key not in f.lower() and len(f) > 5000 and not r, f"the secret is in no file, log or report {r}")

    # TangE restarted: it's an answer, but people have to approve.
    g.approved = False; check(until(lambda: way()["state"] == "closed", 90), f"it knows that TangE waits for approval {way()}")
    n = len(g.beats); v("sync"); p.v.kill(); p.on(); time.sleep(45); w = keys(); check(len(w["waiting"]) == 2 and not right() and len(g.beats) == n, f"after a power cut everything is locked, and it can't check in {w}")
    g.approved = True; check(until(lambda: not keys()["waiting"] and right(), 120), "once approved, everything opens"); check(until(lambda: len(g.beats) > n, 150), "and the check-ins go on")
    v("systemctl restart arknas-storage"); p.ready(); n = len(g.beats); check(until(lambda: len(g.beats) > n and way()["state"] == "open", 200) and right(), f"the service was restarted, and it still checks in {keys()}")

    # The lock. The shortest time on the page is 10 minutes, so the test makes it one.
    s, r = b("PUT", "/unlock/ways/tange/lock", {"minutes": 5}); check(s >= 400, f"5 minutes are refused {s} {r}")
    s, r = b("PUT", "/unlock/ways/tange/lock", {"minutes": 10, "anyway": False}); check(s == 200 and r["ways"][0]["check_in"]["lock"] == 10, f"10 are saved {s} {r}")
    r = v("arknas key lock tange never && arknas key lock tange 10"); check("after 10 minutes" in r, "also on the command line " + r[-300:])
    v("sed -i 's/lock_after = 10/lock_after = 1/' /etc/arknas/unlock.toml; systemctl restart arknas-storage"); p.ready(); n = len(g.beats); check(until(lambda: len(g.beats) > n and way()["lock"] == 1 and way()["state"] == "open", 200), f"one minute, for the test {way()}")
    one = boot(); v("systemctl show -p ExecMainStatus arknas-storage"); g.on = False; t = time.time()
    check(until(lambda: way().get("lock_at"), 150), f"it says when it locks {way()}")
    time.sleep(max(0, t + 200 - time.time())); check(boot() == one and right(), "a few lost check-ins aren't enough")
    check(until(lambda: len(boot()) == 36 and boot() != one, 700, 5), "then the server restarts"); p.v.up(600); p.ready(); two = boot()
    w = keys(); check(len(w["waiting"]) == 2 and not right(), f"and its storage is locked {w}")
    j = v("journalctl -b -u arknas-storage | grep waiting"); check("nothing was heard from TangE" in j, "people are told why " + j[-400:])
    j = v("arknas array journal")  # the check after the power cut above is in it too
    last = j.rpartition("begin array stop")[2]; check("begin array start" in last and "begin parity check" not in last, "it was a clean stop " + last[-500:])
    # Opened by hand while TangE is still away: that may not lock it again.
    r = v(f"printf '{PHRASE}\\n' | arknas key open --passphrase 2>&1"); check(until(lambda: right(), 60), "the passphrase opens it " + r[-200:])
    time.sleep(420); check(boot() == two and right(), "and it stays open without TangE"); check("locked =" not in v("cat /etc/arknas/unlock.toml"), "the reason is gone")
    g.on = True; n = len(g.beats); check(until(lambda: len(g.beats) > n and way()["state"] == "open", 300), f"TangE is back {way()}")
    s, r = b("DELETE", "/unlock/ways/tange"); time.sleep(5); n = len(g.beats); time.sleep(70); check(len(g.beats) == n and not keys()["ways"], "removed, it's silent")
    k = v(FAULTS + "; systemctl --failed --no-legend"); check(not k.strip(), f"nothing failed {k}"); p.v.off(); g.web.shutdown(); g.tang.kill()
