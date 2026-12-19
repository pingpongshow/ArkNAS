#!/usr/bin/env python3
"""The soak test: days of ordinary use, with a health sample every 10 minutes. Runs on the PC, as root.

  soak.py start [--days N]    starts it as the transient unit arknas-hw-soak (gone after a restart)
  soak.py stop                stops it; it removes everything it made
  soak.py status              the last health sample and the guard's totals
  soak.py cleanup             removes what a run left, any number of times
  soak.py --dry-run start     prints the plan and the drives, and changes nothing
  soak.py start --profile home --apps a,b [--copy-gb 4] [--gpu-vm NAME]
                              a busy home on top: see soakhome.py

Every hour, at a random minute: 20 to 70 MB over SMB to the share (default Test) and back, files
older than a day removed, listings, restarts of its own two containers, a look for updates, pages.
Every day: a parity check of a small array in memory, `zpool scrub`, a mover run, a backup to
memory, 2 minutes of Intel VA-API if there is such a unit. The backup's source is a stable set of
files of which a day changes a little, as at a home: 5% rewritten, 2% new, 1% deleted.
With --profile home, the parity check and the scrub are weekly instead (soakhome.py). Health goes to
/run/arknas-stress/soak/health.csv, and a copy of the last day to the share once an hour.
"""
import argparse, csv, io, json, os, random, shutil, signal, subprocess, sys, time
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import hwlib as L, guard as G, ramstore as RS, stress as S, soakhome as H

UNIT = "arknas-hw-soak"
DIR = os.path.join(L.RUN, "soak")
CSV = os.path.join(DIR, "health.csv")
FOLDER = "arknas-hw-soak"  # in the share
APPS = [f"{L.LABEL}-soak1", f"{L.LABEL}-soak2"]
RAM_SIZES = [1024, 1024, 1024, 768]  # parity, 2 data, a pool
FIELDS = ["time", "service", "rss_kb", "fds", "threads", "restarts", "journal_mb", "errors", "cpu_c", "drive_c", "page_s", "failed", "memory_mb", "cpu_pct"]


# ---- the maths of the daily summary, without the computer ----------------------------------

def slope(xs, ys):
    """Least squares: the change of y for each unit of x."""
    n = len(xs)
    if n < 2: return 0.0
    mx, my = sum(xs) / n, sum(ys) / n
    d = sum((x - mx) ** 2 for x in xs)
    return sum((x - mx) * (y - my) for x, y in zip(xs, ys)) / d if d else 0.0


def trends(rows, rss_mb_day=5.0, fd_steps=0.8, step_mb=20.0):
    """Of health rows of one service and more: what grows. Returns ["service: why", ...].
    Memory: a jump of more than step_mb MB between two samples is a step, said once, such as a large
    list read; growth is a slope of more than rss_mb_day MB a day after the largest step, or over the last
    2/3 of the samples without one. Open files: up in most hours, and more at the end than at the start."""
    by = {}
    for r in rows:
        if r.get("service") and r["service"] != "-": by.setdefault(r["service"], []).append(r)
    out = []
    for s, rs in sorted(by.items()):
        rs.sort(key=lambda r: float(r["time"]))
        if len(rs) < 12 or float(rs[-1]["time"]) - float(rs[0]["time"]) < 6 * 3600: continue
        t = [float(r["time"]) / 86400 for r in rs]
        if len({r["restarts"] for r in rs}) > 1: out.append(f"{s}: restarted ({rs[0]['restarts']} -> {rs[-1]['restarts']})")
        mb = [int(r["rss_kb"]) / 1024 for r in rs]
        jump, at = max(((b - a, i + 1) for i, (a, b) in enumerate(zip(mb, mb[1:]))), default=(0, 0))
        start = len(rs) // 3
        if jump > step_mb:
            out.append(f"{s}: memory stepped up {jump:.0f} MB once ({mb[at - 1]:.0f} -> {mb[at]:.0f} MB at {time.strftime('%Y-%m-%d %H:%M', time.localtime(float(rs[at]['time'])))})")
            start = at
        if len(rs) - start >= 12 and t[-1] - t[start] >= 0.25:
            m = slope(t[start:], mb[start:])
            if m > rss_mb_day: out.append(f"{s}: memory grows {m:.1f} MB a day")
        hours = {}
        for r in rs: hours[int(float(r["time"]) // 3600)] = int(r["fds"])
        h = [hours[k] for k in sorted(hours)]
        ups = sum(b > a for a, b in zip(h, h[1:])); downs = sum(b < a for a, b in zip(h, h[1:]))
        if len(h) >= 6 and h[-1] > h[0] and ups >= fd_steps * (len(h) - 1) - downs and downs <= len(h) // 10:
            out.append(f"{s}: open files grow steadily ({h[0]} -> {h[-1]})")
    return out


def due(now, last, every):
    return last is None or now - last >= every


# ---- the work ---------------------------------------------------------------------------------

class Soak:
    def __init__(s, a, h, r, g, log):
        s.a, s.h, s.r, s.g, s.log = a, h, r, g, log
        s.store, s.backup, s.web, s.sums = None, {}, None, {}
        s.state = {"hour": None, "day": None, "sample": None, "copy": None, "next_minute": random.randint(0, 59), "summary": None}
        s.home = H.Home(s) if getattr(a, "profile", "plain") == "home" else None
        s.home_top = os.path.join(RS.user(), FOLDER, "home")  # the backup's source

    def ctx(s): return S.Ctx(s.a, s.h, s.r, s.g, s.log)

    # once at the start
    def begin(s):
        os.makedirs(DIR, exist_ok=True)
        c = s.ctx(); S.build_client(c); S.pull_small(c)
        for n in APPS: L.wait_task(L.must("PUT", "/docker/apps", S.app(n, "busybox:1", "sleep 100000")), guard=s.g); L.wait_task(L.must("POST", f"/docker/apps/{n}/start"), guard=s.g)
        try:
            why = RS.refusals()
            if why: raise L.Refused("; ".join(why))
            st = RS.Store(s.g, s.log)
            ds = st.begin(RAM_SIZES)
            st.array(ds[0], ds[1:3])
            st.pool("hwsk", [ds[3]], "btrfs")
            st.share(FOLDER, "--primary", "pool:hwsk", "--secondary", "array", "--mover", "to-secondary")
            s.store = st
            target = RS.mounted("hwsk") + "/arknas-hw-backup"
            os.makedirs(target, exist_ok=True)
            s.home_top = os.path.join(RS.user(), FOLDER, "home")
            s.sums = RS.files(s.home_top, 300, 1, 64)
            s.keep_sums()
            p = L.must("PUT", "/backup/places", {"name": f"{L.LABEL}-ram", "kind": "folder", "path": target})["id"]
            t = L.must("PUT", "/backup/sets", {"name": f"{L.LABEL}-set", "items": [s.home_top]})["id"]
            j = L.must("PUT", "/backup/jobs", {"name": f"{L.LABEL}-job", "set": t, "place": p, "on": True, "keep": {"last": 3}})["id"]
            s.backup = {"places": p, "sets": t, "jobs": j}
            with open(os.path.join(DIR, "backup.json"), "w") as f: json.dump(s.backup, f)
            s.log("array in memory: parity + 2 data, pool hwsk, share", FOLDER, "with a backup job of", s.home_top, "to the pool")
        except Exception as e:
            s.log("no array in memory, so no daily parity check, mover run or backup:", e)

    def keep_sums(s):
        with open(os.path.join(DIR, "backup-sums.json"), "w") as f: json.dump(s.sums, f)

    def change_a_little(s):
        """A day at a home: a few files of the backup's source rewritten, a few new, a few deleted."""
        rnd = random.Random()
        again, gone, new = H.churn(list(s.sums), rnd)
        for p in gone: os.remove(p); del s.sums[p]
        for p in again:
            b = os.urandom(rnd.randint(1, 256 * 1024)); open(p, "wb").write(b); s.sums[p] = H.hashlib.sha256(b).hexdigest()
        n = 0
        for i in range(new):
            p = os.path.join(s.home_top, f"d{rnd.randrange(13)}", f"n{int(time.time())}-{i}.bin"); os.makedirs(os.path.dirname(p), exist_ok=True)
            b = os.urandom(rnd.randint(1, 256 * 1024)); open(p, "wb").write(b); s.sums[p] = H.hashlib.sha256(b).hexdigest(); n += 1
        s.keep_sums()
        return len(again), n, len(gone)

    def runs(s, j):
        return {x["id"] for x in (L.must("GET", "/backup") or {}).get("runs") or [] if x.get("job") == j}

    def wait_backup(s, j, before, secs=3600):
        """The run of job j that isn't one of before, once it has ended."""
        end = time.time() + secs
        while time.time() < end:
            s.g.check(); time.sleep(10)
            v = L.must("GET", "/backup")
            new = [x for x in v.get("runs") or [] if x.get("job") == j and x["id"] not in before]
            if new and not next((x.get("doing") for x in v.get("jobs", []) if x["id"] == j), ""): return new[0]  # the newest first
        return {"state": "still running after an hour"}

    def start_backup(s, j):
        before = s.runs(j); L.must("POST", f"/backup/jobs/{j}/start"); return s.wait_backup(j, before)

    def page_time(s):
        """Seconds for 3 pages: the start page over the network, two lists over the socket."""
        t0 = time.time()
        try:
            s.web = s.web or S.Web()
            code = s.web.ask("GET", "/")[0]
            L.call("GET", "/docker"); L.call("GET", "/shares", sock=L.STORAGE)
            return round(time.time() - t0, 3) if code in (200, 302, 303) else -1
        except Exception: return -1

    def sample(s):
        snap = L.snapshot(s.h, time.time() - 600)
        j = L.Host().out(["journalctl", "--disk-usage"])
        jm = float(x[:-1]) * {"K": 1 / 1024, "M": 1, "G": 1024, "B": 1 / L.MB}.get(x[-1], 1) if (x := next((w for w in j.split() if w[:1].isdigit()), "")) and x[-1] in "KMGB" else -1
        base = {"time": int(time.time()), "journal_mb": round(jm, 1), "errors": len(snap["errors"]), "cpu_c": s.g.temps.get("cpu"),
                "drive_c": max([x for x in (s.g.temps.get("ssd"), s.g.temps.get("nvme")) if x] or [0]) or "", "page_s": s.page_time(),
                "failed": " ".join(snap["failed"]), "memory_mb": (L.mem_available(s.h) or 0) // L.MB}
        if os.path.exists(CSV):
            with open(CSV) as f: head = f.readline().strip()
            if head != ",".join(FIELDS): os.replace(CSV, CSV[:-4] + f"-{int(time.time())}.csv")  # of an older version, with other columns
        new = not os.path.exists(CSV)
        apps = s.home.rows(base) if s.home else []
        with open(CSV, "a", newline="") as f:
            w = csv.DictWriter(f, FIELDS)
            if new: w.writeheader()
            for u, v in snap["services"].items():
                w.writerow({**base, "service": u, "rss_kb": v["rss_kb"], "fds": v["fds"], "threads": v["threads"], "restarts": v["restarts"]})
            if not snap["services"]: w.writerow({**base, "service": "-"})
            w.writerows(apps)
        if snap["failed"]: s.log("failed units:", snap["failed"])

    def rows(s, since):
        try:
            with open(CSV) as f: return [r for r in csv.DictReader(f) if float(r["time"]) >= since]
        except OSError: return []

    def copy_day(s):
        at = RS.user()
        d = os.path.join(at, s.a.share, FOLDER)
        os.makedirs(d, exist_ok=True)
        b = io.StringIO(); w = csv.DictWriter(b, FIELDS); w.writeheader(); w.writerows(s.rows(time.time() - 86400))
        with open(os.path.join(d, "health-last-day.csv.new"), "w") as f: f.write(b.getvalue())
        os.replace(os.path.join(d, "health-last-day.csv.new"), os.path.join(d, "health-last-day.csv"))

    def hourly(s):
        c = s.ctx()
        mb = random.randint(20, 70)
        used = s.g.ssd.used(s.g.totals()["ssd_bytes"], time.time())
        if used + 3 * mb * L.MB > s.g.ssd.limit:  # ZFS writes more than the files; room is kept for the daily work
            s.log(f"hour: no SMB write of {mb} MB today any more, to stay under the SSD budget ({G.mb(used)} MB used)"); mb = 0
        if mb:
            code, o = S.client(c, "python3", "/reader.py", "cycle", "smb", f"//127.0.0.1/{s.a.share}", FOLDER, str(mb), timeout=3600)
            try: x = json.loads(o.strip().splitlines()[-1])
            except (ValueError, IndexError): x = {"errors": [o[-200:]]}
            c.ok(code == 0, f"SMB: {mb} MB in {x.get('files')} files written and read back, {len(x.get('bad', []))} wrong, errors {x.get('errors', [])[:2]}")
        at = RS.user()
        top = os.path.join(at, s.a.share, FOLDER)
        old = [d for d in (os.listdir(top) if os.path.isdir(top) else []) if os.path.isdir(os.path.join(top, d)) and time.time() - os.path.getmtime(os.path.join(top, d)) > 86400 and d not in ("home", "guard-src")]
        for d in old: shutil.rmtree(os.path.join(top, d), ignore_errors=True)
        for p in ("/shares", "/array", "/pools"): L.call("GET", p, sock=L.STORAGE)
        for p in ("/docker", "/vms", "/notices", "/system/graphics", "/system"): L.call("GET", p)
        for n in random.sample(APPS, 1):
            try: L.wait_task(L.must("POST", f"/docker/apps/{n}/restart"), guard=s.g)
            except RuntimeError as e: c.fail(f"restart of {n}: {e}")
        u = L.call("POST", "/system/update/look", timeout=300)
        s.log(f"hour: {len(old)} old folders removed; update look {u[0]}; {c.fails or 'all fine'}")
        if s.home: s.home.hourly()

    def daily(s):
        c = s.ctx()
        st = s.store
        if st:
            top = os.path.join(RS.user(), FOLDER, f"day-{time.strftime('%Y%m%d')}")
            sums = RS.files(top, 300, 1, 64)
            st.cli("mover", "start", FOLDER); time.sleep(5)
            for _ in range(720):
                if (L.must("GET", "/mover", sock=L.STORAGE).get("now") or {}).get("state") not in ("moving", "waiting"): break
                time.sleep(5)
            RS.drop_caches()
            c.ok(not RS.wrong(sums), "mover run in memory: files unchanged")
            if not s.home:  # weekly in the home profile
                st.cli("parity", "check"); time.sleep(5); a = st.idle()
                lc = a.get("last_check") or {}
                c.ok(lc.get("errors", 1) == 0, f"parity check in memory: {lc.get('outcome')}, {lc.get('errors')} errors")
            j = s.backup.get("jobs")
            if j and s.sums:
                ch = s.change_a_little()
                run = s.start_backup(j)
                c.ok(run.get("state") == "done", f"backup to memory after {ch[0]} files changed, {ch[1]} new, {ch[2]} deleted: {run.get('state')}, {run.get('files')} files {run.get('error', '')[:200]}")
                if run.get("state") == "asks": L.call("POST", f"/backup/jobs/{j}/answer", {"yes": True})  # so that the next day isn't stuck too
            shutil.rmtree(top, ignore_errors=True)
        if not s.home:
            s.g.run(["zpool", "scrub", "-w", s.a.pool], timeout=6 * 3600)
            z = L.sh(["zpool", "status", s.a.pool], check=False)[1]
            c.ok("No known data errors" in z, f"zpool scrub {s.a.pool}")
        i = [g for g in L.gpus(s.h) if g["vendor"] == "intel" and g["render"]]
        if i:
            t0 = time.time()
            code, o = S.client(c, "bash", "-c", S.intel_script(i[0]["render"], 120), extra=["--device", i[0]["render"]], timeout=900)
            c.ok("VAAPI-DONE" in o and not S.xid(t0), f"2 minutes of Intel VA-API: {o[-160:]}")
        t = trends(s.rows(time.time() - 86400))
        s.log("day:", c.fails or "all fine", "| growth:", t or "none")
        s.state["summary"] = {"time": int(time.time()), "fails": c.fails, "growth": t}

    def loop(s, until):
        while time.time() < until:
            s.g.check()
            now = time.time()
            if due(now, s.state["sample"], 600): s.sample(); s.state["sample"] = now
            if due(now, s.state["copy"], 3600): s.copy_day(); s.state["copy"] = now
            hour = int(now // 3600)
            if hour != s.state["hour"] and time.localtime(now).tm_min >= s.state["next_minute"]:
                s.state["hour"], s.state["next_minute"] = hour, random.randint(0, 59)
                try: s.hourly()
                except (G.Stop, KeyboardInterrupt): raise
                except Exception as e: s.log("hour: ERROR", repr(e)[:300])
            ev = getattr(s.a, "every", 0) or 0
            if (due(now, s.state["day"], ev * 3600) and now - s.g.ssd.start > 1800 if ev else H.at(now, s.state["day"], 1) if s.home else due(now, s.state["day"], 86400) and now - s.g.ssd.start > 1800):
                s.state["day"] = now
                try: s.daily()
                except (G.Stop, KeyboardInterrupt): raise
                except Exception as e: s.log("day: ERROR", repr(e)[:300])
            if s.home: s.home.tick(now)
            with open(os.path.join(DIR, "state.json"), "w") as f: json.dump({**s.state, "totals": s.g.totals(), "temps": s.g.temps}, f)
            time.sleep(20)


def cleanup(log, share="Test"):
    for n in APPS: S.remove("/docker/apps/" + n)
    S.docker_leftovers()
    S.forget_gone()
    try:
        with open(os.path.join(DIR, "backup.json")) as f: b = json.load(f)
        for k in ("jobs", "sets", "places"):
            if b.get(k): L.call("DELETE", f"/backup/{k}/{b[k]}")
    except (OSError, ValueError): pass
    try:  # a weekly check of the guard that didn't end
        v = L.must("GET", "/backup")
        for k in ("jobs", "sets", "places"):
            for x in v.get(k) or []:
                if x.get("name") == f"{L.LABEL}-guard": L.call("DELETE", f"/backup/{k}/{x['id']}")
    except Exception: pass
    at = RS.user()
    shutil.rmtree(os.path.join(at, share, FOLDER), ignore_errors=True)
    shutil.rmtree(os.path.join(at, share, "arknas-hw-soak-big"), ignore_errors=True)
    RS.teardown(log)
    for f in ("backup.json", "state.json", "backup-sums.json"):
        p = os.path.join(DIR, f)
        if os.path.exists(p): os.remove(p)


def main(argv=None):
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("what", choices=["start", "stop", "run", "status", "cleanup"])
    p.add_argument("--dry-run", action="store_true")
    p.add_argument("--days", type=float, default=7)
    p.add_argument("--pool", default="fast"); p.add_argument("--share", default="Test")
    p.add_argument("--ssd-gb-day", type=float, default=None, help="2, and with --profile home 2 + 1.5 x --copy-gb"); p.add_argument("--stick-mb-day", type=float, default=10)
    p.add_argument("--profile", choices=["plain", "home"], default="plain", help="home: a busy home on top (soakhome.py)")
    p.add_argument("--apps", default="", help="with --profile home: installed apps that should keep running, such as jellyfin,immich")
    p.add_argument("--copy-gb", type=float, default=4, help="with --profile home: the daily large copy over SMB")
    p.add_argument("--every", type=float, default=0, help="with --profile home: a short timeline; the day's work, the parity check and the large copy every this many hours, the weekly work every 3 times that")
    p.add_argument("--parity", choices=["weekly", "nightly"], default="weekly", help="with --profile home: when the RAM array gets its parity check (nightly at 02:00)")
    p.add_argument("--gpu-vm", default="", help="with --profile home: a machine with the graphics card, started every 3 days")
    a = p.parse_args(argv if argv is not None else sys.argv[1:])
    try: H.parse_apps(a.apps)
    except ValueError as e: p.error(str(e))
    if a.gpu_vm and not H.NAME.match(a.gpu_vm): p.error(f"{a.gpu_vm!r} isn't the name of a machine")
    if not 0.5 <= a.copy_gb <= 64: p.error("--copy-gb is from 0.5 to 64")
    if a.ssd_gb_day is None: a.ssd_gb_day = 2 + (1.5 * a.copy_gb if a.profile == "home" else 0)
    me = os.path.abspath(__file__)
    if a.what == "stop":
        if a.dry_run: print(f"would run: systemctl stop {UNIT}"); return 0
        return subprocess.call(["systemctl", "stop", UNIT])
    if a.what == "status":
        print(L.Host().read(os.path.join(DIR, "state.json"), "no state; it doesn't run"))
        try:
            with open(H.HOME) as f: print(json.dumps({"home": H.home_summary(json.load(f))}, indent=1))
        except (OSError, ValueError): pass
        return 0
    h = L.Host(dry=a.dry_run)
    log = L.Report("soak", dry=a.dry_run or a.what == "start")
    if a.what == "cleanup":
        if a.dry_run: log("would remove: its containers, backup job, set and destination, the folder", FOLDER, "in the share, RAM storage"); return 0
        cleanup(log, a.share); return 0
    try: r = L.roles(h, a.pool)
    except L.Refused as e: log("REFUSED:", e); return 3
    log(f"drives: stick {r['stick']}, pool {a.pool} on {r['pool']}, protected (never touched) {r['protected']}")
    log(f"budgets each day: SSD {a.ssd_gb_day} GB, stick {a.stick_mb_day} MB; for {a.days} days")
    log("hourly: SMB write/read 20-70 MB to", a.share, "/", FOLDER, "; listings; restarts of", ", ".join(APPS), "; update look; pages")
    log("daily: parity check of a 3.75 GB array in memory, mover run, backup to memory, zpool scrub", a.pool, "; 2 min Intel VA-API if there is one; growth summary")
    log("every 10 min: health to", CSV)
    if a.profile == "home":
        log("profile home: apps kept running:", H.parse_apps(a.apps) or "none", "- hourly: running, page answers, 1-2 GETs; their memory and processor in", CSV)
        log(f"  daily 03:00: {a.copy_gb} GB over SMB to {a.share} and back, sha256, MB/s; skipped below 20% free")
        ev = getattr(a, "every", 0) or 0
        if ev: log(f"  short timeline: parity check every {ev:g} h, the large copy every {ev:g} h (half a period later), the day's work every {ev:g} h, the weekly work every {3 * ev:g} h; the times below don't apply")
        elif getattr(a, "parity", "weekly") == "nightly": log("  nightly 02:00: parity check (no corrections) of the RAM array")
        log(f"  Sunday 04:00: {'' if getattr(a, 'parity', 'weekly') == 'nightly' else 'parity check (no corrections) of the RAM array; '}scrub of {a.pool} and the RAM pool; restore of 5 files; the backup guard on a throwaway job")
        log(f"  every 3 days 14:00: " + (f"machine {a.gpu_vm} started, shut down, host checked" if a.gpu_vm else "no --gpu-vm, nothing"))
        log("  instead of daily: the parity check and the scrub are weekly; the day's own work is at 01:00")
    if a.dry_run: return 0
    if os.geteuid() != 0: log("run it as root"); return 3
    if a.what == "start":
        if subprocess.call(["systemctl", "is-active", "--quiet", UNIT]) == 0: log("it runs already"); return 1
        argv = ["systemd-run", "--unit", UNIT, "--collect", "--property=KillSignal=SIGTERM", "--property=TimeoutStopSec=900",
                "--setenv=PYTHONUNBUFFERED=1", sys.executable, me, "run", "--days", str(a.days), "--pool", a.pool, "--share", a.share,
                "--ssd-gb-day", str(a.ssd_gb_day), "--stick-mb-day", str(a.stick_mb_day), "--profile", a.profile, "--apps", a.apps,
                "--copy-gb", str(a.copy_gb), "--gpu-vm", a.gpu_vm, "--parity", a.parity, "--every", str(a.every)]
        code = subprocess.call(argv)
        print(f"started: journalctl -fu {UNIT}; stop with: {me} stop")
        return code
    g = G.Guard(h, r, int(a.ssd_gb_day * L.GB), int(a.stick_mb_day * L.MB), daily=True, state=os.path.join(DIR, "guard-state.json"), log=log).start()
    signal.signal(signal.SIGTERM, lambda n, _: g.halt(G.Stop("stopped")))
    signal.signal(signal.SIGINT, lambda n, _: g.halt(G.Stop("stopped")))
    s, code = Soak(a, h, r, g, log), 0
    try:
        s.begin()
        s.loop(time.time() + a.days * 86400)
    except G.Stop as e:
        code = 0 if str(e) == "stopped" else 2
    except Exception as e:
        log("ERROR:", repr(e)[:600]); code = 1
    finally:
        cleanup(log, a.share)
        t = g.end()
        log("growth over the whole run:", trends(s.rows(0)) or "none")
        log(f"written: SSD {G.mb(t['ssd_bytes'])} MB, stick {G.mb(t['stick_bytes'])} MB; report {log.file}")
    return code


if __name__ == "__main__":
    sys.exit(main())
