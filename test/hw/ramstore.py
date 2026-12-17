"""An array, pools and shares of ArkNAS on disks in memory, made through ArkNAS's own command
`arknas`, and taken away again so that the server's settings are as before.

Only on a server without an array of its own: an array of these tests can't stand beside one.
Real shares that may put files on an array are refused too, so that no real file lands in memory.
What was made is written to a file on tmpfs, so that `cleanup` also ends an interrupted run.
"""
import glob, hashlib, json, os, random, secrets, shutil, time
import hwlib as L, ramdisks as R

STATE = os.path.join(L.RUN, "ramstore.json")
SAVED = os.path.join(L.RUN, "etc-backup")
ETC = "/etc/arknas"
TOUCHED = ["array", "pools.toml", "shares", "storage.toml", "unlock.toml", "snapshots.toml"]
PREFIX = "arknas-hw"


def arr(): return L.must("GET", "/array", sock=L.STORAGE)
def pools(): return {p["name"]: p for p in L.must("GET", "/pools", sock=L.STORAGE) or []}
def mounted(name): return pools()[name].get("mounted") or f"/mnt/{name}"
def user():
    try: return L.must("GET", "/shares", sock=L.STORAGE).get("at") or "/mnt/user"
    except Exception: return "/mnt/user"
def shares():
    x = L.must("GET", "/shares", sock=L.STORAGE)
    return x.get("shares", x) if isinstance(x, dict) else x


def refusals():
    """Why an array of these tests can't be made here, or []."""
    why = []
    a = arr()
    if a.get("state") != "empty": why.append(f"the server has an array of its own (state {a.get('state')})")
    for s in shares() or []:
        n = s.get("name", "")
        if n.startswith(PREFIX): continue
        p = s.get("placement", s)
        empty = not any(os.listdir(d) for d in glob.glob(f"/mnt/*/{n}") if os.path.isdir(d))  # no array yet, so nothing of it can be there
        if "array" in (p.get("primary"), p.get("secondary")) and not empty: why.append(f"the share {n} may keep files on an array")
    return why


class Store:
    def __init__(self, g, log, key=None):
        self.g, self.log = g, log
        self.key = key or os.path.join(L.RUN, "hw.key")
        self.made = {"disks": [], "pools": [], "shares": [], "array": False}

    def _keep(self):
        os.makedirs(L.RUN, exist_ok=True)
        with open(STATE, "w") as f: json.dump(self.made, f)

    def cli(self, *a, timeout=3600, check=True):
        """`arknas` with --yes. Every drive it names has to be one of ours."""
        a = list(a)
        for i, x in enumerate(a[:-1]):
            if x in ("--disk", "--erase", "--old"): self._ours(a[i + 1])
            if x == "--place": self._ours(a[i + 1].split("=", 1)[-1])
        return self.g.run(["arknas", *a, "--yes"], timeout=timeout, check=check)

    def _ours(self, s):
        if not s.startswith(L.OURS) or s not in [d.serial for d in self.disks]:
            raise L.Refused(f"{s} isn't a disk of these tests")

    def begin(self, sizes):
        """Makes the disks, after a copy of the settings that this changes."""
        why = refusals()
        if why: raise L.Refused("; ".join(why))
        miss = R.can(L.Host())
        if miss: raise L.Refused(f"this kernel lacks {miss}")
        if not os.path.isdir(SAVED):  # an earlier run's copy is the one from before it
            os.makedirs(SAVED)
            had = [n for n in TOUCHED if os.path.exists(os.path.join(ETC, n))]
            for n in had:
                src = os.path.join(ETC, n)
                (shutil.copytree if os.path.isdir(src) else shutil.copy2)(src, os.path.join(SAVED, n), **({"symlinks": True} if os.path.isdir(src) else {}))
            with open(os.path.join(SAVED, "had.json"), "w") as f: json.dump(had, f)
        if not os.path.exists(self.key):
            fd = os.open(self.key, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
            os.write(fd, secrets.token_urlsafe(24).encode()); os.close(fd)
        self.made["array"] = True  # from here on, cleanup puts the settings back
        self.disks = R.make(R.plan(sizes), self.g)
        self.made["disks"] = [d.serial for d in self.disks]; self._keep()
        self.log("RAM disks:", ", ".join(f"{d.serial}={d.dev} {d.mb} MB" for d in self.disks))
        return self.disks

    def array(self, parity, data):
        places = ["--place", f"parity={parity.serial}"]
        for i, d in enumerate(data): places += ["--place", f"disk {i + 1}={d.serial}"]
        erase = [x for d in [parity, *data] for x in ("--erase", d.serial)]
        self.cli("config", "new", *places, *erase)
        self.cli("array", "start")
        self.idle()
        for s in arr()["slots"]:
            if not s.get("parity") and not s.get("mounted"):
                self.cli("disk", "format", s["name"], "--fs", "xfs")
        self.idle()

    def pool(self, name, ds, fs, profile=None, encrypt=False):
        a = ["pool", "create", name] + [x for d in ds for x in ("--disk", d.serial, "--erase", d.serial)] + ["--fs", fs]
        if profile: a += ["--profile", profile]
        if encrypt: a += ["--encrypt", "--key-file", self.key]
        self.made["pools"].append(name); self._keep()
        self.cli(*a)

    def share(self, name, *opts):
        self.made["shares"].append(name); self._keep()
        self.cli("share", "set", name, "--smb", "no", "--nfs", "no", *opts)

    def idle(self, timeout=7200):
        """Waits until the array isn't busy and nothing runs on it."""
        end = time.time() + timeout
        while time.time() < end:
            self.g.check()
            a = arr()
            w = a.get("work")
            if not a.get("busy") and (not w or w.get("ended") or w.get("paused")) and not a.get("jobs"): return a  # ArkNAS parks a check when a disk fails
            time.sleep(5)
        raise RuntimeError("the array stayed busy")

    def slot(self, name): return next(s for s in arr()["slots"] if s["name"] == name)


def files(top, small=400, large=2, large_mb=64, seed=None):
    """Writes files with random contents. Returns {path: sha256}."""
    rnd = random.Random(seed); out = {}
    os.makedirs(top, exist_ok=True)
    for i in range(small + large):
        n = os.path.join(top, f"d{i % 13}", f"f{i}.bin"); os.makedirs(os.path.dirname(n), exist_ok=True)
        size = large_mb * L.MB if i >= small else rnd.randint(1, 256 * 1024)
        h = hashlib.sha256()
        with open(n, "wb") as f:
            left = size
            while left:
                b = os.urandom(min(left, 4 * L.MB)); f.write(b); h.update(b); left -= len(b)
        out[n] = h.hexdigest()
    return out


def wrong(sums, base_from=None, base_to=None):
    """Files whose contents differ, after an optional move from one folder to another."""
    bad = []
    for p, want in sums.items():
        q = p.replace(base_from, base_to, 1) if base_from else p
        h = hashlib.sha256()
        try:
            with open(q, "rb") as f:
                while b := f.read(4 * L.MB): h.update(b)
            if h.hexdigest() != want: bad.append(q)
        except OSError as e: bad.append(f"{q}: {e}")
    return bad


def fill(top, log=print):
    """Writes files into a folder until the filesystem refuses more: large ones first, then
    smaller ones. Returns the bytes written and the error that stopped it."""
    os.makedirs(top, exist_ok=True)
    n, total, why = 0, 0, None
    block = os.urandom(L.MB)
    for size in (64 * L.MB, L.MB, 64 * 1024, 4096):
        refused = 0
        while refused < 3:
            p = os.path.join(top, f"fill{n:06d}"); n += 1
            try:
                with open(p, "wb") as f:
                    left = size
                    while left:
                        f.write(block[:min(left, len(block))]); left -= min(left, len(block))
                    f.flush(); os.fsync(f.fileno())
                total += size
            except OSError as e:  # ENOSPC, or EDQUOT
                why, refused = e, refused + 1
                try: os.remove(p)
                except OSError: pass
    log(f"filled {top}: {total // L.MB} MB in {n} files; stopped by {why!r}")
    return total, why


def free(path):
    st = os.statvfs(path)
    return st.f_bavail * st.f_frsize, st.f_blocks * st.f_frsize


def drop_caches():
    with open("/proc/sys/vm/drop_caches", "w") as f: f.write("3")


def teardown(log):
    """Takes away what these tests made, and puts the settings back. It may run any number of times."""
    try:
        with open(STATE) as f: made = json.load(f)
    except (OSError, ValueError): made = {}
    said = []
    def tr(*a):
        r = L.sh(["arknas", *a, "--yes"], check=False, timeout=1800)
        if r[0]: said.append(f"arknas {' '.join(a)}: {r[1][-200:]}")
    for s in made.get("shares", []):
        top = os.path.join(user(), s)
        if os.path.isdir(top): shutil.rmtree(top, ignore_errors=True)
        tr("share", "remove", s)
    if made.get("array"): tr("parity", "cancel"); tr("mover", "stop")
    for p in reversed(made.get("pools", [])):
        if p in pools(): tr("pool", "close", p); tr("pool", "forget", p)
    if made.get("array") and arr().get("state") not in ("empty",): tr("array", "stop")
    if os.path.isdir(SAVED):
        with open(os.path.join(SAVED, "had.json")) as f: had = json.load(f)
        L.sh(["systemctl", "stop", "arknas-storage"], check=False)  # so that it doesn't write its own while they're put back
        for n in TOUCHED:
            dst = os.path.join(ETC, n)
            if os.path.isdir(dst) and not os.path.islink(dst): shutil.rmtree(dst)
            elif os.path.lexists(dst): os.remove(dst)
            if n in had:
                src = os.path.join(SAVED, n)
                (shutil.copytree if os.path.isdir(src) else shutil.copy2)(src, dst, **({"symlinks": True} if os.path.isdir(src) else {}))
        r = L.sh(["systemctl", "start", "arknas-storage"], check=False)
        if r[0]: said.append("start of arknas-storage: " + r[1])
        time.sleep(5)
        r = L.sh(["arknas-system", "settings", "save"], check=False)  # one write to the stick
        if r[0]: said.append("settings save: " + r[1])
        else: shutil.rmtree(SAVED)
    said += R.remove_all()
    for f in (STATE, os.path.join(L.RUN, "hw.key")):
        if os.path.exists(f): os.remove(f)
    for x in said: log("cleanup:", x)
    return said
