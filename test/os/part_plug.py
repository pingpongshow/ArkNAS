# Checks of packages, scripts and Python. storage.py reads this file, so it has all of its helpers.

def pack_(p, b, of, f, spoil=False):
    """Sends a package as the page does it. Returns the state and the answer."""
    import http.client, ssl
    c = ssl.create_default_context(); c.check_hostname = False; c.verify_mode = ssl.CERT_NONE
    k = http.client.HTTPSConnection("127.0.0.1", p.v.port + 100, context=c, timeout=240); d = open(f, "rb").read(); d = d[:-9] + b"X" + d[-8:] if spoil else d
    k.request("POST", "/api/v1/packages/" + of, d, {"Sec-Fetch-Site": "same-origin", "Cookie": "; ".join(f"{x.name}={x.value}" for x in b.jar)})
    r = k.getresponse(); t = r.read()
    return r.status, json.loads(t or b"null")


def reach_(b, v, lap, until, sees, ip, on):
    """In the part "tail", while another device is connected: what it may reach, testing, and files that are sent."""
    laptop = next(x for x in b("GET", "/tailscale")[1]["devices"] if x["name"] == "laptop")
    s, r = b("POST", "/tailscale/test", {"ip": laptop["ip"]}, 60); check(s == 200 and r["reached"] and r["direct"], f"the test of a connection says that it's direct {s} {r}")
    s, r = b("PUT", "/tailscale", {**on, "closed": ["pages"]}); ok = poll(lambda: not sees(ip)["server"], 30, 3); r = sees(ip); check(s == 200 and ok and r["container"], f"the pages can be closed for it, and containers stay {s} {r}")
    s, r = b("PUT", "/tailscale", {**on, "closed": ["nonsense"]}); check(s >= 400, f"only what there is can be closed {s} {r}")
    s, r = b("PUT", "/tailscale", {**on, "closed": [], "files": "/mnt/user/nothere/received"}); check(poll(lambda: "no share called nothere" in str(b("GET", "/tailscale")[1].get("notes")), 30, 2), "a folder in a share that isn't there is refused with the reason"); s, r = b("PUT", "/tailscale", {**on, "closed": [], "files": "/mnt/cache/received"}); check(s == 200 and poll(lambda: sees(ip)["server"], 30, 3), f"and they can be opened again {s} {r if s != 200 else ''}")
    v("head -c 300000 /dev/urandom > /run/sent.bin"); time.sleep(5); r = lap(f"file cp /run/sent.bin {ip}:")
    check(poll(lambda: v("cmp /run/sent.bin /mnt/cache/received/sent.bin 2>&1; echo $?") == "0", 60, 2), f"a file that is sent arrives in the folder {r} {v('ls -la /mnt/cache /mnt/cache/received 2>&1; ls -laR /run/arknas/tailscale | head -40; journalctl -b -u arknas-tailscale -o cat | tail -5')} {b('GET', '/tailscale')[1].get('notes')}")
    s, r = b("PUT", "/tailscale", {**on, "ssh": True}); check(s == 403 and r.get("code") == "password", f"signing in to SSH by it needs one's own password {s} {r}")
    b("PUT", "/tailscale", on); check(poll(lambda: sees(ip)["server"], 30, 3), "with the first settings it's as before")


def added():
    """Tailscale as a package: only signed ones, kept on the stick, there without storage, replaced, and removed without a trace."""
    p, v, b, pw = start_("added", [("DRIVEA", 900)]); good = sorted(glob.glob(OUT + "/packages/tailscale-*.pkg"))[-1]; also = OUT + "/fakepkg/tailscale-also.pkg"
    sign = lambda: poll(lambda: b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200, 90, 2)
    see = lambda: b("GET", "/packages/tailscale")[1]; tail = lambda: b("GET", "/tailscale")[1]; runs = lambda: v("pgrep -a '[t]ailscaled'")
    check(see()["state"] == "none" and tail()["state"] == "missing" and not b("GET", "/auth")[1].get("tailscale") and not v("find / -xdev -name 'tailscaled*' -type f 2>/dev/null"), f"a new system has nothing of it {see()['state']} {tail()['state']}")
    s, r = pack_(p, b, "tailscale", good, True); check(s >= 400 and see()["state"] == "none", f"a damaged one is refused {s} {r}")
    s, r = pack_(p, b, "nvidia", good); check(s >= 400 and b("GET", "/packages/nvidia")[1]["state"] == "none", f"and one that is for something else {s} {r}")
    s, r = pack_(p, b, "tailscale", good); check(s == 200 and r["state"] == "loaded" and b("GET", "/auth")[1].get("tailscale") and tail()["state"] == "off", f"a good one is there at once {s} {r}")
    n = r["package"]["version"]; r = v("tailscale version 2>&1 | head -1 || true"); check(n in r, f"its program works in the terminal {r}")
    on = {"on": True, "server": "http://10.0.2.2:9", "networks": [], "exit": False, "accept": False, "names": False, "ssh": False, "closed": ["shares", "ssh"], "port": 41999}
    s, r = b("PUT", "/tailscale", on); check(s == 200 and poll(lambda: "--port=41999" in runs(), 40, 2), f"it runs with the port that was chosen {s} {runs()}")
    r = poll(lambda: v("nft list ruleset | grep tailscale0"), 30, 2) or v("nft list ruleset | head -40"); check("22" in r and "445" in r, f"what was closed for it is closed {r}")
    for x, w in (({"networks": ["nonsense"]}, "a network"), ({"port": 80}, "a port"), ({"files": "/etc"}, "a folder")):
        s, r = b("PUT", "/tailscale", {**on, **x}); check(s >= 400, f"{w} that can't be used is refused {s} {r}")
    must(p.do("settings set --autostart no")); v("sync"); p.v.kill(); p.on(); b = Browser(p); sign()
    check(p.look()["state"] != "started" and poll(lambda: see()["state"] == "loaded" and "--port=41999" in runs(), 90, 2), f"after a power cut it runs from the stick, though the array is stopped {p.look()['state']} {see()} {runs()}")
    if os.path.exists(also):
        s, r = pack_(p, b, "tailscale", also); check(s == 200 and r["package"]["version"] == "999.0.0", f"another version takes its place {s} {r}")
        b("POST", "/tailscale/restart"); check(poll(lambda: see().get("loaded") == "999.0.0" and runs(), 60, 2), f"and is used after the restart of Tailscale {see()} {runs()}")
        v("sync"); p.v.kill(); p.on(); b = Browser(p); sign(); check(poll(lambda: see().get("loaded") == "999.0.0" and runs(), 90, 2), f"and after a power cut {see()}")
    s, r = b("POST", "/tailscale/forget"); check(s == 200 and poll(lambda: not runs(), 40, 2) and tail()["state"] == "off" and not v("ls /etc/arknas/tailscale/state 2>/dev/null"), f"everything can be forgotten {s} {tail()}")
    s, r = b("DELETE", "/packages/tailscale"); check(s == 200 and r["state"] == "none" and tail()["state"] == "missing" and not v("mount | grep extra/tailscale; ip link show tailscale0 2>/dev/null; nft list ruleset | grep tailscale0"), f"removed, nothing of it is left {s} {r}")
    v("sync"); p.v.kill(); p.on(); b = Browser(p); sign(); check(see()["state"] == "none", f"and it doesn't come back {see()['state']}")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def python():
    """More about scripts: their runs, logs, plans for closing and for the first time, mistakes, earlier texts. And Python."""
    p, v, b, pw = start_("python", [("DRIVEA", 2500)]); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs")); b("PUT", "/shares/system", {"name": "system", "placement": {"primary": "pool:cache"}})
    put = lambda **k: b("PUT", "/scripts", {"was": k.pop("was", ""), "script": {"when": "hand", "storage": False, "tell": False, **k}, "own_password": pw}); get = lambda i: b("GET", "/scripts/" + i)[1]
    def run(i, seconds=60):
        n = (get(i).get("last") or {}).get("number", 0); s, r = b("POST", f"/scripts/{i}/start")
        poll(lambda: not get(i)["running"] and (get(i).get("last") or {}).get("number", 0) > n, seconds); return s, r
    s, r = b("PUT", "/scripts", {"script": {"name": "x", "when": "hand", "text": "echo"}}); check(s == 403 and r["code"] == "password", f"without a password it's asked for {s} {r}")
    s, r = b("POST", "/scripts/check", {"text": "#!/bin/bash\necho a\nif true; then\necho b\ntouch /run/checked\n"}); check(s == 200 and r["kind"] == "shell" and r["faults"] and not v("ls /run/checked 2>/dev/null"), f"a mistake in shell is found, and nothing is run {r}")
    s, r = b("POST", "/scripts/check", {"text": "#!/usr/bin/env python3\nimport os\nprint('a'\nopen('/run/checked', 'w')\n"}); check(s == 200 and r["kind"] == "python" and r["faults"][0]["line"] in (3, 4) and not v("ls /run/checked 2>/dev/null"), f"and one in Python {r}")
    s, r = b("POST", "/scripts/check", {"text": "#!/usr/bin/env python3\nprint('a')\n"}); check(s == 200 and not r["faults"], f"a good one has none {r}")
    s, x = put(name="Runs", text="#!/bin/bash\necho one\n"); i = x["id"]; [run(i) for _ in range(12)]; x = get(i); check(len(x["runs"]) == 10 and x["runs"][0]["number"] == 12, f"the last ten runs are kept {x['runs']}")
    s, x = put(was=i, name="Runs", text="#!/bin/bash\necho two; exit 3\n"); run(i); l = b("GET", f"/scripts/{i}/runs/0/log")[1]; l2 = b("GET", f"/scripts/{i}/runs/12/log")[1]; check("two" in l and "one" not in l and "one" in l2 and "two" not in l2, f"each run has a log of its own {l!r} {l2!r}")
    s, r = b("GET", f"/scripts/{i}/copies"); check(s == 200 and len(r) == 1 and "echo one" in r[0]["text"], f"the earlier text is there {r}")
    s, _ = b("DELETE", f"/scripts/{i}/runs/12"); x = get(i); s2, _ = b("DELETE", f"/scripts/{i}/runs/0"); check(s == s2 == 200 and 12 not in [y["number"] for y in x["runs"]] and not get(i).get("runs"), f"one can be deleted, and all {s} {s2}")
    s, x = put(was=i, name="Runs", tell=True, text="#!/bin/bash\nexit 3\n"); run(i); check(poll(lambda: "Runs has failed" in json.dumps(b("GET", "/notices")[1]), 240, 3), "a notice says when one fails, if that's wanted")
    s, x = put(name="Once", when="first", text="echo x >> /run/once"); s2, y = put(name="Bye", when="close", limit=5, storage=False, text="#!/bin/bash\nls /mnt/cache > /run/bye; echo x >> /run/byes; sleep 100\n"); check(s == s2 == 200, f"plans for the first time and for the end {s} {s2} {y}")
    t = time.time(); r = p.do("pool close cache"); t = time.time() - t; check(not r and v("cat /run/byes") == "x" and "system" in v("cat /run/bye") and 4 < t < 60, f"one runs before storage is closed, which waits as long as was said ({t:.0f} s) {r} {v('cat /run/bye /run/byes')}")
    must(p.do("pool open cache")); time.sleep(25); must(p.do("pool close cache")); must(p.do("pool open cache")); time.sleep(25); r = v("cat /run/byes; ls /run/once 2>/dev/null").split(); check(r == ["x", "x"], f"the other waits for the next start of the server {r}")
    v("sync"); p.v.kill(); p.on(); b = Browser(p); poll(lambda: b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200, 90, 2); r = poll(lambda: v("cat /run/once 2>/dev/null").strip(), 90, 3); must(p.do("pool close cache")); must(p.do("pool open cache")); time.sleep(25); check(r == "x" and v("cat /run/once").strip() == "x", f"and then runs once {r}")
    s, r = b("PUT", f"/scripts/{y['id']}/plan", {"when": "hand", "off": False}); check(s == 200 and get(y["id"])["when"] == "hand" and "sleep 100" in get(y["id"])["text"], f"a plan can be changed alone {s} {r}"); s, r = b("PUT", f"/scripts/{y['id']}/plan", {"when": "nonsense", "off": False}); check(s >= 400, f"but not to nonsense {s}")
    # Python
    s, r = b("GET", "/python"); check(s == 200 and r["version"].startswith("3.") and r["tool"], f"Python is there with its tools {r}")
    r = v("cd /mnt/cache && python3 -m venv try 2>&1 && try/bin/pip --version 2>&1; rm -rf /mnt/cache/try"); check(r.startswith("pip "), f"folders for libraries can be made without the internet {r}")
    s, x = put(name="Snake", text="#!/usr/bin/env python3\nimport sys\nprint(sys.version_info.major, flush=True)\n"); run(x["id"]); l = b("GET", f"/scripts/{x['id']}/runs/0/log")[1]; check(x["kind"] == "python" and str(l).strip().endswith("3"), f"a script in Python runs {l!r}")
    s, r = b("PUT", "/python/sets", {"name": "broken", "libraries": ["arknas-there-is-no-such-thing"], "own_password": pw}); sets = lambda: {z["id"]: z for z in b("GET", "/python")[1]["sets"]}
    check(s == 200 and poll(lambda: sets().get("broken", {}).get("state") == "failed", 300, 5), f"a library that can't be had is told {s} {sets()}"); s, x = put(name="Needs it", set="broken", text="#!/usr/bin/env python3\nprint('ran')\n"); s2, r = b("POST", f"/scripts/{x['id']}/start"); check(s == 200 and s2 >= 400, f"and its scripts don't start {s} {s2} {r}")
    s, r = b("DELETE", "/python/sets/broken"); check(s >= 400, f"a set that is used stays {s} {r}"); b("DELETE", "/scripts/" + x["id"]); s, r = b("DELETE", "/python/sets/broken"); check(s == 200 and not sets() and poll(lambda: not v("ls -A /mnt/user/system/python 2>/dev/null"), 60, 3), f"and goes with its folder after that {s} {r} {v('ls -laR /mnt/user/system/python | head -20')}")
    s, r = b("PUT", "/python/sets", {"name": "bad", "libraries": ["--index-url=http://10.0.2.2/"], "own_password": pw}); check(s >= 400, f"a library can't be an option {s} {r}")
    must(p.do("pool close cache")); r = v("systemctl --failed --no-legend | grep -v arknas-script; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()
