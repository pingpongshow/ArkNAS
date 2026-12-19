#!/usr/bin/env python3
"""The drive guard. Every part of the hardware tests runs under it.

It counts what is written to the pool's SSD and to the boot stick, and stops when a budget is
used up. It stops at once if a protected disk (such as an NVMe with Windows) is written to at all.
It pauses the work while the processor or a drive is too hot, and stops when memory runs short.

  guard.py status            what it would watch, and the counters now
"""
import json, os, re, signal, subprocess, sys, threading, time
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import hwlib as L

CPU_HOT, DRIVE_HOT, COOLER, GIVE_UP = 90.0, 70.0, 10.0, 15 * 60
LEAST_MEMORY = 6 * L.GB


class Stop(Exception):
    """The work has to end: a budget, the heat or memory. Clean up, then exit non-zero."""


class Abort(Stop):
    """A protected disk was written to. Everything ends at once."""


# ---- the maths, without the computer, so that it can be tested ------------------------------

class Counter:
    """Adds up a counter that starts again at 0 now and then (the /sys counters at each start)."""
    def __init__(self, total=0, last=None):
        self.total, self.last = total, last

    def see(self, v):
        if v is None: return self.total
        if self.last is not None:
            self.total += v - self.last if v >= self.last else v  # smaller: it began again from 0
        self.last = v
        return self.total


class Budget:
    """A limit in bytes, for the whole run or for each day of it."""
    def __init__(self, limit, daily=False, start=0.0):
        self.limit, self.daily, self.start = limit, daily, start
        self.day, self.at_day = 0, 0  # which day, and the total when it began

    def used(self, total, now):
        if self.daily:
            d = int((now - self.start) // 86400)
            if d != self.day: self.day, self.at_day = d, total
            return total - self.at_day
        return total

    def over(self, total, now): return self.used(total, now) > self.limit


class Heat:
    """Pauses above a limit, goes on 10 °C below it, and gives up after 15 minutes."""
    def __init__(self, limit, cooler=COOLER, give_up=GIVE_UP):
        self.limit, self.cooler, self.give_up, self.since = limit, cooler, give_up, None

    def see(self, t, now):
        """Returns "ok", "pause" or "stop"."""
        if t is None: return "pause" if self.since else "ok"
        if self.since is None:
            if t < self.limit: return "ok"
            self.since = now
        elif t <= self.limit - self.cooler:
            self.since = None
            return "ok"
        return "stop" if now - self.since > self.give_up else "pause"


# ---- the guard on the computer --------------------------------------------------------------

class Guard:
    def __init__(self, host, r, ssd_limit, stick_limit, daily=False, state=None, log=print, every=60):
        self.h, self.r, self.log, self.every = host, r, log, every
        self.state = state or os.path.join(L.RUN, "guard-state.json")
        now = time.time()
        self.ssd, self.stick = Budget(ssd_limit, daily, now), Budget(stick_limit, daily, now)
        self.counts = {"ssd": Counter(), "ssd_smart": Counter(), "stick": Counter()}
        self.prot = {d: L.written(host, d) for d in r["protected"]}
        self.hot = {"cpu": Heat(CPU_HOT), "drives": Heat(DRIVE_HOT)}
        self.why, self.paused, self.groups, self.mu = None, False, set(), threading.Lock()
        self.temps, self.steps, self.stopped = {}, [], threading.Event()
        # the out-of-memory step sets 0 while it runs. 6 GB, or a fifth of the memory (at least 2 GB) on a smaller PC
        tot = re.search(r"^MemTotal:\s+(\d+) kB", host.read("/proc/meminfo") or "", re.M)
        self.least = min(LEAST_MEMORY, max(2 * L.GB, int(tot[1]) * 1024 // 5)) if tot else LEAST_MEMORY
        self._load()

    # what is kept on tmpfs, so that a second run of a script goes on counting
    def _load(self):
        try:
            with open(self.state) as f: s = json.load(f)
        except (OSError, ValueError): return
        if s.get("boot") != self._boot(): return
        for k, c in s.get("counts", {}).items():
            if k in self.counts: self.counts[k] = Counter(c["total"], c["last"])
        self.ssd.start = self.stick.start = s.get("start", self.ssd.start)

    def _save(self):
        os.makedirs(os.path.dirname(self.state), exist_ok=True)
        s = {"boot": self._boot(), "start": self.ssd.start, "counts": {k: vars(c) for k, c in self.counts.items()}, "totals": self.totals()}
        with open(self.state + ".new", "w") as f: json.dump(s, f)
        os.replace(self.state + ".new", self.state)

    def _boot(self): return self.h.read("/proc/sys/kernel/random/boot_id").strip()

    def totals(self):
        ssd = max(self.counts["ssd"].total, self.counts["ssd_smart"].total)
        return {"ssd_bytes": ssd, "stick_bytes": self.counts["stick"].total, "ssd_sys_bytes": self.counts["ssd"].total, "ssd_smart_bytes": self.counts["ssd_smart"].total}

    def sample(self, smart=True):
        """Reads the counters, and decides. Returns the totals."""
        now = time.time()
        sys_ = [L.written(self.h, d) for d in self.r["pool"]]
        self.counts["ssd"].see(sum(x for x in sys_ if x is not None) if any(x is not None for x in sys_) else None)
        if smart:
            w = [L.smart_written(self.h, d) for d in self.r["pool"]]
            if all(x[0] is not None for x in w): self.counts["ssd_smart"].see(sum(x[0] for x in w))
            t = [x[1] for x in w if x[1] is not None]
            self.temps["ssd"] = max(t) if t else None
        self.counts["stick"].see(L.written(self.h, self.r["stick"]))
        t = self.totals()
        if self.ssd.over(t["ssd_bytes"], now):
            self.halt(Stop(f"the SSD budget is used up: {mb(self.ssd.used(t['ssd_bytes'], now))} MB written, {mb(self.ssd.limit)} MB allowed" + (" today" if self.ssd.daily else "")))
        if self.stick.over(t["stick_bytes"], now):
            self.halt(Stop(f"the stick budget is used up: {mb(self.stick.used(t['stick_bytes'], now))} MB written, {mb(self.stick.limit)} MB allowed" + (" today" if self.stick.daily else "")))
        self._save()
        return t

    def watch(self):
        """The quick look, every few seconds: protected disks, heat and memory."""
        now = time.time()
        for d, was in self.prot.items():
            v = L.written(self.h, d)
            if v is not None and was is not None and v != was:
                self.halt(Abort(f"{d} must never be written to, but {v - was} bytes were. Everything stops"))
        self.temps["cpu"], self.temps["nvme"] = L.cpu_temp(self.h), max(L.nvme_temps(self.h) or [0]) or None
        drive = max([x for x in (self.temps.get("ssd"), self.temps.get("nvme")) if x is not None] or [0]) or None
        a, b = self.hot["cpu"].see(self.temps["cpu"], now), self.hot["drives"].see(drive, now)
        if "stop" in (a, b): self.halt(Stop(f"it stayed too hot for 15 minutes: {self.temps}"))
        self.pause("pause" in (a, b))
        m = L.mem_available(self.h)
        if m is not None and m < self.least: self.halt(Stop(f"only {m // L.MB} MB of memory are available"))

    def pause(self, on):
        if on == self.paused: return
        self.paused = on
        self.log(("pausing, too hot: " if on else "going on: ") + json.dumps(self.temps))
        with self.mu:
            for g in list(self.groups):
                try: os.killpg(g, signal.SIGSTOP if on else signal.SIGCONT)
                except ProcessLookupError: self.groups.discard(g)

    def halt(self, e):
        if self.why is None or isinstance(e, Abort) and not isinstance(self.why, Abort):
            self.why = e; self.log("GUARD: " + str(e))
        with self.mu:
            for g in list(self.groups):
                for s in (signal.SIGCONT, signal.SIGTERM):
                    try: os.killpg(g, s)
                    except ProcessLookupError: pass

    def start(self):
        self.sample()
        def loop():
            last = time.time()
            while not self.stopped.wait(5):
                try:
                    self.watch()
                    if time.time() - last >= self.every: self.sample(); last = time.time()
                except Exception as e:  # a guard that can't look stops the work
                    self.halt(Stop(f"the guard can't read the counters: {e!r}"))
        threading.Thread(target=loop, daemon=True, name="guard").start()
        return self

    def end(self):
        self.stopped.set()
        return self.sample()

    def check(self):
        """For the work itself: raises when it has to end, and waits while it's paused."""
        while self.paused and self.why is None: time.sleep(5)
        if self.why is not None: raise self.why

    def run(self, argv, timeout=3600, check=True, input=None):
        """Runs a command under the guard, in a process group of its own. Returns (code, output)."""
        L.check_argv(argv, self.r)
        self.check()
        p = subprocess.Popen(argv, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, stdin=subprocess.PIPE if input else subprocess.DEVNULL, text=True, start_new_session=True)
        with self.mu: self.groups.add(p.pid)
        out, end = [], time.time() + timeout
        t = threading.Thread(target=lambda: out.append(p.communicate(input)[0]), daemon=True); t.start()
        try:
            while t.is_alive():
                t.join(2)
                if self.why is not None or time.time() > end and not self.paused:
                    for s in (signal.SIGTERM, signal.SIGKILL):
                        try: os.killpg(p.pid, s)
                        except ProcessLookupError: break
                        t.join(10)
                        if not t.is_alive(): break
                    if self.why is not None: raise self.why
                    raise RuntimeError(f"{' '.join(argv)[:120]}: took longer than {timeout} s")
                if self.paused: end += 2
        finally:
            with self.mu: self.groups.discard(p.pid)
        o = (out[0] if out else "") or ""
        if check and p.returncode: raise RuntimeError(f"{' '.join(argv)[:160]}: exit {p.returncode}: {o[-600:]}")
        return p.returncode, o

    def step(self, name):
        return _Step(self, name)


class _Step:
    def __init__(self, g, name): self.g, self.name = g, name
    def __enter__(self):
        self.t0, self.a = time.time(), self.g.sample()
        return self
    def __exit__(self, *e):
        b = self.g.sample()
        d = {k: b[k] - self.a[k] for k in b}
        self.g.steps.append({"step": self.name, "seconds": round(time.time() - self.t0), **d})
        self.g.log(f"{self.name}: SSD {mb(d['ssd_bytes'])} MB, stick {mb(d['stick_bytes'])} MB written, {round(time.time() - self.t0)} s")


def mb(b): return round(b / L.MB, 1)


if __name__ == "__main__":
    h = L.Host(); r = L.roles(h, os.environ.get("ARKNAS_HW_POOL", "fast"))
    print(json.dumps({"roles": {k: v for k, v in r.items() if k != "names"}, "protected_names": r["names"],
                      "written_mb": {d: mb(L.written(h, d) or 0) for d in r["pool"] + [r["stick"]] + r["protected"]},
                      "cpu_c": L.cpu_temp(h), "nvme_c": L.nvme_temps(h), "memory_available_mb": (L.mem_available(h) or 0) // L.MB}, indent=1))
