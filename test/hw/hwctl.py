"""The PC's side of restarts.sh. It's sent over SSH each time (python3 - COMMAND ...), so it uses
only the standard library and nothing else of this folder.

  look                 key=value lines: stick, writes, boot, pool, shares, containers, failed units
  keep-make            makes the container arknas-hw-keep (busybox, not started) through ArkNAS
  keep-change          changes its "wait before the next one" through ArkNAS; prints the new value
  keep-check VALUE     says ok or bad
  keep-remove          removes it, and ArkNAS's record of it
  update-file PATH     installs an update file through ArkNAS's updater, and waits until it waits
  update-state         the updater's view as key=value lines
  back                 asks ArkNAS to use the other version from the next restart on
"""
import http.client, json, os, random, socket, subprocess, sys, time

MANAGER, STORAGE = "/run/arknas/manager/manager.sock", "/run/arknas/storage.sock"
KEEP = "arknas-hw-keep"


class Unix(http.client.HTTPConnection):
    def __init__(self, path, timeout):
        super().__init__("arknas", timeout=timeout); self.unix = path
    def connect(self):
        s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM); s.settimeout(self.timeout); s.connect(self.unix); self.sock = s


def call(method, path, body=None, sock=MANAGER, timeout=120, raw=None, size=None):
    c = Unix(sock, timeout)
    try:
        if raw is not None:
            c.request(method, "/api/v1" + path, raw, {"Content-Type": "application/octet-stream", "Content-Length": str(size)})
        else:
            b = None if body is None else json.dumps(body).encode()
            c.request(method, "/api/v1" + path, b, {"Content-Type": "application/json"} if b else {})
        r = c.getresponse(); d = r.read()
        try: d = json.loads(d) if d else None
        except ValueError: d = d.decode("utf-8", "replace")
        if r.status >= 300: raise SystemExit(f"{method} {path}: {r.status} {str(d)[:300]}")
        return d
    finally: c.close()


def task(d, secs=600):
    t = (d or {}).get("task") if isinstance(d, dict) else None
    end = time.time() + secs
    while t and time.time() < end:
        x = call("GET", "/tasks/" + t["id"])
        if x.get("state") in ("done", "failed", "cancelled"):
            if x["state"] != "done": raise SystemExit(f"task: {x['state']} {x.get('error', '')}")
            return
        time.sleep(2)


def out(*argv):
    try: return subprocess.run(argv, capture_output=True, text=True, timeout=60).stdout.strip()
    except (OSError, subprocess.TimeoutExpired): return ""


def look(pool):
    lb = json.loads(out("lsblk", "-J", "-o", "NAME,LABEL,PKNAME") or "{}").get("blockdevices", [])
    sticks = set()
    def walk(xs, parent=""):
        for x in xs:
            if (x.get("label") or "").upper() == "ARKNAS": sticks.add(x.get("pkname") or parent)
            walk(x.get("children", []), x["name"])
    walk(lb)
    print("stick=" + (sorted(sticks)[0] if len(sticks) == 1 else "?"))
    print(f"stick_sectors={stick_sectors()}")
    s = open("/proc/sys/kernel/random/boot_id").read().strip()
    print(f"boot={s}")
    print("uptime=" + open("/proc/uptime").read().split(".")[0])
    print("pool=" + (out("zpool", "list", "-Ho", "health", pool) or "missing"))
    print("pool_disks=" + " ".join(sorted({os.path.basename(l.split()[0]) for l in out("zpool", "status", "-LP", pool).splitlines() if l.strip().startswith("/dev/")})))
    try: sh = " ".join(sorted(x["name"] for x in call("GET", "/shares", sock=STORAGE, timeout=20).get("shares") or []))
    except BaseException: sh = "?"
    print("shares=" + sh)
    print("running=" + " ".join(sorted(out("docker", "ps", "--format", "{{.Names}}").split())))
    print("failed=" + " ".join(l.split()[0] for l in out("systemctl", "--failed", "--plain", "--no-legend").splitlines() if l.strip()))
    print("state=" + out("systemctl", "is-system-running"))
    try: u = call("GET", "/system/update", timeout=20)
    except BaseException: u = {}
    state(u)


def stick_sectors():
    for l in out("lsblk", "-rno", "LABEL,PKNAME").splitlines():
        w = l.split()
        if len(w) == 2 and w[0] == "ARKNAS": return int(open(f"/sys/block/{w[1]}/stat").read().split()[6])
    return -1


def keep_make():
    if not out("docker", "image", "inspect", "-f", "x", "busybox:1"): out("docker", "pull", "-q", "busybox:1")
    have = [a["name"] for a in (call("GET", "/docker") or {}).get("apps") or []]
    if KEEP not in have:
        task(call("PUT", "/docker/apps", {"app": {"name": KEEP, "image": "busybox:1", "command": "sleep 100000", "network": "none", "restart": "never", "start": False}}))
    print("ok")


def keep_change():
    now = (call("GET", "/docker/apps/" + KEEP) or {}).get("app", {}).get("wait_seconds", 0)
    v = random.choice([x for x in range(1, 600) if x != now])
    call("PUT", f"/docker/apps/{KEEP}/start", {"start": False, "order": 0, "wait_seconds": v})
    print(v)


def keep_check(v):
    now = (call("GET", "/docker/apps/" + KEEP) or {}).get("app", {}).get("wait_seconds", 0)
    print("ok" if str(now) == v else f"bad: {now}, not {v}")


def keep_remove():
    try: task(call("DELETE", "/docker/apps/" + KEEP))
    except SystemExit: pass
    for g in call("GET", "/docker/gone") or []:
        if g.get("name", "").startswith("arknas-hw"): call("DELETE", "/docker/gone/" + g["name"] + ("?stack=1" if g.get("stack") else ""))
    print("ok")


def update_file(path):
    size = os.path.getsize(path)
    with open(path, "rb") as f: call("POST", "/system/update/file", raw=f, size=size, timeout=3600)
    for _ in range(360):
        u = call("GET", "/system/update")
        if not u.get("busy"): break
        time.sleep(5)
    if u.get("why"): raise SystemExit("the updater says: " + u["why"])
    state(u)


def state(u):
    r, o = u.get("running") or {}, u.get("other") or {}
    for k, v in (("version", r.get("version", "?")), ("build", r.get("build", "?")), ("slot", u.get("slot", "?")), ("confirmed", u.get("confirmed", False)),
                 ("trial", u.get("trial", False)), ("next", u.get("next", False)), ("update_failed", u.get("failed", False)), ("other", o.get("version", ""))):
        print(f"{k}={str(v).lower() if isinstance(v, bool) else v}")


if __name__ == "__main__":
    a = sys.argv[1:]
    {"look": lambda: look(a[1] if len(a) > 1 else "fast"), "stick": lambda: print(stick_sectors()),
     "keep-make": keep_make, "keep-change": keep_change, "keep-check": lambda: keep_check(a[1]), "keep-remove": keep_remove,
     "update-file": lambda: update_file(a[1]), "update-state": lambda: state(call("GET", "/system/update")), "back": lambda: (call("POST", "/system/update/back"), print("ok"))}[a[0]]()
