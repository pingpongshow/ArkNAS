#!/usr/bin/env python3
"""Installs apps from the lists as the Apps page does, on a real server, and checks each runs and answers.

    python3 apps_try.py install jellyfin immich ...   # installs and checks, leaves them installed
    python3 apps_try.py check jellyfin immich ...     # checks installed ones again
    python3 apps_try.py remove jellyfin immich ...    # removes them; their folders stay

Folders an app needs and doesn't name go to the share Media/<app>. Results go to /run/arknas-stress/apps/<app>.json.
"""
import json, os, re, subprocess, sys, time
import hwlib as L

OUT = "/run/arknas-stress/apps"
WANT = {"EULA": "TRUE", "TZ": "UTC", "LANGUAGE": "eng"}


def sh(c, t=120):
    r = subprocess.run(c, shell=True, capture_output=True, text=True, timeout=t)
    return (r.stdout + r.stderr).strip()


def boxes(name, group):
    f = f"--filter label=com.docker.compose.project={name}" if group else f"--filter name=^{name}$"
    return [x for x in sh(f"docker ps -a --format '{{{{.Names}}}}|{{{{.State}}}}|{{{{.Status}}}}' {f}").splitlines() if x]


def up(name, group):
    l = boxes(name, group)
    return bool(l) and all("|running|" in y and "health: starting" not in y and "unhealthy" not in y for y in l)


def page(name, x):
    d = L.must("GET", "/docker")
    link = next((y.get("page") for y in d.get("apps") or [] if y.get("page") and (y["name"] == name or y.get("stack") == name)), "")
    if not link and x:
        p = next((q for q in x.get("ports") or [] if q.get("protocol", "tcp") == "tcp"), None)
        link = f"http://127.0.0.1:{p['outside']}/" if p else ""
    def port(m):
        return str(next((q["outside"] for q in (x or {}).get("ports") or [] if q["inside"] == int(m[1])), m[1]))
    link = re.sub(r"\[PORT:(\d+)\]", port, link)
    return re.sub(r"\[IP\]|^(https?://)[^/:]+", lambda m: "127.0.0.1" if m[0] == "[IP]" else m[1] + "127.0.0.1", link)


def ask(u):
    return sh(f"curl -skL -m 20 -o /dev/null -w '%{{http_code}}' '{u}'", 40) if u else "-"


def mem(name, group):
    f = f"--filter label=com.docker.compose.project={name}" if group else f"--filter name=^{name}$"
    ids = sh(f"docker ps -q {f}").split()
    if not ids: return 0
    t = 0.0
    for line in sh("docker stats --no-stream --format '{{.MemUsage}}' " + " ".join(ids)).splitlines():
        v = line.split("/")[0].strip(); n = float(re.sub(r"[^0-9.]", "", v) or 0)
        t += n * {"KiB": 1 / 1024, "MiB": 1, "GiB": 1024, "kB": 1 / 1000, "MB": 1, "GB": 1000, "B": 1 / 1048576}.get(re.sub(r"[0-9. ]", "", v), 1)
    return round(t)


def logs(name, group, n=15):
    f = f"--filter label=com.docker.compose.project={name}" if group else f"--filter name=^{name}$"
    out = []
    for c in sh(f"docker ps -aq {f}").split():
        out += [l for l in sh(f"docker logs --tail 400 {c} 2>&1").splitlines() if re.search(r"(?i)\b(error|fatal|panic|exception|denied|failed)\b", l)][-n:]
    return out


def install(i):
    t0 = time.time()
    s, r = L.call("GET", "/docker/store/" + i)
    if s != 200: return {"app": i, "ok": False, "why": f"not in the store: {s} {str(r)[:200]}"}
    x, g = r.get("app"), r.get("stack"); name = (x or g)["name"]
    sh(f"mkdir -p /mnt/user/Media/{i}; chown 99:100 /mnt/user/Media/{i}; chmod 2775 /mnt/user/Media/{i}")
    if x:
        for f in x.get("folders") or []:
            if f.get("required") and not f.get("outside"): f["outside"] = f"/mnt/user/Media/{i}"
        for q in x.get("variables") or []:
            if q.get("required") and not q.get("value"): q["value"] = WANT.get(q["name"], "made-up-" + q["name"].lower())
        s, r2 = L.call("PUT", "/docker/apps", {"app": {**x, "start": True}}, timeout=1800)
        for _ in range(5):  # a port in use: take the one ArkNAS suggests, as a person would
            m = s == 409 and isinstance(r2, dict) and r2.get("code") == "port" and re.search(r"port (\d+) is in use.*such as (\d+)", r2.get("error", ""))
            if not m: break
            for q in x.get("ports") or []:
                if q["outside"] == int(m[1]): q["outside"] = int(m[2])
            s, r2 = L.call("PUT", "/docker/apps", {"app": {**x, "start": True}}, timeout=1800)
    else:
        env = g.get("env", "")
        for q in r.get("asks") or []:
            env = re.sub(rf"(?m)^{q['name']}=.*$", f"{q['name']}=" + (f"/mnt/user/Media/{i}" if q["kind"] == "folder" else WANT.get(q["name"], "made-up")), env)
        s, r2 = L.call("PUT", "/docker/stacks/" + name, {**g, "env": env, "go": True}, timeout=1800)
    res = {"app": i, "name": name, "group": bool(g), "install": s, "install_answer": str(r2)[:400] if s != 200 else ""}
    if s != 200:
        res.update(ok=False, why=f"install refused {s}"); return res
    res.update(check(i, name, bool(g), x, t0)); return res


def check(i, name, group, x=None, t0=None):
    t0 = t0 or time.time(); end = t0 + 1200
    while time.time() < end and not up(name, group): time.sleep(5)
    on = up(name, group); u = page(name, x); code = "-"
    end = time.time() + 300
    while time.time() < end:
        code = ask(u)
        if code[:1] in "23-" or code in ("401", "403"): break
        time.sleep(5)
    time.sleep(20); still = up(name, group)
    ok = on and still and (code[:1] in "23-" or code in ("401", "403"))
    return {"ok": ok, "running": on, "still": still, "page": u, "code": code, "seconds": round(time.time() - t0), "memory_mb": mem(name, group),
            "boxes": boxes(name, group), "log_errors": logs(name, group), "why": "" if ok else ("not running" if not (on and still) else f"page answers {code}")}


def main():
    what, apps = sys.argv[1], [a for a in sys.argv[2:] if not a.startswith("--")]
    os.makedirs(OUT, exist_ok=True)
    for i in apps:
        if what == "install": r = install(i)
        elif what == "check":
            s, d = L.call("GET", "/docker/store/" + i); x, g = d.get("app"), d.get("stack"); name = (x or g)["name"]
            r = {"app": i, "name": name, **check(i, name, bool(g), x)}
        elif what == "remove":
            s, d = L.call("GET", "/docker/store/" + i); x, g = d.get("app"), d.get("stack"); name = (x or g)["name"]
            s, a = L.call("DELETE", ("/docker/stacks/" if g else "/docker/apps/") + name, timeout=600)
            r = {"app": i, "removed": s, "answer": str(a)[:200]}
        else: sys.exit("install, check or remove")
        json.dump(r, open(f"{OUT}/{i}.json", "w"), indent=1)
        print(("PASS " if r.get("ok", r.get("removed") == 200) else "FAIL ") + json.dumps({k: r.get(k) for k in ("app", "code", "seconds", "memory_mb", "why", "removed")}), flush=True)


if __name__ == "__main__":
    main()
