#!/usr/bin/env python3
"""The full stress suite for an ArkNAS PC. Runs on the PC itself, as root, under the drive guard.

  stress.py [--dry-run] [STEP ...]     steps: ram-storage pool-full ssd-read api docker vms gpu igpu (default: all)
  stress.py --risky [STEP ...]         also oom and ssd-detach, which may need someone at the machine
  stress.py cleanup                    takes away what an earlier run left, any number of times

The step "restarts" runs from another computer: restarts.sh. The report goes to
/run/arknas-stress/report-TIME.txt (tmpfs) and is printed at the end.
"""
import argparse, concurrent.futures as cf, hashlib, json, os, random, re, secrets, shlex, shutil, signal, socket, ssl, sys, threading, time, urllib.parse
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import hwlib as L, guard as G, ramdisks as R, ramstore as RS

HERE = os.path.dirname(os.path.abspath(__file__))
STEPS = ["ram-storage", "pool-full", "ssd-read", "api", "docker", "vms", "gpu", "igpu"]
RISKY = ["oom", "ssd-detach"]  # only with --risky: they may need someone at the machine
IMAGE = "arknas-hw-client:1"
SMALL = ["alpine:3", "busybox:1", "nginx:alpine"]  # the only images that are pulled, once
READSET = "arknas-hw-read"
# parity, 3 data disks, a spare for a replacement; btrfs 2, zfs 2, encrypted 1, in MB
RAM_SIZES = [3072, 3072, 3072, 3072, 3072, 1024, 1024, 1024, 1024, 1024]
FULL_SIZES = [1024]  # the pool that is filled


class Skip(Exception):
    """A step that can't run here. Not a failure."""


class Ctx:
    def __init__(s, args, h, r, g, log):
        s.a, s.h, s.r, s.g, s.log, s.undo, s.fails = args, h, r, g, log, [], []
    def fail(s, what): s.fails.append(what); s.log("FAIL:", what)
    def ok(s, cond, what):
        if cond: s.log("ok:", what)
        else: s.fail(what)
        return cond
    def later(s, f, *a): s.undo.append((f, a))
    def unwind(s):
        while s.undo:
            f, a = s.undo.pop()
            try: f(*a)
            except Exception as e: s.log("cleanup:", f.__name__, repr(e)[:200])


# ---- containers that are only helpers --------------------------------------------------------

def client(c, *cmd, name=None, extra=(), timeout=3600, check=False):
    """Runs the client image once, with its work folder on tmpfs. Returns (code, output)."""
    n = name or f"{L.LABEL}-c{secrets.token_hex(3)}"
    argv = ["docker", "run", "--rm", "--name", n, "--label", f"{L.LABEL}=1", "--network", "host", "--tmpfs", "/work:size=2g",
            "-v", f"{HERE}/client/reader.py:/reader.py:ro", *extra, IMAGE, *cmd]
    return c.g.run(argv, timeout=timeout, check=check)


def build_client(c):
    if L.sh(["docker", "image", "inspect", IMAGE], check=False)[0] == 0: return
    c.log("building the client image (its layers count against the SSD budget)")
    c.g.run(["docker", "build", "-q", "-t", IMAGE, f"{HERE}/client"], timeout=3600)


def pull_small(c):
    for i in SMALL:
        if L.sh(["docker", "image", "inspect", i], check=False)[0]: c.g.run(["docker", "pull", "-q", i], timeout=1800)


def docker_leftovers():
    L.sh(f"docker ps -aq --filter label={L.LABEL}=1 | xargs -r docker rm -f", check=False)


def remove(path):
    """Removes a container or group through ArkNAS, and waits until it's gone."""
    s, d = L.call("DELETE", path)
    if s < 300:
        try: L.wait_task(d, timeout=300)
        except RuntimeError: pass


def forget_gone():
    """ArkNAS keeps the description of each removed container and group (docker/gone/) so that it
    can be installed again. Those of these tests are forgotten through its own route."""
    s, d = L.call("GET", "/docker/gone")
    for g in (d if s == 200 and isinstance(d, list) else []):
        if g.get("name", "").startswith(L.LABEL):
            L.call("DELETE", "/docker/gone/" + urllib.parse.quote(g["name"], safe="") + ("?stack=1" if g.get("stack") else ""))


# ---- 1. storage on RAM disks ----------------------------------------------------------------

def ram_storage(c):
    st = RS.Store(c.g, c.log)
    c.later(RS.teardown, c.log)
    try: why = RS.refusals()
    except Exception as e: raise Skip(f"ArkNAS's storage service doesn't answer: {e}")
    if why: raise Skip("; ".join(why))
    if any(n.startswith("hw") for n in RS.pools()): raise Skip("pools of an earlier run are there; run `stress.py cleanup`")
    ds = st.begin(RAM_SIZES)
    par, data, spare, bt, zf, en = ds[0], ds[1:4], ds[4], ds[5:7], ds[7:9], ds[9]
    st.array(par, data)
    c.ok(all(s.get("mounted") for s in RS.arr()["slots"] if not s.get("parity")), "the array started with every data disk mounted")
    st.share("arknas-hw-arr", "--primary", "array")
    st.pool("hwbt", bt, "btrfs", "raid1")
    st.pool("hwzf", zf, "zfs", "mirror")
    enc = not (L.must("GET", "/unlock", sock=L.STORAGE) or {}).get("ways") and not any(p.get("encrypted") for p in RS.pools().values() if not p["name"].startswith("hw"))
    if enc: st.pool("hwen", [en], "btrfs", encrypt=True)
    else: c.log("skipped the encrypted pool: the server has encrypted storage, or ways to open it, of its own")
    st.share("arknas-hw-mix", "--primary", "pool:hwbt", "--secondary", "array", "--mover", "to-secondary")
    top = RS.user()
    sums = RS.files(f"{top}/arknas-hw-arr", 600, 4, 128)
    mix = RS.files(f"{top}/arknas-hw-mix", 1500, 3, 96)
    zs = RS.files(RS.mounted("hwzf") + "/arknas-hw", 300, 2, 64)
    c.log(f"files written: {len(sums) + len(mix) + len(zs)}")

    def parity_check(what):
        st.cli("parity", "check")
        time.sleep(5); a = st.idle()
        last = a.get("last_check") or {}
        c.ok(last.get("errors", 1) == 0 and last.get("outcome", "").lower() not in ("failed", "cancelled"), f"{what}: parity check without errors ({last.get('outcome')}, {last.get('errors')} errors)")
    parity_check("after setting up")

    st.cli("mover", "start", "arknas-hw-mix"); time.sleep(5)
    for _ in range(720):
        c.g.check()
        if (L.must("GET", "/mover", sock=L.STORAGE).get("now") or {}).get("state") not in ("moving", "waiting"): break
        time.sleep(5)
    RS.drop_caches()
    c.ok(not RS.wrong(mix), "the mover moved many small and some large files, and each is unchanged")

    st.cli("pool", "scrub", "hwzf"); c.g.run(["zpool", "wait", "-t", "scrub", "hwzf"], timeout=3600)
    s = L.sh(["zpool", "status", "hwzf"], check=False)[1]
    c.ok("errors: No known data errors" in s and not RS.wrong(zs), "ZFS scrub of hwzf finds nothing, and the files are unchanged")

    if enc:
        es = RS.files(RS.mounted("hwen") + "/arknas-hw", 100, 1, 32)
        st.cli("pool", "close", "hwen")
        c.ok(RS.pools()["hwen"]["state"] in ("closed", "locked"), "the encrypted pool closes")
        st.cli("pool", "open", "hwen", "--key-file", st.key)
        RS.drop_caches()
        c.ok(RS.pools()["hwen"]["state"] == "open" and not RS.wrong(es), "and opens again with its key, with every file unchanged")

    # faults under disk 2: a range that can't be read
    d2 = data[1]
    R.fault(d2, "badrange"); RS.drop_caches()
    bad = RS.wrong(sums)
    sl = st.slot("disk 2")
    c.ok(not bad, f"with read errors on disk 2, every file is still right ({sl['condition']}, {sl['errors']} errors, from parity: {sl.get('from_parity')})")
    R.fault(d2, "linear")
    notes(c, "read errors on disk 2")
    # a slow disk during a check. RAM disks are checked in seconds; with 40 ms on each request of
    # disk 1 it takes about half a minute.
    R.fault(data[0], "delay", 40)
    st.cli("parity", "check"); time.sleep(10)
    w = RS.arr().get("work") or {}
    c.log(f"parity check with a slow disk 1: {w.get('percent')}% after 10 s")
    # a disk that vanishes during that check: the check reads it, can't write back what it
    # makes from parity, and the driver takes it out of use. A disk that vanishes while
    # nothing reads or writes it isn't noticed before something does.
    running = bool(RS.arr().get("work"))
    R.vanish(data[2]); st.idle()
    R.fault(data[0], "linear")
    c.ok(st.slot("disk 1")["condition"] == "ok", "a slow disk isn't taken out of use")
    sl = st.slot("disk 3")
    c.ok(running and sl["condition"] != "ok", f"a disk that vanishes during a check is taken out of use ({sl['condition']}, check still running then: {running})")
    RS.drop_caches()
    c.ok(not RS.wrong(sums), "and the files are read from parity, unchanged")
    notes(c, "disk 3 vanished")
    R.back(data[2])
    # it comes back: the same disk again, rebuilt from parity
    st.cli("array", "stop"); st.idle()
    st.cli("disk", "replace", "disk 3", "--disk", data[2].serial, "--erase", data[2].serial)  # it starts the array and the rebuild
    time.sleep(5); st.idle()
    RS.drop_caches()
    c.ok(st.slot("disk 3")["condition"] == "ok" and not RS.wrong(sums), "disk 3 is rebuilt from parity, and the files are unchanged")
    # disk 2 is replaced by the spare
    st.cli("array", "stop"); st.idle()
    st.cli("disk", "replace", "disk 2", "--disk", spare.serial, "--erase", spare.serial)  # it starts the array and the rebuild
    time.sleep(5); st.idle()
    RS.drop_caches()
    c.ok(st.slot("disk 2")["condition"] == "ok" and not RS.wrong(sums) and not RS.wrong(mix), "disk 2 replaced by another one, rebuilt from parity, every file unchanged")
    parity_check("after the rebuilds")


def notes(c, when):
    a = RS.arr()
    n = [x.get("text", "") for x in a.get("notices", []) + a.get("alerts", [])]
    c.log(f"{when}: notices of the array: {n[:6]}")
    k = L.must("GET", "/notices") or {}
    c.log(f"{when}: newest notifications: {[x.get('title') for x in (k.get('notices') or [])[:5]]}")


# ---- a full pool, in memory ------------------------------------------------------------------

FULL = "hwfull"


def sha_file(p):
    h = hashlib.sha256()
    try:
        with open(p, "rb") as f:
            while b := f.read(4 * L.MB): h.update(b)
    except OSError: return ""
    return h.hexdigest()


def said_full(name):
    """What ArkNAS says about a full pool: its alerts, the pool's problems, and notifications."""
    a = [x.get("text", "") for x in (RS.arr().get("alerts") or []) if name in x.get("text", "") or name in x.get("what", "")]
    p = RS.pools().get(name, {}).get("problems") or []
    n = [x.get("title", "") + " " + x.get("text", "") for x in ((L.call("GET", "/notices")[1] or {}).get("notices") or [])[:20] if name in x.get("title", "") + x.get("text", "")]
    return a + [str(x) for x in p] + n


def answers(web):
    """Seconds for the API and the start page, or None if one doesn't answer."""
    t0 = time.time()
    try:
        for p, k in (("/array", L.STORAGE), ("/shares", L.STORAGE), ("/pools", L.STORAGE)): L.must("GET", p, sock=k, timeout=15)
        L.must("GET", "/system", timeout=15)
        if web.ask("GET", "/", t=15)[0] not in (200, 302, 303): return None
    except Exception: return None
    return round(time.time() - t0, 2)


def pool_full(c):
    try: why = RS.refusals()
    except Exception as e: raise Skip(f"ArkNAS's storage service doesn't answer: {e}")
    if why: raise Skip("; ".join(why))
    build_client(c)
    st = RS.Store(c.g, c.log)
    c.later(RS.teardown, c.log)
    ds = st.begin(FULL_SIZES)
    st.pool(FULL, ds, "btrfs")
    st.share(f"{RS.PREFIX}-full", "--primary", f"pool:{FULL}", "--secondary", "none", "--smb", "yes", "--access", "public")
    time.sleep(10)
    top = os.path.join(RS.mounted(FULL), f"{RS.PREFIX}-full")
    web = Web()
    smb = lambda cmd: client(c, "bash", "-c", f"head -c {32 * L.MB} /dev/urandom > /work/f && smbclient //127.0.0.1/{RS.PREFIX}-full -N -E -c '{cmd}'", timeout=300)
    code, o = smb("put /work/f before")
    c.ok(code == 0, f"SMB writes to the share while there is room: {o[-160:]}")
    first = {os.path.join(top, "before"): sha_file(os.path.join(top, "before"))}
    total, err = RS.fill(os.path.join(top, "fill"), c.log)
    f, size = RS.free(top)
    c.ok(err is not None and f < 0.02 * size, f"the pool is full: {f // L.MB} MB of {size // L.MB} MB free ({err!r})")
    told = []
    for _ in range(60):  # ArkNAS looks every few minutes at most
        c.g.check(); told = said_full(FULL)
        if told: break
        time.sleep(5)
    c.ok(bool(told), f"ArkNAS says that {FULL} is full: {told[:3]}")
    sh_ = next((x for x in RS.shares() if x["name"] == f"{RS.PREFIX}-full"), {})
    c.ok(sh_.get("free_bytes", 1) < 0.02 * size, f"the share shows little free space: {sh_.get('free_bytes')}")
    t0 = time.time(); code, o = smb("put /work/f full")
    c.ok(code != 0 and time.time() - t0 < 120 and re.search(r"DISK_FULL|NO_SPACE|No space|DISK FULL", o, re.I), f"an SMB write fails cleanly, in {time.time() - t0:.0f} s: {o[-200:]}")
    c.ok(answers(web) is not None, f"the API and the start page answer while it's full ({answers(web)} s)")
    shutil.rmtree(os.path.join(top, "fill"), ignore_errors=True); os.sync()
    for _ in range(36):
        f2, _ = RS.free(top)
        if f2 > size // 3: break
        time.sleep(5)
    c.ok(f2 > size // 3, f"deleting frees space: {f2 // L.MB} MB free")
    for _ in range(60):
        c.g.check()
        if not said_full(FULL): break
        time.sleep(5)
    c.ok(not said_full(FULL), f"and ArkNAS stops saying it's full: {said_full(FULL)[:2]}")
    code, o = smb("put /work/f after; get after /work/g")
    c.ok(code == 0, f"SMB writes and reads again: {o[-160:]}")
    c.ok(not RS.wrong(first) and answers(web) is not None, "the file from before is unchanged, and everything answers")


# ---- risky: memory runs out, the pool's SSD goes away ----------------------------------------

def oom(c):
    """An unlimited container takes all the memory. The kernel must end it, and nothing of ArkNAS."""
    build_client(c)
    before = {u: (v["pid"], v["restarts"]) for u, v in L.snapshot(c.h, time.time())["services"].items()}
    web = Web(); t0 = time.time()
    was = c.g.least; c.g.least = 0  # the guard would stop it first
    c.later(setattr, c.g, "least", was)
    name = f"{L.LABEL}-oom"
    c.later(L.sh, ["docker", "rm", "-f", name], 60, False)
    hog = "import time\nx = []\nwhile True:\n    x.append(b\"x\" * (256 << 20))  # written, so that it really takes memory\n    time.sleep(0.05)\n"
    res = {}
    th = threading.Thread(target=lambda: res.update(r=L.sh(["docker", "run", "--name", name, "--label", f"{L.LABEL}=1", IMAGE, "python3", "-c", hog], timeout=1800, check=False)), daemon=True)
    th.start()
    slow = []
    while th.is_alive():
        th.join(5); slow.append(answers(web))
    st = L.sh(["docker", "inspect", "-f", "{{.State.OOMKilled}} {{.State.ExitCode}}", name], check=False)[1]
    k = L.sh(["bash", "-c", f"journalctl -k --since @{int(t0)} -o cat | grep -iE 'out of memory|oom-kill|killed process' | tail -8"], check=False)[1]
    after = {u: (v["pid"], v["restarts"]) for u, v in L.snapshot(c.h, time.time())["services"].items()}
    c.ok("137" in st or "true" in st, f"the kernel ended the container ({st.strip()}): {k[-300:]}")
    c.ok(after == before, f"no ArkNAS service was ended or restarted: {[u for u in before if after.get(u) != before[u]]}")
    c.ok(answers(web) is not None, f"the API and the page answer afterwards; while it ran, {sum(x is None for x in slow)} of {len(slow)} looks got no answer")


def detach_target(h, r, pool):
    """The one disk of the pool that may be taken away for a moment: the pool is "fast", it has a
    single disk, and that disk is on USB. Anything else is refused."""
    if pool != "fast": raise L.Refused(f"only the pool fast may lose its disk, not {pool}")
    if len(r["pool"]) != 1: raise L.Refused(f"the pool fast has {len(r['pool'])} disks; only one on USB is allowed")
    d = r["pool"][0]
    if d == r["stick"] or d in r["protected"] or d.startswith("nvme") or not d.startswith("sd"):
        raise L.Refused(f"{d} isn't a USB disk of the pool")
    path = h.realpath(f"/sys/block/{d}")
    if "/usb" not in path: raise L.Refused(f"{d} isn't on USB ({path})")
    if not h.exists(f"/sys/block/{d}/device/delete"): raise L.Refused(f"{d} can't be taken away by the kernel")
    return d


def ssd_detach(c):
    d = detach_target(c.h, c.r, c.a.pool)
    L.check_argv([d], c.r)
    host = re.search(r"/(host\d+)/", os.path.realpath(f"/sys/block/{d}/device"))
    if not host: raise Skip(f"the SCSI host of {d} can't be found")
    build_client(c)
    at = RS.user()
    top = os.path.join(at, c.a.share, READSET + "-detach")
    c.later(shutil.rmtree, top, True)
    man = {}
    os.makedirs(top, exist_ok=True)
    for i in range(8):  # 512 MB, written once
        p = os.path.join(top, f"f{i}.bin"); b = os.urandom(64 * L.MB)
        with open(p, "wb") as f: f.write(b)
        man[f"{READSET}-detach/f{i}.bin"] = hashlib.sha256(b).hexdigest()
    os.sync()
    mdir = os.path.join(L.RUN, "detach"); os.makedirs(mdir, exist_ok=True)
    with open(f"{mdir}/manifest.json", "w") as f: json.dump(man, f)
    res = {}
    th = threading.Thread(target=lambda: res.update(r=client(c, "python3", "/reader.py", "read", "smb", "240", "/m/manifest.json", f"//127.0.0.1/{c.a.share}", extra=["-v", f"{mdir}:/m:ro"], timeout=1200)), daemon=True)
    th.start(); time.sleep(30)
    c.log(f"taking {d} away (pool {c.a.pool}, {host[1]})")
    with open(f"/sys/block/{d}/device/delete", "w") as f: f.write("1")
    t0 = time.time(); seen, hung = None, []
    for _ in range(24):
        t1 = time.time()
        try:
            p = L.must("GET", "/pools", sock=L.STORAGE, timeout=15)
            x = next((q for q in p if q["name"] == c.a.pool), {})
            if x.get("degraded") or x.get("missing") or x.get("problems") or x.get("state") != "open": seen = x; break
        except Exception as e: hung.append(repr(e)[:80])
        if time.time() - t1 > 14: hung.append("slow")
        time.sleep(5)
    c.ok(seen is not None, f"ArkNAS shows the pool's disk as missing after {time.time() - t0:.0f} s: {json.dumps(seen)[:300] if seen else ''}")
    c.ok(not hung and answers(Web()) is not None, f"its API and page don't hang meanwhile: {hung[:4]}")
    with open(f"/sys/class/scsi_host/{host[1]}/scan", "w") as f: f.write("- - -")
    time.sleep(15)
    L.sh(["zpool", "clear", c.a.pool], check=False, timeout=300)
    ok = False
    for _ in range(60):
        z = L.sh(["zpool", "list", "-Ho", "health", c.a.pool], check=False, timeout=60)[1].strip()
        if z == "ONLINE": ok = True; break
        time.sleep(5)
    c.ok(ok, f"after a rescan the pool is ONLINE again ({z})")
    th.join(1200)
    code, o = res.get("r", (1, ""))
    c.log(f"the reader during it: {o.strip().splitlines()[-1][:300] if o.strip() else code}")
    st = L.sh(["zpool", "status", c.a.pool], check=False)[1]
    c.ok("No known data errors" in st and not RS.wrong({os.path.join(at, c.a.share, k): v for k, v in man.items()}), "no file is damaged")
    r2 = L.roles(c.h, c.a.pool)
    c.ok(r2["protected"] == c.r["protected"], f"no other disk changed: {r2['protected']}")
    c.r.update(r2)  # the disk may have another name now


# ---- 2. reading from the real pool ----------------------------------------------------------

def ssd_read(c):
    sh = next((s for s in RS.shares() if s["name"] == c.a.share), None)
    if not sh: raise Skip(f"there is no share {c.a.share}")
    at = RS.user()
    top = f"{at}/{c.a.share}/{READSET}"
    build_client(c)
    c.later(lambda: shutil.rmtree(top, ignore_errors=True))
    man, gb = {}, c.a.read_gb
    os.makedirs(top, exist_ok=True)
    big = gb // 2; small = (gb * L.GB - big * L.GB) // (256 * 1024)
    for i in range(big + small):
        c.g.check()
        n = f"{READSET}/{'big' if i < big else 'small/' + str(i % 64)}/f{i}.bin"
        p = f"{at}/{c.a.share}/{n}"; os.makedirs(os.path.dirname(p), exist_ok=True)
        size, h = (L.GB if i < big else 256 * 1024), hashlib.sha256()
        with open(p, "wb") as f:
            left = size
            while left: b = os.urandom(min(left, 4 * L.MB)); f.write(b); h.update(b); left -= len(b)
        man[n] = h.hexdigest()
    os.sync()
    mdir = os.path.join(L.RUN, "readset"); os.makedirs(mdir, exist_ok=True)
    with open(f"{mdir}/manifest.json", "w") as f: json.dump(man, f)
    c.log(f"{gb} GB written once: {big} files of 1 GB and {small} of 256 KB")
    # NFS for the share, only for this step
    nfs = sh.get("nfs", {}).get("export") == "yes"
    if not nfs:
        L.sh(["arknas", "share", "set", c.a.share, "--nfs", "yes", "--nfs-access", "secure", "--yes"])
        c.later(L.sh, ["arknas", "share", "set", c.a.share, "--nfs", "no", "--yes"])
    if not (L.must("GET", "/array/settings", sock=L.STORAGE).get("nfs") or {}).get("enabled"):
        L.sh(["arknas", "settings", "set", "--nfs-service", "yes", "--yes"])
        c.later(L.sh, ["arknas", "settings", "set", "--nfs-service", "no", "--yes"])
    time.sleep(10)
    ex = next((w[0] for l in L.Host().read("/etc/exports").splitlines() if (w := shlex.split(l, comments=True)) and w[0].rstrip("/").endswith("/" + c.a.share)), None)
    secs = c.a.minutes * 60
    jobs = [("smb", f"//127.0.0.1/{c.a.share}")] * c.a.clients + ([("nfs", f"127.0.0.1:{ex}")] * c.a.clients if ex else [])
    if not ex: c.fail("the share isn't exported over NFS, so only SMB is read")
    def one(j):
        kind, src = j
        extra = ["-v", f"{mdir}:/m:ro"] + (["--privileged"] if kind == "nfs" else [])
        code, o = client(c, "python3", "/reader.py", "read", kind, str(secs), "/m/manifest.json", src, extra=extra, timeout=secs + 900)
        try: return kind, json.loads(o.strip().splitlines()[-1])
        except (ValueError, IndexError): return kind, {"errors": [o[-300:]], "bad": []}
    with cf.ThreadPoolExecutor(len(jobs)) as ex_:
        res = list(ex_.map(one, jobs))
    for kind, x in res:
        c.ok(not x.get("bad") and not x.get("errors"), f"{kind} reader: {x.get('reads')} files, {round(x.get('bytes', 0) / L.GB, 1)} GB, {x.get('lists')} listings, {len(x.get('bad', []))} wrong, errors {x.get('errors', [])[:3]}")
    c.g.run(["zpool", "scrub", "-w", c.a.pool], timeout=6 * 3600)
    s = L.sh(["zpool", "status", c.a.pool], check=False)[1]
    c.ok("No known data errors" in s, f"zpool scrub {c.a.pool} finds nothing")


# ---- 3. the pages and the API ---------------------------------------------------------------

class Web:
    def __init__(s):
        k = L._Unix(L.MANAGER, 10); k.request("GET", "/ports"); p = json.loads(k.getresponse().read()); k.close()
        s.tls = p["secure"] or not p["http"]
        s.port = p["https"] if s.tls else p["http"]
        s.ctx = ssl.create_default_context(); s.ctx.check_hostname = False; s.ctx.verify_mode = ssl.CERT_NONE

    def sock(s, t=20):
        k = socket.create_connection(("127.0.0.1", s.port), t)
        return s.ctx.wrap_socket(k) if s.tls else k

    def ask(s, method, path, body=None, cookie=None, head=None, t=30):
        b = b"" if body is None else body if isinstance(body, bytes) else json.dumps(body).encode()
        h = {"Host": f"127.0.0.1:{s.port}", "Connection": "close", "Sec-Fetch-Site": "same-origin", "Content-Type": "application/json", **({"Cookie": cookie} if cookie else {}), **(head or {})}
        req = f"{method} {path} HTTP/1.1\r\n".encode() + b"".join(f"{k}: {v}\r\n".encode() for k, v in h.items()) + f"Content-Length: {len(b)}\r\n\r\n".encode() + b
        t0 = time.time(); k = s.sock(t); out = b""
        try:
            k.sendall(req)
            while x := k.recv(65536): out += x
        except OSError: pass
        finally: k.close()
        a, _, d = out.partition(b"\r\n\r\n"); m = re.match(rb"HTTP/1\.\d (\d+)", a)
        return (int(m[1]) if m else 0), a.decode("latin1"), d, time.time() - t0


def restarts(h): return {u: v["restarts"] for u, v in L.snapshot(h, time.time())["services"].items()}


def api(c):
    w = Web(); before = restarts(c.h); t0 = time.time()
    name, pw = f"{L.LABEL}-{secrets.token_hex(3)}", secrets.token_urlsafe(24)  # the password is never printed
    L.must("PUT", "/users/" + name, {"password": pw, "role": "admin", "shares": False}, sock=L.STORAGE)
    c.later(L.call, "DELETE", "/users/" + name)
    def login():
        s, a, d, dt = w.ask("POST", "/api/v1/auth/login", {"name": name, "password": pw})
        m = re.search(r"(?im)^Set-Cookie:\s*([^;\r\n]+)", a)
        return s, (m[1] if m else None), dt
    s, ck, _ = login()
    if not c.ok(s == 200 and ck, f"the throwaway administrator signs in ({s})"): return
    reads = ["/api/v1/system", "/api/v1/shares", "/api/v1/docker", "/api/v1/vms", "/api/v1/notices", "/api/v1/array", "/api/v1/pools", "/api/v1/system/graphics", "/api/v1/users", "/"]
    times, codes, lock = [], {}, threading.Lock()
    end = time.time() + c.a.api_minutes * 60
    def session(i):
        s, ck, dt = login()
        while time.time() < end and c.g.why is None:
            for p in random.sample(reads, 4):
                s, a, d, dt = w.ask("GET", p, cookie=ck)
                with lock: times.append(dt); codes[s] = codes.get(s, 0) + 1
            if random.random() < 0.1:
                s, ck2, dt = login()
                with lock: times.append(dt); codes[s] = codes.get(s, 0) + 1
                ck = ck2 or ck
    with cf.ThreadPoolExecutor(c.a.sessions) as ex: list(ex.map(session, range(c.a.sessions)))
    times.sort()
    p95 = times[int(len(times) * 0.95)] if times else 0
    c.ok(not any(k >= 500 for k in codes), f"{len(times)} requests from {c.a.sessions} sessions: answers {codes}")
    c.ok(p95 < c.a.p95 and (times[-1] if times else 0) < 10 * c.a.p95, f"response time p50 {times[len(times) // 2] if times else 0:.2f} s, p95 {p95:.2f} s, most {times[-1] if times else 0:.2f} s (limit p95 {c.a.p95} s)")
    # nonsense, too much and too slow
    odd = []
    for p in ("/api/v1/auth/login", "/api/v1/docker/apps", "/api/v1/shares/x", "/api/v1/system/name", "/api/v1/vms/machines"):
        for body in (b"{", b"[]" * 100, b'{"a":' * 5000, b"\xff\xfe" * 100, b"{}" + b" " * (12 * L.MB), json.dumps({"name": "\x00" * 10}).encode()):
            s, a, d, dt = w.ask("PUT" if "login" not in p else "POST", p, body, cookie=ck, t=60)
            if s >= 500 or s == 0 and len(body) < L.MB: odd.append((p, len(body), s))
    c.ok(not odd, f"malformed and oversized bodies get no 5xx and no lost connection: {odd[:6]}")
    slow = []
    def slowloris():
        k = w.sock(60)
        try:
            k.sendall(b"GET / HTTP/1.1\r\nHost: x\r\n")
            for _ in range(20): time.sleep(3); k.sendall(b"X-a: b\r\n")
        except OSError: pass
        finally: k.close()
    th = [threading.Thread(target=slowloris, daemon=True) for _ in range(200)]
    [t.start() for t in th]; time.sleep(5)
    for _ in range(20):
        s, a, d, dt = w.ask("GET", "/api/v1/system", cookie=ck); slow.append((s, dt))
    [t.join(90) for t in th]
    c.ok(all(s == 200 and dt < 5 for s, dt in slow), f"200 slow clients don't keep others out: {[(s, round(dt, 1)) for s, dt in slow[:5]]}")
    raw = {"two lengths": f"POST /api/v1/auth/login HTTP/1.1\r\nHost: x\r\nContent-Length: 4\r\nContent-Length: 60\r\n\r\nabcd", "chunks and length": "POST /api/v1/auth/login HTTP/1.1\r\nHost: x\r\nContent-Length: 6\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n", "bytes": "\x00\xff" * 500, "header of 2 MB": "GET / HTTP/1.1\r\nHost: x\r\nX: " + "a" * 2000000 + "\r\n\r\n"}
    got = {}
    for k_, x in raw.items():
        so = w.sock(10); o = b""
        try:
            so.sendall(x.encode("latin1"))
            while y := so.recv(65536): o += y
        except OSError: pass
        finally: so.close()
        got[k_] = [int(m) for m in re.findall(rb"HTTP/1\.\d (\d+)", o)]
    c.ok(all(not any(s >= 500 or s == 200 for s in v) for v in got.values()), f"requests put together wrongly are refused: {got}")
    after = restarts(c.h)
    c.ok(after == before, f"no arknas service restarted: {before} -> {after}")
    pan = L.sh(["bash", "-c", f"journalctl --since @{int(t0)} -o cat | grep -cE '^panic:|^fatal error:|nil pointer|index out of range|concurrent map' || true"], check=False)[1]
    c.ok(pan.strip() in ("", "0"), f"no panic in the journal ({pan.strip()})")


# ---- 4. containers --------------------------------------------------------------------------

def counts():
    g = lambda cmd: len([l for l in L.sh(["bash", "-c", cmd], check=False)[1].splitlines() if l.strip()])
    return {"networks": g("docker network ls -q"), "veths": g("ip -o link show type veth"), "mounts": g("cat /proc/self/mounts"),
            "iptables": g("iptables-save 2>/dev/null; ip6tables-save 2>/dev/null"), "nft": g("nft list ruleset 2>/dev/null"), "containers": g("docker ps -aq")}


def app(name, image, cmd=None, devices=(), options="--tmpfs /tmp:size=16m --read-only", env=()):
    return {"app": {"name": name, "image": image, "network": "bridge", "restart": "never", "start": False, "options": options,
                    **({"command": cmd} if cmd else {}), "devices": [{"outside": d, "inside": d} for d in devices],
                    "variables": [{"name": k, "value": v} for k, v in env]}}


def docker_step(c):
    pull_small(c)
    n, rounds = c.a.containers, c.a.rounds
    names = [f"{L.LABEL}-d{i}" for i in range(n)]
    def gone():
        for x in names: remove("/docker/apps/" + x)
        remove(f"/docker/stacks/{L.LABEL}-g")
        forget_gone()
    c.later(gone)
    compose = "services:\n  web:\n    image: nginx:alpine\n    read_only: true\n    tmpfs: [/var/cache/nginx, /var/run, /tmp]\n  idle:\n    image: busybox:1\n    command: sleep 3600\n    read_only: true\n    tmpfs: [/tmp]\n"
    base, grew = None, {}
    for r in range(rounds):
        c.g.check()
        for i, x in enumerate(names):
            L.wait_task(L.must("PUT", "/docker/apps", app(x, SMALL[i % 2], "sleep 3600")), guard=c.g)
        for d in ("start", "stop", "start", "restart"):
            for x in names: L.wait_task(L.must("POST", f"/docker/apps/{x}/{d}"), guard=c.g)
        if r == 0:
            for x in names[:2]: L.wait_task(L.must("POST", f"/docker/apps/{x}/update"), guard=c.g)
        L.wait_task(L.must("PUT", f"/docker/stacks/{L.LABEL}-g", {"name": f"{L.LABEL}-g", "compose": compose, "start": False}), guard=c.g)
        for d in ("start", "restart", "stop"): L.wait_task(L.must("POST", f"/docker/stacks/{L.LABEL}-g/{d}"), guard=c.g)
        for x in names: L.wait_task(L.must("DELETE", "/docker/apps/" + x), guard=c.g)
        L.wait_task(L.must("DELETE", f"/docker/stacks/{L.LABEL}-g"), guard=c.g)
        time.sleep(3)
        now = counts()
        if base is None: base = now; c.log(f"after round 1: {now}")
        else:
            for k, v in now.items():
                if v > base[k]: grew[k] = (base[k], v)
    c.ok(not grew, f"{rounds} rounds of {n} containers and a Compose group leave nothing behind: {grew or counts()}")


# ---- 5. virtual machines --------------------------------------------------------------------

def vm_state(i): return next((m.get("state", "") for m in (L.must("GET", "/vms") or {}).get("machines") or [] if m.get("id") == i), "gone")


def app_state(n): return next((a.get("state", "") for a in (L.must("GET", "/docker") or {}).get("apps") or [] if a.get("name") == n), "gone")


def until(c, f, want, secs):
    end = time.time() + secs
    while time.time() < end:
        c.g.check(); v = f()
        if v in want: return v
        time.sleep(3)
    return f()


def iso(c):
    if c.a.iso:
        p = c.a.iso
        if p.startswith("https://"):
            if not c.a.iso_sha256: raise Skip("--iso URL needs --iso-sha256")
            q = os.path.join(L.RUN, "vm.iso")
            if not os.path.exists(q): c.g.run(["curl", "-fsSL", "-o", q, p], timeout=1800)
            p = q
        if c.a.iso_sha256:
            h = hashlib.sha256(open(p, "rb").read()).hexdigest()
            if h != c.a.iso_sha256.lower(): os.remove(p) if p.startswith(L.RUN) else None; raise RuntimeError(f"the ISO's SHA256 is {h}, not the one given")
        c.log(f"VM disc: {c.a.iso} (sha256 {c.a.iso_sha256 or 'not checked'})")
        return p
    c.log("no --iso: the machines start into their firmware only, and are switched off")
    return ""


def vms(c):
    disc = iso(c)
    m = L.must("GET", "/vms/new?os=linux")
    m.update({"name": f"{L.LABEL}-vm", "memory_mb": 1024, "cpus": 2, "start": False, "networks": [], "pci": [], "usb": [], "folders": [],
              "disks": [{"file": disc, "kind": "disc", "bus": "sata", "format": "raw", "boot": 1}] if disc else []})
    i = L.must("PUT", "/vms/machines", m)["machine"]["id"]
    c.later(L.call, "DELETE", f"/vms/machines/{i}")
    ok = 0
    for n in range(c.a.vm_loops):
        L.wait_task(L.must("POST", f"/vms/machines/{i}/start"), guard=c.g)
        s = until(c, lambda: vm_state(i), ("running",), 60)
        time.sleep(20 if disc else 5)
        L.wait_task(L.must("POST", f"/vms/machines/{i}/{'stop' if disc else 'end'}"), guard=c.g)
        e = until(c, lambda: vm_state(i), ("stopped",), 120)
        if e != "stopped": L.call("POST", f"/vms/machines/{i}/end"); e = until(c, lambda: vm_state(i), ("stopped",), 60)
        ok += s == "running" and e == "stopped"
    c.ok(ok == c.a.vm_loops, f"{ok} of {c.a.vm_loops} starts and shutdowns went as they should")
    nv = [g for g in L.gpus(c.h) if g["vendor"] == "nvidia"]
    if not nv: c.log("no Nvidia card: the hand-over to a machine is skipped"); return
    if c.a.no_gpu_vm: c.log("--no-gpu-vm: the hand-over to a machine is skipped"); return
    a = nv[0]["address"]; fs = L.functions(c.h, a)
    busy = L.sh(["bash", "-c", "nvidia-smi --query-compute-apps=pid --format=csv,noheader 2>/dev/null"], check=False)[1].strip()
    if busy: c.fail(f"the Nvidia card is in use by {busy}, so it isn't handed to a machine"); return
    g = dict(m, name=f"{L.LABEL}-gpu", memory_mb=2048, firmware="uefi", pci=fs, disks=[])
    j = L.must("PUT", "/vms/machines", g)["machine"]["id"]
    c.later(L.call, "DELETE", f"/vms/machines/{j}")
    L.wait_task(L.must("POST", f"/vms/machines/{j}/start"), guard=c.g)
    s = until(c, lambda: vm_state(j), ("running",), 90)
    drv = lambda: os.path.basename(os.path.realpath(f"/sys/bus/pci/devices/{a}/driver")) if os.path.exists(f"/sys/bus/pci/devices/{a}/driver") else ""
    c.ok(s == "running" and drv() == "vfio-pci", f"the machine runs with the card ({s}, driver {drv()})")
    time.sleep(20)
    L.wait_task(L.must("POST", f"/vms/machines/{j}/end"), guard=c.g)
    until(c, lambda: vm_state(j), ("stopped",), 60)
    back = until(c, drv, ("nvidia",), 120)
    smi = L.sh(["nvidia-smi", "-L"], check=False)
    c.ok(back == "nvidia" and smi[0] == 0, f"afterwards the server has the card again (driver {back}; nvidia-smi: {smi[1][:120]})")


# ---- 6. and 7. graphics units ---------------------------------------------------------------

NV_ENV = ["--runtime=nvidia", "-e", "NVIDIA_VISIBLE_DEVICES=all", "-e", "NVIDIA_DRIVER_CAPABILITIES=compute,video,utility"]
def nv_cmd(secs): return ["bash", "-c", f"ls /dev/dri 2>&1; nvidia-smi -L; ffmpeg -hide_banner -loglevel error -re -f lavfi -i testsrc2=size=3840x2160:rate=60 -t {secs} -c:v hevc_nvenc -preset p7 -f null - && echo NVENC-DONE"]
def intel_script(node, secs): return f"ls /dev/dri; command -v nvidia-smi && echo NVIDIA-SEEN; vainfo --display drm --device {node} 2>&1 | head -5; ffmpeg -hide_banner -loglevel error -vaapi_device {node} -re -f lavfi -i testsrc2=size=1920x1080:rate=60 -t {secs} -vf format=nv12,hwupload -c:v h264_vaapi -f null - && echo VAAPI-DONE"
def intel_cmd(node, secs): return f"bash -c '{intel_script(node, secs)}'"


def nv_sample():
    n = "/run/arknas/extra/nvidia/usr"  # the plugin's own folder; ArkNAS runs it the same way
    o = L.sh(["env", f"LD_LIBRARY_PATH={n}/lib/x86_64-linux-gnu", f"{n}/bin/nvidia-smi", "--query-gpu=temperature.gpu,utilization.gpu,clocks_throttle_reasons.active,power.draw", "--format=csv,noheader,nounits"], check=False)[1]
    return o.strip()


def xid(since): return L.sh(["bash", "-c", f"journalctl -k --since @{int(since)} -o cat | grep -E 'NVRM: Xid|i915.*(GPU HANG|reset|error)|xe .*(GPU hang|reset|error)' | tail -20"], check=False)[1].strip()


def gpu(c):
    if not [g for g in L.gpus(c.h) if g["vendor"] == "nvidia"]: raise Skip("no Nvidia card")
    build_client(c); t0 = time.time(); secs = c.a.gpu_minutes * 60
    res = {}
    th = threading.Thread(target=lambda: res.update(r=client(c, *nv_cmd(secs), extra=NV_ENV, timeout=secs + 600)), daemon=True); th.start()
    hot = []
    while th.is_alive():
        th.join(30); s = nv_sample(); hot.append(s)
        t = s.split(",")[0].strip()
        if t.isdigit() and int(t) >= 90: c.g.halt(G.Stop(f"the Nvidia card is at {t} °C"))
    code, o = res.get("r", (1, "")); c.log("Nvidia samples (°C, %, throttle, W):", hot[::4][:12])
    c.ok(code == 0 and "NVENC-DONE" in o, f"{c.a.gpu_minutes} minutes of NVENC in a container: {o[-300:]}")
    c.ok(not xid(t0), f"no Xid or driver error: {xid(t0)[:300]}")


def intel_freq(h, node):
    card = [n for n in h.ls("/sys/class/drm") if n.startswith("card") and "-" not in n and h.realpath(f"/sys/class/drm/{n}/device") == h.realpath(f"/sys/class/drm/{os.path.basename(node)}/device")]
    for f in ("gt_cur_freq_mhz", "device/tile0/gt0/freq0/cur_freq", "gt_act_freq_mhz"):
        if card and h.exists(f"/sys/class/drm/{card[0]}/{f}"): return h.read(f"/sys/class/drm/{card[0]}/{f}").strip()
    return "?"


def igpu(c):
    gs = L.gpus(c.h); i = [g for g in gs if g["vendor"] == "intel"]; nv = [g for g in gs if g["vendor"] == "nvidia"]
    if not i: raise Skip("no Intel graphics unit (vendor 8086, class 03xx): absent or switched off in the BIOS")
    i = i[0]
    c.log(f"Intel: {i['address']} driver {i['driver'] or 'none'} render {i['render'] or 'none'}; Nvidia: {[(g['address'], g['driver'], g['render'] or 'none') for g in nv]}")
    if not c.ok(i["driver"] in ("i915", "xe") and i["render"] and os.path.exists(i["render"]), "i915 or xe drives it, with a render node"): return
    pk = L.call("GET", "/packages/intel/cards"); gr = L.call("GET", "/system/graphics")
    c.log(f"ArkNAS's Intel package: {pk[0]} {str(pk[1])[:300]}")
    c.ok(gr[0] == 200 and i["address"] in json.dumps(gr[1]), f"ArkNAS lists the Intel unit under /system/graphics ({gr[0]})")
    build_client(c)
    name, t0, secs = f"{L.LABEL}-igpu", time.time(), c.a.gpu_minutes * 60
    c.later(forget_gone)
    c.later(remove, "/docker/apps/" + name)
    def run_intel(s):
        L.wait_task(L.must("PUT", "/docker/apps", app(name, IMAGE, intel_cmd(i["render"], s), [i["render"]], options="--tmpfs /work:size=256m")), guard=c.g)
        L.wait_task(L.must("POST", f"/docker/apps/{name}/start"), guard=c.g)
        f = []
        end = time.time() + s + 300
        while time.time() < end:
            c.g.check(); time.sleep(30); f.append(intel_freq(c.h, i["render"]))
            if app_state(name) not in ("running", "starting", "waiting"): break
        log = L.call("GET", f"/docker/apps/{name}/log")[1]
        return f, json.dumps(log) if not isinstance(log, str) else log
    f, log = run_intel(secs)
    c.log("Intel frequency samples (MHz):", f[:20])
    c.ok("VAAPI-DONE" in log and "NVIDIA-SEEN" not in log and (not nv or not nv[0]["render"] or os.path.basename(nv[0]["render"]) not in log),
         f"{c.a.gpu_minutes} minutes of VA-API in a container that ArkNAS gave only the Intel node: {log[-300:]}")
    if nv:
        remove("/docker/apps/" + name)
        res = {}
        th = threading.Thread(target=lambda: res.update(r=client(c, *nv_cmd(300), extra=NV_ENV, timeout=900)), daemon=True); th.start()
        f, log = run_intel(300); th.join(900)
        code, o = res.get("r", (1, ""))
        c.ok("VAAPI-DONE" in log and code == 0 and "NVENC-DONE" in o and i["render"].split("/")[-1] not in o.split("\n")[0],
             f"both at once, each container with only its own unit: Intel {log[-120:]} | Nvidia {o[-120:]}")
    c.ok(not xid(t0), f"no i915, xe or Nvidia error in the kernel's log: {xid(t0)[:300]}")


# ---- the run ---------------------------------------------------------------------------------

FUNCS = {"ram-storage": ram_storage, "pool-full": pool_full, "oom": oom, "ssd-detach": ssd_detach, "ssd-read": ssd_read, "api": api, "docker": docker_step, "vms": vms, "gpu": gpu, "igpu": igpu}
PLAN = {"ram-storage": "RAM disks (loop on /dev/shm -> dm -> LIO tcm_loop, 20 GB) with an array (parity + 3), btrfs, ZFS and encrypted pools; parity check, mover, scrub, lock/unlock, read errors, a slow and a vanishing disk, two rebuilds. Settings it touches are copied first and put back",
        "pool-full": "a 1 GB btrfs pool on a RAM disk with an SMB share, filled to 100%: ArkNAS says so, SMB writes fail cleanly, API and page answer; deleting recovers it. Only on a server without an array",
        "oom": "RISKY: a container without limits takes all memory; the kernel must end it, and no ArkNAS service; API and page answer. The guard's memory floor is off meanwhile",
        "ssd-detach": "RISKY: during an SMB read, the pool's USB disk is deleted from the SCSI layer; ArkNAS must show it missing without hanging; rescan, zpool clear, ONLINE again, files unchanged",
        "ssd-read": "writes {read_gb} GB once to share {share}, then {minutes} min of {clients} SMB and {clients} NFS readers checking sha256; zpool scrub {pool}; the files are deleted",
        "api": "a throwaway administrator; {sessions} sessions for {api_minutes} min; malformed, oversized and slow requests; restarts and panics",
        "docker": "pulls {small} once; {rounds} rounds of {containers} containers and a Compose group through ArkNAS; leaked networks, veths, mounts, rules",
        "vms": "{vm_loops} starts and shutdowns of a machine through ArkNAS; the Nvidia card to a machine and back, then nvidia-smi",
        "gpu": "{gpu_minutes} min of NVENC in a container with the Nvidia runtime",
        "igpu": "the Intel unit by vendor 8086: driver, render node, ArkNAS's view; {gpu_minutes} min of VA-API in a container made by ArkNAS, then together with NVENC"}


def plan_text(a, r, steps, h=None):
    v = {**vars(a), "small": ", ".join(SMALL)}
    out = [f"drives: stick {r['stick']}, pool {a.pool} on {r['pool']}, protected (never touched) {r['protected']}",
           f"budgets: SSD {a.ssd_gb} GB, stick {a.stick_mb} MB; stop at CPU {G.CPU_HOT} °C, drives {G.DRIVE_HOT} °C, under {G.LEAST_MEMORY // L.GB} GB free memory"]
    out += [f"  {s}: {PLAN[s].format(**v)}" for s in steps]
    if {"ssd-read", "gpu", "igpu"} & set(steps): out.append(f"client image: {IMAGE}, built once from client/Dockerfile (debian:stable-slim); its layers go to Docker's pool")
    if "ram-storage" in steps: out.append(f"RAM disks: {len(RAM_SIZES)}, {sum(RAM_SIZES) // 1024} GB on /dev/shm, serials {L.OURS}0001..; only on a server without an array")
    if "ssd-detach" in steps and h is not None:
        try: out.append(f"disk that ssd-detach takes away for a moment: {detach_target(h, r, a.pool)}")
        except L.Refused as e: out.append(f"ssd-detach is REFUSED here: {e}")
    if "vms" in steps: out.append(f"VM disc: {a.iso or 'none (firmware only)'}{' sha256 ' + a.iso_sha256 if a.iso_sha256 else ''}")
    return out


def cleanup(log):
    log("cleanup")
    docker_leftovers()
    d = L.call("GET", "/docker")[1] or {}
    for p, k in (("/docker/apps/", "apps"), ("/docker/stacks/", "stacks")):
        for x in d.get(k) or []:
            if x.get("name", "").startswith(L.LABEL): remove(p + x["name"])
    forget_gone()
    v = L.call("GET", "/vms")[1] or {}
    for m in (v.get("machines") or [] if isinstance(v, dict) else []):
        if m.get("name", "").startswith(L.LABEL): L.call("POST", f"/vms/machines/{m['id']}/end"); time.sleep(3); L.call("DELETE", f"/vms/machines/{m['id']}")
    u = L.call("GET", "/users", sock=L.STORAGE)[1] or {}
    for x in (u.get("users") or [] if isinstance(u, dict) else []):
        if x.get("name", "").startswith(L.LABEL): L.call("DELETE", "/users/" + x["name"])
    at = RS.user()
    for s in os.listdir(at) if os.path.isdir(at) else []:
        for p in (os.path.join(at, s, READSET), os.path.join(at, s, READSET + "-detach")):
            if os.path.isdir(p): shutil.rmtree(p, ignore_errors=True)
    RS.teardown(log)
    for p in ("readset", "detach", "vm.iso"):
        q = os.path.join(L.RUN, p)
        if os.path.isdir(q): shutil.rmtree(q)
        elif os.path.exists(q): os.remove(q)


def args(argv):
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("steps", nargs="*", help="steps, or cleanup")
    p.add_argument("--dry-run", action="store_true", help="prints the plan and the drives, and changes nothing")
    p.add_argument("--pool", default="fast"); p.add_argument("--share", default="Test")
    p.add_argument("--ssd-gb", type=float, default=20); p.add_argument("--stick-mb", type=float, default=50)
    p.add_argument("--read-gb", type=int, default=8); p.add_argument("--minutes", type=int, default=30); p.add_argument("--clients", type=int, default=3)
    p.add_argument("--sessions", type=int, default=40); p.add_argument("--api-minutes", type=int, default=10); p.add_argument("--p95", type=float, default=2.0)
    p.add_argument("--rounds", type=int, default=20); p.add_argument("--containers", type=int, default=10)
    p.add_argument("--vm-loops", type=int, default=10); p.add_argument("--iso", help="a local file or an https:// address of a small Linux ISO"); p.add_argument("--iso-sha256")
    p.add_argument("--no-gpu-vm", action="store_true", help="don't hand the Nvidia card to a machine")
    p.add_argument("--gpu-minutes", type=int, default=10)
    p.add_argument("--risky", action="store_true", help=f"also {', '.join(RISKY)}, which may need someone at the machine")
    a = p.parse_args(argv)
    bad = [s for s in a.steps if s not in STEPS + RISKY + ["cleanup", "all"]]
    if bad: p.error(f"unknown steps {bad}; there are {', '.join(STEPS)}, cleanup, and with --risky {', '.join(RISKY)}")
    if not a.risky and set(a.steps) & set(RISKY): p.error(f"{', '.join(set(a.steps) & set(RISKY))} may need someone at the machine; add --risky")
    return a


def chosen(a):
    every = STEPS + (RISKY if a.risky else [])
    return every if not a.steps or "all" in a.steps else [s for s in every if s in a.steps]


def main(argv=None):
    a = args(argv if argv is not None else sys.argv[1:])
    steps = chosen(a)
    h = L.Host(dry=a.dry_run)
    log = L.Report("report", dry=a.dry_run)
    if a.steps == ["cleanup"]:
        if a.dry_run: log("would remove: containers, groups, machines and users named arknas-hw*, the read set, RAM storage, and put back saved settings"); return 0
        cleanup(log); return 0
    try: r = L.roles(h, a.pool)
    except L.Refused as e: log("REFUSED:", e); return 3
    for l in plan_text(a, r, steps, h): log(l)
    if a.dry_run: return 0
    if os.geteuid() != 0: log("run it as root"); return 3
    g = G.Guard(h, r, int(a.ssd_gb * L.GB), int(a.stick_mb * L.MB), log=log).start()
    def stop(sig, _): g.halt(G.Stop(f"stopped by signal {sig}"))
    signal.signal(signal.SIGTERM, stop); signal.signal(signal.SIGINT, stop)
    code, results = 0, []
    for s in steps:
        c = Ctx(a, h, r, g, log); t0 = time.time()
        log(f"== {s}")
        try:
            with g.step(s): FUNCS[s](c)
            results.append((s, "failed" if c.fails else "passed", c.fails))
        except Skip as e: results.append((s, "skipped", [str(e)])); log("skipped:", e)
        except G.Stop as e: results.append((s, "stopped", [str(e)])); code = 2
        except Exception as e: results.append((s, "error", [repr(e)[:400]])); log("ERROR:", repr(e)[:600]); code = code or 1
        finally:
            c.unwind()
            snap = L.snapshot(h, t0)
            log(f"{s} health:", json.dumps({k: snap[k] for k in ("services", "failed")}))
            for k in ("errors", "kernel"):
                if snap[k]: log(f"{s} {k} ({len(snap[k])}):", *[f"\n    {x}" for x in snap[k][-15:]])
        if code == 2: break
        code = code or (1 if c.fails else 0)
    try: cleanup(log)
    except Exception as e: log("cleanup:", repr(e)[:300]); code = code or 1
    t = g.end()
    log("== summary")
    for s, how, why in results: log(f"{s}: {how}", *(f"\n    {w}" for w in why))
    log("written:", json.dumps(g.steps), f"total SSD {G.mb(t['ssd_bytes'])} MB, stick {G.mb(t['stick_bytes'])} MB")
    if g.why: log("GUARD:", g.why); code = 2
    log("report:", log.file)
    return code


if __name__ == "__main__":
    sys.exit(main())
