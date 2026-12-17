"""What every part of the hardware tests shares: commands, the two sockets of ArkNAS, the roles
of the drives, temperatures, memory and the report. Python's standard library only.

Drives are found by their role, never by a letter such as sdb:
  stick      the boot stick: the disk with the partition labelled ARKNAS
  pool       the disks of the ZFS pool given (default "fast"), from `zpool status -LP`
  ours       RAM disks that these tests made (serial numbers that begin with ARKHW)
  protected  every other disk, such as an NVMe with Windows. Nothing may name one, and if one is
             written to, everything stops.
"""
import http.client, json, os, re, shlex, socket, subprocess, time


RUN = os.environ.get("ARKNAS_HW_RUN", "/run/arknas-stress")  # tmpfs; reports and state
MANAGER = "/run/arknas/manager/manager.sock"
STORAGE = "/run/arknas/storage.sock"
OURS = "ARKHW"  # serial numbers of the RAM disks
LABEL = "arknas-hw"  # Docker label and name prefix of everything these tests make
GB, MB = 1 << 30, 1 << 20
SKIP = re.compile(r"^(loop|ram|zram|dm-|md|nmd|sr|fd|nbd|zd)")


class Refused(Exception):
    """A step that would touch something it must not."""


class Host:
    """The computer. Tests give a fake one with another root and canned answers."""
    def __init__(self, root="/", dry=False):
        self.root, self.dry = root, dry

    def path(self, p): return os.path.join(self.root, p.lstrip("/"))

    def read(self, p, default=""):
        try:
            with open(self.path(p), errors="replace") as f: return f.read()
        except OSError: return default

    def ls(self, p):
        try: return sorted(os.listdir(self.path(p)))
        except OSError: return []

    def exists(self, p): return os.path.exists(self.path(p))

    def realpath(self, p): return os.path.realpath(self.path(p))

    def out(self, argv, timeout=120, ok=(0,)):
        """The output of a command that only looks. Errors give ""."""
        try:
            r = subprocess.run(argv, capture_output=True, text=True, timeout=timeout)
            return r.stdout if r.returncode in ok else ""
        except (OSError, subprocess.TimeoutExpired):
            return ""


def sh(argv, timeout=600, check=True, input=None, env=None):
    """Runs a command that changes something. Returns (code, output)."""
    if isinstance(argv, str): argv = ["bash", "-c", argv]
    r = subprocess.run(argv, capture_output=True, text=True, timeout=timeout, input=input, env=env)
    o = (r.stdout + r.stderr).strip()
    if check and r.returncode: raise RuntimeError(f"{shlex.join(argv)[:200]}: exit {r.returncode}: {o[-600:]}")
    return r.returncode, o


# ---- the sockets of ArkNAS -------------------------------------------------------------------

class _Unix(http.client.HTTPConnection):
    def __init__(self, path, timeout):
        super().__init__("arknas", timeout=timeout); self.unix = path
    def connect(self):
        s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM); s.settimeout(self.timeout); s.connect(self.unix); self.sock = s


def call(method, path, body=None, sock=MANAGER, timeout=120):
    """Asks ArkNAS as root on this computer, which counts as an administrator. Returns (status, JSON or text)."""
    c = _Unix(sock, timeout)
    try:
        b = None if body is None else json.dumps(body).encode()
        c.request(method, "/api/v1" + path, b, {"Content-Type": "application/json"} if b else {})
        r = c.getresponse(); d = r.read()
        try: return r.status, json.loads(d) if d else None
        except ValueError: return r.status, d.decode("utf-8", "replace")
    finally: c.close()


def must(method, path, body=None, sock=MANAGER, timeout=120):
    s, d = call(method, path, body, sock, timeout)
    if s >= 300: raise RuntimeError(f"{method} {path}: {s} {str(d)[:300]}")
    return d


def wait_task(answer, timeout=900, guard=None):
    """Waits for a task that an answer names, if any. Returns the task or None."""
    t = (answer or {}).get("task") if isinstance(answer, dict) else None
    if not t: return None
    end = time.time() + timeout
    while time.time() < end:
        if guard: guard.check()
        x = must("GET", "/tasks/" + t["id"])
        if x.get("state") in ("done", "failed", "cancelled"):
            if x["state"] != "done": raise RuntimeError(f"task {x.get('kind')} {x.get('about')}: {x['state']}: {x.get('error', '')}")
            return x
        time.sleep(2)
    raise RuntimeError(f"task {t.get('kind')} didn't end in {timeout} s")


# ---- drives by role --------------------------------------------------------------------------

def disk_of(h, name):
    """The whole disk of a partition, such as sdb for sdb1 or nvme0n1 for nvme0n1p2."""
    if h.exists(f"/sys/class/block/{name}/partition"):
        return os.path.basename(os.path.dirname(h.realpath(f"/sys/class/block/{name}")))
    return name


def serial(h, d):
    s = h.read(f"/sys/block/{d}/device/serial").strip("\x00 \n")
    if not s:
        try:
            with open(h.path(f"/sys/block/{d}/device/vpd_pg80"), "rb") as f: b = f.read()
        except OSError: b = b""
        s = b[4:].decode("ascii", "replace").strip("\x00 \n") if len(b) > 4 else ""
    return s


def disks(h):
    return [d for d in h.ls("/sys/block") if not SKIP.match(d) and h.read(f"/sys/block/{d}/size", "0").strip() not in ("", "0")]


def roles(h, pool="fast"):
    """Finds the drives by role. Refuses if one can't be found for sure."""
    j = h.out(["lsblk", "-J", "-o", "NAME,TYPE,LABEL,PKNAME"])
    try: devs = json.loads(j).get("blockdevices", []) if j else []
    except ValueError: devs = []
    flat = []
    def walk(xs, parent=""):
        for x in xs:
            flat.append({**x, "parent": x.get("pkname") or parent}); walk(x.get("children", []), x["name"])
    walk(devs)
    sticks = sorted({disk_of(h, x["name"]) for x in flat if (x.get("label") or "").upper() == "ARKNAS"})
    if len(sticks) != 1: raise Refused(f"the boot stick can't be told for sure (partitions labelled ARKNAS on {sticks or 'none'})")
    z = h.out(["zpool", "status", "-LP", pool])
    members = sorted({disk_of(h, os.path.basename(m)) for m in re.findall(r"^\s+(/dev/\S+)", z, re.M)})
    if not members: raise Refused(f"the pool {pool} isn't there, or `zpool status -LP {pool}` names no drive")
    ours = sorted(d for d in disks(h) if serial(h, d).startswith(OURS))
    if sticks[0] in members: raise Refused("the boot stick is a part of the pool")
    protected = sorted(d for d in disks(h) if d not in sticks and d not in members and d not in ours)
    return {"stick": sticks[0], "pool": members, "ours": ours, "protected": protected,
            "names": {d: names_of(h, d) for d in protected}}


def names_of(h, d):
    """Every way a command could name a disk: its name, serial and links in /dev/disk."""
    out = {d}
    s = serial(h, d)
    if len(s) >= 4: out.add(s)
    for kind in ("by-id", "by-path", "by-uuid", "by-partuuid"):  # labels and sequence numbers are common words and numbers
        for l in h.ls(f"/dev/disk/{kind}"):
            t = os.path.basename(h.realpath(f"/dev/disk/{kind}/{l}"))
            if t == d or disk_of(h, t) == d: out.add(l)
    return sorted(out)


def check_argv(argv, r):
    """Refuses a command that names a protected disk in any way."""
    text = " ".join(argv) if isinstance(argv, (list, tuple)) else str(argv)
    for d, ns in r["names"].items():
        for n in ns:
            part = r"(p\d+)?" if n[-1].isdigit() else r"(\d+)?"  # nvme0n1p3 or sda3, but not nvme0n10
            if re.search(r"(?<![A-Za-z0-9_.-])" + re.escape(n) + part + r"(?![A-Za-z0-9_])", text):
                raise Refused(f"this would name {d} ({n}), which must never be touched: {text[:200]}")


def written(h, d):
    """Bytes written to a disk since the computer started (/sys/block/*/stat, field 7 in sectors)."""
    f = h.read(f"/sys/block/{d}/stat").split()
    return int(f[6]) * 512 if len(f) > 6 else None


def smart_written(h, dev):
    """What the SSD itself says it wrote, if its numbers can be trusted: NVMe data units (also behind a USB bridge)."""
    o = h.out(["smartctl", "-j", "-A", "/dev/" + dev], ok=range(0, 256))
    try: j = json.loads(o)
    except ValueError: return None, None
    n = j.get("nvme_smart_health_information_log") or {}
    t = (j.get("temperature") or {}).get("current")
    if "data_units_written" in n: return n["data_units_written"] * 512000, t
    return None, t  # ATA attribute 241 has a different unit for each maker, so it isn't used for the budget


# ---- temperatures and memory -----------------------------------------------------------------

def cpu_temp(h):
    best = None
    for m in h.ls("/sys/class/hwmon"):
        n = h.read(f"/sys/class/hwmon/{m}/name").strip()
        if n not in ("coretemp", "k10temp", "zenpower"): continue
        for f in h.ls(f"/sys/class/hwmon/{m}"):
            if not f.endswith("_label"): continue
            l = h.read(f"/sys/class/hwmon/{m}/{f}").strip()
            if l.startswith("Package") or l in ("Tctl", "Tdie"):
                v = h.read(f"/sys/class/hwmon/{m}/{f[:-6]}_input").strip()
                if v.isdigit(): best = max(best or 0, int(v) / 1000)
    return best


def nvme_temps(h):
    """Of NVMe drives, from hwmon only: nothing is asked of the drive itself."""
    out = []
    for m in h.ls("/sys/class/hwmon"):
        if h.read(f"/sys/class/hwmon/{m}/name").strip() == "nvme":
            v = h.read(f"/sys/class/hwmon/{m}/temp1_input").strip()
            if v.isdigit(): out.append(int(v) / 1000)
    return out


def mem_available(h):
    m = re.search(r"^MemAvailable:\s+(\d+) kB", h.read("/proc/meminfo"), re.M)
    return int(m[1]) * 1024 if m else None


# ---- health of the services ------------------------------------------------------------------

def units(h):
    o = h.out(["systemctl", "list-units", "--plain", "--no-legend", "--type=service", "arknas-*"])
    return sorted(l.split()[0] for l in o.splitlines() if l.strip())


def snapshot(h, since):
    """RSS, threads, open files and restarts of each arknas-* service, and what went wrong since a time."""
    s = {"time": time.time(), "services": {}}
    for u in units(h):
        p = h.out(["systemctl", "show", "-p", "MainPID", "-p", "NRestarts", "--value", u]).split()
        pid, restarts = (p + ["0", "0"])[:2]
        st = h.read(f"/proc/{pid}/status") if pid != "0" else ""
        g = lambda k: int(m[1]) if (m := re.search(rf"^{k}:\s+(\d+)", st, re.M)) else 0
        s["services"][u] = {"pid": int(pid or 0), "restarts": int(restarts or 0), "rss_kb": g("VmRSS"), "threads": g("Threads"), "fds": len(h.ls(f"/proc/{pid}/fd")) if pid != "0" else 0}
    at = f"@{int(since)}"
    s["errors"] = [l for l in h.out(["journalctl", "--since", at, "-p", "err", "-o", "short-iso", "--no-pager"]).splitlines() if l and not l.startswith("-- ")][-60:]
    s["kernel"] = [l for l in h.out(["journalctl", "-k", "--since", at, "-p", "warning", "-o", "short-iso", "--no-pager"]).splitlines() if l and not l.startswith("-- ")][-60:]
    s["failed"] = [l.split()[0] for l in h.out(["systemctl", "--failed", "--plain", "--no-legend"]).splitlines() if l.strip()]
    return s


def gpus(h):
    """Graphics units by PCI vendor and class: [{address, vendor, driver, render}]."""
    out = []
    for a in h.ls("/sys/bus/pci/devices"):
        c = h.read(f"/sys/bus/pci/devices/{a}/class").strip()
        if not c.startswith("0x03"): continue
        v = h.read(f"/sys/bus/pci/devices/{a}/vendor").strip()
        drv = os.path.basename(h.realpath(f"/sys/bus/pci/devices/{a}/driver")) if h.exists(f"/sys/bus/pci/devices/{a}/driver") else ""
        r = [n for n in h.ls(f"/sys/bus/pci/devices/{a}/drm") if n.startswith("renderD")]
        out.append({"address": a, "vendor": {"0x8086": "intel", "0x10de": "nvidia", "0x1002": "amd"}.get(v, v), "driver": drv, "render": "/dev/dri/" + r[0] if r else ""})
    return out


def functions(h, address):
    """All functions of a card's slot, such as its sound part."""
    base = address.rsplit(".", 1)[0]
    return [a for a in h.ls("/sys/bus/pci/devices") if a.rsplit(".", 1)[0] == base]


# ---- the report ------------------------------------------------------------------------------

class Report:
    def __init__(self, name, dry=False):
        self.lines, self.dry = [], dry
        self.file = os.path.join(RUN, f"{name}-{time.strftime('%Y%m%d-%H%M%S')}.txt")
    def __call__(self, *a):
        l = time.strftime("%H:%M:%S ") + " ".join(str(x) for x in a)
        print(l, flush=True); self.lines.append(l)
        if not self.dry:
            os.makedirs(RUN, exist_ok=True)
            with open(self.file, "a") as f: f.write(l + "\n")
