"""Display, Notifications, Language, and Date and time, on an emulated PC. mine() is called by storage.py."""
import re, time
from vm import *


def mine(PC, Browser):
    """The clock can be looked at and set, messages go where each kind should, and the language is kept once for all."""
    import http.server, json, socket, struct, threading
    p = PC("03", "mine", [("DRIVEA", 2000)]); p.on(); v = lambda c, t=60: p.v.ssh(c, timeout=t); b = Browser(p)
    b("POST", "/auth/setup", {"name": "annabella", "password": "long enough"})

    # ---- the clock
    ahead = 100.0  # this time server's clock is so many seconds before ours
    u = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); u.bind(("127.0.0.1", p.v.port + 301))
    def ntp():
        while True:
            q, who = u.recvfrom(100); t = time.time() + ahead + 2208988800; s = struct.pack(">II", int(t), int(t % 1 * 2**32))
            u.sendto(struct.pack(">BBbb", 0x24, 2, 6, -20) + bytes(8) + b"\x7f\x7f\x01\x01" + s + q[40:48] + s + s, who)
    threading.Thread(target=ntp, daemon=True).start(); server = f"10.0.2.2:{p.v.port + 301}"
    s, r = b("GET", "/system/clock"); check(s == 200 and not r["by_hand"] and r["usual_servers"] and (r["right"] or r.get("why")), f"how the clock is {s} {r}")
    s, r = b("POST", "/system/clock/try", {"server": server}); check(s == 200 and r["good"] and -103 < r["off_ms"] / 1000 < -97, f"a time server is tried, and nothing changes {s} {r}")
    s, r = b("POST", "/system/clock/try", {"server": "10.0.2.2:9"}); check(s == 200 and not r["good"] and r["why"], f"one that isn't there {r}")
    s, r = b("POST", "/system/clock/try", {"server": "a b;c"}); check(s == 400, f"no address {s} {r}")
    s, r = b("PUT", "/system/clock", {"time": "2027-03-04T05:06:07Z"}); check(s == 409, f"the clock isn't set by hand while servers set it {s} {r}")
    s, r = b("PUT", "/system/settings", {"clock_by_hand": True, "time_zone": "America/New_York"}); check(s == 200 and r["clock_by_hand"] and "inactive" in v("systemctl is-active systemd-timesyncd"), f"by hand {s} {r}")
    s, r = b("PUT", "/system/clock", {"time": "1999-01-01T00:00:00Z"}); check(s == 400, f"an impossible year {s} {r}")
    # Not far ahead, as sign-ins and certificates go by this clock too.
    want = int(v("date +%s")) + 600; s, r = b("PUT", "/system/clock", {"time": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(want))})
    hw = int(v("date -u -d \"$(cat /sys/class/rtc/rtc0/date) $(cat /sys/class/rtc/rtc0/time)\" +%s")); check(s == 200 and abs(int(v("date +%s")) - want) < 20 and abs(hw - want) < 20, f"the clock is set, also the computer's own {s} {r} {hw - want}")
    check("America/New_York" in v("readlink /etc/localtime"), "the zone"); p.v.ssh("systemctl restart arknas-manager"); time.sleep(5)
    check("inactive" in v("systemctl is-active systemd-timesyncd"), "by hand stays so"); s, r = b("PUT", "/system/settings", {"clock_by_hand": False, "time_servers": []}); check(s == 200 and v("systemctl is-active systemd-timesyncd").strip() == "active", f"servers again {s}")

    # ---- messages
    to = f"http://10.0.2.2:{p.v.port + 300}"; got = []
    class H(http.server.BaseHTTPRequestHandler):
        def do_POST(s): got.append((s.path, json.loads(s.rfile.read(int(s.headers["Content-Length"]))))); s.send_response(200); s.end_headers()
        def log_message(s, *a): pass
    h = http.server.HTTPServer(("127.0.0.1", p.v.port + 300), H); threading.Thread(target=h.serve_forever, daemon=True).start()
    ways = [{"name": n, "kind": "webhook", "on": True, "takes": t, "url": f"{to}/{n}"} for n, t in (("bad", ["urgent", "warning"]), ("report", ["report"]), ("none", []))] + [{"name": "bark", "kind": "bark", "on": True, "takes": ["warning"], "url": to, "secret": "device1"}]
    s, r = b("PUT", "/notices/settings", {"ways": ways, "only_titles": True}); check(s == 200 and r["tell_solved"] and r["pop_ups"]["seconds"] and r["ways"][2]["takes"] == [], f"ways for kinds of messages; the rest stays {s} {r}")
    s, r = b("PUT", "/notices/settings", {"quiet": {"on": True, "from": "10:00", "to": "10:00"}}); check(s >= 400, f"quiet hours without an end {s}")
    s, r = b("POST", "/notices/test", {**ways[3], "secret": ""}); check(s == 200 and got[-1][0] == "/push" and got[-1][1]["device_key"] == "device1", f"a test by Bark with the saved key {s} {r} {got}"); got.clear()
    s, r = b("POST", "/notices/telegram", {"name": "x", "kind": "telegram"}); check(s in (400, 409), f"no chat without a token {s} {r}")
    def wait(n, seconds=300):
        for _ in range(seconds // 3):
            if len(got) >= n: break
            time.sleep(3)
        return got
    v("systemd-run --unit=broken-thing false"); wait(2); check(sorted(g[0] for g in got) == ["/bad", "/push"] and not got[0][1].get("text"), f"a warning goes where warnings go, with its title only {got}"); got.clear()
    now = int(v("date +%-H")) * 60 + int(v("date +%-M")); hm = lambda m: f"{m // 60 % 24:02d}:{m % 60:02d}"
    b("PUT", "/notices/settings", {"quiet": {"on": True, "from": hm(now - 5), "to": hm(now + 6)}, "report": {"every": "daily", "at": hm(now + 3)}}); v("systemctl reset-failed broken-thing; systemd-run --unit=other-thing false")
    time.sleep(200); check(not got, f"nothing is sent in quiet hours {got}"); wait(3, 400); r = [g[1] for g in got if g[0] == "/report"]; check(len(r) == 1 and "has failed" in r[0]["text"] and "/bad" in [g[0] for g in got], f"what waited follows, and the report comes once {got}"); h.shutdown()
    s, n = b("GET", "/notices"); check(s == 200 and n["sent"].get("bad") and any(x.get("sort") == "report" for x in n["notices"]), f"when each way last worked {s} {n['sent']}")

    # ---- the language and how things look
    c = Browser(p); s, r = b("PUT", "/auth/look/common", {"language": "de", "clock": "24"}); s2, r2 = c("GET", "/auth/look"); check(s == 200 and s2 == 200 and r2["everybody"] == {"language": "de", "clock": "24"}, f"the server's language, also for the page to sign in {r} {r2}")
    s, r = b("PUT", "/auth/look", {**r, "language": "fr", "gauge": "after", "wwn": True, "users_in": "settings"}); check(s == 200 and r["language"] == "fr" and r["everybody"]["language"] == "de", f"and one's own above it {s} {r}")
    s, r = b("GET", "/drives"); check(s == 200 and r, f"drives {s}"); p.v.ssh("systemctl restart arknas-manager"); time.sleep(5); s, r = b("GET", "/auth/look"); check(r["language"] == "fr" and r["everybody"]["clock"] == "24", f"both are kept {r}"); p.v.off()
