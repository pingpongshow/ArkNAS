"""Only one management service: words it doesn't know don't start it, and neither does calling it
again. The first one keeps its socket, and the pages work with many requests at once.

Run: run.sh storage-alone."""
import time
from vm import *

SOCK = "/run/arknas/manager/manager.sock"


def alone(PC, Browser):
    p = PC("03", "alone"); p.on(); v = lambda c, t=60: p.v.ssh(c, timeout=t); b = Browser(p)
    s, r = b("POST", "/auth/setup", {"name": "anna", "password": "long enough"}); check(s == 200, f"the first administrator {s} {r}")
    now = lambda: v(f"systemctl show -p MainPID --value arknas-manager; stat -c '%i %a %G' {SOCK}").split()
    # Eight at once: the web service needs new connections for them.
    many = lambda: v("for i in 1 2 3 4 5 6 7 8; do curl -sk -m 10 -o /dev/null -w '%{http_code} ' https://localhost/api/v1/docker & done; wait").split()
    first = now(); check(len(first) == 4 and first[2:] == ["660", "arknas-web"], f"the socket is there {first}"); check(many() == ["401"] * 8, "many requests are answered")
    for w in ("help", "--help", "status", "wifi", "docker-layer", "firewall-off please"):
        r = v(f"timeout 20 arknas-manager {w} 2>&1; echo $?"); check(r.endswith("\n2") and "systemctl restart arknas-manager" in r, f"“{w}” only says what it is {r[-200:]!r}")
    r = v("timeout 20 arknas-manager 2>&1; echo $?"); check(r.endswith("\n1") and "running already" in r, f"a second one is refused {r[-200:]!r}")
    check(now() == first, f"the first one and its socket are as before {now()}"); r = many(); check(r == ["401"] * 8, f"and many requests are answered {r}")
    v("systemctl restart arknas-manager"); time.sleep(5); a = now(); check(len(a) == 4 and a[0] != first[0] and a[2:] == first[2:], f"started again by the system {a}"); r = many(); check(r == ["401"] * 8, f"it answers {r}")
    v("systemctl kill -s KILL arknas-manager"); time.sleep(12); c = now(); check(len(c) == 4 and c[0] not in ("0", a[0]), f"after a crash it comes back by itself {c}"); r = many(); check(r == ["401"] * 8, f"and answers {r}")
    s, r = b("GET", "/system"); check(s == 200, f"who was signed in still is {s}"); p.v.off()
