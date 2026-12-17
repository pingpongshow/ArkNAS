"""Disks in memory that ArkNAS takes for real ones.

ArkNAS leaves loop, ram and dm devices alone, so each disk is a chain:
  a file on /dev/shm -> a loop device -> a device-mapper target (linear, or a fault) ->
  a LIO block backstore with the serial number ARKHW... -> tcm_loop -> a SCSI disk /dev/sdX.
Faults are made by loading another table into the device-mapper target: error, flakey or delay.
Nothing here names a disk that isn't one of these.
"""
import glob, os, re, time
import hwlib as L

SHM, CFS = "/dev/shm/arknas-hw", "/sys/kernel/config/target"
WWN = "naa.50014050000a4b00"  # the loopback target of these tests
NEXUS = "naa.50014050000a4b01"
MODULES = ["loop", "dm_mod", "dm_flakey", "dm_delay", "target_core_mod", "target_core_iblock", "tcm_loop"]


class Disk:
    def __init__(self, n, mb): self.n, self.mb, self.serial, self.loop, self.dev = n, mb, f"{L.OURS}{n:04d}", "", ""
    @property
    def dm(self): return f"arknas-hw-{self.n}"
    @property
    def file(self): return f"{SHM}/{self.n}.img"
    @property
    def sectors(self): return self.mb * L.MB // 512


def plan(sizes, first=1):
    """The disks for a list of sizes in MB."""
    return [Disk(first + i, m) for i, m in enumerate(sizes)]


def can(host):
    """What is missing to make them, or ""."""
    miss = [m for m in MODULES if not host.out(["modinfo", "-n", m]).strip() and not host.exists(f"/sys/module/{m}")]
    for t in ("dmsetup", "losetup"):
        if not host.out(["which", t]).strip(): miss.append(t)
    return ", ".join(miss)


def _w(p, s):
    with open(p, "w") as f: f.write(s)


def make(ds, g):
    """Makes them. Returns them with .dev set, such as "sdf"."""
    for m in MODULES: L.sh(["modprobe", m])
    if not os.path.isdir(CFS): L.sh(["mount", "-t", "configfs", "configfs", "/sys/kernel/config"])
    os.makedirs(SHM, exist_ok=True)
    tpg = f"{CFS}/loopback/{WWN}/tpgt_1"
    os.makedirs(tpg, exist_ok=True)
    try: have = open(f"{tpg}/nexus").read().strip()
    except OSError: have = ""  # tcm_loop answers ENODEV until a nexus is set
    if not have: _w(f"{tpg}/nexus", NEXUS)
    for d in ds:
        g.check()
        L.sh(["truncate", "-s", f"{d.mb}M", d.file])
        d.loop = L.sh(["losetup", "--find", "--show", d.file])[1].strip()
        L.sh(["dmsetup", "create", d.dm, "--table", f"0 {d.sectors} linear {d.loop} 0"])
        b = f"{CFS}/core/iblock_0/{d.dm}"
        os.makedirs(b, exist_ok=True)
        _w(f"{b}/control", f"udev_path=/dev/mapper/{d.dm}")
        _w(f"{b}/wwn/vpd_unit_serial", d.serial)
        _w(f"{b}/enable", "1")
        lun = f"{tpg}/lun/lun_{d.n}"
        os.makedirs(lun, exist_ok=True)
        os.symlink(b, f"{lun}/{d.dm}")
    for d in ds: d.dev = find(d.serial)
    return ds


def total_mb(ds): return sum(d.mb for d in ds)


def find(serial, wait=30):
    end = time.time() + wait
    while time.time() < end:
        for p in glob.glob("/sys/block/sd*/device/vpd_pg80"):
            try:
                if open(p, "rb").read()[4:].strip(b"\0 ").decode() == serial: return p.split("/")[3]
            except OSError: pass
        time.sleep(1)
    raise RuntimeError(f"the disk {serial} didn't appear")


def fault(d, kind, ms=300):
    """Puts a fault under a disk: "linear" (none), "error", "flakey" (fails 1 s in 5), "delay", or "badrange" (errors in its middle)."""
    n, lo = d.sectors, d.loop
    t = {"linear": f"0 {n} linear {lo} 0", "error": f"0 {n} error", "flakey": f"0 {n} flakey {lo} 0 4 1",
         "delay": f"0 {n} delay {lo} 0 {ms}"}.get(kind)
    if kind == "badrange":
        a, b = n // 2, n // 2 + 2048
        t = f"0 {a} linear {lo} 0\n{a} {b - a} error\n{b} {n - b} linear {lo} {b}"
    L.sh(["dmsetup", "suspend", "--noflush", d.dm])
    try: L.sh(["dmsetup", "load", d.dm], input=t + "\n")
    finally: L.sh(["dmsetup", "resume", d.dm])


def vanish(d):
    """The disk is gone, as if its cable were pulled."""
    if d.dev and os.path.exists(f"/sys/block/{d.dev}/device/delete"): _w(f"/sys/block/{d.dev}/device/delete", "1")


def back(d):
    """It's there again, perhaps under another name. tcm_loop doesn't find a deleted disk by a
    SCSI rescan; taking its LUN link away and putting it back adds it again, as a new plug-in."""
    link = f"{CFS}/loopback/{WWN}/tpgt_1/lun/lun_{d.n}/{d.dm}"
    if os.path.islink(link): os.unlink(link)
    os.symlink(f"{CFS}/core/iblock_0/{d.dm}", link)
    d.dev = find(d.serial)


def remove_all():
    """Takes away every disk of these tests, also those of an earlier run. Errors are only told."""
    said = []
    def tr(f, *a):
        try: f(*a)
        except Exception as e: said.append(repr(e)[:200])
    tpg = f"{CFS}/loopback/{WWN}/tpgt_1"
    for lun in glob.glob(f"{tpg}/lun/lun_*"):
        for l in glob.glob(f"{lun}/arknas-hw-*"): tr(os.unlink, l)
        tr(os.rmdir, lun)
    if os.path.isdir(tpg):
        tr(os.rmdir, tpg)  # the kernel removes the nexus with it
    tr(lambda: os.path.isdir(f"{CFS}/loopback/{WWN}") and os.rmdir(f"{CFS}/loopback/{WWN}"))
    for b in glob.glob(f"{CFS}/core/iblock_*/arknas-hw-*"): tr(os.rmdir, b)
    o = L.sh(["dmsetup", "ls"], check=False)[1]
    for n in re.findall(r"^(arknas-hw-\d+)", o, re.M):
        tr(L.sh, ["dmsetup", "remove", "--retry", n])
    for l in L.sh(["losetup", "-a"], check=False)[1].splitlines():
        if SHM in l: tr(L.sh, ["losetup", "-d", l.split(":")[0]])
    for f in glob.glob(f"{SHM}/*.img"): tr(os.remove, f)
    tr(lambda: os.path.isdir(SHM) and os.rmdir(SHM))
    return said
