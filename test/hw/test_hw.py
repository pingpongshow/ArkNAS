#!/usr/bin/env python3
"""Local checks of the hardware tests, without a server: python3 test/hw/test_hw.py"""
import contextlib, io, json, os, sys, tempfile, time, unittest
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import hwlib as L, guard as G, soak as K, soakhome as H, stress as S, ramdisks

GB, MB = L.GB, L.MB


class Fake(L.Host):
    """A computer in a folder: a stick (sdb), a pool SSD (sdc), an NVMe with another system, a RAM disk of ours."""
    def __init__(self, root, answers):
        super().__init__(root); self.answers = answers
    def out(self, argv, timeout=120, ok=(0,)):
        return self.answers.get(argv[0], "")


def build(root):
    def put(p, s=""):
        p = os.path.join(root, p.lstrip("/")); os.makedirs(os.path.dirname(p), exist_ok=True)
        with open(p, "w") as f: f.write(s)
    def link(p, to):
        p = os.path.join(root, p.lstrip("/")); os.makedirs(os.path.dirname(p), exist_ok=True); os.symlink(to, p)
    for d, serial, w in (("sdb", "STICK0001", 100), ("sdc", "SSD000042", 5000), ("nvme0n1", "WINNVME77", 9), ("sdd", "ARKHW0001", 0)):
        put(f"/sys/block/{d}/size", "1000000")
        put(f"/sys/block/{d}/stat", f"1 0 2 3 4 0 {w} 5 0 0 0")
        put(f"/sys/block/{d}/device/serial", serial)
        put(f"/sys/devices/x/{d}/size", "")
    put("/sys/block/loop0/size", "100")
    put("/sys/block/dm-0/size", "100")
    # partitions point to their disk
    for p, d in (("sdb1", "sdb"), ("sdc1", "sdc"), ("nvme0n1p3", "nvme0n1")):
        put(f"/sys/devices/x/{d}/{p}/partition", "1")
        link(f"/sys/class/block/{p}", os.path.join(root, f"sys/devices/x/{d}/{p}"))
    link("/dev/disk/by-id/nvme-WIN_DRIVE_WINNVME77", os.path.join(root, "dev/nvme0n1"))
    link("/dev/disk/by-id/nvme-WIN_DRIVE_WINNVME77-part3", os.path.join(root, "dev/nvme0n1p3"))
    link("/dev/disk/by-uuid/1234-ABCD", os.path.join(root, "dev/nvme0n1p3"))
    # graphics: Intel and Nvidia
    for a, v, drv, r in (("0000:00:02.0", "0x8086", "i915", "renderD129"), ("0000:01:00.0", "0x10de", "nvidia", "renderD128"), ("0000:01:00.1", "0x10de", "snd_hda_intel", "")):
        put(f"/sys/bus/pci/devices/{a}/class", "0x030000" if not a.endswith(".1") else "0x040300")
        put(f"/sys/bus/pci/devices/{a}/vendor", v)
        put(f"/sys/bus/drivers/{drv}/x", "")
        link(f"/sys/bus/pci/devices/{a}/driver", os.path.join(root, f"sys/bus/drivers/{drv}"))
        if r: put(f"/sys/bus/pci/devices/{a}/drm/{r}/dev", "")
    put("/sys/class/hwmon/hwmon0/name", "coretemp")
    put("/sys/class/hwmon/hwmon0/temp1_label", "Package id 0")
    put("/sys/class/hwmon/hwmon0/temp1_input", "71000")
    put("/sys/class/hwmon/hwmon1/name", "nvme")
    put("/sys/class/hwmon/hwmon1/temp1_input", "44850")
    put("/proc/meminfo", "MemTotal: 65000000 kB\nMemAvailable:   50000000 kB\n")
    lsblk = {"blockdevices": [
        {"name": "sdb", "type": "disk", "label": None, "children": [{"name": "sdb1", "type": "part", "label": "ARKNAS", "pkname": "sdb"}]},
        {"name": "sdc", "type": "disk", "label": None, "children": [{"name": "sdc1", "type": "part", "label": "fast", "pkname": "sdc"}]},
        {"name": "nvme0n1", "type": "disk", "children": [{"name": "nvme0n1p3", "type": "part", "label": "Windows", "pkname": "nvme0n1"}]},
        {"name": "sdd", "type": "disk"}]}
    zpool = "  pool: fast\n state: ONLINE\nconfig:\n\n\tNAME         STATE\n\tfast         ONLINE\n\t  /dev/sdc1  ONLINE\n\nerrors: No known data errors\n"
    return Fake(root, {"lsblk": json.dumps(lsblk), "zpool": zpool})


class Budgets(unittest.TestCase):
    def test_counter_adds_and_survives_a_reset(self):
        c = G.Counter()
        self.assertEqual(c.see(1000), 0)       # the first value is the start
        self.assertEqual(c.see(1500), 500)
        self.assertEqual(c.see(None), 500)     # can't be read: nothing changes
        self.assertEqual(c.see(200), 700)      # began again from 0, so 200 more
        self.assertEqual(c.see(300), 800)

    def test_budget_for_a_run(self):
        b = G.Budget(20 * GB)
        self.assertFalse(b.over(20 * GB, 0))
        self.assertTrue(b.over(20 * GB + 1, 0))

    def test_budget_for_each_day(self):
        b = G.Budget(2 * GB, daily=True, start=1000)
        self.assertEqual(b.used(1 * GB, 1000 + 3600), 1 * GB)
        self.assertTrue(b.over(int(2.5 * GB), 1000 + 7200))
        # the next day begins with what was written by then
        self.assertEqual(b.used(int(2.5 * GB), 1000 + 86400), 0)
        self.assertFalse(b.over(4 * GB, 1000 + 86400 + 60))
        self.assertTrue(b.over(int(4.6 * GB), 1000 + 86400 + 120))
        self.assertEqual(b.used(5 * GB, 1000 + 3 * 86400), 0)  # a skipped day changes nothing

    def test_heat(self):
        h = G.Heat(90, give_up=900)
        self.assertEqual(h.see(85, 0), "ok")
        self.assertEqual(h.see(90, 10), "pause")
        self.assertEqual(h.see(None, 20), "pause")   # while paused, no reading isn't enough to go on
        self.assertEqual(h.see(81, 30), "pause")     # not yet 10 °C below
        self.assertEqual(h.see(80, 40), "ok")
        self.assertEqual(h.see(95, 100), "pause")
        self.assertEqual(h.see(92, 100 + 901), "stop")

    def test_guard_stops_on_budget_and_aborts_on_a_protected_write(self):
        with tempfile.TemporaryDirectory() as d:
            h = build(d); r = L.roles(h)
            g = G.Guard(h, r, 4000 * 512, 50 * MB, state=os.path.join(d, "g.json"), log=lambda *a: None)
            g.sample(smart=False)
            self.assertIsNone(g.why)
            with open(os.path.join(d, "sys/block/sdc/stat"), "w") as f: f.write("1 0 2 3 4 0 9001 5 0 0 0")
            g.sample(smart=False)
            self.assertIsInstance(g.why, G.Stop); self.assertIn("SSD budget", str(g.why))
            with self.assertRaises(G.Stop): g.check()
            self.assertTrue(os.path.exists(os.path.join(d, "g.json")))
            with open(os.path.join(d, "sys/block/nvme0n1/stat"), "w") as f: f.write("1 0 2 3 4 0 10 5 0 0 0")
            g.watch()
            self.assertIsInstance(g.why, G.Abort)

    def test_guard_stops_when_memory_runs_short(self):
        with tempfile.TemporaryDirectory() as d:
            h = build(d); r = L.roles(h)
            g = G.Guard(h, r, GB, MB, state=os.path.join(d, "g.json"), log=lambda *a: None)
            g.watch(); self.assertIsNone(g.why)
            self.assertEqual(g.temps["cpu"], 71.0)
            with open(os.path.join(d, "proc/meminfo"), "w") as f: f.write("MemAvailable: 5000000 kB\n")
            g.watch(); self.assertIn("memory", str(g.why))


class Roles(unittest.TestCase):
    def test_roles(self):
        with tempfile.TemporaryDirectory() as d:
            r = L.roles(build(d))
            self.assertEqual((r["stick"], r["pool"], r["ours"], r["protected"]), ("sdb", ["sdc"], ["sdd"], ["nvme0n1"]))
            self.assertEqual(set(r["names"]["nvme0n1"]), {"nvme0n1", "WINNVME77", "nvme-WIN_DRIVE_WINNVME77", "nvme-WIN_DRIVE_WINNVME77-part3", "1234-ABCD"})

    def test_refuses_without_a_sure_stick_or_pool(self):
        with tempfile.TemporaryDirectory() as d:
            h = build(d); h.answers["zpool"] = ""
            with self.assertRaises(L.Refused): L.roles(h)
            h = build(d + "/2"); h.answers["lsblk"] = json.dumps({"blockdevices": []})
            with self.assertRaises(L.Refused): L.roles(h)

    def test_argv_naming_a_protected_disk_is_refused(self):
        with tempfile.TemporaryDirectory() as d:
            r = L.roles(build(d))
        for bad in (["mount", "/dev/nvme0n1p3", "/mnt"], ["zpool", "import", "-d", "/dev/disk/by-id/nvme-WIN_DRIVE_WINNVME77-part3"],
                    ["smartctl", "-a", "/dev/nvme0n1"], ["arknas", "disk", "add", "--disk", "WINNVME77"], "dd of=/dev/disk/by-uuid/1234-ABCD"):
            with self.assertRaises(L.Refused, msg=bad): L.check_argv(bad, r)
        for good in (["zpool", "scrub", "fast"], ["smartctl", "-A", "/dev/sdc"], ["arknas", "disk", "add", "--disk", "ARKHW0001"], ["ls", "/dev/nvme0n10"], ["echo", "WINNVME777"]):
            L.check_argv(good, r)

    def test_graphics_by_vendor_and_class(self):
        with tempfile.TemporaryDirectory() as d:
            g = L.gpus(build(d))
            self.assertEqual([(x["vendor"], x["driver"], x["render"]) for x in g], [("intel", "i915", "/dev/dri/renderD129"), ("nvidia", "nvidia", "/dev/dri/renderD128")])
            self.assertEqual(L.functions(build(d + "/2"), "0000:01:00.0"), ["0000:01:00.0", "0000:01:00.1"])


class Detach(unittest.TestCase):
    """The SSD may only be taken away if it's the one disk of the pool fast, on USB."""
    def fake(self, d, disk, usb=True, delete=True):
        bus = "devices/pci0000:00/0000:00:14.0/usb2/2-1/2-1:1.0/host6/target6:0:0/6:0:0:0" if usb else "devices/pci0000:00/0000:00:17.0/ata3/host2/target2:0:0/2:0:0:0"
        real = os.path.join(d, "sys", bus, "block", disk)
        os.makedirs(os.path.join(real, "device"), exist_ok=True)
        if delete: open(os.path.join(real, "device", "delete"), "w").close()
        os.makedirs(os.path.join(d, "sys/block"), exist_ok=True)
        os.symlink(real, os.path.join(d, "sys/block", disk))
        return L.Host(d)

    def roles(self, pool=("sdc",)):
        return {"stick": "sdb", "pool": list(pool), "ours": [], "protected": ["nvme0n1"], "names": {"nvme0n1": ["nvme0n1"]}}

    def test_a_usb_pool_disk_may_go(self):
        with tempfile.TemporaryDirectory() as d:
            self.assertEqual(S.detach_target(self.fake(d, "sdc"), self.roles(), "fast"), "sdc")

    def test_refusals(self):
        with tempfile.TemporaryDirectory() as d:
            h = self.fake(d, "sdc")
            for pool, r, why in (("tank", self.roles(), "only the pool fast"), ("fast", self.roles(("sdc", "sdd")), "2 disks"),
                                 ("fast", self.roles(("nvme0n1",)), "isn't a USB disk"), ("fast", self.roles(("sdb",)), "isn't a USB disk"),
                                 ("fast", {**self.roles(), "protected": ["sdc"]}, "isn't a USB disk")):
                with self.assertRaises(L.Refused, msg=why) as e: S.detach_target(h, r, pool)
                self.assertIn(why, str(e.exception))
        with tempfile.TemporaryDirectory() as d:
            with self.assertRaises(L.Refused) as e: S.detach_target(self.fake(d, "sdc", usb=False), self.roles(), "fast")
            self.assertIn("isn't on USB", str(e.exception))
        with tempfile.TemporaryDirectory() as d:
            with self.assertRaises(L.Refused) as e: S.detach_target(self.fake(d, "sdc", delete=False), self.roles(), "fast")
            self.assertIn("can't be taken away", str(e.exception))

    def test_dry_run_says_what_it_would_take(self):
        with tempfile.TemporaryDirectory() as d:
            h = self.fake(d, "sdc", usb=False)
            t = S.plan_text(S.args(["--risky", "ssd-detach"]), self.roles(), ["ssd-detach"], h)
        self.assertTrue(any("ssd-detach is REFUSED here" in x for x in t), t)


class Plans(unittest.TestCase):
    def roles(self):
        return {"stick": "sdb", "pool": ["sdc"], "ours": [], "protected": ["nvme0n1"], "names": {"nvme0n1": ["nvme0n1"]}}

    def test_stress_dry_run_prints_the_plan_and_touches_nothing(self):
        was = L.roles; L.roles = lambda h, pool="fast": self.roles()
        try:
            o = io.StringIO()
            with contextlib.redirect_stdout(o): code = S.main(["--dry-run", "api", "igpu"])
        finally: L.roles = was
        t = o.getvalue()
        self.assertEqual(code, 0)
        self.assertIn("protected (never touched) ['nvme0n1']", t)
        self.assertIn("  api:", t); self.assertIn("  igpu:", t); self.assertNotIn("  docker:", t)
        for s in S.STEPS: self.assertIn(s, S.PLAN)
        o = io.StringIO()
        with contextlib.redirect_stdout(o): S.main(["--dry-run"])
        self.assertTrue(all(f"  {s}:" in o.getvalue() for s in S.STEPS) or "REFUSED" in o.getvalue())

    def test_stress_refuses_unknown_steps(self):
        with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit): S.args(["nope"])

    def test_soak_dry_run(self):
        was = L.roles; L.roles = lambda h, pool="fast": self.roles()
        try:
            o = io.StringIO()
            with contextlib.redirect_stdout(o): code = K.main(["start", "--dry-run", "--days", "3"])
        finally: L.roles = was
        self.assertEqual(code, 0)
        self.assertIn("SSD 2 GB, stick 10 MB", o.getvalue())

    def test_trends(self):
        rows, t0 = [], 1_000_000
        for i in range(24 * 6):  # a day, every 10 minutes
            t = t0 + i * 600
            rows.append({"time": t, "service": "arknas-manager", "rss_kb": 50_000 + i * 60, "fds": 30 + i // 6, "restarts": 0})  # 8.4 MB a day, one more file each hour
            rows.append({"time": t, "service": "arknas-storage", "rss_kb": 40_000 + (i % 7) * 500, "fds": 20 + i % 3, "restarts": 0})
            rows.append({"time": t, "service": "arknas-web", "rss_kb": 30_000, "fds": 10, "restarts": 0 if i < 50 else 1})
        t = K.trends(rows)
        self.assertTrue(any(x.startswith("arknas-manager: memory grows") for x in t), t)
        self.assertTrue(any(x.startswith("arknas-manager: open files grow") for x in t), t)
        self.assertFalse(any(x.startswith("arknas-storage") for x in t), t)
        self.assertIn("arknas-web: restarted (0 -> 1)", t)
        self.assertEqual(K.trends(rows[:30]), [])  # too short to say
        # A list read once: one step up, then flat with noise. A step, and no growth.
        step = [{"time": t0 + i * 600, "service": "arknas-manager", "rss_kb": (64 if i < 40 else 168) * 1024 + (i % 5) * 300, "fds": 30, "restarts": 0} for i in range(24 * 6)]
        t = K.trends(step)
        self.assertEqual(len(t), 1, t); self.assertTrue(t[0].startswith("arknas-manager: memory stepped up 103 MB once (65 -> 168 MB"), t)
        # A step, and afterwards a real leak of 10 MB a day.
        leak = [dict(r, rss_kb=r["rss_kb"] + (i - 40) * 70 if i >= 40 else r["rss_kb"]) for i, r in enumerate(step)]
        t = K.trends(leak)
        self.assertTrue(any("stepped up" in x for x in t) and any("memory grows" in x for x in t), t)


    def test_ram_disks_stay_small(self):
        import ramdisks as R
        ds = R.plan(S.RAM_SIZES)
        self.assertLessEqual(R.total_mb(ds), 24 * 1024)
        self.assertEqual([d.serial for d in ds[:2]], ["ARKHW0001", "ARKHW0002"])
        self.assertEqual(ds[0].sectors, 3072 * 2048)
        self.assertLessEqual(R.total_mb(R.plan(K.RAM_SIZES)), 4 * 1024)
        self.assertTrue(all(d.serial.startswith(L.OURS) for d in ds))

    def test_risky_steps_need_risky(self):
        with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit): S.args(["oom"])
        with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit): S.args(["ssd-detach", "api"])
        self.assertEqual(S.chosen(S.args([])), S.STEPS)
        self.assertNotIn("oom", S.chosen(S.args(["all"])))
        self.assertEqual(S.chosen(S.args(["--risky"])), S.STEPS + S.RISKY)
        self.assertEqual(S.chosen(S.args(["--risky", "ssd-detach"])), ["ssd-detach"])
        self.assertIn("pool-full", S.STEPS)

    def test_slope_and_due(self):
        self.assertAlmostEqual(K.slope([0, 1, 2], [1, 3, 5]), 2.0)
        self.assertTrue(K.due(100, None, 60)); self.assertFalse(K.due(100, 50, 60)); self.assertTrue(K.due(110, 50, 60))


class Home(unittest.TestCase):
    """The home profile of the soak: when its jobs run, and what it reads."""
    def setUp(self):
        self.tz = os.environ.get("TZ"); os.environ["TZ"] = "Europe/Berlin"; time.tzset()
    def tearDown(self):
        if self.tz is None: os.environ.pop("TZ", None)
        else: os.environ["TZ"] = self.tz
        time.tzset()

    def t(self, s): return time.mktime(time.strptime(s, "%Y-%m-%d %H:%M"))

    def test_daily_at_its_hour(self):
        t = self.t
        self.assertFalse(H.at(t("2026-12-17 02:59"), None, 3))
        self.assertTrue(H.at(t("2026-12-17 03:00"), None, 3))
        self.assertTrue(H.at(t("2026-12-17 04:30"), None, 3))
        self.assertFalse(H.at(t("2026-12-17 05:30"), None, 3))  # a late start waits for tomorrow
        self.assertFalse(H.at(t("2026-12-17 03:20"), t("2026-12-17 03:00"), 3))  # once
        self.assertTrue(H.at(t("2026-12-18 03:01"), t("2026-12-17 03:00"), 3))

    def test_weekly_on_sunday(self):
        t = self.t  # 20 December 2026 is a Sunday
        self.assertFalse(H.at(t("2026-12-19 04:10"), None, 4, 6))
        self.assertTrue(H.at(t("2026-12-20 04:10"), None, 4, 6))
        self.assertFalse(H.at(t("2026-12-21 04:10"), t("2026-12-20 04:00"), 4, 6))
        self.assertTrue(H.at(t("2026-12-27 04:00"), t("2026-12-20 04:00"), 4, 6))
        self.assertEqual(H.slot(t("2026-12-23 12:00"), 4, 6), t("2026-12-20 04:00"))

    def test_every_three_days(self):
        t = self.t
        self.assertTrue(H.at(t("2026-12-17 14:05"), None, 14, days=3))
        last = t("2026-12-17 14:05")
        self.assertFalse(H.at(t("2026-12-18 14:05"), last, 14, days=3))
        self.assertFalse(H.at(t("2026-12-19 14:05"), last, 14, days=3))
        self.assertTrue(H.at(t("2026-12-20 14:00"), last, 14, days=3))

    def test_across_a_change_of_summer_time(self):
        t = self.t  # 29 March 2026: 02:00 becomes 03:00
        self.assertTrue(H.at(t("2026-03-29 03:10"), t("2026-03-28 03:00"), 3))
        self.assertEqual(time.localtime(H.slot(t("2026-03-29 12:00"), 3)).tm_hour, 3)

    def test_apps(self):
        self.assertEqual(H.parse_apps(" jellyfin, immich,,jellyfin ,pihole"), ["jellyfin", "immich", "pihole"])
        self.assertEqual(H.parse_apps(""), [])
        for bad in ("a b", "../x", "-x", "x;rm"):
            with self.assertRaises(ValueError): H.parse_apps(bad)
        with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit): K.main(["start", "--dry-run", "--profile", "home", "--apps", "a b"])

    def test_docker_output(self):
        st = H.parse_stats("jellyfin\t512.5MiB / 15.4GiB\t3.25%\nimmich-server\t1.2GiB / 15.4GiB\t0.00%\nbroken line\nx\t-- / --\t--\n")
        self.assertEqual(st["jellyfin"], {"rss_kb": 524800, "cpu_pct": 3.25})
        self.assertEqual(st["immich-server"]["rss_kb"], int(1.2 * 1024 * 1024))
        self.assertEqual(st["x"], {"rss_kb": 0, "cpu_pct": 0.0})
        ins = H.parse_inspect("/jellyfin 2 4242 running\n/pihole 0 0 exited\nnonsense\n")
        self.assertEqual(ins, {"jellyfin": {"restarts": 2, "pid": 4242, "status": "running"}, "pihole": {"restarts": 0, "pid": 0, "status": "exited"}})

    def test_where_a_page_is(self):
        self.assertEqual(H.local_url({"page": "http://192.168.1.5:8096/web", "ports": []}), "http://127.0.0.1:8096/web")
        self.assertEqual(H.local_url({"page": "https://[IP]:8443", "ports": []}), "https://127.0.0.1:8443/")
        self.assertEqual(H.local_url({"page": "", "ports": [{"protocol": "udp", "outside": 53}, {"protocol": "tcp", "outside": 8080}]}), "http://127.0.0.1:8080/")
        self.assertIsNone(H.local_url({"page": "http://10.0.0.9:80", "address": "10.0.0.9", "ports": []}))
        self.assertIsNone(H.local_url({"ports": []}))

    def test_scrub_and_kernel(self):
        z = "  scan: scrub repaired 0B in 01:02:03 with 0 errors on Sun Dec 20 05:02:03 2026\nerrors: No known data errors\n"
        self.assertEqual(H.scrub_result("zfs", z), (0, "repaired 0B in 01:02:03, 0 errors"))
        self.assertEqual(H.scrub_result("zfs", z.replace("with 0", "with 3").replace("No known data errors", "1 data errors"))[0], 4)
        self.assertIsNone(H.scrub_result("zfs", "  scan: scrub in progress")[0])
        self.assertEqual(H.scrub_result("btrfs", "Status: finished\nError summary:    no errors found")[0], 0)
        self.assertEqual(H.scrub_result("btrfs", "Status: finished\nError summary:    csum=2 read=0")[0], 1)
        k = "vfio-pci 0000:01:00.0: enabling device\nDMAR: DRHD: handling fault status reg 2\nnvidia: loading\nAMD-Vi: Event logged [IO_PAGE_FAULT]\n"
        self.assertEqual(len(H.iommu_errors(k)), 2)

    def test_room_and_a_day_of_changes(self):
        self.assertTrue(H.room(100 * GB, 40 * GB, 4 * GB)); self.assertFalse(H.room(100 * GB, 23 * GB, 4 * GB)); self.assertFalse(H.room(0, 0, 1))
        import random
        names = [f"f{i}" for i in range(301)]
        again, gone, new = H.churn(names, random.Random(1))
        self.assertEqual((len(again), len(gone), new), (15, 3, 6))
        self.assertFalse(set(again) & set(gone))
        self.assertLess(len(gone) * 100, len(names) * 5)  # far below what the backup asks about

    def test_status_says_what_failed(self):
        st = {"apps": {"jellyfin": {"up": True, "since": 1, "restarts": {"jellyfin": 1}}, "pihole": {"up": False, "since": 2, "restarts": {}}},
              "weekly": [{"time": 10, "what": "parity check", "errors": 0}, {"time": 20, "what": "scrub fast", "errors": 0}],
              "copies": [{"time": 5, "gb": 4, "write_mbs": 300}, {"time": 6, "skipped": "share too full"}], "gpu_vm": [], "restores": [], "guard": [],
              "issues": [{"time": 1, "what": "app pihole: not running"}, {"time": 2, "what": "copy: bad"}]}
        x = H.home_summary(st)
        self.assertTrue(x["apps"]["jellyfin"].startswith("up") and x["apps"]["pihole"].startswith("DOWN"))
        self.assertEqual(x["copy"]["write_mbs"], 300)
        self.assertEqual(len(x["weekly"]), 2)
        self.assertTrue(x["issues"][0].endswith("copy: bad"))

    def test_dry_run_of_the_home_profile(self):
        was = L.roles; L.roles = lambda h, pool="fast": Plans.roles(self)
        try:
            o = io.StringIO()
            with contextlib.redirect_stdout(o): code = K.main(["start", "--dry-run", "--days", "365", "--profile", "home", "--apps", "jellyfin,pihole", "--gpu-vm", "win11-gpu"])
        finally: L.roles = was
        self.assertEqual(code, 0)
        for s in ("SSD 8.0 GB", "jellyfin", "Sunday 04:00", "machine win11-gpu"): self.assertIn(s, o.getvalue())


if __name__ == "__main__":
    unittest.main()
