"""The "home" profile of the soak test: a busy home server, not the most stress it can take.

On top of the hourly work of soak.py:
  hourly            the apps named with --apps run, and their pages answer (status < 500); one or two
                    GETs each; memory and processor of each container go to health.csv as "app:NAME"
  daily 03:00       --copy-gb of random data over SMB to the test share and back, sha256 compared,
                    MB/s both ways; skipped if the share would be less than 20% free
  Sunday 04:00      a parity check (no corrections) of the array of RAM disks, then a scrub of each test
                    pool, one after another; a restore of a few files from the backup; the backup's
                    guard against mass deletion fires on a throwaway job
  every 3 days 14:00  with --gpu-vm NAME: that machine is started, runs, and is shut down; the host's
                    Nvidia driver and kernel log are checked afterwards
It only touches the test pool (--pool), the RAM disks ARKHW* with their pool, and the test share.
"""
import hashlib, http.client, json, os, random, re, shutil, ssl, time, urllib.parse
import hwlib as L, ramstore as RS, stress as S

HOME = os.path.join(L.RUN, "soak", "home.json")
NAME = re.compile(r"^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$")


# ---- without the computer: times, parsing, decisions -----------------------------------------

def parse_apps(s):
    """--apps a,b,c: names in order, each once. A name that can't be a container's is an error."""
    out = []
    for n in (x.strip() for x in (s or "").split(",")):
        if not n: continue
        if not NAME.match(n): raise ValueError(f"{n!r} isn't the name of an app")
        if n not in out: out.append(n)
    return out


def slot(now, hour, weekday=None):
    """The latest local time at hour:00 that isn't after now, on that weekday if given (0 is Monday)."""
    t = time.localtime(now)
    for back in range(8):
        d = time.mktime((t.tm_year, t.tm_mon, t.tm_mday - back, hour, 0, 0, 0, 0, -1))
        if d <= now and (weekday is None or time.localtime(d).tm_wday == weekday): return d
    raise ValueError("no such time")


def at(now, last, hour, weekday=None, days=1, late=7200):
    """Whether a job at hour:00 (local) is due: its time has come up to `late` seconds ago, it hasn't run
    since, and with days > 1 the last run is that many days back. A late start waits for the next time."""
    s = slot(now, hour, weekday)
    if now - s > late or (last is not None and last >= s): return False
    return days <= 1 or last is None or s - last >= (days - 0.5) * 86400


def size_kb(s):
    """Docker's sizes, such as "123.4MiB" or "1.2GB", in KiB."""
    m = re.match(r"^\s*([\d.]+)\s*([KMGT]?i?B)\s*$", s or "")
    if not m: return 0
    f = {"B": 1 / 1024, "KiB": 1, "KB": 1000 / 1024, "MiB": 1024, "MB": 1e6 / 1024, "GiB": 1024 ** 2, "GB": 1e9 / 1024, "TiB": 1024 ** 3, "TB": 1e12 / 1024}.get(m[2], 0)
    return int(float(m[1]) * f)


def parse_stats(text):
    """`docker stats --no-stream --format '{{.Name}}\\t{{.MemUsage}}\\t{{.CPUPerc}}'` by name."""
    out = {}
    for l in text.splitlines():
        p = l.split("\t")
        if len(p) != 3: continue
        out[p[0].strip()] = {"rss_kb": size_kb(p[1].split("/")[0]), "cpu_pct": float(p[2].strip().rstrip("%") or 0) if re.match(r"^[\d.]+%?$", p[2].strip()) else 0.0}
    return out


def parse_inspect(text):
    """`docker inspect --format '{{.Name}} {{.RestartCount}} {{.State.Pid}} {{.State.Status}}'` by name."""
    out = {}
    for l in text.splitlines():
        p = l.split()
        if len(p) == 4 and p[1].isdigit() and p[2].isdigit(): out[p[0].lstrip("/")] = {"restarts": int(p[1]), "pid": int(p[2]), "status": p[3]}
    return out


def local_url(seen):
    """Where the host reaches a container's page: its page with 127.0.0.1, or its first TCP port. None if
    it has an address of its own (the host can't reach those) or no page or port."""
    if seen.get("address"): return None
    p = (seen.get("page") or "").replace("[IP]", "127.0.0.1")
    if p:
        u = urllib.parse.urlsplit(p if "://" in p else "http://" + p)
        if u.scheme in ("http", "https") and u.port:
            return urllib.parse.urlunsplit((u.scheme, f"127.0.0.1:{u.port}", u.path or "/", u.query, ""))
    t = next((x for x in seen.get("ports") or [] if x.get("protocol") == "tcp" and x.get("outside")), None)
    return f"http://127.0.0.1:{t['outside']}/" if t else None


def room(total, free, need, keep=0.2):
    """Whether need bytes can be written and more than keep of the space stays free."""
    return total > 0 and free - need > keep * total


def scrub_result(kind, text):
    """(errors, how it ended) of `zpool status` or `btrfs scrub status`. None errors: it can't be told."""
    if kind == "zfs":
        m = re.search(r"scan: scrub repaired (\S+) in (\S+) with (\d+) errors", text)
        if not m: return None, "no finished scrub in zpool status"
        bad = int(m[3]) + (0 if "No known data errors" in text else 1)
        return bad, f"repaired {m[1]} in {m[2]}, {m[3]} errors"
    if re.search(r"no errors found", text, re.I): return 0, "no errors"
    m = re.search(r"Error summary:\s*(.*)", text)
    if m: return len(re.findall(r"=\s*[1-9]", m[1])) or 1, m[1].strip()
    return None, "no summary in btrfs scrub status"


def iommu_errors(text):
    """Kernel lines about VFIO or the IOMMU that say something went wrong."""
    w = re.compile(r"vfio|iommu|dmar|amd-vi", re.I); bad = re.compile(r"error|fail|fault|timeout|hang|reset fail", re.I)
    return [l for l in text.splitlines() if w.search(l) and bad.search(l)]


def churn(names, rnd, changed=0.05, new=0.02, gone=0.01):
    """What a day changes of a set of files, as at a home: (to rewrite, to delete, how many new)."""
    names = sorted(names)
    k = lambda share: max(1, round(len(names) * share)) if names else 0
    out = rnd.sample(names, min(len(names), k(changed) + k(gone)))
    return out[:k(changed)], out[k(changed):], max(1, round(len(names) * new))


def issues(state, since=None):
    """What failed, newest first, for `soak.py status`."""
    return [x for x in reversed(state.get("issues", [])) if since is None or x["time"] >= since]


# ---- the work ---------------------------------------------------------------------------------

class Home:
    def __init__(s, soak):
        s.k, s.a, s.g, s.log = soak, soak.a, soak.g, soak.log
        s.started = time.time()
        s.apps = parse_apps(s.a.apps)
        s.state = {"profile": "home", "apps": {n: {"up": None, "since": None, "restarts": {}, "pages": None} for n in s.apps},
                   "weekly": [], "copies": [], "gpu_vm": [], "restores": [], "guard": [], "issues": [], "last": {}}
        try:
            with open(HOME) as f: old = json.load(f)
            s.state.update({k: v for k, v in old.items() if k in ("weekly", "copies", "gpu_vm", "restores", "guard", "issues", "last")})
        except (OSError, ValueError): pass

    def save(s):
        os.makedirs(os.path.dirname(HOME), exist_ok=True)
        for k in ("weekly", "copies", "gpu_vm", "restores", "guard"): s.state[k] = s.state[k][-60:]
        s.state["issues"] = s.state["issues"][-300:]
        with open(HOME + ".new", "w") as f: json.dump(s.state, f, indent=1)
        os.replace(HOME + ".new", HOME)

    def fail(s, what):
        s.log("FAIL:", what); s.state["issues"].append({"time": int(time.time()), "what": what}); s.save()

    def note(s, kind, x):
        s.state[kind].append({"time": int(time.time()), **x}); s.save()

    def tick(s, now):
        """Starts what is due, one at a time."""
        last = s.state["last"]
        for kind, hour, wd, days, f in (("parity", 2, None, 1, s.nightly), ("copy", 3, None, 1, s.big_copy), ("weekly", 4, 6, 1, s.weekly), ("gpu", 14, None, 3, s.gpu_vm)):
            if kind == "gpu" and not s.a.gpu_vm: continue
            if kind == "parity" and not s.nightly_parity(): continue
            if not s.due(kind, now, hour, wd, days): continue
            last[kind] = now; s.save()
            try: f()
            except Exception as e:
                if type(e).__name__ in ("Stop", "KeyboardInterrupt"): raise
                s.fail(f"{kind}: {repr(e)[:300]}")

    # -- apps --
    def containers(s):
        """{app: [what /docker says of each of its containers]}; a Compose group's are all of it."""
        v = (L.must("GET", "/docker") or {}).get("apps") or []
        return {n: [x for x in v if x.get("name") == n or x.get("stack") == n] for n in s.apps}

    def facts(s, names):
        if not names: return {}, {}
        st = parse_stats(L.sh(["docker", "stats", "--no-stream", "--format", "{{.Name}}\t{{.MemUsage}}\t{{.CPUPerc}}", *names], check=False, timeout=120)[1])
        ins = parse_inspect(L.sh(["docker", "inspect", "--format", "{{.Name}} {{.RestartCount}} {{.State.Pid}} {{.State.Status}}", *names], check=False, timeout=120)[1])
        return st, ins

    def rows(s, base):
        """Health rows of the apps' containers, for each sample."""
        out = []
        try: cs = s.containers()
        except Exception: return out
        names = [x["name"] for xs in cs.values() for x in xs]
        st, ins = s.facts(names)
        for n in names:
            i = ins.get(n, {}); pid = i.get("pid", 0)
            pst = L.Host().read(f"/proc/{pid}/status") if pid else ""
            th = int(m[1]) if (m := re.search(r"^Threads:\s+(\d+)", pst, re.M)) else 0
            out.append({**base, "service": "app:" + n, "rss_kb": st.get(n, {}).get("rss_kb", 0), "cpu_pct": st.get(n, {}).get("cpu_pct", ""),
                        "fds": len(L.Host().ls(f"/proc/{pid}/fd")) if pid else 0, "threads": th, "restarts": i.get("restarts", 0)})
        return out

    def hourly(s):
        cs = s.containers()
        _, ins = s.facts([x["name"] for xs in cs.values() for x in xs])
        for n, xs in cs.items():
            a = s.state["apps"].setdefault(n, {"up": None, "since": None, "restarts": {}, "pages": None})
            if not xs:
                s.fail(f"app {n}: not installed"); a["up"] = False; continue
            down = [x["name"] for x in xs if x.get("state") != "running"]
            rs = {x["name"]: ins.get(x["name"], {}).get("restarts", 0) for x in xs}
            more = {k: v for k, v in rs.items() if v > a["restarts"].get(k, v)}
            a["restarts"] = rs
            if more: s.fail(f"app {n}: restarted by Docker ({', '.join(f'{k} {v}' for k, v in more.items())})")
            if down:
                if a["up"] is not False: a["since"] = int(time.time())
                a["up"] = False
                s.fail(f"app {n}: {', '.join(down)} not running ({', '.join(x.get('state', '?') for x in xs if x['name'] in down)}), restarts {rs}")
                continue
            if a["up"] is not True: a["since"] = int(time.time())
            a["up"] = True
            web = [u for x in xs if (u := local_url(x))]
            if not web: a["pages"] = "no page the host can reach"; continue
            codes = []
            for _ in range(random.randint(1, 2)):
                codes.append(get(web[0])); time.sleep(1)
            a["pages"] = f"{web[0]} {codes}"
            if any(not isinstance(c, int) or c >= 500 for c in codes): s.fail(f"app {n}: its page {web[0]} answered {codes}")
        s.log("apps:", ", ".join(f"{n} {'up' if a['up'] else 'DOWN'}" for n, a in s.state["apps"].items()) or "none")
        s.save()

    # -- daily large copy --
    def big_copy(s):
        gb = s.a.copy_gb; need = int(gb * L.GB)
        top = os.path.join(RS.user(), s.a.share)
        u = shutil.disk_usage(top)
        if not room(u.total, u.free, need):
            s.log(f"copy: skipped, {gb} GB would leave {s.a.share} less than 20% free ({u.free // L.GB} of {u.total // L.GB} GB free)")
            s.note("copies", {"skipped": "share too full"}); return
        used = s.g.ssd.used(s.g.totals()["ssd_bytes"], time.time())
        if used + 1.5 * need > s.g.ssd.limit:
            s.log(f"copy: skipped, it would pass the day's SSD budget ({used // L.MB} MB used)")
            s.note("copies", {"skipped": "SSD budget"}); return
        c = s.k.ctx()
        code, o = S.client(c, "python3", "/reader.py", "big", "smb", f"//127.0.0.1/{s.a.share}", "arknas-hw-soak-big", str(int(gb * 1024)), timeout=6 * 3600)
        try: x = json.loads(o.strip().splitlines()[-1])
        except (ValueError, IndexError): x = {"errors": [o[-300:]]}
        r = {"gb": gb, "write_mbs": x.get("write_mbs"), "read_mbs": x.get("read_mbs"), "bad": len(x.get("bad", [])), "errors": x.get("errors", [])[:3]}
        s.log(f"copy: {gb} GB over SMB, write {r['write_mbs']} MB/s, read {r['read_mbs']} MB/s, {r['bad']} wrong, errors {r['errors']}")
        s.note("copies", r)
        if code != 0 or r["bad"] or r["errors"]: s.fail(f"copy: {r}")
        shutil.rmtree(os.path.join(top, "arknas-hw-soak-big"), ignore_errors=True)

    # -- weekly --
    def ours(s):
        """The array is the one of RAM disks that this soak made, and nothing else."""
        st = s.k.store
        if not st: return False
        a = RS.arr()
        return bool(a.get("slots")) and all(L.OURS in (x.get("disk") or L.OURS) for x in a["slots"])

    def due(s, kind, now, hour, wd, days):
        """By the clock, or with --every H on a short timeline: the parity check and the large copy every
        H hours (the copy half a period later), the weekly work every 3 H, and no machine with the card."""
        h = getattr(s.a, "every", 0) or 0
        if not h: return at(now, s.state["last"].get(kind), hour, wd, days)
        if kind == "gpu": return False
        period = h * 3600 * (3 if kind == "weekly" else 1)
        first = s.started + {"parity": 600, "copy": 600 + h * 1800, "weekly": 600 + h * 3600}[kind]
        last = s.state["last"].get(kind)
        return now >= first and (last is None or last < s.started or now - last >= period)

    def nightly_parity(s):
        return getattr(s.a, "parity", "weekly") == "nightly" or bool(getattr(s.a, "every", 0))

    def parity(s, when):
        if s.ours():
            st = s.k.store; t0 = time.time()
            st.cli("parity", "check"); time.sleep(5); a = st.idle(timeout=12 * 3600)
            lc = a.get("last_check") or {}
            r = {"what": "parity check", "seconds": int(time.time() - t0), "errors": lc.get("errors"), "outcome": lc.get("outcome"), "correct": lc.get("correct", False)}
            s.log(f"{when}: parity check (no corrections) in {r['seconds']} s: {r['outcome']}, {r['errors']} errors")
            s.note("weekly", r)
            if lc.get("errors", 1) != 0 or lc.get("correct") or (lc.get("outcome") or "").lower() in ("failed", "cancelled"): s.fail(f"{when} parity check: {r}")
        else: s.log(f"{when}: no parity check, the array of RAM disks isn't there (or has other disks)"); s.note("weekly", {"what": "parity check", "skipped": "no RAM array"})

    def nightly(s):
        s.parity("nightly")

    def weekly(s):
        if not s.nightly_parity(): s.parity("weekly")
        for p in s.pools(): s.scrub(p)
        s.restore_check()
        s.guard_check()

    def pools(s):
        """The test pool, and the soak's own pools on RAM disks."""
        own = list((s.k.store.made.get("pools") if s.k.store else None) or [])
        return [s.a.pool] + [p for p in own if p != s.a.pool]

    def scrub(s, name):
        t0 = time.time()
        zfs = L.sh(["zpool", "list", "-H", "-o", "name", name], check=False)[0] == 0
        s.g.run(["arknas", "pool", "scrub", name], timeout=600)
        if zfs:
            s.g.run(["zpool", "wait", "-t", "scrub", name], timeout=24 * 3600)
            text = L.sh(["zpool", "status", name], check=False)[1]
        else:
            m = RS.mounted(name); end = time.time() + 12 * 3600
            time.sleep(10)
            while time.time() < end:
                s.g.check(); text = L.sh(["btrfs", "scrub", "status", m], check=False)[1]
                if not re.search(r"Status:\s+running", text): break
                time.sleep(30)
        bad, how = scrub_result("zfs" if zfs else "btrfs", text)
        r = {"what": f"scrub {name}", "seconds": int(time.time() - t0), "errors": bad, "outcome": how}
        s.log(f"weekly: scrub of {name} in {r['seconds']} s: {how}")
        s.note("weekly", r)
        if bad != 0: s.fail(f"weekly scrub of {name}: {how}")

    def restore_check(s):
        """A few files of the last backup, brought back into a folder on the RAM pool, are as they were."""
        j, sums = s.k.backup.get("jobs"), s.k.sums
        if not j or not sums: s.note("restores", {"skipped": "no backup in memory"}); return
        pick = random.sample(sorted(sums), min(5, len(sums)))
        to = os.path.join(RS.mounted("hwsk"), f"arknas-hw-restore-{int(time.time())}")
        wrong = []
        os.makedirs(to, exist_ok=True)
        try:
            for p in pick:
                f = (L.must("GET", "/backup/jobs/" + j + "/find?text=" + urllib.parse.quote(os.path.basename(p))) or {}).get("files") or []
                hit = next((x for x in f if os.path.basename(x["path"]) == os.path.basename(p) and x.get("in")), None)
                if not hit: wrong.append(f"{os.path.basename(p)}: not in the backup"); continue
                before = s.k.runs(j)
                L.must("POST", f"/backup/jobs/{j}/restore", {"version": hit["in"][0], "paths": [hit["path"]], "to": to})
                run = s.k.wait_backup(j, before)
                if run.get("state") != "done": wrong.append(f"{os.path.basename(p)}: {run.get('state')} {run.get('error', '')[:120]}"); continue
                got = [os.path.join(d, n) for d, _, ns in os.walk(to) for n in ns if n == os.path.basename(p)]
                if not got or sha(got[0]) != sums[p]: wrong.append(f"{os.path.basename(p)}: {'missing' if not got else 'different'}")
        finally: shutil.rmtree(to, ignore_errors=True)
        s.log(f"weekly: restore of {len(pick)} files: {wrong or 'all as they were'}")
        s.note("restores", {"files": len(pick), "wrong": wrong})
        if wrong: s.fail(f"restore: {wrong}")

    def guard_check(s):
        """On a throwaway job: everything deleted, and the backup stops to ask."""
        if not s.k.store: return
        top = os.path.join(RS.user(), "arknas-hw-soak", "guard-src")
        dest = os.path.join(RS.mounted("hwsk"), "arknas-hw-guard")
        made, state = {}, None
        try:
            RS.files(top, 40, 0, 1)
            os.makedirs(dest, exist_ok=True)
            made["places"] = L.must("PUT", "/backup/places", {"name": f"{L.LABEL}-guard", "kind": "folder", "path": dest})["id"]
            made["sets"] = L.must("PUT", "/backup/sets", {"name": f"{L.LABEL}-guard", "items": [top]})["id"]
            made["jobs"] = j = L.must("PUT", "/backup/jobs", {"name": f"{L.LABEL}-guard", "set": made["sets"], "place": made["places"], "on": True, "keep": {"last": 2}})["id"]
            first = s.k.start_backup(j).get("state")
            for n in os.listdir(top): shutil.rmtree(os.path.join(top, n), ignore_errors=True)
            r = s.k.start_backup(j)
            state = r.get("state")
            if state == "asks": L.call("POST", f"/backup/jobs/{j}/answer", {"yes": False})
            ok = first == "done" and state == "asks"
            s.log(f"weekly: the guard against mass deletion {'asks, as it should' if ok else 'did NOT ask'} (first run {first}, then {state}: {r.get('error', '')[:100]})")
            s.note("guard", {"first": first, "then": state})
            if not ok: s.fail(f"backup guard: first run {first}, after deleting everything {state}")
        finally:
            for k in ("jobs", "sets", "places"):
                if made.get(k): L.call("DELETE", f"/backup/{k}/{made[k]}")
            shutil.rmtree(top, ignore_errors=True); shutil.rmtree(dest, ignore_errors=True)

    # -- every 3 days: the machine with the graphics card --
    def gpu_vm(s):
        name = s.a.gpu_vm
        m = next((x for x in (L.must("GET", "/vms") or {}).get("machines") or [] if x.get("name") == name), None)
        if not m: s.log(f"gpu vm: there is no machine {name}, skipped"); s.note("gpu_vm", {"skipped": "no such machine"}); return
        if m.get("state") != "stopped": s.log(f"gpu vm: {name} is {m.get('state')}, so it's left alone"); s.note("gpu_vm", {"skipped": f"it was {m.get('state')}"}); return
        i, t0 = m["id"], time.time()
        state = lambda: S.vm_state(i)
        L.wait_task(L.must("POST", f"/vms/machines/{i}/start"), guard=s.g)
        up, how = S.until(s.k.ctx(), state, ("running",), 180) == "running", ""
        if up:
            end = time.time() + 300
            while time.time() < end:
                s.g.check(); v = next((x for x in (L.must("GET", "/vms") or {}).get("machines") or [] if x.get("id") == i), {})
                ips = [a for c in v.get("networks") or [] for a in c.get("addresses") or [] if ":" not in a]
                if v.get("agent"): how = "its agent answers"; break
                if ips and L.sh(["ping", "-c", "1", "-W", "2", ips[0]], check=False)[0] == 0: how = f"it answers ping at {ips[0]}"; break
                if v.get("state") != "running": up = False; break
                time.sleep(10)
            else: how = "it ran for 5 minutes"
        L.wait_task(L.must("POST", f"/vms/machines/{i}/stop"), guard=s.g)
        gone, forced = S.until(s.k.ctx(), state, ("stopped",), 180), False
        if gone != "stopped":
            forced = True; L.call("POST", f"/vms/machines/{i}/end"); gone = S.until(s.k.ctx(), state, ("stopped",), 60)
        time.sleep(20)
        nv = [g for g in L.gpus(s.k.h) if g["vendor"] == "nvidia"]
        smi = L.sh(["bash", "-c", "nvidia-smi -L 2>/dev/null || LD_LIBRARY_PATH=/run/arknas/extra/nvidia/usr/lib/x86_64-linux-gnu /run/arknas/extra/nvidia/usr/bin/nvidia-smi -L"], check=False)
        kern = iommu_errors(L.sh(["journalctl", "-k", "--since", f"@{int(t0)}", "-o", "cat", "--no-pager"], check=False)[1])
        r = {"up": up, "how": how, "stopped": gone == "stopped", "forced": forced, "seconds": int(time.time() - t0),
             "driver": [g["driver"] for g in nv], "nvidia_smi": smi[0] == 0, "kernel": kern[:5]}
        s.log(f"gpu vm {name}: {'ran' if up else 'did NOT run'} ({how}), {'forced off' if forced else 'shut down'}; host driver {r['driver']}, nvidia-smi {'ok' if r['nvidia_smi'] else 'FAILS'}, kernel {kern[:2] or 'quiet'}")
        s.note("gpu_vm", r)
        if not up or gone != "stopped" or not nv or any(g["driver"] != "nvidia" for g in nv) or smi[0] != 0 or kern: s.fail(f"gpu vm {name}: {r}")

    def summary(s):
        return home_summary(s.state)


def home_summary(st):
    last = lambda k: next((x for x in reversed(st.get(k, [])) if "skipped" not in x), (st.get(k) or [None])[-1])
    return {"apps": {n: ("up" if a.get("up") else "DOWN" if a.get("up") is False else "?") + (f" since {time.strftime('%Y-%m-%d %H:%M', time.localtime(a['since']))}" if a.get("since") else "") + f", restarts {sum((a.get('restarts') or {}).values())}" for n, a in st.get("apps", {}).items()},
            "weekly": [x for x in st.get("weekly", []) if x["time"] >= (st["weekly"][-1]["time"] - 86400 if st.get("weekly") else 0)],
            "copy": last("copies"), "gpu_vm": st.get("gpu_vm", [])[-5:], "restore": last("restores"), "guard": last("guard"),
            "issues": [f"{time.strftime('%Y-%m-%d %H:%M', time.localtime(x['time']))} {x['what']}" for x in issues(st)[:30]]}


def sha(p):
    h = hashlib.sha256()
    with open(p, "rb") as f:
        while b := f.read(1 << 22): h.update(b)
    return h.hexdigest()


def get(url, t=20):
    """The status of a GET, without following a redirect; the error if there is none."""
    u = urllib.parse.urlsplit(url)
    try:
        k = (http.client.HTTPSConnection(u.hostname, u.port, timeout=t, context=ssl._create_unverified_context()) if u.scheme == "https" else http.client.HTTPConnection(u.hostname, u.port, timeout=t))
        k.request("GET", (u.path or "/") + (f"?{u.query}" if u.query else ""), headers={"User-Agent": "arknas-hw-soak"})
        c = k.getresponse().status; k.close(); return c
    except Exception as e: return type(e).__name__
