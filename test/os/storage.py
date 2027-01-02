"""Uses the finished system as an owner would: the storage daemon that starts with the
computer, and the command line. Parts: use, stick, pools, cuts [NUMBER [SEED]].
cuts interrupts the daemon and the whole computer at random moments, in the middle of
random work, and checks every file afterwards."""
import glob, hashlib, json, os, random, re, sys, threading
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from vm import *

SRC = "/arrays" if os.path.isdir("/arrays") else "/out/arrays"
args = sys.argv[1:]
parts = [a for a in args if not a.isdigit() and a not in ("new", "only")] or ["use", "stick", "pools", "changes", "broken", "care", "keys", "internal", "recrypt", "vault", "shares", "mover", "network", "pages", "config", "docker", "vms", "nets", "notices", "browse", "cuts"]
if parts[0] == "realapps": parts = ["realapps"]  # what follows are names of programs
numbers = [int(a) for a in args if a.isdigit()]
FAULTS = "dmesg | grep -vE 'WARNING: (Pool .* (has encountered|has been|was suspended)|See https://kernel.org/doc/html/latest/admin-guide/hw-vuln/)' | grep -E 'BUG:|kernel BUG|Oops|WARNING:|Call Trace|stuck for|hung task|read-only block' | head"


class PC:
    """One emulated computer with an array, and its disks and stick as files."""
    def __init__(self, nr, name, spares=(), https=True):
        self.dir, self.name = glob.glob(f"{SRC}/{nr}-*")[0], name
        sh(f"rm -rf {W}/disks; mkdir -p {W}/disks; cp --sparse=always {self.dir}/slot*.img {W}/disks/")
        self.files = [(f, f"T{nr}S{os.path.basename(f)[4:6]}") for f in sorted(glob.glob(W + "/disks/*.img"))]
        for serial, mb in spares:
            sh(f"truncate -s {mb}M {W}/disks/{serial}.img")
            self.files.append((f"{W}/disks/{serial}.img", serial))
        self.stick = new_stick("/out/arknas/arknas-stick.img", f"{W}/{name}.img", https)
        self.v = None

    ssd = False
    mem = 3072
    cards = 1
    slow = 0  # bytes per second of the extra drives
    nvme = False  # the extra drives wipe themselves, and return zeros afterwards
    all_slow = False  # the array disks too
    first = ""  # the serial number of a drive from which the computer starts, before the stick
    firmware = "bios"
    out = False  # the stick isn't plugged in
    more = []  # other choices for the emulated PC

    def on(self):
        extra = []
        for i, (f, serial) in enumerate(self.files):
            if i % 6 == 0:
                extra += ["-device", f"ich9-ahci,id=c{i // 6}"]
            slow = f",throttling.bps-total={self.slow}" if self.slow and (self.all_slow or not serial.startswith("T")) else ""
            if self.nvme and not serial.startswith("T"):
                extra += ["-drive", f"if=none,id=a{i},file={f},format=raw,discard=unmap,detect-zeroes=unmap{slow}", "-device", f"nvme,drive=a{i},serial={serial}"]; continue
            extra += ["-drive", f"if=none,id=a{i},file={f},format=raw{slow}{',discard=unmap' if self.ssd else ''}", "-device", f"ide-hd,drive=a{i},bus=c{i // 6}.{i % 6},serial={serial}" + (",rotation_rate=1" if self.ssd else "") + (",bootindex=0" if serial == self.first else "")]
        extra += self.more
        self.v = VM(None if self.out else self.stick, firmware=self.firmware, name=self.name, mem=self.mem, extra=extra, cards=self.cards)
        if self.v.up(600) is None:
            print(self.v.console()[-3000:])
            raise RuntimeError("it doesn't start")
        try: self.v.put(os.path.dirname(os.path.abspath(__file__)) + "/smbclient.py", "/run/smbclient.py")
        except subprocess.CalledProcessError: pass  # the part "terminal" takes our key away
        return self.ready()

    def ready(self):
        """Waits for the daemon, and returns the array's state."""
        for _ in range(120):
            a = self.look()
            if a:
                return a
            time.sleep(1)
        print(self.v.ssh("systemctl status arknas-storage; journalctl -b -u arknas-storage | tail -40"))
        raise RuntimeError("the daemon doesn't answer")

    def look(self):
        try:
            return json.loads(self.v.ssh("arknas array status --json 2>/dev/null", timeout=60))
        except ValueError:
            return None

    def do(self, cmd, timeout=600):
        """Returns "" or the error."""
        r = self.v.ssh(f"arknas {cmd} --yes >/run/said 2>&1; c=$?; [ $c = 0 ] || cat /run/said; echo \"exit $c\"", timeout=timeout)
        return "" if r.endswith("exit 0") else r or "?"

    def sure(self, cmd):
        """Does it, and waits if the daemon is just finishing something else."""
        for _ in range(60):
            r = self.do(cmd)
            if "another change is running" not in r and "rebuild or clear is running" not in r and "in use by" not in r.lower() and "have changed since this plan" not in r:
                break
            time.sleep(1)
        must(r)

    def wait(self, test, seconds=300):
        a = None
        for _ in range(seconds):
            a = self.look()
            if a and test(a):
                return a
            time.sleep(1)
        print(json.dumps(a, indent=1)[:6000])
        raise RuntimeError("it takes too long")

    def ended(self):
        """Waits until the last parity check is over and its result is written down."""
        for _ in range(600):
            r = self.v.ssh("arknas parity history --json 2>&1")
            if not r.startswith("["): print("no history now:", r[:300], self.v.ssh("systemctl show -p ActiveState,NRestarts arknas-storage | xargs")); time.sleep(1); continue
            h = json.loads(r)[-1]
            if h.get("outcome", "parked") != "parked":
                return h
            time.sleep(1)
        raise RuntimeError(f"the check doesn't end: {h}")

    def log(self):
        return self.v.ssh("journalctl -b -u arknas-storage -o cat | tail -30; arknas array status; arknas array journal | tail -25; dmesg | tail -20")


def must(r):
    if r:
        raise RuntimeError(r)


def use():
    p = PC("03", "use", [("SPAREA", 400)])
    a = p.on()
    check(a["state"] == "empty" and not a["notices"], f"starts with no array ({a['state']})")
    sh(f"tar -C {p.dir} -cf {W}/config.tar config")
    p.v.put(W + "/config.tar", "/run/config.tar"); p.v.ssh("tar -C /run -xf /run/config.tar")
    e = p.do("array start"); check("isn't possible" in e, "refuses to start without an array")
    must(p.do("settings set --check off")); must(p.do("array import --from /run/config"))
    must(p.do("array start"))
    a = p.look()
    data = [s for s in a["slots"] if s.get("mounted")]
    check(a["state"] == "started" and len(data) >= 2 and all(s["condition"] == "ok" for s in a["slots"]), "imports and starts an Unraid array")
    print(p.v.ssh("arknas array status; arknas disk list; arknas settings"))
    p.wait(lambda a: (l := json.loads(p.v.ssh("arknas disk health --json"))) and all(d.get("read") or d.get("trouble") for d in l) and any(d.get("name") for d in l), 120)  # their places come a moment after the array
    h = json.loads(p.v.ssh("arknas disk health --json")); print(p.v.ssh("arknas disk health; arknas disk health 'disk 1'"))
    check(all(d.get("read") for d in h if d.get("name")) and {"disk 1", "parity"} <= {d.get("name") for d in h} and len(h) >= len(p.files), f"watches the health of all {len(h)} drives")
    must(p.do("disk test disk 1"))
    a = p.look(); check(a["alerts"] == [], f"no alerts for healthy drives {a['alerts']}")
    m = data[0]["mounted"]
    p.v.ssh(f"head -c 5000000 /dev/urandom > {m}/new; sync; sha256sum {m}/new > /etc/arknas/sum; arknas-system settings save", ok=True)
    p.v.ssh("nohup sh -c 'exec sleep 100000 < " + m + "/new' >/dev/null 2>&1 &")
    e = p.do("array stop"); check("in use by" in e.lower() and "sleep" in e, "says what keeps the array from stopping: " + e.splitlines()[0][:160])
    a = p.look(); check(a["state"] == "started", "and goes on")
    p.v.ssh("pkill sleep")
    p.v.ssh("systemctl restart arknas-storage"); a = p.ready()
    check(a["state"] == "started" and all(s.get("mounted") for s in a["slots"] if s["name"] == data[0]["name"]), "the array keeps running while the daemon is restarted")
    p.v.ssh("systemctl kill -s KILL arknas-storage"); time.sleep(6); a = p.ready()
    check(a["state"] == "started", "and when the daemon crashes")
    must(p.do("parity check")); time.sleep(2)
    p.v.ssh("systemctl reboot"); time.sleep(15)
    if p.v.up(600) is None: raise RuntimeError("it doesn't start again")
    a = p.ready(); p.wait(lambda a: a["state"] != "stopped", 90)
    log = p.v.ssh("journalctl -b -u arknas-storage -o cat")
    a = p.look()
    check(a["state"] in ("started", "working") and not a.get("interrupted"), f"starts the array by itself after a restart ({a['state']})")
    h = json.loads(p.v.ssh("arknas parity history --json"))
    check(len(h) == 1 and h[0]["by"] != "power cut", f"a restart counts as a clean stop; the check goes on: {h[-1]}")
    check("OK" in p.v.ssh("sha256sum -c /etc/arknas/sum"), "the new file is there")
    p.wait(lambda a: not a.get("work"))
    p.v.kill()
    p.on(); a = p.wait(lambda a: len(json.loads(p.v.ssh("arknas parity history --json"))) == 2, 90)
    h = json.loads(p.v.ssh("arknas parity history --json"))
    check(h[-1]["by"] == "power cut" and not h[-1].get("correct"), "after a power cut it starts and checks parity, without changing it")
    h = p.ended()
    check(h["errors"] == 0 and h["outcome"] == "finished", f"and finds nothing: {h['percent']}%, {h['errors']} errors")
    must(p.do("settings set --autostart no --check week --weekday sunday --start 02:00 --stop-at 05:00"))
    print(p.v.ssh("cat /etc/arknas/storage.toml"))
    must(p.do("array stop"))
    p.v.off(); p.on()
    a = p.look(); check(a["state"] == "stopped", "doesn't start by itself if that is switched off")
    check("sunday" in p.v.ssh("cat /etc/arknas/storage.toml"), "the settings were kept")
    check(p.v.ssh("ls -l /run/arknas/storage.sock").startswith("srw-------"), "only root can talk to the daemon")
    check("another storage daemon" in p.v.ssh("arknas-storage"), "a second daemon refuses to run")
    k = p.v.ssh(FAULTS); check(k == "", f"use: no kernel faults {k}")
    p.v.off()


def stick():
    p = PC("03", "stickless", [("SPAREA", 400)])
    p.on()
    sh(f"tar -C {p.dir} -cf {W}/config.tar config")
    p.v.put(W + "/config.tar", "/run/config.tar"); p.v.ssh("tar -C /run -xf /run/config.tar")
    must(p.do("settings set --check off")); must(p.do("array import --from /run/config")); must(p.do("array start"))
    p.v.qmp("device_del", id="stickdev"); time.sleep(4)
    e = p.do("parity check")
    a = p.wait(lambda a: a.get("stick_problem"), 60)
    check(a["state"] in ("started", "unsettled"), "the array goes on without the stick: " + a["stick_problem"][:150])
    if a["state"] != "started": must(p.do("array settle"))
    e = p.do("parity check"); check("boot stick" in e, "refuses changes that need it: " + e.splitlines()[0][:200])
    m = [s["mounted"] for s in p.look()["slots"] if s.get("mounted")][0]
    p.v.ssh(f"echo hello > {m}/hello; sync", ok=True)
    must(p.do("array stop")); check(p.look()["state"] == "stopped", "the array can be stopped")
    p.v.qmp("device_add", driver="usb-storage", bus="x.0", port="1", drive="stick", id="stickdev", removable=True)
    p.wait(lambda a: not a.get("stick_problem"), 60)
    check(True, "it goes on by itself when the stick is back")
    must(p.do("array start"))
    j = p.v.ssh("arknas array journal"); check("array stop" in j and "array import" in j, "the journal has everything, also from the time without the stick")
    p.v.kill(); p.on()
    j2 = p.v.ssh("arknas array journal"); check(j.splitlines()[-1].split("  ")[0] in j2, "and it's on the stick")
    k = p.v.ssh(FAULTS); check(k == "", f"stick: no kernel faults {k}")
    p.v.off()


def pools():
    """Takes over the pools of an Unraid system beside its array, and lives with them."""
    p = PC("03", "pools", [(s, 400) for s in ("POOLA", "POOLB", "POOLC", "POOLD", "POOLE", "FREE")])
    p.on()
    sh(f"tar -C {p.dir} -cf {W}/config.tar config")
    p.v.put(W + "/config.tar", "/run/config.tar")
    ids = lambda *ss: "".join(f'diskId{"." + str(i) if i else ""}="QEMU_HARDDISK_{s}"\n' for i, s in enumerate(ss))
    cfg = {"cache": 'diskFsType="btrfs"\ndiskFsProfile="raid1"\n' + ids("POOLA", "POOLB"), "fast": 'diskFsType="zfs"\ndiskFsProfile="mirror"\n' + ids("POOLC", "POOLD"),
           "safe": 'diskFsType="luks:xfs"\n' + ids("POOLE")}
    # As another system would have made them.
    s = ["set -e", "tar -C /run -xf /run/config.tar; rm -rf /run/config/pools; mkdir -p /run/config/pools /run/t", "printf 'the key of the pool' > /run/key", "modprobe zfs; mkdir -p /etc/arknas/sums",
         "dev() { lsblk -ndo NAME,SERIAL | awk -v s=$1 '$2==s {print $1}'; }",
         "for x in POOLA POOLB POOLC POOLD POOLE; do d=$(dev $x); blockdev --setrw /dev/$d; printf '2048,\\n' | sfdisk -q /dev/$d; udevadm settle; blockdev --setrw /dev/${d}1; declare $x=/dev/${d}1; done",
         "fill() { mkdir -p $1/appdata; for i in 1 2 3 4 5; do head -c 900000 /dev/urandom > $1/appdata/f$i; done; (cd $1 && sha256sum appdata/*) > /etc/arknas/sums/$2; }",
         "mkfs.btrfs -q -f -d raid1 -m raid1 $POOLA $POOLB; mount $POOLA /run/t; fill /run/t cache; umount /run/t",
         "printf 'the key of the pool' | cryptsetup luksFormat -q --pbkdf pbkdf2 --key-file - $POOLE; cryptsetup open --key-file /run/key $POOLE t; mkfs.xfs -q /dev/mapper/t; mount /dev/mapper/t /run/t; fill /run/t safe; umount /run/t; cryptsetup close t",
         "zpool create -f -R /run/z -m /mnt/fast fast mirror $POOLC $POOLD; fill /run/z/mnt/fast fast; zpool export fast",
         "for x in POOLA POOLB POOLC POOLD POOLE; do d=$(dev $x); blockdev --setro /dev/${d}1 /dev/$d; done; arknas-system settings save; echo made"]
    for n, c in cfg.items():
        s.insert(2, f"cat > /run/config/pools/{n}.cfg <<'X'\n{c}X")
    open(W + "/make.sh", "w").write("\n".join(s) + "\n"); p.v.put(W + "/make.sh", "/run/make.sh")
    r = p.v.ssh("bash /run/make.sh 2>&1", timeout=300)
    if not r.endswith("made"): raise RuntimeError(r)
    must(p.do("settings set --check off")); must(p.do("array import --from /run/config")); must(p.do("array start"))

    def look():
        for _ in range(60):
            try:
                return {x["name"]: x for x in json.loads(p.v.ssh("arknas pool list --json")) if x["known"]}
            except ValueError:
                time.sleep(1)
        raise RuntimeError(p.log())
    right = lambda *ns: [n for n in ns if p.v.ssh(f"cd /mnt/{n} && sha256sum -c --quiet /etc/arknas/sums/{n} && echo right") != "right"]

    print(p.v.ssh("arknas pool list; arknas disk list"))
    check("T03S" not in p.v.ssh("arknas pool list"), "drives of the array aren't shown as pools")
    e = p.do("pool import --from /run/config safe --key-file /etc/hostname"); check("doesn't open" in e, "refuses a wrong key")
    must(p.do("pool import --from /run/config --key-file /run/key"))
    a = look(); print(p.v.ssh("arknas pool list"))
    check(sorted(a) == ["cache", "fast", "safe"] and all(x["state"] == "open" for x in a.values()) and not right("cache", "fast", "safe"), "takes over three pools, and every file is right")
    e = p.do("disk clear --disk POOLA --erase POOLA"); check("belongs to the pool cache" in e, "the array can't take a pool's drive: " + e[:150])
    d = {x["serial"]: x for x in json.loads(p.v.ssh("arknas disk list --json"))}
    check(not d["FREE"].get("refuse") and all(d[s].get("refuse") for s in ("POOLA", "POOLB", "POOLC", "POOLD", "POOLE")), "and the list of drives says so")
    p.v.ssh("nohup sh -c 'exec sleep 100000 < /mnt/fast/appdata/f1' >/dev/null 2>&1 &"); time.sleep(1)
    e = p.do("pool close fast"); check("sleep" in e and look()["fast"]["state"] == "open", "says what keeps a pool from closing: " + e.splitlines()[0][:160])
    p.v.ssh("pkill sleep")
    must(p.do("pool close fast")); check(look()["fast"]["state"] == "closed" and p.v.ssh("zpool list -H; ls /mnt | grep fast") == "", "closes a pool")
    e = p.do("disk clear --disk POOLC --erase POOLC"); check("belongs to the pool fast" in e, "its drives are still protected then")
    must(p.do("pool open fast")); check(not right("fast"), "and opens it again")
    p.v.ssh("systemctl kill -s KILL arknas-storage"); time.sleep(6); p.ready(); a = look()
    check(all(x["state"] == "open" for x in a.values()), "the pools stay open when the daemon crashes")
    # An array drive in the settings of a pool.
    slot = [x["disk"] for x in p.look()["slots"] if x["name"] == "disk 1"][0]
    p.v.ssh(f"mkdir -p /run/evil; cp -r /run/config/. /run/evil/; rm /run/evil/pools/*; printf 'diskFsType=\"xfs\"\\ndiskId=\"{slot}\"\\n' > /run/evil/pools/evil.cfg")
    e = p.do("pool import --from /run/evil --force --degraded"); check("evil" in e and "evil" not in look(), "never opens an array drive as a pool: " + e[:200])
    for way in ("restart", "power cut"):
        p.v.ssh("cp /etc/hostname /mnt/cache/" + way[:5] + "; cp /etc/hostname /mnt/fast/" + way[:5] + "; sync")
        if way == "restart":
            p.v.ssh("systemctl reboot"); time.sleep(15)
            if p.v.up(600) is None: raise RuntimeError("it doesn't start again")
            p.ready()
        else:
            p.v.kill(); p.on()
        a = look()
        check([a[n]["state"] for n in ("cache", "fast", "safe")] == ["open", "open", "locked"], f"after a {way} it opens what it can: " + str({n: (x["state"], x.get("why")) for n, x in a.items()}))
        check(not right("cache", "fast") and p.v.ssh(f"ls /mnt/cache/{way[:5]} /mnt/fast/{way[:5]} | wc -l") == "2", "with every file")
        p.v.ssh("printf 'the key of the pool' > /run/key")
        must(p.do("pool open safe --key-file /run/key")); check(not right("safe"), "and the encrypted one with its key")
    # One drive is gone.
    p.v.ssh("systemctl poweroff"); time.sleep(10); p.v.kill()
    p.files = [x for x in p.files if x[1] != "POOLB"]
    p.on(); a = look()
    check([a[n]["state"] for n in ("cache", "fast")] == ["closed", "open"] and "POOLB" in str(a["cache"]["missing"]), "a pool with a missing drive stays closed")
    check("on purpose" in p.do("pool open cache"), "until someone decides")
    must(p.do("pool open cache --degraded")); check(not right("cache"), "then its files are there")
    must(p.do("pool close cache")); must(p.do("pool forget cache"))
    check("cache" not in look(), "and it can be forgotten")
    k = p.v.ssh(FAULTS); check(k == "", f"no kernel faults {k}")
    print(p.log()); p.v.off()


def changes(rounds=0):
    """Makes pools, and gives them other drives, with all that can happen meanwhile. With a
    number, a ZFS pool is closed that many times at some moment of a replacement instead."""
    names = [f"DRIVE{x}" for x in "ABCDE"]  # with 12 disks the emulated BIOS does not start the stick any more
    p = PC("03", "changes", [(s, 900) for s in names] + [("SMALLONE", 300)])
    p.slow = 40 << 20  # so that there is time to disturb it
    p.on()
    must(p.do("settings set --check off"))
    v = lambda cmd, t=300: p.v.ssh(cmd, timeout=t)

    def look(n):
        for _ in range(60):
            try:
                return {x["name"]: x for x in json.loads(v("arknas pool list --json"))}.get(n)
            except ValueError:
                time.sleep(1)
        raise RuntimeError(p.log())

    def fill(n, mb=220):
        v(f"mkdir -p /etc/arknas/sums; cd /mnt/{n} && for i in $(seq {mb // 4}); do head -c 4000000 /dev/urandom > f$i; done; sha256sum f* > /etc/arknas/sums/{n}; sync; arknas-system settings save")
    right = lambda n: v(f"cd /mnt/{n} && sha256sum -c --quiet /etc/arknas/sums/{n} 2>&1 | tail -3 && echo right") == "right"
    drives = lambda n: sorted(x["id"].split("_")[-1] for x in look(n)["drives"])

    def busy(n):
        """Waits until some of the work is done, so that it's interrupted in the middle."""
        for _ in range(200):
            a = look(n)
            if not a.get("work"): return False
            if a.get("work_percent", 0) >= 3: return True
            time.sleep(0.3)
        return True

    def idle(n, what, want, degraded=False):
        for _ in range(400):
            a = look(n)
            if a and a["state"] == "open" and not a.get("work"): break
            time.sleep(1)
        if a["filesystem"] == "btrfs" and "replace" in what:  # it checks the new drive by itself
            for _ in range(300):
                time.sleep(2); s = look(n).get("scrub")
                if not s or s.get("outcome"): break
        got = drives(n)
        scrub = f"btrfs scrub start -B /mnt/{n}" if a["filesystem"] == "btrfs" else f"zpool scrub -w {n}; zpool status {n}"
        s = v(scrub + " 2>&1", 600)
        clean = "no errors found" in s if a["filesystem"] == "btrfs" else "errors: No known data errors" in s and "repaired 0B" in s and "DEGRADED" not in s
        ok = got == sorted("DRIVE" + x for x in want) and right(n) and clean and not a.get("why") and not a.get("degraded") and not a["missing"]
        check(ok, f"{n}: {what}")
        if not ok:
            print(json.dumps(a, indent=1), got, s, p.log(), v(f"btrfs fi usage /mnt/{n}; btrfs balance status /mnt/{n}; btrfs replace status -1 /mnt/{n}; dmesg | grep -v nmdcmd | tail -40"))
            raise RuntimeError(what)

    def disturb(n, how):
        was = busy(n)
        if how == "the daemon crashes":
            v("systemctl kill -s KILL arknas-storage"); time.sleep(3); p.ready()
        elif how == "a restart":
            v("systemctl reboot"); time.sleep(15)
            if p.v.up(600) is None: raise RuntimeError("it doesn't start again")
            p.ready()
        elif how == "a power cut":
            p.v.kill(); p.on()
        elif how == "closing it":
            e = p.do(f"pool close {n}", 900); print("  closing: " + (e or "done"))
            if not e: check(look(n)["state"] in ("closed", "locked"), f"{n}: closes during the work")
        a = look(n)
        if a["state"] == "locked" or a["state"] == "closed":
            v("printf 'the key of the pool' > /run/key")
            must(p.do(f"pool open {n}" + (" --key-file /run/key" if a.get("encrypted") else "")))
        print(f"  {how}, {'in the middle' if was else 'AFTER the work had ended'}")
        return was

    v("printf 'the key of the pool' > /run/key")
    use = lambda *s: " ".join(f"--disk DRIVE{x} --erase DRIVE{x}" for x in s)
    tried = 0
    for fs, opts in (("btrfs", "--encrypt --key-file /run/key"), ("zfs", ""))[bool(rounds):]:
        n = "tank" + fs[0]
        key = " --key-file /run/key" if opts else ""
        must(p.do(f"pool create {n} {use('A', 'B')} --fs {fs} {opts}"))
        check(look(n)["state"] == "open" and bool(look(n).get("encrypted")) == bool(opts), f"{n}: is made and open")
        fill(n); idle(n, "two drives, and every file right", "AB")
        e = p.do(f"pool replace {n} --old DRIVEA --disk SMALLONE --erase SMALLONE{key}"); check(e != "", f"{n}: a drive that is too small is refused: " + e[:140])
        steps = [("replace", "--old DRIVEA " + use("C"), "BC"), ("add", use("D"), "BCD"), ("replace", "--old DRIVEB " + use("A"), "ACD"), ("remove", "--old DRIVEC", "AD"), ("add", use("B"), "ABD"), ("remove", "--old DRIVEA", "BD"), ("replace", "--old DRIVED " + use("A"), "AB")]
        ways = [None, "the daemon crashes", "a power cut", "a restart", "a power cut", "the daemon crashes", "closing it"]
        if rounds:
            steps, rnd, stuck = [], random.Random(rounds), 0
            for r in range(rounds):  # A goes, C comes, and the other way round
                old, new = ("A", "C") if r % 2 == 0 else ("C", "A")
                must(p.do(f"pool replace {n} --old DRIVE{old} {use(new)}")); time.sleep(rnd.uniform(0, 9)); tried += disturb(n, "closing it")
                time.sleep(3); z = v(f"zpool status {n}"); stuck += "replacing" in z and "resilver in progress" not in z
                idle(n, f"round {r + 1}, replaced and closed", sorted("B" + new))
            print(f"  ZFS had forgotten the old drive {stuck} times")
            if rounds % 2: must(p.do(f"pool replace {n} --old DRIVEC {use('A')}")); idle(n, "A is back", "AB")
        for (what, how, want), way in zip(steps, ways):
            must(p.do(f"pool {what} {n} {how}" + (key if what != "remove" else "")))
            if way: tried += disturb(n, way)
            idle(n, f"{what} {how.split(' --erase')[0]}" + (f", and {way}" if way else ""), want)
        if fs == "btrfs":
            for prof, way in (("single", "a power cut"), ("raid1", "closing it")):
                must(p.do(f"pool convert {n} --profile {prof}")); tried += disturb(n, way)
                idle(n, f"converted to {prof}, and {way}", "AB")
                m = v(f"btrfs fi df /mnt/{n}"); check(f"Data, {prof}".lower() in m.lower() and m.lower().count("data, ") == 2, f"{n}: everything is {prof} now")
        # One drive dies.
        v("systemctl poweroff"); time.sleep(10); p.v.kill()
        lost = [x for x in p.files if x[1] == "DRIVEA"]; p.files = [x for x in p.files if x[1] != "DRIVEA"]
        p.on(); v("printf 'the key of the pool' > /run/key")
        if look(n)["state"] != "open": must(p.do(f"pool open {n} --degraded{key}"))
        a = look(n); check(a["state"] == "open" and a.get("degraded") and right(n), f"{n}: without one drive its files are still there")
        gone = [x for x in a["missing"]]; print("  missing:", gone)
        must(p.do(f"pool replace {n} --old DRIVEA {use('E')}{key}")); tried += disturb(n, "the daemon crashes")
        idle(n, "the missing drive is replaced", "BE")
        # It comes back later, with old contents.
        v("systemctl poweroff"); time.sleep(10); p.v.kill(); p.files += lost; p.on(); v("printf 'the key of the pool' > /run/key")
        if look(n)["state"] != "open": must(p.do(f"pool open {n}{key}"))
        idle(n, "the old drive came back, and isn't used", "BE")
        must(p.do(f"pool close {n}")); must(p.do(f"pool forget {n}"))
        for x in "ABCDE":  # free for the next one
            v(f"for d in $(lsblk -ndo NAME,SERIAL | awk '$2==\"DRIVE{x}\" {{print $1}}'); do blockdev --setrw /dev/$d /dev/${{d}}1; wipefs -qa /dev/${{d}}1 /dev/$d; blockdev --setro /dev/$d; done")
        v("systemctl restart arknas-storage"); p.ready()
    check(tried >= (rounds // 3 if rounds else 10), f"{tried} changes were really interrupted in the middle")
    must(p.do(f"pool create solo {use('A')} --fs xfs --encrypt --key-file /run/key")); fill("solo", 20)
    p.v.kill(); p.on(); check(look("solo")["state"] == "locked", "solo: is locked after a power cut")
    v("printf 'the key of the pool' > /run/key"); must(p.do("pool open solo --key-file /run/key")); check(right("solo"), "solo: and its key opens it")
    e = p.do(f"pool create more {use('A')}"); check("solo" in e, "a drive in use is refused: " + e[:140])
    k = p.v.ssh(FAULTS); check(k == "", f"no kernel faults {k}")
    print(p.log()); p.v.off()


def broken(last=False):
    """Takes drives away from pools in use, and brings them back."""
    p = PC("03", "broken", [(f"DRIVE{x}", 700) for x in "ABCDE"]); p.on()
    v = lambda cmd, t=120: p.v.ssh(cmd, timeout=t)
    must(p.do("settings set --check off"))
    v("printf 'the key of the pool' > /run/key")
    use = lambda *s: " ".join(f"--disk DRIVE{x} --erase DRIVE{x}" for x in s)
    must(p.do(f"pool create tankb {use('A', 'B')} --fs btrfs --encrypt --key-file /run/key")); must(p.do(f"pool create tankz {use('C', 'D')} --fs zfs")); must(p.do(f"pool create solo {use('E')} --fs xfs"))

    def look(n):
        t = time.time(); a = {x["name"]: x for x in json.loads(v("arknas pool list --json"))}[n]
        if time.time() - t > 20: check(False, f"the list of pools took {time.time() - t:.0f} s")
        return a

    def until(n, what, test, seconds=90):
        for _ in range(seconds):
            a = look(n)
            if test(a): break
            time.sleep(1)
        if not check(test(a), f"{n}: {what}: " + str(a.get("trouble", ""))[:200]):
            print(json.dumps(a, indent=1), p.log(), v(f"zpool status -P {n}; zpool events | tail -20; systemctl status zfs-zed | head -5; journalctl -b -u zfs-zed | tail; lsblk")); raise RuntimeError(what)
        return a
    ready = lambda path: v(f"arknas ready {path} 2>&1; echo $?").splitlines()
    def pull(*ds): v("; ".join(f"echo 1 > /sys/block/$(lsblk -ndo NAME,SERIAL | awk '$2==\"DRIVE{d}\" {{print $1}}')/device/delete" for d in ds))
    def plug(): v("for h in /sys/class/scsi_host/*/scan; do echo '- - -' > $h; done; udevadm settle"); time.sleep(3)
    def write(n, name): v(f"mkdir -p /etc/arknas/sums; cd /mnt/{n} && head -c 20000000 /dev/urandom > {name} && sha256sum {name} >> /etc/arknas/sums/{n}; sync -f .")
    right = lambda n: v(f"echo 3 > /proc/sys/vm/drop_caches; cd /mnt/{n} && sha256sum -c --quiet /etc/arknas/sums/{n} 2>&1 | tail -3 && echo right") == "right"
    def first():

        r = v("mkdir -p /mnt/cache/appdata 2>&1; touch /mnt/file 2>&1; ls /mnt")
        check(r.count("Read-only") == 2 and "cache" not in r.splitlines()[-1], "nothing can be written beside the pools: " + r.replace("\n", " | "))
        check(ready("/mnt/tankb/appdata")[-1] == "0" and ready("/mnt/cache/appdata")[-1] == "1" and ready("/mnt/../etc")[-1] == "1", "and programs can ask: " + " ".join(ready("/mnt/cache/appdata")))
        v("touch /mnt/tankb/nocow; chattr +C /mnt/tankb/nocow; head -c 30000000 /dev/urandom > /mnt/tankb/nocow")
        for n in ("tankb", "tankz", "solo"): write(n, "one")

        pull("B", "D")
        for n in ("tankb", "tankz"):
            write(n, "two")
            until(n, "notices that a drive is gone", lambda a: a.get("health") == "degraded" and a["state"] == "open")
            check(right(n) and ready(f"/mnt/{n}")[-1] == "0", f"{n}: goes on working")
        v("head -c 30000000 /dev/urandom > /mnt/tankb/nocow; sha256sum /mnt/tankb/nocow > /run/nocow; sync")
        j = v("journalctl -b -u arknas-storage | grep 'works without all'"); check("tankb" in j and "tankz" in j, "and tells people")
        plug()
        until("tankz", "ZFS uses the drive again by itself", lambda a: a.get("health", "") in ("", "errors") and not a["missing"])
        s = v("zpool scrub -w tankz; zpool status tankz"); check(right("tankz") and "DEGRADED" not in s and "repaired 0B" in s, "tankz: and every file is on both drives")
        a = until("tankb", "Btrfs doesn't get the old contents back", lambda a: a.get("health") == "degraded" and any("DRIVEB" in x for x in a["missing"]))
        must(p.do("pool close tankb"))
        e = p.do("pool open tankb --key-file /run/key"); check("DRIVEB is missing" in e, "tankb: isn't opened with a drive whose contents are old: " + e[:160])
        must(p.do("pool open tankb --degraded --key-file /run/key"))
        e = p.do("disk clear --disk DRIVEB --erase DRIVEB"); check("belongs to the pool tankb" in e, "the old drive is still protected")
        must(p.do("pool replace tankb --old DRIVEB --disk DRIVEB --erase DRIVEB --key-file /run/key"))
        until("tankb", "the drive takes its own place", lambda a: not a.get("work") and not a.get("health") and len(a["drives"]) == 2 and not a["missing"], 200)
        s = v("btrfs scrub start -B /mnt/tankb"); check("no errors found" in s and right("tankb"), "tankb: every file is right")
        same = [v("echo 3 > /proc/sys/vm/drop_caches; sha256sum -c --quiet /run/nocow && echo same") for _ in range(6)]; check(same == ["same"] * 6, "tankb: also those without checksums")
        must(p.do("pool close tankb")); must(p.do("pool open tankb --key-file /run/key")); check(look("tankb")["state"] == "open", "tankb: opens normally again")

        pull("E"); v("touch /mnt/solo/x; sync -f /mnt/solo")
        until("solo", "notices that its only drive is gone", lambda a: a.get("health") == "failed")
        r = ready("/mnt/solo/x"); check(r[-1] == "1", "solo: programs aren't allowed to use it: " + " ".join(r))
        must(p.do("pool close solo")); r = v("touch /mnt/solo/x 2>&1; ls /mnt"); check("solo" not in r.splitlines()[-1], "solo: can be closed, and nothing can be written in its place")
        plug(); must(p.do("pool open solo")); check(right("solo") and not look("solo").get("health"), "solo: is back with every file")

        pull("A", "B"); v("timeout 20 touch /mnt/tankb/x; timeout 20 sync -f /mnt/tankb")
        until("tankb", "notices that all its drives are gone", lambda a: a.get("health") == "failed")
        must(p.do("pool close tankb")); plug(); must(p.do("pool open tankb --key-file /run/key")); check(right("tankb"), "tankb: is back with every file")
        pull("C", "D"); v("(touch /mnt/tankz/x; sync) >/dev/null 2>&1 &")
        until("tankz", "notices that all its drives are gone", lambda a: a.get("health") == "failed")
        check(look("solo")["state"] == "open" and right("solo") and right("tankb"), "the other pools go on working")
        plug(); e = p.do("pool close tankz", 400); print("closing tankz with its drives back:", e or "done")
        if not e:
            must(p.do("pool open tankz")); check(right("tankz"), "tankz: is back with every file")
            pull("C", "D"); v("(touch /mnt/tankz/x; sync) >/dev/null 2>&1 &"); until("tankz", "notices it again", lambda a: a.get("health") == "failed")
    if last:
        for n in ("tankb", "tankz", "solo"): write(n, "a")
        pull("C", "D"); v("(touch /mnt/tankz/x; sync) >/dev/null 2>&1 &"); until("tankz", "notices it", lambda a: a.get("health") == "failed")
    else:
        first()
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); print(p.log())
    t = time.time(); v("systemctl reboot"); time.sleep(20)
    up = p.v.up(900); print(f"restarted after {time.time() - t:.0f} s"); check(up is not None and time.time() - t < 400, "the server can be restarted although ZFS waits for its drives")
    p.ready(); a = look("tankz"); check(a["state"] == "open" and right("tankz"), "tankz: and is open after that")
    p.v.off()


def care():
    """Scrubs, trims and fills pools."""
    p = PC("03", "care", [(f"DRIVE{x}", 600) for x in "ABCDEFG"]); p.ssd = True; p.on()
    v = lambda cmd, t=120: p.v.ssh(cmd, timeout=t)
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar")
    must(p.do("settings set --check off --scrub never --trim never")); must(p.do("array import --from /run/config")); must(p.do("array start"))
    use = lambda *s: " ".join(f"--disk DRIVE{x} --erase DRIVE{x}" for x in s)
    must(p.do(f"pool create tankb {use('A', 'B')} --fs btrfs")); must(p.do(f"pool create tankz {use('C', 'D')} --fs zfs")); must(p.do(f"pool create solo {use('E')} --fs btrfs"))
    v("printf 'the key of the pool' > /run/key")
    for n, x, fs in (("safez", "F", "zfs"), ("safeb", "G", "btrfs")): must(p.do(f"pool create {n} {use(x)} --fs {fs} --encrypt --key-file /run/key"))
    look = lambda n: {x["name"]: x for x in json.loads(v("arknas pool list --json"))}[n]
    dev = lambda s: v(f"lsblk -ndo NAME,SERIAL | awk '$2==\"{s}\" {{print $1}}'")

    def until(n, what, test, seconds=120):
        for _ in range(seconds):
            a = look(n)
            if test(a): break
            time.sleep(1)
        if not check(test(a), f"{n}: {what}"):
            print(json.dumps(a, indent=1), p.log()); raise RuntimeError(what)
        return a
    for n in ("tankb", "tankz", "solo"):
        v(f"mkdir -p /etc/arknas/sums; cd /mnt/{n} && for i in 1 2 3 4 5 6; do head -c 20000000 /dev/urandom > f$i; done; sha256sum f* > /etc/arknas/sums/{n}; sync")
    v("head -c 30000000 /dev/urandom > /mnt/disk1/care; sync")
    right = lambda n: v(f"echo 3 > /proc/sys/vm/drop_caches; cd /mnt/{n} && sha256sum -c --quiet /etc/arknas/sums/{n} 2>&1 | tail -3 && echo right") == "right"
    ended = lambda a: a.get("scrub", {}).get("outcome", "") != ""

    # TRIM. Each drive counts how much it was told is free.
    told = lambda s: int(v(f"cat /sys/block/{dev(s)}/stat").split()[13])
    again = lambda n: (must(p.do(f"pool close {n}")), must(p.do(f"pool open {n} --key-file /run/key")))
    v("for n in safez safeb; do head -c 40000000 /dev/urandom > /mnt/$n/f; done; sync"); must(p.do("settings set --trim-encrypted no"))
    for n in ("safez", "safeb"): again(n); r = p.do(f"pool trim {n}"); check("off for encrypted" in str(r), f"{n}: isn't told if that is switched off {r}")
    must(p.do("settings set --trim-encrypted yes")); r = p.do("pool trim safez"); check("next opening" in str(r), f"and it says that it has to be opened again {r}")
    for n in ("safez", "safeb"): again(n)
    old = {s: told(s) for _, s in p.files}
    v("rm /mnt/safez/f /mnt/safeb/f; sync")
    for n in ("safez", "safeb"): must(p.do(f"pool trim {n}"))
    v("rm /mnt/tankb/f6 /mnt/tankz/f6 /mnt/disk1/care; sed -i '/f6$/d' /etc/arknas/sums/tankb /etc/arknas/sums/tankz; sync")
    for n in ("tankb", "tankz"): must(p.do(f"pool trim {n}"))
    v("fstrim -v /mnt/disk1 2>&1; sync"); time.sleep(8)
    new = {s: told(s) for _, s in p.files}; print(old, new)
    check(all(new[f"DRIVE{x}"] > old[f"DRIVE{x}"] for x in "ABCDFG"), "pools are trimmed, encrypted ones too")
    check(all(new[s] == 0 for _, s in p.files if s.startswith("T03")), "and no disk of the array ever was, not even on request")

    # Damage on one of two copies, then on the only one.
    for n, s in (("tankb", "DRIVEB"), ("tankz", "DRIVED"), ("solo", "DRIVEE")):
        d = dev(s)
        v(f"sync; blockdev --setrw /dev/{d} /dev/{d}1; for at in $(seq 150 7 400); do dd if=/dev/urandom of=/dev/{d}1 bs=64k count=1 seek=$((at * 16)) conv=notrunc oflag=direct status=none; done; echo 3 > /proc/sys/vm/drop_caches")
    for n in ("tankb", "tankz", "solo"):
        must(p.do(f"pool scrub {n}"))
    for n in ("tankb", "tankz"):
        a = until(n, "the scrub ends", ended); print(a["scrub"])
        check(a["scrub"]["outcome"] == "finished" and a["scrub"]["fixed_bytes"] > 0 and a["scrub"]["lost"] == 0 and right(n), f"{n}: damaged copies were repaired, and every file is right")
        until(n, "and then it counts as well again", lambda a: not a.get("health"), 90)
        must(p.do(f"pool scrub {n}")); a = until(n, "another scrub", ended); check(a["scrub"]["fixed_bytes"] == 0, f"{n}: the next scrub finds nothing")
    a = until("solo", "the scrub ends", ended); print(a["scrub"], v("cd /mnt/solo; sha256sum -c --quiet /etc/arknas/sums/solo 2>&1"))
    check(a["scrub"]["lost"] > 0 and any(f.startswith("f") for f in a["scrub"].get("files", [])), "solo: files with a single copy are named")
    j = v("sleep 6; journalctl -b -u arknas-storage | grep 'damaged files'"); check("solo" in j, "and people are told: " + j[-200:])

    # A scrub is cut short.
    v("head -c 250000000 /dev/urandom > /mnt/tankb/big; head -c 250000000 /dev/urandom > /mnt/tankz/big; sync")
    for n in ("tankb", "tankz"): must(p.do(f"pool scrub {n}"))
    e = p.do("pool add tankb --disk DRIVEE --erase DRIVEE"); check("scrub is running" in e or "belongs" in e, "no change during a scrub: " + e[:150])
    e = p.do("pool scrub --stop tankb"); print("stop:", e or "done"); must(p.do("pool scrub tankb"))
    e = p.do("pool close tankb"); check(not e, "tankb: can be closed during a scrub " + e); must(p.do("pool open tankb"))
    p.v.kill(); p.on()
    for n in ("tankb", "tankz"):
        a = until(n, "the scrub is begun again and ends", ended, 300); check(a["scrub"]["outcome"] == "finished" and right(n), f"{n}: finished after a power cut")

    # By itself at night.
    must(p.do("settings set --scrub 1 --trim 1")); v("timedatectl set-ntp false; date -s '+3 days 03:10'")
    for n in ("tankb", "tankz"):
        until(n, "is scrubbed at night", lambda a: a["scrub"].get("by") == "schedule" and ended(a), 200)
    must(p.do("settings set --scrub never --trim never"))

    # Space.
    v("head -c 9000000000 /dev/zero | tr '\\0' 'x' > /mnt/tankz/full1 2>/dev/null; head -c 560000000 /dev/urandom > /mnt/tankb/full1 2>/dev/null; sync; sleep 12", 1800)
    v("head -c 900000000 /dev/urandom > /mnt/tankz/full2 2>/dev/null; sync; sleep 12")
    j = v("journalctl -b -u arknas-storage | grep -E 'is [0-9]+% full|no room'"); print(j); check("tankb" in j and "tankz" in j, "people are warned before a pool is full")
    v("rm /mnt/tankb/full1 /mnt/tankz/full1 /mnt/tankz/full2; sync; sleep 20"); j = v("journalctl -b -u arknas-storage | grep over:"); check("tankb" in j and "tankz" in j, "and told when there is space again")
    for n in ("tankb", "tankz"): check(right(n), f"{n}: every file is right")
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); print(p.log()); p.v.off()


def keys():
    """Opens storage with a USB stick, a PIN and a helper (Tang) on another computer."""
    sh(f"rm -rf {W}/tang; mkdir -p {W}/tang; jose jwk gen -i '{{\"alg\":\"ES512\"}}' -o {W}/tang/sig.jwk; jose jwk gen -i '{{\"alg\":\"ECMR\"}}' -o {W}/tang/exc.jwk; truncate -s 64M {W}/key.img; mkfs.vfat -F 32 -n KEYS -i 1A2B3C4D {W}/key.img >/dev/null")
    print_ = sh(f"jose jwk thp -a S256 -i {W}/tang/sig.jwk").strip()
    port, helper = 7500 + int(os.environ.get("ARKNAS_PORT", "2222")) % 10, None

    def tang(on):
        nonlocal helper
        if helper: helper.kill(); helper.wait(); helper = None
        if on: helper = subprocess.Popen(["/usr/libexec/tangd", "-p", str(port), "-l", W + "/tang"], stderr=subprocess.DEVNULL); time.sleep(1)
    tang(True)
    p = PC("03", "keys", [(f"DRIVE{x}", 600) for x in "ABC"]); p.on()
    v = lambda cmd, t=120: p.v.ssh(cmd, timeout=t)

    def plug(on):
        if on:
            p.v.qmp("blockdev-add", **{"driver": "raw", "node-name": "key", "file": {"driver": "file", "filename": W + "/key.img"}})
            r = p.v.qmp("device_add", driver="usb-storage", bus="x.0", port="2", drive="key", id="keydev", serial="KEYSTICK")
            if "error" in r: raise RuntimeError(r)
            time.sleep(5)
        else:
            p.v.qmp("device_del", id="keydev"); time.sleep(3); p.v.qmp("blockdev-del", **{"node-name": "key"})
    phrase = "correct horse battery"
    v(f"printf '{phrase}' > /run/key"); sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar")
    must(p.do("settings set --check off")); must(p.do("array import --from /run/config")); must(p.do("array start"))
    must(p.do("pool create tank --disk DRIVEA --erase DRIVEA --disk DRIVEB --erase DRIVEB --fs btrfs --encrypt --key-file /run/key"))
    e = p.do("disk format disk 1 --fs luks:xfs --key-file /run/key"); print("format:", e or "done")
    where = "/mnt/tank /mnt/disk1" if not e else "/mnt/tank"
    v(f"for d in {where}; do head -c 5000000 /dev/urandom > $d/f; done; sha256sum $(for d in {where}; do echo $d/f; done) > /etc/arknas/sums; sync")
    right = lambda: v("sha256sum -c --quiet /etc/arknas/sums 2>&1 | tail -3 && echo right") == "right"
    ways = lambda: json.loads(v("arknas key list --json"))
    add = lambda what, lines=2, pin="": v(f"printf '{pin}{(phrase + chr(92) + 'n') * lines}' | arknas key add {what} 2>&1; echo exit $?")

    def opens(what, seconds=90):
        for _ in range(seconds):
            if not ways()["waiting"] and right(): break
            time.sleep(1)
        ok = check(not ways()["waiting"] and right(), what)
        if not ok: print(ways(), p.log())
        return ok

    def stays(what, seconds=45):
        time.sleep(seconds)
        w, r = ways(), right()
        if not check(len(w["waiting"]) >= 1 and not r, what):
            print(w, r, v("cat /etc/arknas/sums; ls /mnt/tank; arknas pool list; journalctl -b -u arknas-storage -o short-monotonic | tail -40"))
    again = lambda: (v("sync"), p.v.kill(), p.on())

    r = add("usb --usb KEYSTICK"); check("no USB stick" in r, "a stick that isn't there is refused")
    plug(True); print(v("arknas key sticks"))
    boot = v("lsblk -ndo SERIAL,TRAN | awk '$2==\"usb\" && $1!=\"KEYSTICK\" {print $1}'")
    s = v("arknas key sticks --json"); check("starts from it" in s, "the boot stick is refused")
    before = v("sha256sum /etc/arknas/unlock.toml 2>&1"); r = v("printf 'wrong one\\nwrong one\\n' | arknas key add usb --usb KEYSTICK 2>&1"); check("doesn't open anything" in r and v("sha256sum /etc/arknas/unlock.toml 2>&1") == before, "a wrong passphrase is refused")
    r = add("usb --usb KEYSTICK"); check(r.endswith("exit 0"), "a USB key is set up: " + r[-300:])
    r = add(f"net --helper http://10.0.2.2:{port}"); check(print_ in r and "exit 1" in r, "the helper's fingerprint has to be confirmed")
    r = add(f"me --helper http://127.0.0.1:{port}"); check("this server itself" in r, "a helper on the same server is refused")
    r = add(f"net --helper http://10.0.2.2:{port} --fingerprint {print_}"); check(r.endswith("exit 0"), "a helper is set up: " + r[-300:])
    r = add(f"all --usb KEYSTICK --pin --helper http://10.0.2.2:{port} --fingerprint {print_}", pin="4711\\n4711\\n"); check(r.endswith("exit 0"), "all three together are set up: " + r[-300:])
    f = v("cat /etc/arknas/unlock.toml /etc/arknas/*.toml; journalctl -b; arknas diagnostics"); check(phrase not in f and "4711" not in f, "neither the passphrase nor the PIN is in a file, the log or the report")
    plug(False); tang(False)

    again(); stays("without the stick and the helper, everything stays locked")
    j = v("journalctl -b -u arknas-storage | grep waiting"); check("waiting for its key" in j, "and people are told")
    plug(True); opens("the USB key opens everything"); plug(False)
    tang(True); again(); opens("the helper opens everything"); tang(False)
    sh(f"cp -r {W}/tang {W}/tang.good; rm {W}/tang/exc.jwk; jose jwk gen -i '{{\"alg\":\"ECMR\"}}' -o {W}/tang/exc.jwk"); tang(True)
    again(); stays("another helper at the same address opens nothing"); tang(False); sh(f"rm -rf {W}/tang; mv {W}/tang.good {W}/tang"); tang(True); opens("the right one does, as soon as it's back"); tang(False)

    for w in ("usb", "net"): print(v(f"arknas key remove {w}"))
    tang(True); again(); plug(True); stays("with a PIN, nothing opens by itself")
    r = v("printf '4712\\n' | arknas key open --pin 2>&1"); check("PIN is wrong" in r, "a wrong PIN is refused")
    tang(False); r = v("printf '4711\\n' | arknas key open --pin 2>&1"); check("didn't help" in r, "the right one needs the helper too: " + r[:200])
    tang(True); plug(False); r = v("printf '4711\\n' | arknas key open --pin 2>&1"); check("isn't plugged in" in r, "and the stick")
    plug(True); r = v("printf '4711\\n' | arknas key open --pin 2>&1"); opens("with all three it opens"); plug(False)
    again(); r = v(f"printf '{phrase}\\n' | arknas key open --passphrase 2>&1"); opens("the passphrase alone always opens everything")

    # A new key, headers, and losing one.
    r = add(f"net --helper http://10.0.2.2:{port} --fingerprint {print_}")
    v("printf 'a new passphrase' > /run/new; arknas header backup DRIVEA /run/old-header")
    v(f"printf '{phrase}' > /run/key"); must(p.do("pool key tank --key-file /run/key --new-key-file /run/new"))
    if not e: must(p.do("key change --key-file /run/key --new-key-file /run/new"))
    again(); opens("after changing the key, the helper still opens everything")
    v("printf 'a new passphrase' > /run/new; arknas header backup DRIVEA /run/new-header"); must(p.do("pool close tank"))
    n = v("lsblk -ndo NAME,SERIAL | awk '$2==\"DRIVEA\" {print $1}'")
    v(f"blockdev --setrw /dev/{n} /dev/{n}1; dd if=/dev/zero of=/dev/{n}1 bs=1M count=16 conv=notrunc,fsync; blockdev --setro /dev/{n}; systemctl restart arknas-storage"); p.ready()
    r = p.do("pool open tank --key-file /run/new"); check(r != "", "a drive without its header can't be opened: " + r[:200])
    r = p.do("pool header restore tank --old DRIVEB --from /run/new-header --key-file /run/new"); check(r != "", "another drive's header is refused: " + r[:200])
    must(p.do("pool header restore tank --old DRIVEA --from /run/new-header --key-file /run/new")); r = p.do("pool open tank --key-file /run/new")  # with the header back, the helper may have opened it by itself already
    check(poll(right, 90), "with its header from the backup, every file is right")
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); print(p.log()); p.v.off(); tang(False)


def internal():
    """Uses drives from which Unraid itself starts, laid out as its version 7.3 does."""
    p = PC("03", "internal", [(f"DRIVE{x}", 2000) for x in "ABC"])
    for x in "ABC":
        f = f"{W}/disks/DRIVE{x}.img"
        sh(f"sgdisk -o -a 1 -n 1:2048:4095 -t 1:ef02 -c 1:'BIOS Boot Partition' -n 2:4096:1048575 -t 2:ef00 -c 2:'EFI System Partition' -n 3:1048576:2097151 -t 3:8300 -c 3:'Unraid Boot Partition' -n 4:2097152:0 -t 4:8300 {f} >/dev/null")
        sh(f"head -c 400000 /dev/urandom | dd of={f} bs=1M seek=1 conv=notrunc status=none; mkfs.vfat -F 32 -n EFI --offset 4096 {f} 522240 >/dev/null")
    p.on(); v = lambda cmd, t=200: p.v.ssh(cmd, timeout=t)
    dev = lambda s: v(f"lsblk -ndo NAME,SERIAL | awk '$2==\"{s}\" {{print $1}}'")
    v("systemctl stop arknas-storage; modprobe zfs"); d = [dev("DRIVE" + x) for x in "ABC"]
    print(v(f"for d in {' '.join(d)}; do blockdev --setrw /dev/$d /dev/${{d}}3 /dev/${{d}}4; done; zpool create -f -o ashift=12 -m none -R /run/flash flash mirror {d[0]}3 {d[1]}3 && zfs create -o mountpoint=/boot flash/boot && echo bzimage > /run/flash/boot/bzimage; zpool export flash; "
            f"mkfs.btrfs -q -f -d raid1 -m raid1 /dev/{d[0]}4 /dev/{d[1]}4; mkdir -p /run/t; mount /dev/{d[0]}4 /run/t; head -c 30000000 /dev/urandom > /run/t/f; mkdir -p /etc/arknas; sha256sum < /run/t/f > /etc/arknas/sum; umount /run/t; sync; for d in {' '.join(d)}; do blockdev --setro /dev/${{d}}3 /dev/${{d}}4 /dev/$d; done"))
    v("mkdir -p /run/config/pools; printf 'diskFsType=\"btrfs\"\\ndiskFsProfile=\"raid1\"\\ndiskId=\"QEMU_HARDDISK_DRIVEA\"\\ndiskId.1=\"QEMU_HARDDISK_DRIVEB\"\\ndiskBootSize=\"1024\"\\n' > /run/config/pools/cache.cfg; printf 'diskFsType=\"zfs\"\\ndiskId=\"QEMU_HARDDISK_DRIVEC\"\\ndiskBootSize=\"1024\"\\n' > /run/config/pools/boot.cfg")
    sums = lambda: [v(f"blockdev --flushbufs /dev/{x}; head -c 1073741824 /dev/{x} | sha256sum") for x in d]
    old = sums(); v("systemctl start arknas-storage"); p.ready()
    e = p.do("pool import --from /run/config"); check(e == "", "a pool behind Unraid's own system is imported " + e[:300])
    ps = {x["name"]: x for x in json.loads(v("arknas pool list --json"))}; print(json.dumps(ps, indent=1)[:1500])
    check("cache" in ps and ps["cache"]["state"] == "open" and "flash" not in ps and "boot" not in ps, "Unraid's own pool isn't offered")
    right = lambda: v("sha256sum < /mnt/cache/f") == v("cat /etc/arknas/sum"); check(right(), "every file is right")
    for c in ("pool create more --disk DRIVEC --erase DRIVEC --fs xfs", "pool add cache --disk DRIVEC --erase DRIVEC", "pool replace cache --old DRIVEA --disk DRIVEC --erase DRIVEC"):
        e = p.do(c); check("starts from" in e or "system to start from" in e, f"refused: {c}: {e[:200]}")
    v("head -c 50000000 /dev/urandom > /mnt/cache/g; sync"); must(p.do("pool scrub cache")); v("systemctl reboot"); time.sleep(15)
    if p.v.up(600) is None: raise RuntimeError("it doesn't start again")
    p.ready(); d = [dev("DRIVE" + x) for x in "ABC"]
    check({x["name"]: x for x in json.loads(v("arknas pool list --json"))}["cache"]["state"] == "open" and right(), "it's open after a restart")
    must(p.do("pool close cache")); new = sums(); check(new == old, "not one byte of the boot part changed, nor the partition tables")
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); print(p.log()); p.v.off()


def cuts(number, seed):
    rnd = random.Random(seed)
    p = PC("03", f"cuts", [("SPAREA", 400), ("SPAREB", 400)])
    p.on()
    sh(f"tar -C {p.dir} -cf {W}/config.tar config")
    p.v.put(W + "/config.tar", "/run/config.tar"); p.v.ssh("tar -C /run -xf /run/config.tar")
    must(p.do("settings set --check off")); must(p.do("array import --from /run/config")); must(p.do("array start"))
    a = p.look()
    disks = {s["name"]: s["mounted"] for s in a["slots"] if s.get("mounted")}
    files = {}  # path: checksum, only of what was certainly stored
    power = crashes = settled = n = finds = explained = 0
    did, began = {}, time.time()
    writing = False

    def store():
        m = rnd.choice(list(disks.values()))
        f = f"{m}/cut-{rnd.randrange(12)}"
        files.pop(f, None)
        r = p.v.ssh(f"mountpoint -q {m} && head -c {rnd.randrange(1, 6000000)} /dev/urandom > {f} && sync -f {f} && sha256sum {f}", timeout=300)
        if re.fullmatch(r"[0-9a-f]{64}  " + re.escape(f), r):
            files[f] = r[:64]

    def order():
        """Brings the array back into use, as a person would."""
        nonlocal settled
        for _ in range(40):
            a = p.ready()
            s = a["state"]
            if a["busy"]:
                time.sleep(1); continue
            if s == "unsettled":
                settled += 1; p.sure("array settle")
            elif s in ("stopped", "changed"):
                e = p.do("array start")
                if e: print("start:", e.splitlines()[0][:300])
            elif s == "unassigned":
                p.do("array rescan")
            elif s in ("started", "working", "paused"):
                if all(x.get("mounted") for x in a["slots"] if x["name"] in disks):
                    return a
            elif s == "maintenance":
                p.do("array stop")
            time.sleep(1)
        print(json.dumps(a, indent=1)[:5000]); raise RuntimeError("the array can't be used again")

    def look(when):
        bad = 0
        if files:
            lines = "\n".join(f"{c}  {f}" for f, c in files.items())
            r = p.v.ssh(f"echo 3 > /proc/sys/vm/drop_caches; sha256sum -c --quiet <<'X'\n{lines}\nX", timeout=600)
            if r:
                bad = 1; print(when, r)
        return bad

    def whole():
        """Lets every rebuild end, also one that was stopped or cut short."""
        for _ in range(900):
            a = p.ready()
            behind = [s["name"] for s in a["slots"] if s["condition"] != "ok"]
            if a["busy"] or a["state"] == "working":
                pass
            elif a["state"] != "started" and a["state"] != "paused":
                order()
            elif not behind:
                return
            else:
                e = p.do("parity resume" if a["state"] == "paused" else "disk rebuild")
                if e and "another change" not in e: print(behind, e.splitlines()[0][:200])
            time.sleep(1)
        print(json.dumps(a, indent=1)[:5000]); raise RuntimeError("a disk isn't rebuilt")

    def spare(a):
        used = " ".join(s["disk"] + s.get("found", "") for s in a["slots"])
        return [s for _, s in p.files if not used.count(s)]

    wrong = 0
    while n < number and not wrong:
        a = p.ready()
        if rnd.random() < 0.6 and a["state"] in ("started", "working", "paused"):
            store()
            p.sure("array stop")  # so that what needs a stopped array is interrupted too
            if rnd.random() < 0.15:
                p.sure("array start --maintenance")
            a = p.ready()
        s = a["state"]
        c = "parity check"
        if s == "started":
            c = rnd.choice(["parity check", "parity check --correct", "array stop", "array stop", "disk check disk 1"])
        elif s == "working":
            c = rnd.choice(["parity pause", "parity cancel", "array stop"])
        elif s == "paused":
            c = rnd.choice(["parity resume", "parity cancel", "array stop"])
        elif s in ("stopped", "changed"):
            free = spare(a)
            c = rnd.choice(["array start", "array start --maintenance", "array rescan"] + ["replace"] * 4)
            if c == "replace":
                x = rnd.choice([i for i in a["slots"]])
                if free and s == "stopped":
                    d = rnd.choice(free)
                    c = f"disk replace {x['name']} --disk {d} --erase {d}"
                else:
                    c = "array start"
        elif s == "maintenance":
            c = rnd.choice(["array stop", "parity check"])
        elif s == "unsettled":
            c = "array settle"
        writing = rnd.random() < 0.5 and s in ("started", "working", "paused")
        if writing:
            for _ in range(rnd.randrange(1, 4)):
                store()
        # The command runs by itself, and something happens at a random moment of it.
        bg = "nohup sh -c 'while :; do head -c 3000000 /dev/urandom > " + rnd.choice(list(disks.values())) + "/noise; sync; done' >/dev/null 2>&1 & " if writing else ""
        p.v.ssh(f"{bg}nohup arknas {c} --yes >/run/last 2>&1 </dev/null &")
        time.sleep(rnd.random() ** 3 * 6)  # most changes take only moments
        n += 1
        if rnd.random() < 0.25:
            power += 1; kind = "power cut"
            p.v.kill(); p.on()
        else:
            crashes += 1; kind = "crash of the daemon"
            p.v.ssh("systemctl kill -s KILL arknas-storage; systemctl reset-failed arknas-storage; sleep 0.2; systemctl start arknas-storage; pkill -f noise")
        what = c.replace("--disk", "\n").split("\n")[0]
        what = " ".join(what.split()[:2]) if what.startswith("disk") else what
        did[what] = did.get(what, 0) + 1
        try:
            order()
        except RuntimeError as e:
            print(f"after interruption {n} ({kind} during {c}): {e}\n{p.log()}"); wrong = 1; break
        wrong = look(f"after interruption {n} ({kind} during {c}):")
        k = p.v.ssh(FAULTS)
        if k:
            print(k); wrong = 1
        if n % 25 == 0 and not wrong:
            # Now nothing may be in doubt: let every work end, correct what a cut left, and check again.
            whole()
            p.wait(lambda a: not a.get("work") or a["work"].get("paused"), 600); time.sleep(6); p.wait(lambda a: not a.get("work") or a["work"].get("paused"), 600)
            if p.look().get("work"): p.sure("parity cancel")
            for again in (True, False):
                p.sure("parity check --correct" if again else "parity check"); time.sleep(1)
                h = p.ended()
                if again: finds += h["errors"]
                elif h["errors"] or h["outcome"] != "finished":
                    print("parity is wrong after it was corrected:", h); wrong = 1
            wrong = wrong or look("after the check")
            print(did); print(f"{n} interruptions: {power} power cuts, {crashes} crashes, {settled} left a decision, {finds} blocks of parity corrected, {len(files)} files right, {int(time.time() - began)} s", flush=True)
    check(not wrong and n >= number, f"{n} interruptions ({power} power cuts), every stored file was right after each")
    if wrong: print(p.log())
    p.v.off()


def recrypt(number, seed):
    """Adds encryption to pools and takes it away, while power fails and the daemon crashes."""
    rnd = random.Random(seed)
    p = PC("03", "recrypt", [(f"DRIVE{x}", 700) for x in "ABCDE"]); p.slow = 40 << 20; p.on()
    v = lambda cmd, t=300: p.v.ssh(cmd, timeout=t)
    key = "printf 'a key for the pools' > /run/key; "
    must(p.do("settings set --check off --scrub never --trim never"))
    use = lambda s: " ".join(f"--disk DRIVE{x} --erase DRIVE{x}" for x in s)
    for n, d, f in (("tankb", "AB", "btrfs"), ("tankz", "CD", "zfs"), ("solo", "E", "xfs")):
        must(p.do(f"pool create {n} {use(d)} --fs {f}"))
    names = ["tankb", "tankz", "solo"]
    files, turns, wrong = {n: {} for n in names}, {n: 0 for n in names}, 0

    def looks():
        for _ in range(60):
            try: return {x["name"]: x for x in json.loads(v("arknas pool list --json"))}
            except ValueError: time.sleep(1)
        raise RuntimeError(p.log())

    def store(n, mb=6):
        f = f"/mnt/{n}/f{rnd.randrange(14)}"; files[n].pop(f, None)
        r = v(f"mountpoint -q /mnt/{n} && head -c {rnd.randrange(1, mb * 1000000)} /dev/urandom > {f} && sync -f {f} && sha256sum {f}")
        if re.fullmatch(r"[0-9a-f]{64}  " + re.escape(f), r): files[n][f] = r[:64]
        else: print("not stored:", n, r[:200])

    def right(n, when):
        lines = "\n".join(f"{c}  {f}" for f, c in files[n].items())
        r = v(f"echo 3 > /proc/sys/vm/drop_caches; sha256sum -c --quiet <<'X'\n{lines}\nX", 600) if lines else ""
        if r: print(when, n, r)
        return not r

    def opened(when):
        """Opens what is locked, as its owner would, and goes on with what was begun."""
        for n in names:
            v(key)
            for k in range(40):
                a = looks()[n]
                if a["state"] == "open": break
                e = p.do(f"pool open {n} --key-file /run/key")
                if e and k == 39 or a.get("problems"): print(when, n, e, json.dumps(a)[:1500])
                if e: time.sleep(1)
            if a["state"] != "open": a = looks()[n]
            if a["state"] != "open": raise RuntimeError(f"{when}: {n} can't be opened\n{p.log()}")

    def begin(n):
        a = looks()[n]
        if a.get("work"): return False
        c = "decrypt" if a.get("encrypted") else "encrypt"
        if n != "solo":
            p.sure(f"pool scrub {n}")
            for _ in range(300):
                if looks()[n].get("scrub", {}).get("outcome"): break
                time.sleep(0.5)
        v(key + f"nohup arknas pool {c} {n} --key-file /run/key --yes >/run/last-{n} 2>&1 </dev/null &"); turns[n] += 1
        return True

    for n in names:
        for _ in range(14): store(n, 30)
    # First without any trouble.
    for what in ("encrypt", "decrypt"):
        for n in names:
            begin(n); r = ""
            while not r or "another change" in r:  # the first of its changes take a while
                if r: v(key + f"nohup arknas pool {what} {n} --key-file /run/key --yes >/run/last-{n} 2>&1 </dev/null &")
                time.sleep(2); r = v(f"pgrep -f 'arknas poo[l] {what} {n}' >/dev/null || cat /run/last-{n}")
            print(what, n, r[-300:])
        for n in names: store(n)
        end = time.time() + 1500
        while time.time() < end and any(a.get("work") for a in looks().values()): time.sleep(3)
        a = looks(); w = what == "encrypt"
        for n in names:
            if not check(not a[n].get("work") and bool(a[n].get("encrypted")) == w and a[n]["state"] == "open" and right(n, what), f"{n}: {what} ends, and every file is right"):
                print(json.dumps(a[n], indent=1)[:2500], p.log()); wrong = 1
        d = v("for x in /sys/block/sd*; do n=${x##*/}; s=$(lsblk -ndo SERIAL /dev/$n); case $s in DRIVE*) echo $s $(blkid -p -s TYPE -o value /dev/${n}1);; esac; done"); print(d)
        check(d.count("crypto_LUKS") == (5 if w else 0), f"and all drives agree after {what}")
    if wrong: raise RuntimeError("stopped")

    n = power = 0; began = time.time()
    while n < number and not wrong:
        for x in names:
            if rnd.random() < 0.7: begin(x)
            if rnd.random() < 0.5: store(x)
        time.sleep(rnd.random() ** 2 * 25)
        n += 1
        if rnd.random() < 0.6:
            power += 1; kind = "power cut"; p.v.kill(); p.on()
        else:
            kind = "crash of the daemon"; v("systemctl kill -s KILL arknas-storage; systemctl reset-failed arknas-storage; sleep 0.2; systemctl start arknas-storage"); p.ready()
        try:
            opened(f"after interruption {n} ({kind})")
            if kind != "power cut" or any("needs the key" in a.get("why", "") for a in looks().values()):  # it has lost the key
                for x, a in looks().items():
                    if x in names and a.get("work"):
                        e = p.do(f"pool {'decrypt' if 'away' in a['work'] else 'encrypt'} {x} --key-file /run/key")
                        if e and "already" not in e: print(x, e.splitlines()[-1][:300])
        except RuntimeError as e:
            print(e); wrong = 1; break
        wrong = any([not right(x, f"after interruption {n} ({kind}):") for x in names])
        k = v(FAULTS)
        if k: print(k); wrong = 1
        if n % 10 == 0: print(f"{n} interruptions: {power} power cuts, changes begun {turns}, {sum(map(len, files.values()))} files right, {int(time.time() - began)} s", flush=True)
        if n % 50 == 0 and not wrong:
            end = time.time() + 1800
            while time.time() < end and any(a.get("work") for a in looks().values()): time.sleep(3)
            a = looks(); print({x: (a[x].get("work"), a[x].get("encrypted"), a[x].get("health")) for x in names})
            if any(a[x].get("work") for x in names): print("it doesn't end"); wrong = 1
            wrong = wrong or any([not right(x, "when all has ended:") for x in names])
    check(not wrong and n >= number, f"{n} interruptions of adding and removing encryption ({power} power cuts), every file right after each")
    if wrong: print(json.dumps(looks(), indent=1)[:5000], p.log())
    p.v.off()


def vault(number, seed, basics=True):
    """Adds encryption to disks of the array and takes it away. Parity has to be right all the time."""
    rnd = random.Random(seed)
    p = PC("03", "vault", [("SPAREA", 8)]); p.on()
    v = lambda cmd, t=300: p.v.ssh(cmd, timeout=t)
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar")
    must(p.do("settings set --check off --scrub never --trim never")); must(p.do("array import --from /run/config")); must(p.do("array start"))
    key = "printf 'a key for the disks' > /run/key; "
    slots = lambda a: {s["name"]: s for s in a["slots"] if s["name"].startswith("disk")}
    names = sorted(n for n, s in slots(p.look()).items() if s.get("mounted")); print(names)
    files, wrong, begun = {n: {} for n in names}, 0, 0

    def store(n, mb=4):
        d = "/mnt/" + n.replace(" ", ""); f = f"{d}/v{rnd.randrange(8)}"; files[n].pop(f, None)
        r = v(f"mountpoint -q {d} && head -c {rnd.randrange(1, mb * 1000000)} /dev/urandom > {f} && sync -f {f} && sha256sum {f}")
        if re.fullmatch(r"[0-9a-f]{64}  " + re.escape(f), r): files[n][f] = r[:64]
        else: print("not stored:", n, r[:200])

    def right(when):
        lines = "\n".join(f"{c}  {f}" for n in names for f, c in files[n].items())
        r = v(f"echo 3 > /proc/sys/vm/drop_caches; sha256sum -c --quiet <<'X'\n{lines}\nX", 600)
        if r: print(when, r)
        return not r

    def parity(correct=False):
        p.sure("parity check" + (" --correct" if correct else "")); time.sleep(1); h = p.ended(); return h["errors"]

    working = lambda a: any(not j.get("ended") for j in a.get("jobs", []))

    def ends(what):
        for _ in range(900):
            a = p.ready()
            if not working(a) and not a["busy"]: return a
            time.sleep(1)
        print(json.dumps(a, indent=1)[:3000], p.log()); raise RuntimeError(what + " doesn't end")

    def order(when):
        """Brings everything back into use, as its owner would."""
        v(key)
        for _ in range(60):
            a = p.ready(); s = a["state"]
            if a["busy"]: time.sleep(1); continue
            if s == "unsettled": p.sure("array settle")
            elif s in ("stopped", "changed"):
                e = p.do("array start")
                if e: print("start:", e[:300])
            elif s == "unassigned": p.do("array rescan")
            elif s in ("started", "working", "paused"):
                e = p.do("unlock --key-file /run/key")
                a = p.ready()
                if all(slots(a)[n].get("mounted") for n in names): return a
            time.sleep(1)
        print(json.dumps(a, indent=1)[:4000]); raise RuntimeError(f"{when}: the array can't be used again\n{p.log()}")

    for n in names:
        for _ in range(8): store(n)
    n = names[0]
    v(key)
    if basics: check(parity() == 0, "parity is right before")
    for what in ("encrypt", "decrypt") if basics else ():
        r = p.do(f"disk {what} {n} --key-file /run/key") if not v(key) else "?"
        check(r == "", f"disk {what} begins {r}"); store(n)
        a = ends(what); s = slots(a)[n]
        check(bool(s.get("encrypted")) == (what == "encrypt") and s.get("mounted") and right(what), f"disk {what}: every file is right")
        check(parity() == 0, "and parity matches everywhere")
        k = v(FAULTS); check(k == "", f"no kernel faults {k}")

    # A disk is replaced in the middle of it.
    must(p.do(f"disk encrypt {n} --key-file /run/key")); time.sleep(2); print(v("arknas array status")[-900:])
    p.v.kill()
    i = next(i for i, (f, s) in enumerate(p.files) if s == "T03S" + n.split()[1].zfill(2))
    old = p.files.pop(i); spare = next(x for x in p.files if x[1] == "SPAREA")
    sh(f"truncate -s {os.path.getsize(old[0])} {spare[0]}"); p.on(); v(key)
    r = p.do(f"disk replace {n} --disk SPAREA --erase SPAREA"); check(r == "", "a disk of the same size may take its place meanwhile " + r[:400])
    order("after replacing it")
    for _ in range(900):
        a = p.ready()
        if a["state"] == "started" and not working(a) and all(s["condition"] == "ok" for s in a["slots"]): break
        if a["state"] == "unsettled": p.sure("array settle")
        time.sleep(1)
    s = slots(a)[n]; check(s.get("encrypted") and s.get("mounted") and right("replaced") and not working(a), f"{n}: was rebuilt, then encrypted completely, and every file is right")
    if not s.get("encrypted"): print(json.dumps(a, indent=1)[:5000], p.log())
    print("blocks of parity corrected after the power cut:", parity(True)); check(parity() == 0, "parity matches afterwards")

    i = power = 0; began = time.time()
    while i < number and not wrong:
        a = p.ready()
        if not working(a) and a["state"] == "started":
            n = rnd.choice(names); c = "decrypt" if slots(a)[n].get("encrypted") else "encrypt"
            if power and v("arknas parity history --json | tail -c 400") and a.get("unclean", True): parity(True)
            v(key + f"nohup arknas disk {c} {n} --key-file /run/key --yes >/run/last 2>&1 </dev/null &"); begun += 1
        if rnd.random() < 0.5: store(rnd.choice(names))
        time.sleep(rnd.random() ** 2 * 12); i += 1
        if rnd.random() < 0.5: power += 1; kind = "power cut"; p.v.kill(); p.on()
        else: kind = "crash of the daemon"; v("systemctl kill -s KILL arknas-storage; systemctl reset-failed arknas-storage; sleep 0.2; systemctl start arknas-storage")
        order(f"after interruption {i} ({kind})")
        wrong = not right(f"after interruption {i} ({kind}):"); k = v(FAULTS)
        if k: print(k); wrong = 1
        if i % 10 == 0: print(f"{i} interruptions: {power} power cuts, {begun} changes begun, last: {v('tail -c 200 /run/last')!r}, {sum(map(len, files.values()))} files right, {int(time.time() - began)} s", flush=True)
        if i % 25 == 0 and not wrong:
            ends("the work"); n1 = parity(True); n2 = parity(); print("parity corrected:", n1, "then", n2); wrong = n2 or not right("when all has ended:")
    check(not wrong and i >= number, f"{i} interruptions of encrypting and decrypting disks ({power} power cuts), every file right after each")
    if wrong: print(p.log())
    p.v.off()


def shares():
    """Shares from an Unraid system: files land where the rules say, whatever comes and goes."""
    p = PC("03", "shares", [("DRIVEA", 900), ("DRIVEB", 900), ("DRIVEC", 900)]); p.on()
    v = lambda cmd, t=300: p.v.ssh(cmd, timeout=t)
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar")
    must(p.do("settings set --check off --scrub never --trim never --sleep never"))
    r = v("ls -d /mnt/user 2>&1; arknas share list"); check("No such file" in r and "no shares yet" in r, f"without storage there are no shares {r}")
    must(p.do("array import --from /run/config")); must(p.do("array start"))
    must(p.do("pool create cache --disk DRIVEA --disk DRIVEB --erase DRIVEA --erase DRIVEB")); must(p.do("pool create fast --disk DRIVEC --erase DRIVEC --fs xfs"))
    names = [s["name"].replace(" ", "") for s in p.look()["slots"] if s.get("mounted")]; print(names)
    cfg = lambda n, **k: v(f"mkdir -p /run/config/shares; cat > '/run/config/shares/{n}.cfg' <<'X'\n" + "\n".join(f'share{a}="{b}"' for a, b in k.items()) + "\nX")
    cfg("Media", Comment="Films", UseCache="yes", CachePool="cache", Allocator="mostfree", SplitLevel="1", Floor="20000", Include="", Exclude="disk3")
    cfg("appdata", UseCache="only", CachePool="fast"); cfg("Old files", UseCache="no", Allocator="fillup", SplitLevel="", Floor="0", Include="disk2")
    r = v("arknas share import --from /run/config --yes"); print(r)
    s = lambda: {x["name"]: x for x in json.loads(v("arknas share list --json"))["shares"]}
    a = s(); check(a["Media"]["placement"]["primary"] == "pool:cache" and a["Media"]["placement"]["minimum_free"] == "20480000" and a["Old files"]["placement"]["allocation"] == "fill-up", "settings of Unraid's shares are taken over")
    for n in ("Media", "appdata", "Old files"): must(p.do(f"share set '{n}' --comment here"))
    a = s(); check(a["appdata"]["on"] == ["fast"] and a["Media"]["on"] == ["cache"] and a["Old files"]["on"] == ["disk2"] and all(a[n]["ready"] for n in ("Media", "appdata", "Old files")), "their folders are made where they belong")
    files = {}

    def store(f, where, mb=1):
        r = v(f"head -c {mb}000000 /dev/urandom > '/mnt/user/{f}' && sync -f '/mnt/user/{f}' && sha256sum < '/mnt/user/{f}'; ls -d /mnt/*/'{f}'")
        at = [x.split("/")[2] for x in r.split("\n")[1:] if not x.startswith("/mnt/user/")]
        files[f] = r[:64]; check(at == [where] if isinstance(where, str) else len(at) == 1 and at[0] in where, f"{f} is on {at}")

    def right(when):
        lines = "\n".join(f"{c}  /mnt/user/{f}" for f, c in files.items())
        r = v(f"echo 3 > /proc/sys/vm/drop_caches; sha256sum -c --quiet <<'X' 2>&1\n{lines}\nX"); check(r == "", f"{when}: every file is right {r}")

    v("mkdir /mnt/user/Media/Film"); store("Media/Film/a", "cache"); store("appdata/db", "fast"); store("Old files/x", "disk2")
    must(p.do("share set Media --primary array --secondary none --mover off")); store("Media/b", [n for n in names if n != "disk3"])
    r = v("ln '/mnt/user/Old files/x' /mnt/user/appdata/linked && sleep 2 && stat -c %h '/mnt/user/Old files/x'; mv /mnt/user/Media/b /mnt/user/appdata/b; ls /mnt/disk*/appdata/")
    check(r.startswith("2"), f"hard links between shares work, and files move between shares at once: {r!r}"); files["appdata/b"] = files.pop("Media/b")
    r = v("cd /mnt/user/appdata; stat -c '%a %u:%g' .; dd if=/dev/zero of=big bs=1M count=200 conv=fsync 2>&1 | tail -1; dd if=/dev/zero of=/mnt/fast/big2 bs=1M count=200 conv=fsync 2>&1 | tail -1; echo 3 > /proc/sys/vm/drop_caches; dd if=big of=/dev/null bs=1M 2>&1 | tail -1; dd if=/mnt/fast/big2 of=/dev/null bs=1M 2>&1 | tail -1; rm big /mnt/fast/big2")
    print("written through the share and directly, then read:\n" + r)
    check(v("arknas ready /mnt/user/appdata >/dev/null && echo yes") == "yes", "a share says that it's ready")

    # The daemon crashes while a program writes.
    v("nohup sh -c 'for i in $(seq 200); do echo $i; sleep 0.1; done > /mnt/user/appdata/log' >/dev/null 2>&1 </dev/null &")
    v("systemctl kill -s KILL arknas-storage; sleep 1; systemctl restart arknas-storage"); p.ready(); store("Media/Film/c", "cache" if False else names + ["cache"])
    time.sleep(20); check(v("tail -1 /mnt/user/appdata/log") == "200", "a program writes on while the daemon is restarted")

    # mergerfs ends by itself.
    v("systemctl kill -s KILL arknas-shares; sleep 8"); right("after mergerfs crashed")

    # The array can't be stopped while someone reads from it, and then it can.
    v("nohup sh -c 'exec 3< \"/mnt/user/Old files/x\"; exec sleep 600' >/dev/null 2>&1 </dev/null & sleep 1")
    r = p.do("array stop"); check("sleep (process" in r, f"stopping says which program uses a share: {r[:500]}")
    a = p.ready(); time.sleep(6); right("the array goes on"); v("pkill sleep; sleep 1"); must(p.do("array stop"))
    r = v("ls /mnt/user; arknas ready '/mnt/user/Old files'; arknas ready /mnt/user/appdata; echo $?; echo x > '/mnt/user/Old files/lost' && echo written; ls -d /mnt/disk*")
    check("the array isn't started" in r and "written" not in r and "0" in r.split("\n"), f"without the array its shares aren't ready, and the others are: {r}")
    must(p.do("array start")); right("the array is back")
    r = p.do("pool close fast"); check(r == "", f"a pool can be closed {r}"); r = v("arknas ready /mnt/user/appdata"); check("fast isn't open" in r, r); must(p.do("pool open fast")); right("the pool is back")

    v("sync; sleep 6"); p.v.kill(); p.on(); time.sleep(6)
    if p.look()["state"] == "stopped": must(p.do("array start"))
    right("after a power cut"); a = s(); check(a["Media"]["placement"]["primary"] == "array" and a["appdata"]["ready"], "and the settings are there")
    for _ in range(300):
        if not p.look().get("work"): break
        time.sleep(1)
    p.sure("parity check --correct"); p.ended()
    v("nohup sh -c 'cd /mnt/user/Media; exec 3> open; while :; do echo x >&3; sleep 0.1; done' >/dev/null 2>&1 </dev/null &"); p.v.off(); p.on(); time.sleep(6)
    a = p.look(); check(a["state"] == "started" and not a.get("work"), f"switching off with an open file stops everything cleanly: {a['state']} {a.get('work')}")
    right("after switching off"); p.sure("parity check"); h = p.ended(); check(h["errors"] == 0, "and parity is right")
    r = p.do("share rename Media Films"); check(r == "", f"a share gets another name {r}"); files = {f.replace("Media/", "Films/"): c for f, c in files.items()}; right("renamed")
    r = p.do("share remove Films"); check("isn't empty" in r, "a share with files isn't removed"); v("rm -r /mnt/user/Films/*"); must(p.do("share remove Films")); check("Films" not in s() and "Media" not in s(), "an empty one is")
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); print(v("journalctl -b -u arknas-shares -o cat | tail -5")); p.v.off()


def mover(n=150, seed=1):
    """Moves files between pools and the array, and cuts the power or ends the daemon while it does."""
    import random
    r = random.Random(seed)
    p = PC("03", "mover", [("DRIVEA", 1500), ("DRIVEB", 1500), ("DRIVEC", 1500)]); p.slow, p.all_slow = 40 << 20, True; p.on()  # slow, so that there is time to disturb it
    v = lambda cmd, t=300: p.v.ssh(cmd, timeout=t)
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar")
    must(p.do("settings set --check off --scrub never --trim never --sleep never --mover-every never"))
    must(p.do("array import --from /run/config")); must(p.do("array start"))
    for name, d, fs in (("bt", "DRIVEA", "btrfs"), ("zf", "DRIVEB", "zfs"), ("xf", "DRIVEC", "xfs")): must(p.do(f"pool create {name} --disk {d} --erase {d} --fs {fs}"))
    shares = {"Films": "bt", "Photos": "zf", "Music": "xf"}
    for s, pool in shares.items(): must(p.do(f"share set {s} --primary pool:{pool} --secondary array --mover to-secondary"))
    # Files of every kind, with their sums, owners and times.
    v("""cd /mnt/user; for s in Films Photos Music; do for d in a 'b c' d/e; do mkdir -p "$s/$d"; for i in $(seq 12); do head -c $((RANDOM * (i % 4 == 0 ? 100 : 3))) /dev/urandom > "$s/$d/f$i"; done; done
        ln "$s/a/f1" "$s/d/linked"; ln -s ../a/f2 "$s/d/pointer"; truncate -s 300M "$s/image"; echo middle | dd of="$s/image" bs=1 seek=150000000 conv=notrunc status=none; chown 1234:100 "$s/a/f3"; chmod 600 "$s/a/f3"; touch -d 2020-02-03 "$s/a/f4"; mkdir "$s/empty"; done; sync""")
    LIST = "cd /mnt/user; find Films Photos Music -mindepth 1 ! -type d -printf '%p %y %s %U:%G %m %T@ %l\\n' | sort; find Films Photos Music -type f ! -name image -print0 | sort -z | xargs -0 sha256sum; tr -d '\\0' < Films/image"
    DUP = "cd /mnt; for d in disk* bt zf xf; do (cd $d && find Films Photos Music ! -type d 2>/dev/null); done | sort | uniq -d; find /mnt/disk* /mnt/bt /mnt/zf /mnt/xf -name '.arknas-*'"
    want = v(LIST); print(len(want.split("\n")), "lines describe the files")
    where = lambda: v("cd /mnt; for d in disk* bt zf xf; do echo $d $(find $d -type f | wc -l); done | tr '\\n' ' '")

    def right(when, quiet=False):
        for _ in range(150): # a copy that was there twice
            dup = v(DUP)
            if not dup: break
            time.sleep(1)
        got = v(LIST); ok = got == want and not dup
        if not ok or not quiet: check(ok, f"{when}: every file is right and there once. {where()}")
        if not ok:
            print("there twice, or left over:", dup); a, b = set(want.split("\n")), set(got.split("\n")); print("missing:", sorted(a - b)[:10], "\nnew:", sorted(b - a)[:10]); print(p.log()); raise RuntimeError("files are wrong")

    print(v("arknas mover start", 900)); right("to the array"); check("0" == v("find /mnt/bt /mnt/zf /mnt/xf -type f -not -path '/mnt/*/system/*' | wc -l"), "the pools are empty, but for ArkNAS's own files")
    for s in shares: must(p.do(f"share set {s} --mover to-primary"))
    must(p.do("settings set --mover-compare yes")); print(v("arknas mover start", 900)); right("back to the pools, compared"); check("0" == v("cd /mnt; find disk*/Films disk*/Photos disk*/Music -type f 2>/dev/null | wc -l"), "the array has none of them"); must(p.do("settings set --mover-compare no"))

    # Unmounting doesn't wait for the mover, and a parity check makes it wait.
    for s in shares: must(p.do(f"share set {s} --mover to-secondary"))
    v("nohup arknas mover start >/run/m 2>&1 </dev/null & sleep 0.5"); must(p.do("pool close bt")); must(p.do("pool open bt")); st = v("sleep 1; arknas mover status"); check("stopped" in st, "closing a pool stops the mover: " + st.split("\n")[0]); right("a pool was closed meanwhile")
    p.sure("parity check"); v("nohup arknas mover start >/run/m 2>&1 </dev/null & sleep 2"); st = v("arknas mover status"); print(st); waited = "parity check" in st; p.ended()
    for _ in range(300):
        st = v("arknas mover status")
        if "last run" in st: break
        time.sleep(1)
    check(waited and "finished" in st, "it waits for the end of a parity check, and goes on: " + st.split("\n")[0]); right("after the check")

    t0, cuts, way = time.time(), 0, "to-primary"
    for i in range(1, n + 1):
        for s in shares: must(p.do(f"share set {s} --mover {way}"))
        v("nohup arknas mover start >/run/m 2>&1 </dev/null &"); time.sleep(r.choice((0.2, 1, 3)) * r.random())
        if i % 5 < 2:
            cuts += 1; p.v.kill(); p.on(); p.ready()
            if p.look()["state"] == "stopped": must(p.do("array start"))
        else:
            v("systemctl kill -s KILL arknas-storage; sleep 1; systemctl restart arknas-storage"); p.ready()
        time.sleep(1); right(f"interruption {i}", True)
        if i % 10 == 0: print(f"{i} interruptions: {cuts} power cuts, {where()}, {time.time() - t0:.0f} s", flush=True)
        if i % 3 == 0: # let it end sometimes, or it would always be the same files
            print(v("arknas mover start", 900).split("\n")[0]); right(f"a whole run after interruption {i}", True); way = "to-secondary" if way == "to-primary" else "to-primary"
    check(True, f"{n} interruptions of the mover ({cuts} power cuts), every file right and there once after each")
    k = v(FAULTS); check(k == "", f"no kernel faults {k}")
    p.v.off(); p.on(); p.ready(); time.sleep(5)
    for _ in range(600):
        if not p.look().get("work"): break
        time.sleep(1)
    p.sure("parity check"); p.ended(); p.sure("parity check"); h = p.ended(); check(h["errors"] == 0, "parity is right"); p.v.off()


def network():
    """Shares for other computers: who may do what with SMB and NFS, and what happens to them when storage goes."""
    p = PC("03", "network", [("DRIVEA", 900), ("DRIVEB", 900)]); p.on()
    v = lambda cmd, t=300: p.v.ssh(cmd, timeout=t)
    for d in glob.glob(os.path.dirname(os.path.abspath(__file__)) + "/debs/*.deb"): p.v.put(d, "/run/" + os.path.basename(d).split("_")[0] + ".deb")
    v("mkdir -p /run/c; mkdir -p /run/c/usr/bin /run/c/usr/lib/x-gnu; install -m755 /run/smbclient.py /run/c/usr/bin/smbclient")
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar")
    must(p.do("settings set --check off --scrub never --trim never --sleep never --mover-every never"))
    must(p.do("array import --from /run/config")); must(p.do("array start"))
    must(p.do("pool create fast --disk DRIVEA --erase DRIVEA --fs btrfs")); must(p.do("pool create apps --disk DRIVEB --erase DRIVEB --fs xfs"))

    def client(share, user, *cmds, t=60):  # what another computer gets to see
        who = "-N" if user is None else f"-U '{user}'"
        return v(f"cd /run; LD_LIBRARY_PATH=$(echo /run/c/usr/lib/*-gnu) timeout {t} /run/c/usr/bin/smbclient '//127.0.0.1/{share}' {who} -c '{'; '.join(cmds)}' 2>&1", t + 30)
    listing = lambda user=None: v(f"LD_LIBRARY_PATH=$(echo /run/c/usr/lib/*-gnu) /run/c/usr/bin/smbclient -g -L 127.0.0.1 {'-N' if user is None else '-U ' + user} 2>&1")
    no = lambda r: "ACCESS_DENIED" in r or "LOGON_FAILURE" in r or "BAD_NETWORK" in r or "MEDIA_WRITE" in r
    check(v("systemctl is-active arknas-smb nfs-server avahi-daemon arknas-wsd; ss -Hltn | grep -c ':445\\|:2049\\|:111 '") == "inactive\ninactive\ninactive\ninactive\n0", "nothing is offered before a share asks for it")

    # Unraid's users and shares.
    v("""printf 'anna:x:1000:100:Anna:/:/bin/false\nben:x:1001:100:Ben:/:/bin/false\nbackup:x:1005:100:A name that Debian uses:/:/bin/false\n' > /run/config/passwd
        printf 'anna:1000:%s:8846F7EAEE8FB117AD06BDD830B7586C:[U          ]:LCT-5F000000:\nbackup:1005:%s:8846F7EAEE8FB117AD06BDD830B7586C:[U          ]:LCT-5F000000:\n' X X > /run/config/smbpasswd""")
    cfg = lambda n, **k: v(f"mkdir -p /run/config/shares; cat > '/run/config/shares/{n}.cfg' <<'X'\n" + "\n".join(f'share{a}="{b}"' for a, b in k.items()) + "\nX")
    cfg("Open", UseCache="only", CachePool="fast", Export="e", Security="public", ExportNFS="e", SecurityNFS="public")
    cfg("Films", Comment="Films and 100%", UseCache="yes", CachePool="fast", Export="eh", Security="secure", WriteList="anna", ExportNFS="e", SecurityNFS="private", HostListNFS="127.0.0.1(sec=sys,rw,all_squash) 10.0.2.77(sec=sys,ro)")
    cfg("My files", UseCache="no", Export="e", Security="private", WriteList="anna,ben", ReadList="backup", ExportNFS="e", SecurityNFS="private", HostListNFS="10.9.9.9(sec=sys,rw)")
    r = v("arknas user import --from /run/config --yes; arknas share import --from /run/config --yes"); print(r)
    print(v("cat /run/arknas/lan/smb.conf /etc/exports; arknas share list; arknas user list")); check("ben: has no password" in r, "a user without a password is mentioned")
    r = p.v.ssh("printf 'secret of ben' > /run/pw; arknas user password ben --key-file /run/pw; arknas user add carl --comment Carl --key-file /run/pw; rm /run/pw"); check(r == "", f"users get passwords {r}")
    check(v("systemctl is-active arknas-smb nfs-server avahi-daemon arknas-wsd").split("\n") == ["active"] * 4, "now the services run: " + v("systemctl --failed --no-legend"))
    A, B, C, U = "anna%password", "ben%secret of ben", "carl%secret of ben", "backup%password"

    def rights(when):
        ok = True
        def it(what, good, r=""):
            nonlocal ok; ok &= check(good, f"{when}: {what}" + ("" if good else " " + r[:300]))
        l = listing(); it("a guest sees what isn't hidden", "Disk|Open|" in l and "Films" not in l and "Disk|My files|" in l and "fast" not in l and "IPC" in l, l)
        r = client("Open", None, "put /etc/hostname guest.txt", "ls"); it("a guest may write to a public share", not no(r) and "guest.txt" in r and v("stat -c '%u:%g %a' /mnt/user/Open/guest.txt") == "99:100 666", r + v("ls -ln /mnt/user/Open"))
        r = client("Films", None, "ls"); w = client("Films", None, "put /etc/hostname x"); it("a guest may read a secure one, and not write", not no(r) and no(w), r + w)
        r = client("Films", A, 'mkdir "New folder"', 'put /etc/hostname "New folder/anna.txt"'); it("a chosen user may write there", not no(r) and v("stat -c '%u:%g %a' '/mnt/user/Films/New folder' '/mnt/user/Films/New folder/anna.txt'") == "1000:100 777\n1000:100 666", r + v("ls -lnR /mnt/user/Films"))
        w = client("Films", B, "put /etc/hostname y"); it("and the others not", no(w), w)
        r = client("My files", None, "ls"); w = client("My files", C, "ls"); x = client("My files", "anna%wrong", "ls"); it("a private share is closed to guests, to other users and with a wrong password", no(r) and no(w) and no(x), r + w + x)
        r = client("My files", A, "put /etc/hostname both.txt"); w = client("My files", B, "put /etc/passwd both.txt"); it("two who may write can change each other's files", not no(r) and not no(w) and v("cmp /etc/passwd '/mnt/user/My files/both.txt' && echo same") == "same", r + w)
        r = client("My files", U, "get both.txt /run/got"); w = client("My files", U, "del both.txt"); it("one whose name Debian uses too may read, and not delete", not no(r) and no(w) and v("ls '/mnt/user/My files/both.txt'") != "", r + w)
        r = v("LD_LIBRARY_PATH=$(echo /run/c/usr/lib/*-gnu) /run/c/usr/bin/smbclient -m NT1 --option='client min protocol=NT1' -N -L 127.0.0.1 2>&1"); it("version 1 of SMB is refused", "Disk|" not in r and "failed" in r.lower(), r)
        return ok
    rights("imported")
    sid = v("net -s /run/arknas/lan/smb.conf getlocalsid"); print(sid)
    v("head -c 300000000 /dev/urandom > /run/big; sha256sum < /run/big > /run/big.sum")
    r = client("Open", None, "put /run/big big", "get big /run/back", t=200); check(v("sha256sum < /run/back | cmp - /run/big.sum && echo same") == "same", "a large file comes back the same: " + " ".join(re.findall(r"\(([0-9.]+ kB/s|[0-9.]+ KiloBytes/sec)", r))); v("rm /run/back /mnt/user/Open/big")

    # A computer that keeps files open, as Windows does: the kernel's own client.
    mount = lambda s, d, o: v(f"mkdir -p {d}; mount -i -t cifs '//127.0.0.1/{s}' {d} -o ip=127.0.0.1,vers=3.1.1,{o} 2>&1")
    r = mount("My files", "/run/m", "username=anna,password=password"); check(r == "", f"Linux mounts a share {r}")
    v("nohup sh -c 'exec 3>> /run/m/kept; echo begin >&3; exec sleep 900' >/dev/null 2>&1 </dev/null & sleep 2; sync")
    r = p.do("array stop"); check(r == "", f"the array can be stopped although another computer has a file open {r}")
    r = client("My files", A, "ls"); check(no(r), "its shares are gone: " + r[:100]); check("guest.txt" in client("Open", None, "ls"), "and the others stay"); must(p.do("array start")); time.sleep(6)
    check(v("cat '/mnt/user/My files/kept'") == "begin" and "kept" in v("timeout 60 ls /run/m"), "they come back, and the other computer connects again by itself")
    v("pkill sleep; sleep 1")

    # Rights that are taken away count at once, also for those who are connected.
    v("ls /run/m"); must(p.do("share set 'My files' --write ben")); r = v("timeout 60 ls /run/m 2>&1; echo no > /run/m/late 2>&1; ls '/mnt/user/My files'"); check("late" not in r.split("\n"), "someone who may not any more is cut off: " + r[:200])
    must(p.do("share set 'My files' --write anna,ben")); v("timeout 60 umount -l /run/m")
    r = p.do("share set 'My files' --write anna,nobodyknows"); check("no user nobodyknows" in r, "an unknown user is refused: " + r)
    must(p.do("user remove carl")); must(p.do("user add dora --comment Dora --key-file /etc/hostname")); check(json.loads(v("arknas user list --json"))["users"][-1]["number"] == 1007, "a new user never gets the number of a former one")

    # A file that another computer has open isn't moved.
    r = mount("Films", "/run/f", "username=anna,password=password"); v("nohup sh -c 'exec 3>> /run/f/writing; echo 1 >&3; sleep 25; echo 2 >&3' >/dev/null 2>&1 </dev/null & sleep 2")
    r = v("arknas mover start Films"); l = v("ls -lnR --time-style=full-iso /mnt/fast/Films"); check("writing: " in r and "writing" in l and "anna.txt" not in l, "the mover leaves a file that another computer has open: " + r[:300] + l)
    time.sleep(26); r = v("cat /mnt/user/Films/writing; umount /run/f; sleep 2; arknas mover start Films; ls /mnt/fast/Films; cat /mnt/user/Films/writing"); check(r.startswith("1\n2\n") and r.endswith("1\n2"), "and moves it later " + r[-300:])

    # NFS.
    nfs = lambda s, d, o: v(f"mkdir -p {d}; timeout 60 mount -t nfs -o {o},soft,timeo=100 '127.0.0.1:/mnt/user/{s}' {d} 2>&1")
    for o in ("vers=4.2", "vers=3"):
        r = nfs("Films", "/run/n", o); check(r == "", f"NFS {o}: is mounted {r}")
        r = v("cd /run/n && mkdir -p dir && echo text > dir/a && ! chown 1000 dir/a 2>/dev/null; mv dir/a dir/b && cat dir/b && echo more >> dir/b && stat -c '%u:%g' dir/b && cat '/mnt/user/Films/dir/b' && ls | tr '\n' ' '; cp /run/big big && echo 3 > /proc/sys/vm/drop_caches && sha256sum < big | cmp - /run/big.sum && echo same; rm big")
        check(r.startswith("text\n99:100\ntext\nmore") and r.endswith("same"), f"NFS {o}: files are made, renamed and read: {r!r}")
        r = v("cd /run/n; for i in $(seq 300); do echo $i > dir/n$i; done; ls dir | wc -l; rm dir/n*; ls dir | wc -l"); check(r == "301\n1", f"NFS {o}: many files {r}"); v("cd /; umount /run/n")
    must(p.do("settings set --nfs-service yes")); r = nfs("Films", "/run/n", "vers=4.2"); check(r == "", f"NFS again {r}")
    v("nohup sh -c 'exec 3>> /run/n/nfswrite; echo 1 >&3; sync /run/n/nfswrite; sleep 20; echo 2 >&3' >/dev/null 2>&1 </dev/null & sleep 3"); r = v("arknas mover start Films"); check("nfswrite: " in r, "the mover leaves a file that is open with NFS: " + r[:300])
    time.sleep(20); v("echo 3 >> /run/n/nfswrite; sync"); r = v("arknas mover start Films; ls /mnt/fast/Films; echo 3 > /proc/sys/vm/drop_caches; cat /run/n/nfswrite; echo 4 >> /run/n/nfswrite; cat /mnt/user/Films/nfswrite; mv /run/n/nfswrite /run/n/renamed; cat /run/n/renamed; umount /run/n")
    check(r.endswith("\n1\n2\n3\n1\n2\n3\n4\n1\n2\n3\n4"), "and a client reads, adds to and renames a file that was moved meanwhile: " + r[-300:])
    r = nfs("My files", "/run/n", "vers=4.2"); check("denied" in r or "No such file" in r, "NFS: another computer than the chosen one is refused: " + r); r = nfs("Open", "/run/n", "vers=4.2"); check(r == "" and v("echo x > /run/n/nfs && stat -c %u:%g /mnt/user/Open/nfs") == "99:100", f"NFS: everybody may use a public share {r}")
    v("nohup sh -c 'exec 3>> /run/n/open; echo begin >&3; exec sleep 900' >/dev/null 2>&1 </dev/null & sleep 1")
    r = p.do("pool close fast"); check(r == "", f"a pool can be closed although a computer has a file open with NFS {r}"); must(p.do("pool open fast")); time.sleep(6); check("nfs" in v("pkill sleep; timeout 100 ls /run/n"), "and it's there again after that"); v("umount -f -l /run/n")

    # Mistakes in the owner's own lines, and other settings.
    v("echo 'this is = wrong' > /etc/arknas/smb-extra.conf; sleep 8"); r = v("arknas share list"); check("extra settings" in r and "guest.txt" in client("Open", None, "ls"), "extra lines with a mistake aren't used: " + r[-200:])
    v("echo 'max log size = 77' > /etc/arknas/smb-extra.conf; sleep 8"); check("include = /etc/arknas/smb-extra.conf" in v("cat /run/arknas/lan/smb.conf") and "extra settings" not in v("arknas share list"), "right ones are"); v("rm /etc/arknas/smb-extra.conf")
    must(p.do("settings set --smb-service no --nfs-service no")); check(v("systemctl is-active arknas-smb nfs-server avahi-daemon arknas-wsd").split("\n") == ["inactive"] * 4, "everything can be switched off"); must(p.do("settings set --smb-service yes --nfs-service yes"))
    print(v("journalctl -b -u avahi-daemon -u arknas-wsd -u arknas-smb -u nfs-server -o cat | tail -40; cat /etc/avahi/services/arknas.service"))
    check("successfully established" in v("journalctl -b -u avahi-daemon -o cat") and v("ss -Hlun | grep -c ':3702 '") != "0", "the server announces itself to Macs, Linux and Windows")
    hashes = v("grep -o '[0-9A-F]\\{32\\}' /etc/arknas/passwords.toml").split("\n"); v("arknas diagnostics > /run/report 2>/dev/null; journalctl -b > /run/journal")
    check(len(hashes) == 4 and all(v(f"grep -l {h} /run/report /run/journal /etc/arknas/users.toml") == "" for h in hashes) and v("stat -c %a /etc/arknas/passwords.toml /run/arknas/lan/smbpasswd") == "600\n600" and v("grep -l 'secret of ben' /run/report /run/journal") == "", "passwords and their hashes are in no report and no log")

    def running(when):  # an emulated PC without KVM can need longer than a real one
        t = time.time()
        while time.time() - t < 240:
            a = p.look()
            if a and a["state"] == "started" and "Disk|My files|" in listing(): break
            time.sleep(3)
        print(f"{when}: the array and its shares were there after {time.time() - t:.0f} s: {a and a['state']}"); return a or {"state": "no answer"}
    prepare = lambda: v("mkdir -p /run/c/usr/bin /run/c/usr/lib/x-gnu; install -m755 /run/smbclient.py /run/c/usr/bin/smbclient")
    v("sync"); p.v.kill(); p.on(); prepare(); a = running("after a power cut"); check(a["state"] == "started", f"the array starts by itself after a power cut: {a['state']}")
    v("mkdir -p /run/c"); 
    for d in glob.glob(os.path.dirname(os.path.abspath(__file__)) + "/debs/*.deb"): p.v.put(d, "/run/" + os.path.basename(d).split("_")[0] + ".deb")
    v("mkdir -p /run/c/usr/bin /run/c/usr/lib/x-gnu; install -m755 /run/smbclient.py /run/c/usr/bin/smbclient"); rights("after a power cut"); check(v("net -s /run/arknas/lan/smb.conf getlocalsid") == sid, "the server's number is the same")
    v("mkdir -p /run/m; mount -i -t cifs //127.0.0.1/Open /run/m -o ip=127.0.0.1,guest,vers=3.1.1; nohup sh -c 'exec 3> /run/m/open; while :; do echo x >&3; sleep 0.1; done' >/dev/null 2>&1 </dev/null &"); time.sleep(3); t = time.time(); p.v.off(); took = time.time() - t; p.on(); prepare(); a = running("after switching off")
    check(a["state"] == "started" and took < 120, f"the server is switched off cleanly while others are connected ({took:.0f} s)")
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); p.v.off()


class Browser:
    """Talks to the server's pages like one."""
    def __init__(self, p, **h):
        import http.cookiejar, ssl, urllib.request
        c = ssl.create_default_context(); c.check_hostname = False; c.verify_mode = ssl.CERT_NONE
        self.jar = http.cookiejar.CookieJar(); self.h = {"Sec-Fetch-Site": "same-origin", **h}; self.at = f"https://127.0.0.1:{p.v.port + 100}"
        self.o = urllib.request.build_opener(urllib.request.HTTPSHandler(context=c), urllib.request.HTTPCookieProcessor(self.jar))

    def __call__(self, method, path, body=None, wait=30):
        r = self.once(method, path, body, wait); end = time.time() + 90
        while path.startswith("/auth/") and r[0] == 0 and time.time() < end:  # just after a start, the pages may not be there yet
            time.sleep(3); r = self.once(method, path, body, wait)
        return r

    def once(self, method, path, body, wait):
        import urllib.request, urllib.error
        t0 = time.time(); q = urllib.request.Request(self.at + "/api/v1" + path, method=method, headers=self.h, data=None if body is None else body if isinstance(body, bytes) else json.dumps(body).encode())
        try:
            r = self.o.open(q, timeout=wait); t = r.read()
        except urllib.error.HTTPError as e:
            t = e.read(); r = e
        except OSError as e:
            print(f"no answer to {method} {path} within {time.time() - t0:.0f} s: {e}", flush=True); return 0, str(e)
        try:
            return r.status, json.loads(t or b"null")
        except ValueError:
            return r.status, t.decode()

    def raw(self, method, path, body):
        """The answer's number, its headers with small letters, and its bytes."""
        import urllib.request
        r = self.o.open(urllib.request.Request(self.at + "/api/v1" + path, method=method, headers=self.h, data=json.dumps(body).encode()), timeout=60)
        return r.status, {k.lower(): v for k, v in r.headers.items()}, r.read()


def pages():
    """The web service: the first steps, signing in, and what the part without rights can't do."""
    p = PC("03", "pages"); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); b = Browser(p)
    r = v("systemctl is-active arknas-manager arknas-web; systemctl --failed --no-legend"); check(r == "active\nactive", "both services run " + r)
    answer_(b, "/auth"); s, me = b("GET", "/auth"); check(s == 200 and me["setup"], f"a new server says so {s} {me}")
    issue = v("cat /etc/issue.d/arknas.issue"); poll(lambda: "This server is new" in p.v.console(), 60); check("This server is new" in p.v.console() and "in a browser" in issue, "the server's own screen says where to set it up: " + repr(p.v.console()[-500:]))
    fp = v("openssl x509 -in /etc/arknas/tls/server.crt -noout -fingerprint -sha256 2>/dev/null | cut -d= -f2"); check(not fp or fp in issue, "with the certificate's fingerprint")
    s, r = b("POST", "/auth/setup", {"name": "eve", "password": "short"}); check(s == 409, f"a short password is refused {s} {r}")
    s, r = b("POST", "/auth/setup", {"name": "anna", "password": "long enough"}); check(s == 200 and r["role"] == "admin", f"the first administrator {s} {r}")
    check(not v("cat /etc/issue.d/arknas.issue 2>/dev/null"), "the screen no longer says that it's new"); s, r = Browser(p)("POST", "/auth/setup", {"name": "eve", "password": "long enough"}); check(s == 409, f"only once {s}")
    s, r = b("GET", "/system"); check(s == 200 and r["cpu"]["threads"] == 6 and r["memory"]["total"] > 2 << 30 and r["networks"][0]["addresses"], f"the server describes itself {r if s != 200 else r['board']}")
    s, r = b("GET", "/array"); check(s == 200 and r["state"] == "empty", f"storage answers through it {s}")
    print(v("systemd-analyze security arknas-web | tail -1"))
    w = lambda c: v(f"systemd-run -q --pipe --wait -p User=arknas-web sh -c '{c}' 2>&1")
    r = w("cat /etc/arknas/passwords.toml; ls /run/arknas/manager/private; curl -sS --unix-socket /run/arknas/storage.sock http://x/api/v1/array; curl -s --unix-socket /run/arknas/manager/manager.sock http://x/api/v1/system; arknas array status")
    print(r); check(r.lower().count("permission denied") == 3 and "Could not connect" in r and "sign-in" in r, "the part that talks to the network can't read secrets, nor reach storage, nor do anything without someone who is signed in")
    r = v("curl -s --unix-socket /run/arknas/manager/manager.sock http://x/api/v1/system | head -c 80"); check('"name":"arknas"' in r, "root on the server itself needs no password " + r)
    v("systemctl kill -s KILL arknas-manager arknas-web"); s, r = answer_(b, "/system"); check(s == 200, f"a crash signs nobody out {s}")
    v("systemctl stop arknas-storage"); s, r = b("GET", "/array"); t, q = Browser(p)("POST", "/auth/login", {"name": "anna", "password": "long enough"}); check(s == 502 and t == 200, f"without the storage service one can still sign in {s} {t}"); v("systemctl start arknas-storage"); p.ready()
    s, r = b("POST", "/users/vera/x"); s0, r0 = b("PUT", "/users/vera", {"role": "viewer", "password": "long enough too"}); s, r = b("PUT", "/users/vera", {"role": "viewer", "password": "long enough too", "own_password": "long enough"}); check(s0 == 403 and s == 200, f"another user {r}")
    s, t = b("POST", "/auth/tokens", {"password": "long enough", "name": "Monitor", "can": ["system:read"], "days": 30}); k = Browser(p, Authorization="Bearer " + t["text"]); check(k("GET", "/system")[0] == 200 and k("GET", "/array")[0] == 403, "a key for a program can do what it's for, and no more")
    s, r = b("PUT", "/system/name", {"name": "Attic"}); r = v("hostname; cat /etc/arknas/hostname"); check(s == 200 and r == "attic\nattic", f"another name {s} {r}")
    s, r = b("POST", "/system/restart"); check(s == 202, f"restart from the page {s} {r}"); time.sleep(15); p.v.up(); p.ready()
    s = 0
    while s == 0: time.sleep(1); s, r = b("GET", "/system")
    check(s == 200, f"a sign-in outlasts a restart (since 1.0.1) {s} {r}"); s, r = b("POST", "/auth/login", {"name": "anna", "password": "long enough"}); check(s == 200 and r["server"] == "attic" and not r["setup"], f"the administrator and the name are still there {s} {r}")
    check(k("GET", "/system")[0] == 200, "and so is the key")
    v("sync"); p.v.kill(); p.on(); answer_(b, "/system"); s, r = b("POST", "/auth/login", {"name": "vera", "password": "long enough too"}); check(s == 200 and b("PUT", "/system/name", {"name": "x"})[0] == 403, f"after a power cut too {s}")
    v("printf garbage > /etc/arknas/access.toml; systemctl restart arknas-manager"); answer_(b, "/system"); s, r = Browser(p)("POST", "/auth/login", {"name": "anna", "password": "long enough"}); check(s == 500, f"if second factors can't be checked, nobody gets in {s} {r}")
    r = v("rm /etc/arknas/access.toml; systemctl restart arknas-manager; arknas user list; arknas diagnostics > /run/report; journalctl -b > /run/j; grep -c 'argon2id\\|long enough\\|PRIVATE KEY' /run/report /run/j"); print(r); check(r.endswith("report:0\n/run/j:0"), "no secrets in the report or the log")
    s, r = Browser(p)("POST", "/auth/login", {"name": "anna", "password": "long enough"}); b = Browser(p); b("POST", "/auth/login", {"name": "anna", "password": "long enough"}); s, r = b("POST", "/system/shutdown"); t = time.time()
    while p.v.p.poll() is None and time.time() - t < 120: time.sleep(1)
    check(s == 202 and p.v.p.poll() is not None, f"switching off from the page {s} {r}")


def clock(p, b, v):
    """The clock and the ports of the pages."""
    s, x = b("PUT", "/system/settings", {"time_zone": "Asia/Tokyo", "idle_minutes": 60, "time_servers": ["192.0.2.1"]}); r = v("date +%Z; cat /run/systemd/timesyncd.conf.d/arknas.conf; systemctl is-active systemd-timesyncd; arknas server settings"); check(s == 200 and r.startswith("JST") and "NTP=192.0.2.1" in r and "Asia/Tokyo" in r, f"the clock's settings apply at once {s} {r}")
    s, z = b("GET", "/system/zones"); check(s == 200 and len(z) > 300 and "Europe/Berlin" in z, f"time zones to choose from {s} {len(z)}")
    get = lambda u: v(f"curl -ks -o /dev/null -w '%{{http_code}} %{{redirect_url}}' {u}")
    s, r = b("PUT", "/system/settings", {"https_port": 8443, "http_port": 8080}); time.sleep(4); r = [get("https://localhost:8443/api/v1/auth"), get("https://localhost/"), get("http://localhost:8080/x"), get("http://localhost/")]; check(s == 200 and r[0][:3] == "200" and r[1][:3] == "000" and "https://localhost:8443/x" in r[2] and r[3][:3] == "000", f"the pages move to other ports {s} {r}")
    v("sync"); p.v.kill(); p.on(); poll(lambda: get("https://localhost:8443/api/v1/auth").startswith("200")); r = v("date +%Z") + " " + get("https://localhost:8443/api/v1/auth"); check(r.startswith("JST 200"), "after a power cut they're still there " + r)
    r = v("printf 'https_port = \"x' > /etc/arknas/manage.toml; systemctl restart arknas-manager arknas-web; sleep 4; systemctl is-active arknas-manager arknas-web") + " " + get("https://localhost/api/v1/auth"); check(r.startswith("active\nactive 200"), "with a broken file the usual ports are used " + r)
    r = v("rm /etc/arknas/manage.toml; arknas server settings set --time-zone Europe/Berlin --http-port off; sleep 4"); check("off" in r and get("http://localhost/")[:3] == "000", "from the command line " + r)


def config(cuts=8):
    """Settings of the pages and clock, the owner's certificate, a lost phone, and backups of the settings."""
    import base64, hmac, random, ssl, struct
    p = PC("03", "config"); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); b = Browser(p); pw = "long enough"
    setup = lambda b, n: b("POST", "/auth/setup", {"name": n, "password": pw})
    def sign(n="anna", **x):
        for _ in range(40):  # the pages may come up after SSH
            b = Browser(p); s, r = b("POST", "/auth/login", {"name": n, "password": pw, **x})
            if s: break
            time.sleep(1)
        return b, s, r
    answer_(b, "/auth"); check(setup(b, "anna")[0] == 200, "an administrator"); sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar")
    must(p.do("array import --from /run/config")); must(p.do("array start")); b("PUT", "/shares/Films", {"name": "Films", "comment": "then", "placement": {"primary": "array"}}); v("echo precious > /mnt/user/Films/f; sync")

    if "new" not in args: clock(p, b, v)
    b, _, _ = sign(); v("systemd-run -q systemd-socket-activate -l 9000 cat; sleep 2"); s, r = b("PUT", "/system/settings", {"https_port": 9000}); check(s == 409, f"a port that is used is refused {s} {r}")

    b, s, r = sign(); check(s == 200, f"signed in {s} {r}")
    own = {"cert": v("cat /etc/arknas/tls/server.crt"), "key": v("cat /etc/arknas/tls/server.key")}; b("PUT", "/system/name", {"name": "attic"})  # then the server makes another
    seen = lambda: ssl.get_server_certificate(("127.0.0.1", p.v.port + 100)).strip() == own["cert"].strip(); n = 0
    while seen() and n < 70: n += 1; time.sleep(1)
    check(not seen(), f"another name gets another certificate after {n} s")
    s, r = b("PUT", "/system/certificate", own); n = 0
    while not seen() and n < 70: n += 1; time.sleep(1)
    check(s == 200 and r["own"] and seen(), f"the owner's certificate is used {s} after {n} s")
    s, r = b("PUT", "/system/certificate", {"cert": own["cert"], "key": ""}); check(s in (400, 422), f"one without its key isn't {s} {r}")
    r = v("arknas server certificate remove"); check("server itself" in r, "back to the server's")

    s, f = b("POST", "/auth/second"); k = base64.b32decode(f["secret"] + "=" * (-len(f["secret"]) % 8))
    def code():
        h = hmac.new(k, struct.pack(">Q", int(v("date +%s")) // 30), "sha1").digest(); o = h[19] & 15; return "%06d" % ((struct.unpack(">I", h[o:o + 4])[0] & 0x7fffffff) % 10**6)
    s, r = b("PUT", "/auth/second", {"password": pw, "secret": f["secret"], "code": code()}); q = sign(); check(s == 200 and q[1] == 401, f"a second factor {s} {q[1:]}")
    r = v("arknas user second remove anna"); b, s, x = sign(); check(s == 200, f"root on the server helps after a lost phone {r} {s}")

    s, r = b("POST", "/system/backup", {"password": "wrong"}); check(s == 403, f"no backup without the password {s} {r}")
    r = v(f"printf secret-words > /run/pass; arknas server backup /run/b1 --encrypt --key-file /run/pass; arknas server backup /run/b2; stat -c '%a %s' /run/b1 /run/b2; grep -c argon2id /run/b1; grep -l 'Films' /run/b1"); print(r); check(r.count("600 ") == 2 and "b1" not in r.split("\n")[-1], "backups from the command line")
    blob = base64.b64encode(subprocess.run(["ssh", "-i", KEY, "-p", str(p.v.port), "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-o", "LogLevel=ERROR", "root@127.0.0.1", "cat /run/b1"], capture_output=True).stdout).decode()
    s, r = b("POST", "/system/restore", {"password": pw, "backup": blob}); check(r.get("code") == "passphrase", f"an encrypted one asks for its passphrase {s} {r}")

    change = lambda b: (b("PUT", "/shares/Films", {"name": "Films", "comment": "now", "placement": {"primary": "array"}})[0], b("PUT", "/users/late", {"role": "viewer", "password": pw, "own_password": pw})[0])
    def state():
        r = v("arknas share list --json; arknas user list --json"); old, new = '"then"' in r and '"late"' not in r, '"now"' in r and '"late"' in r
        return "old" if old and not new else "new" if new and not old else "mixed " + r
    check(change(b) == (200, 200) and state() == "new", "changes after the backup"); done = []
    for i in range(cuts):
        if state() == "old": change(b)
        v("sync"); t = random.choice([0, .01, .02, .04, .06, .1, .2, .5, 2]) if i else 60
        s = threading.Thread(target=lambda: b("POST", "/system/restore", {"password": pw, "backup": blob, "passphrase": "secret-words", "take": True})); s.start()
        if t == 60: time.sleep(15); p.v.up()
        else: time.sleep(t); p.v.kill(); p.on()
        a = p.wait(lambda a: a["state"] != "working" and not a["busy"]); s.join(); r = state(); done.append((t, r)); b, s, x = sign()
        if not (r in ("old", "new") and (i or r == "old") and s == 200 and a["state"] == "started" and v("cat /mnt/user/Films/f") == "precious" and not v("ls /etc/arknas/restore* /etc/arknas.next 2>/dev/null")): check(False, f"restore {i}: {t} {r} {s} {a['state']} " + v("ls /etc/arknas /; cat /mnt/user/Films/f")); break
        if i % 2: v("sync"); p.v.kill(); p.on(); p.wait(lambda a: a["state"] == "started" and not a["busy"]); q = state(); b = sign()[0]; q == r or check(False, f"another power cut changed it: {r} {q}")
    else: check({"old", "new"} <= {r for _, r in done} or len(done) < 4, f"a restore is done or not, wherever the power fails, and the array stays: {done}")

    sh(f"ssh -i {KEY} -p {p.v.port} -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR root@127.0.0.1 'arknas server backup /run/b3 >/dev/null; cat /run/b3' > {W}/b3"); kept = state(); p.v.off()
    p.stick = new_stick("/out/arknas/arknas-stick.img", f"{W}/config2.img"); a = p.on(); b = Browser(p); answer_(b, "/auth"); check(a["state"] == "empty" and setup(b, "eve")[0] == 200, "a new stick knows nothing")
    s, r = b("POST", "/system/restore", {"password": pw, "backup": base64.b64encode(open(W + "/b3", "rb").read()).decode()}); check(s == 200 and any("aren't started" in x for x in r["steps"]) and any("everything on the server: anna" in x for x in r["holds"]), f"it says what happens {s} {r}")
    s, r = b("POST", "/system/restore", {"password": pw, "backup": base64.b64encode(open(W + "/b3", "rb").read()).decode(), "take": True}); time.sleep(15); p.v.up(); a = p.ready(); time.sleep(20); a = p.look()
    check(a["state"] == "stopped" and any("backup" in n["text"] for n in a["notices"]) and state() == kept, f"the layout is there, but nothing starts by itself {a['state']} {a['notices']}")
    r = v("arknas array start --plan"); print(r); check("backup" in r, "starting says what can happen"); must(p.do("array start")); time.sleep(25)
    a = p.look(); r = v("cat /mnt/user/Films/f; ls /etc/arknas/restored"); check("precious" in r and "No such" in r and not any("backup" in n["text"] for n in a["notices"]), f"after that it's the present one {r} {a['notices']}")
    b, s, _ = sign(); check(s == 200 and sign("eve")[1] == 401, "with the users of the backup")
    v("sync"); p.v.kill(); p.on(); a = p.wait(lambda a: a["state"] == "started" and not a["busy"]); check(v("cat /mnt/user/Films/f") == "precious", "and it starts by itself again"); p.v.off()


class Images:
    """Where containers' images come from: a small registry, reached through the emulated PC's own address."""
    def __init__(self, p, port=5000):
        import http.server, io, tarfile, hashlib
        self.blobs, self.tags, me = {}, {}, self; self.box = subprocess.run(["ssh", "-i", KEY, "-p", str(p.v.port), "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-o", "LogLevel=ERROR", "root@127.0.0.1", "cat /usr/bin/busybox"], capture_output=True).stdout
        class H(http.server.BaseHTTPRequestHandler):
            def log_message(s, *a): pass
            def do_GET(s):
                k = s.path.split("/")[-1]; d = me.tags.get(s.path.split("/")[-3] + ":" + k, k) if "/manifests/" in s.path else k; b = me.blobs.get(d, b"" if s.path == "/v2/" else None)
                s.send_response(200 if b is not None else 404); s.send_header("Content-Type", "application/vnd.docker.distribution.manifest.v2+json" if "/manifests/" in s.path else "application/octet-stream"); s.send_header("Docker-Content-Digest", d); s.send_header("Content-Length", str(len(b or b""))); s.end_headers()
                if s.command == "GET" and b: s.wfile.write(b)
            do_HEAD = do_GET
        self.port = port + p.v.port % 10; self.s = http.server.ThreadingHTTPServer(("127.0.0.1", self.port), H); threading.Thread(target=self.s.serve_forever, daemon=True).start()

    def put(self, b):
        d = "sha256:" + hashlib.sha256(b).hexdigest(); self.blobs[d] = b; return d

    def make(self, name, version, pad=0):
        """An image with busybox in it."""
        import io, tarfile, gzip
        o = io.BytesIO(); t = tarfile.open(fileobj=o, mode="w")
        def add(n, b, mode=0o755): i = tarfile.TarInfo(n); i.size, i.mode = len(b), mode; t.addfile(i, io.BytesIO(b))
        add("bin/busybox", self.box); add("version", version.encode()); add("pad", os.urandom(pad))
        for c in ["sh", "httpd", "cat", "sleep", "test", "echo", "wget", "ls", "touch"]: i = tarfile.TarInfo("bin/" + c); i.type, i.linkname = tarfile.SYMTYPE, "busybox"; t.addfile(i)
        t.close(); raw = o.getvalue(); z = gzip.compress(raw, 1)
        c = json.dumps({"architecture": "amd64", "os": "linux", "config": {"Env": ["PATH=/bin"], "Cmd": ["sleep", "100000"]}, "rootfs": {"type": "layers", "diff_ids": ["sha256:" + hashlib.sha256(raw).hexdigest()]}}).encode()
        m = json.dumps({"schemaVersion": 2, "mediaType": "application/vnd.docker.distribution.manifest.v2+json", "config": {"mediaType": "application/vnd.docker.container.image.v1+json", "size": len(c), "digest": self.put(c)}, "layers": [{"mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip", "size": len(z), "digest": self.put(z)}]}).encode()
        self.tags[name + ":latest"] = self.put(m)


def docker(cuts=8, new=False):
    """Containers: made, changed, updated and grouped, and never without their files."""
    p = PC("03", "docker", [("DRIVEA", 2500), ("DRIVEB", 2500)]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); b = Browser(p); pw = "long enough"
    b("POST", "/auth/setup", {"name": "anna", "password": pw})
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar"); must(p.do("array import --from /run/config")); must(p.do("array start")); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs")); must(p.do("pool create tank --disk DRIVEB --erase DRIVEB --fs zfs"))
    reg = Images(p); reg.make("web", "one"); tunnel = lambda: v(f"systemctl is-active reg || systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}; sleep 1"); tunnel()
    print(b("PUT", "/shares/Films", {"name": "Films", "placement": {"primary": "array"}})[0], b("PUT", "/shares/appdata", {"name": "appdata", "placement": {"primary": "pool:cache"}})[0])

    def sign():
        nonlocal b
        for _ in range(60):
            b = Browser(p); s, r = b("POST", "/auth/login", {"name": "anna", "password": pw})
            if s == 200: return
            time.sleep(1)
    def look(test=lambda d: True, seconds=120):
        for _ in range(seconds):
            s, d = b("GET", "/docker")
            if s == 401: sign()
            if s == 200 and test(d): return d
            time.sleep(1)
        print("not as expected:", json.dumps(d)[:3000], v("journalctl -b -u arknas-manager -u arknas-docker -o cat | tail -15")); return d
    of = lambda d, n: next((a for a in d["apps"] if a["name"] == n), {"state": "gone"})
    runs = lambda *ns: lambda d: all(of(d, n)["state"] == "running" for n in ns)
    def done(r, seconds=180):
        s, x = r
        if s != 200: return f"{s} {x}"
        if not x.get("task"): return ""
        for _ in range(seconds):
            s, t = b("GET", "/tasks/" + x["task"]["id"])
            if s == 200 and t["state"] not in ("waiting", "running"): return t.get("error", "") if t["state"] != "cancelled" else "cancelled"
            time.sleep(.5)
        return "it takes too long"
    get = lambda port=8081: v(f"curl -s -m 5 http://localhost:{port}/version")
    s, r = b("PUT", "/docker/settings", {"enabled": True}); check(s == 409, f"without a pool it can't be switched on {s} {r}")
    s, r = b("PUT", "/docker/settings", {"enabled": True, "pool": "cache", "networks": [{"name": "proxy", "driver": "bridge", "subnet": "172.30.0.0/24"}, {"name": "lan", "driver": "macvlan", "parent": v("ls /sys/class/net | grep ^e | head -1"), "subnet": "192.168.77.0/24", "gateway": "192.168.77.1"}]}); d = look(lambda d: d["state"] == "running"); nets = v("docker network ls --format '{{.Name}} {{.Driver}}'")
    check(s == 200 and d["state"] == "running" and "proxy bridge" in nets and "lan macvlan" in nets, f"Docker runs, with its networks {s} {d['state']} {d.get('why')} " + v("docker info --format '{{.Driver}} {{.DockerRootDir}} {{.DefaultRuntime}}'"))
    # Each container notes if it ever begins without the file that has to be in its folder.
    web = {"name": "web", "image": "127.0.0.1:5000/web:latest", "network": "bridge", "restart": "crash", "start": True, "order": 2, "web": "http://[IP]:[PORT:80]/", "ports": [{"outside": 8081, "inside": 80, "protocol": "tcp"}], "folders": [{"outside": "/mnt/user/appdata/web", "inside": "/config"}, {"outside": "/mnt/user/Films", "inside": "/films", "read_only": True}],
           "variables": [{"name": "PASS", "value": "very secret", "secret": True}], "command": "sh -c '[ -e /config/mark ] || echo new >> /config/empty; touch /config/mark; echo hello; exec httpd -f -p 80 -h /'"}
    if not new:
        r = done(b("PUT", "/docker/apps", {"app": web})); d = look(runs("web")); check(not r and get() == "one" and of(d, "web")["page"] == "http://127.0.0.1:8081/", f"an app is made and runs {r} {of(d, 'web')}")
        r = v("stat -c '%u:%g %a' /mnt/cache/appdata/web; grep -c TZ= /dev/null; docker exec web sh -c 'echo $TZ'"); check(r.startswith("99:100 777") and "Etc/UTC" in r, "its folder belongs to everybody, as on Unraid, and it knows the time zone " + r)
        s, r = b("GET", "/docker/apps/web"); check(s == 200 and "very secret" not in json.dumps(r) and r["app"]["variables"][0]["value"], "secret values aren't shown")
        s, r = b("GET", "/docker/apps/web/log?lines=5"); check(s == 200 and "hello" in r, f"its log {s} {r!r}"); s, r = b("GET", "/docker/apps/web/use"); check(s == 200 and r["memory_bytes"] > 0, f"what it uses {s} {r}")
        # a port that a program holds without waiting at it: the server lets it be chosen, Docker can't take it
        v("nohup python3 -c \"import socket, time; s = socket.socket(); s.bind(('0.0.0.0', 2222)); time.sleep(600)\" >/dev/null 2>&1 & echo $! > /run/hold.pid; sleep 1")
        r["x"] = 0; app = b("GET", "/docker/apps/web")[1]["app"]; app["ports"][0]["outside"] = 2222; r = done(b("PUT", "/docker/apps", {"app": app, "was": "web"})); v("kill $(cat /run/hold.pid)"); check("the old one is used" in r and get() == "one", "a change with which it doesn't start leaves the old one running: " + r[:200])
        app["ports"][0]["outside"] = 8082; app["name"] = "site"; r = done(b("PUT", "/docker/apps", {"app": app, "was": "web"})); check(not r and get(8082) == "one" and v("docker exec site sh -c 'echo $PASS'") == "very secret" and v("docker ps -a --format '{{.Names}}'") == "site", f"another name and port, and the secret is kept {r}")
        reg.make("web", "two", 3000000); r = done(b("POST", "/docker/updates")); d = look(lambda d: of(d, "site").get("update")); check(of(d, "site")["update"], f"it's noticed that there is a newer image {r}")
        r = done(b("POST", "/docker/apps/site/update")); d = look(runs("site")); check(not r and get(8082) == "two" and not of(d, "site")["update"] and len(b("GET", "/docker/images")[1]) == 1, f"updated, and the old image is gone {r}")
    else: web["name"], web["ports"][0]["outside"] = "site", 8082; check(not done(b("PUT", "/docker/apps", {"app": web})), "an app to go on with"); reg.make("web", "two"); done(b("POST", "/docker/apps/site/update"))
    two = {"name": "two", "image": "127.0.0.1:5000/web:latest", "network": "proxy", "address": "172.30.0.50", "restart": "always", "start": True, "order": 1, "folders": [{"outside": "/mnt/cache/appdata/two", "inside": "/config"}], "command": "sh -c '[ -e /config/mark ] || echo new >> /config/empty; touch /config/mark; exec httpd -f -p 80 -h /'"}
    r = done(b("PUT", "/docker/apps", {"app": two})); check(not r and v("curl -s -m 5 http://172.30.0.50/version") == "two", f"one with a fixed address in its own network {r}")
    if not new:
        v("docker exec two sh -c 'busybox killall httpd'"); time.sleep(2); d = look(runs("two")); check(of(d, "two")["state"] == "running", "after a crash it starts again")
        v("docker stop site"); time.sleep(8); check(of(look(), "site")["state"] == "stopped", "one that somebody stopped stays stopped"); r = done(b("POST", "/docker/apps/site/start")); check(not r and get(8082) == "two", f"and starts when it's asked to {r}")

        # Storage goes away.
        must(p.do("array stop")); d = look(lambda d: of(d, "site")["state"] == "waiting"); check(of(d, "site")["state"] == "waiting" and of(d, "two")["state"] == "running", f"without the array, only the app that uses it ends: {of(d, 'site').get('why')}")
        r = v("docker start site; docker run --rm -v /mnt/user/Films:/x 127.0.0.1:5000/web ls /x; docker run --rm -v /mnt/disk1/x:/x 127.0.0.1:5000/web ls /x"); check(r.count("rror") >= 3 and "site" not in v("docker ps --format '{{.Names}}'"), "and Docker's own program can't start it either: " + r[:700])
        must(p.do("array start")); d = look(runs("site", "two")); check(runs("site")(d) and get(8082) == "two", "with the array it's back")
        r = p.do("pool close cache"); d = look(lambda d: d["state"] == "waiting"); check(not r and d["state"] == "waiting" and "no" in v("mountpoint -q /mnt/cache || echo no"), f"a pool with Docker on it can be closed {r} {d['state']} {d.get('why')}")
        must(p.do("pool open cache")); d = look(runs("site", "two")); check(runs("site", "two")(d), "and everything comes back with it")

    # Groups.
    if new != "cuts":
        f = "services:\n  a:\n    image: 127.0.0.1:5000/web\n    restart: always\n    command: httpd -f -p 80\n    ports: ['8090:80']\n    environment: {X: '${WORD}'}\n    volumes: ['/mnt/user/appdata/group:/config']\n  b:\n    image: 127.0.0.1:5000/web\n"
        s, r = b("PUT", "/docker/stacks/group", {"compose": f.replace("/mnt/user/appdata/group", "./data")}); check(s == 409 and "/mnt" in r["error"], f"a folder that would be with the settings is refused {s} {r}")
        s, r = b("PUT", "/docker/stacks/group", {"compose": "services: ["}); check(s == 409, f"a broken file too {s} {str(r)[:200]}")
        r = done(b("PUT", "/docker/stacks/group", {"compose": f, "env": "WORD=there\n", "start": True})); d = look(lambda d: d["stacks"] and d["stacks"][0]["state"] == "running"); check(not r and get(8090) == "two" and v("docker exec group-a-1 sh -c 'echo $X'") == "there", f"a group runs {r} {d['stacks']}")
        r = done(b("POST", "/docker/stacks/group/stop")); time.sleep(5); check(not r and look()["stacks"][0]["state"] == "stopped", f"stopped {r}"); r = done(b("POST", "/docker/stacks/group/start")); check(not r and look()["stacks"][0]["state"] == "running", f"and started again {r}")
        xml = open("/src/test/os/template.xml").read() if os.path.exists("/src/test/os/template.xml") else "<Container version='2'><Name>Tool</Name><Repository>127.0.0.1:5000/web</Repository><Network>bridge</Network><Config Name='P' Target='80' Mode='tcp' Type='Port'>8095</Config><Config Name='C' Target='/config' Mode='rw' Type='Path'>/mnt/user/appdata/t</Config><PostArgs>httpd -f -p 80 -h /</PostArgs></Container>"
        s, r = b("POST", "/docker/template", {"xml": xml}); q = done(b("PUT", "/docker/apps", {"app": r["app"]})); check(s == 200 and not q and get(8095) == "two", f"a template from Unraid becomes an app {s} {r['notes']} {q}"); r = b("DELETE", "/docker/apps/Tool"); check(r[0] == 200 and of(look(), "Tool")["state"] == "gone" and v("ls -d /mnt/user/appdata/t"), "it's removed, and its folder stays")

        # One that Docker starts by itself runs already when ArkNAS looks for ports left from a power cut.
        v("docker run -d --name own --restart unless-stopped -p 8097:80 127.0.0.1:5000/web httpd -f -p 80 -h /"); once = lambda: (v("journalctl -b -u arknas-docker -o cat | grep -c '^Started '"), v("docker inspect -f '{{.State.Running}} {{.RestartCount}}' own"), get(8097))
        # Restarts and power cuts. Everything comes back, and nothing begins without its files.
        b("POST", "/system/restart"); time.sleep(15); p.v.up(); tunnel(); d = look(lambda d: runs("site", "two")(d) and d["stacks"][0]["state"] == "running"); r = v("docker inspect -f '{{.State.StartedAt}}' two site"); check(runs("site", "two")(d) and r == "\n".join(sorted(r.split("\n"))) and d["stacks"][0]["state"] == "running", f"after a restart all run again, in their order {r} {d['stacks']}")
        r = once(); check(r == ("1", "true 0", "two"), f"Docker started once, with a container that it starts by itself {r}"); v("docker rm -f own")
    reg.make("web", "calm", 8000000); t = time.time(); r = done(b("POST", "/docker/apps/site/update")); check(not r and get(8082) == "calm", f"an update without a power cut, in {time.time() - t:.1f} s {r} {get(8082)}")
    bad, seen = "", []
    for i in range(cuts):
        reg.make("web", f"v{i}", 8000000); said = b("POST", "/docker/apps/site/update"); t = random.uniform(6, 16) if i % 4 else 0.6; time.sleep(t); v("sync") if i % 2 else None; p.v.kill(); p.on(); tunnel(); d = look(runs("site", "two"), 180)
        names, ver = v("docker ps -a --format '{{.Names}}'").split("\n"), get(8082); seen.append((round(t, 1), ver, said[0] if said[0] == 200 else said))
        if not (runs("site", "two")(d) and sorted(n for n in names if "group" not in n) == ["site", "two"] and ver in (f"v{i}", "two", "calm", *[f"v{j}" for j in range(i)])): bad = f"{i}: {t} {names} {ver} {[(a['name'], a['state'], a.get('why')) for a in d['apps']]}"; print(v("docker network inspect bridge; docker ps -a --format '{{.Names}} {{.ID}} {{.Status}} {{.Ports}}'; ss -ltnp | grep 8082; journalctl -b -u arknas-docker --no-pager | grep -iE 'sandbox|endpoint|8082|cleanup|restor' | tail -40", 60)); break
    check(not bad and "v" in str(seen), f"power cuts while an app is replaced {bad} {seen}")
    r = v("cat /mnt/cache/appdata/web/empty /mnt/cache/appdata/two/empty"); check(r == "new\nnew", f"no container ever began without its files: {r!r}")
    if not new:
        s, r = b("PUT", "/docker/settings", {"pool": "tank"}); d = look(runs("site", "two"), 240); check(s == 200 and runs("site", "two")(d) and "zfs" in v("docker info --format '{{.Driver}}'") and "new\nnew" == v("cat /mnt/cache/appdata/web/empty /mnt/cache/appdata/two/empty"), f"Docker moves to a ZFS pool, and the apps are made there anew {s} {d['state']} {d.get('why')}")
        must(p.do("pool close tank")); check(True, "which can be closed"); must(p.do("pool open tank")); d = look(runs("site", "two")); check(runs("site", "two")(d), "and opened")
        s, r = b("PUT", "/docker/settings", {"enabled": False}); d = look(lambda d: d["state"] == "off"); check(d["state"] == "off" and "inactive" in v("systemctl is-active arknas-docker"), "switched off"); r = v("arknas diagnostics | grep -c 'very secret'"); check(r == "0", "no secrets in the report " + r)
    p.v.off()


def nets():
    """The network: a good change stays once it's confirmed, a bad one is undone by itself. All of it is seen from outside."""
    class Two(PC): cards = 2
    p = Two("03", "network"); p.on(); v = lambda c, t=60: p.v.ssh(c, timeout=t); b = Browser(p); pw = "long enough"
    b("POST", "/auth/setup", {"name": "anna", "password": pw})
    there = lambda: Browser(p)("GET", "/auth", wait=4)[0] == 200
    def until(yes, seconds):
        t = time.time()
        while time.time() - t < seconds:
            if there() == yes: return round(time.time() - t)
            time.sleep(1)
        return None
    def sign():
        nonlocal b
        for _ in range(60):
            b = Browser(p); s, r = b("POST", "/auth/login", {"name": "anna", "password": pw}, wait=5)
            if s == 200: return
            time.sleep(1)
    at = lambda ip, gw="": {"ipv4": "static", "ipv4_address": ip, **({"ipv4_gateway": gw} if gw else {}), "ipv6": "none"}
    none = {"ipv4": "none", "ipv6": "none"}
    net = lambda links, **k: {"links": links, "dns": [], "search": [], "routes": [], **k}
    s, n = b("GET", "/network"); c = [x["mac"] for x in n["cards"]]; check(s == 200 and c == ["52:54:00:aa:00:00", "52:54:00:aa:00:01"] and "10.0.2.15" in n["addresses"] and not n["config"]["links"], f"two cards, and the router's address {s} {n}")
    wrong = net([{"cards": c[:1], "bridge": True, "vlans": [], "address": at("10.9.9.9/24", "10.9.9.1")}, {"cards": c[1:], "bridge": False, "vlans": [], "address": none}])
    s, r = b("PUT", "/network", net([{"cards": c, "bridge": False, "vlans": [], "address": none}])); check(s == 409, f"a network that can't work is refused {s} {r}")
    s, r = b("PUT", "/network", wrong); off = until(False, 30); back = until(True, 180); sign(); s2, n = b("GET", "/network"); check(s == 200 and off is not None and back is not None and 60 < back < 150 and not n["trying"] and not n["config"]["links"], f"a wrong address cuts the server off after {off} s, and {back} s later it's back by itself {s} {r if s != 200 else ''}")
    left = v("ls /sys/class/net /run/systemd/network; ls /etc/arknas/network.toml 2>&1"); check("br0" not in left and "arknas-" not in left and "No such file" in left, "nothing is left of it " + left.replace("\n", " "))
    v("systemd-run --on-active=30 systemctl kill -s KILL arknas-manager"); b("PUT", "/network", wrong); off = until(False, 30); back = until(True, 180); check(off is not None and back is not None, f"also if the service crashes meanwhile, after {back} s"); sign()
    b("PUT", "/network", wrong); off = until(False, 30); p.v.kill(); p.on(); check(off is not None and there(), "also after a power cut"); sign()
    s, r = b("PUT", "/network", wrong); time.sleep(1); check(s == 200, "and once more"); until(False, 30); until(True, 180); sign()

    good = net([{"cards": c, "bond": "active-backup", "bridge": True, "mtu": 1400, "address": at("10.0.2.15/24", "10.0.2.2"), "vlans": [{"id": 5, "bridge": True, "address": at("10.5.0.1/24")}, {"id": 6, "bridge": False, "address": none}]}], dns=["10.0.2.3"], search=["home.arpa"], routes=[{"to": "10.8.0.0/24", "via": "10.0.2.9"}])
    s, r = b("PUT", "/network", good); time.sleep(8); on = until(True, 40); s2, r2 = Browser(p)("POST", "/network/keep", {"key": "0" * 32}); check(s == 200 and on is not None and s2 == 409, f"two cards as one, with a bridge and VLANs {s} {r if s != 200 else ''}; another key doesn't confirm it {s2}")
    s, r = Browser(p)("POST", "/network/keep", {"key": r.get("key", "")}); check(s == 200, f"it's confirmed with its key, without signing in {s} {r}")
    def right():
        x = v("ip -o -4 addr show br0; ip -o -4 addr show br0.5; ip route; cat /proc/net/bonding/bond0; ls /sys/class/net/br0/brif /sys/class/net/br0.5/brif; resolvectl dns; resolvectl domain; cat /sys/class/net/bond0/mtu; ls -d /sys/class/net/lan0.6")
        return all(w in x for w in ("10.0.2.15/24", "10.5.0.1/24", "default via 10.0.2.2 dev br0", "10.8.0.0/24 via 10.0.2.9 dev br0", "active-backup", "lan0.5", "10.0.2.3", "home.arpa", "1400", "net/lan0.6")) and x.count("Slave Interface") == 2, x
    ok, x = right(); check(ok, "all is as it was said " + ("" if ok else x)); time.sleep(130); check(there(), "and it isn't undone")
    r = v("ip tuntap add vnet9 mode tap && ip link set vnet9 master br0 up; sleep 5; readlink /sys/class/net/vnet9/master; ip link del vnet9"); check(r.endswith("br0"), "a machine's card stays in the bridge " + r)
    for i in (0, 1):
        p.v.qmp("set_link", name=f"nic{i}", up=False); time.sleep(4); on = until(True, 30); p.v.qmp("set_link", name=f"nic{i}", up=True); check(on is not None, f"card {i} loses its cable, and the server can still be reached after {on} s"); time.sleep(5)
    p.v.kill(); p.on(); ok, x = right(); check(there() and ok, "after a power cut it's all there " + ("" if ok else x)); check(not v("systemctl --failed --no-legend"), "nothing has failed")
    sign(); b("PUT", "/network", wrong); off = until(False, 30); back = until(True, 180); time.sleep(5); ok, x = right(); check(off is not None and back is not None and ok, f"a wrong change of it is undone too, after {back} s " + ("" if ok else x))
    sign(); s, r = b("PUT", "/network", net([])); time.sleep(8); on = until(True, 60); s, r = Browser(p)("POST", "/network/keep", {"key": r.get("key", "")}); x = v("ls /sys/class/net"); check(on is not None and s == 200 and "br0" not in x and "lan0" not in x and "bond0" not in x, f"back to automatic {s} {r} " + x.replace("\n", " "))
    v("echo '[[[' > /etc/arknas/network.toml; sleep 15; sync; systemctl reboot"); time.sleep(10); p.v.up(600); check(there() and "can't be used" in v("journalctl -b -u arknas-apply -o cat"), "with broken settings every card asks the router"); p.v.off()


def notices():
    """People are told once about what isn't in order, by the ways they set up; the log can be read, and the report has no names."""
    p = PC("03", "notices", [("DRIVEA", 8000)]); p.on(); v = lambda c, t=60: p.v.ssh(c, timeout=t); b = Browser(p)
    b("POST", "/auth/setup", {"name": "annabella", "password": "long enough"})
    must(p.do("pool create fastpool --disk DRIVEA --erase DRIVEA --fs xfs")); b("PUT", "/shares/HolidayFilms", {"name": "HolidayFilms", "placement": {"primary": "pool:fastpool"}})
    # A service that takes messages, and can be away.
    to = "http://10.0.2.2:" + str(p.v.port + 300)
    got = []; import http.server, threading
    class H(http.server.BaseHTTPRequestHandler):
        def do_POST(s): got.append((json.loads(s.rfile.read(int(s.headers["Content-Length"]))), s.headers["Authorization"])); s.send_response(200); s.end_headers()
        def log_message(s, *a): pass
    def serve():
        h = http.server.HTTPServer(("127.0.0.1", p.v.port + 300), H); threading.Thread(target=h.serve_forever, daemon=True).start(); return h
    h = serve(); way = {"name": "hook", "kind": "webhook", "on": True, "level": "warning", "url": to + "/x", "secret": "tok123"}
    s, r = b("POST", "/notices/test", way); check(s == 200 and got and got[0][1] == "Bearer tok123" and got[0][0]["title"] == "this is a test", f"a test message arrives {s} {r} {got}"); got.clear()
    s, r = b("PUT", "/notices/settings", {"ways": [way], "tell_solved": True}); check(s == 200 and "secret" not in r["ways"][0] and r["ways"][0]["has_secret"], f"the way is saved, and its token isn't shown {s} {r}")
    s, r = b("POST", "/notices/test", {**way, "secret": "", "url": "http://10.0.2.2:1/"}); check(s == 409 and "again" in r["error"], f"it isn't sent to another address {r}")
    def wait(test, seconds=300):
        for _ in range(seconds // 3):
            s, n = b("GET", "/notices")
            if s == 200 and test(n): return n
            time.sleep(3)
        print("not as expected:", n, got, v("journalctl -b -u arknas-manager -o cat | tail -20")); return n
    n = wait(lambda n: False, 150); check(not [x for x in n["notices"] if x["lasts"] and x["level"] != "note"], f"a healthy server has nothing to say {n}")
    v("systemd-run --unit=broken-thing false; fallocate -l 7600M /mnt/fastpool/big"); n = wait(lambda n: len([x for x in n["notices"] if x["lasts"]]) >= 2 and len(got) >= 2); t = " | ".join(x["title"] for x in n["notices"])
    check("broken-thing" in t and "fastpool" in t and len(got) == 2, f"a failed service and a full pool are told, once each: {t} {[g[0]['title'] for g in got]}")
    h.shutdown(); h.server_close(); v("systemctl reset-failed broken-thing"); n = wait(lambda n: n["faults"]); check(n["faults"] and n["faults"][0]["waiting"] >= 1, f"a way that doesn't work is shown {n['faults']}"); v("systemctl kill -s KILL arknas-manager"); time.sleep(3); h = serve(); v("rm /mnt/fastpool/big")
    n = wait(lambda n: len(got) >= 4 and not n["faults"]); check(sorted(g[0]["over"] for g in got) == [False, False, True, True] and all(not x["lasts"] or x["level"] == "note" for x in n["notices"]), f"and what was waiting arrives later, also after a crash of the service {[(g[0]['title'], g[0]['over']) for g in got]} still: {[x['title'] for x in n['notices'] if x['lasts']]} {n['faults']}")
    c = Browser(p); [c("POST", "/auth/login", {"name": "annabella", "password": "wrong"}) for _ in range(12)]; n = wait(lambda n: any("sign in" in x["title"] for x in n["notices"])); check(any("sign in" in x["title"] for x in n["notices"]), "somebody who guesses passwords is noticed")

    s, r = b("GET", "/logs?of=storage&lines=50"); check(s == 200 and r and all(x["from"].startswith(("arknas", "systemd")) for x in r), f"the log of one part {s} {r[-1:]}"); s, r = b("GET", "/logs?find=NOTICE%20(&lines=5"); check(s == 200 and r and all("notice (" in x["text"] for x in r), f"looking for a text {s} {r}")
    s, r = b("GET", "/logs?of=--help"); check(s == 400 or s == 409, f"nothing else can be asked for {s} {r}"); check("volatile" in v("systemd-analyze cat-config systemd/journald.conf | grep ^Storage"), "the log stays in memory, with a limit")
    b("PUT", "/system/name", {"name": "attic-nas"}); s, r = b("GET", "/system/report"); low = r.lower() if isinstance(r, str) else ""; serial = v("cat /sys/class/net/e*/address").split()[0]; bad = [w for w in ("annabella", "holidayfilms", "fastpool", "drivea", "10.0.2.", "tok123", serial, "attic-nas") if w in low]
    check(s == 200 and "notices:" in low and "log:" in low and not bad, f"the report has no names {s} {bad} {len(low)}"); print(low[:6000]); p.v.off()


def rfb(b, path, origin=None):
    """The first bytes of a machine's screen, as a browser gets them."""
    import base64, socket, ssl
    c = ssl.create_default_context(); c.check_hostname = False; c.verify_mode = ssl.CERT_NONE; host = b.at[8:]; h, p = host.split(":")
    s = c.wrap_socket(socket.create_connection((h, int(p)), 10)); cookie = "; ".join(f"{k.name}={k.value}" for k in b.jar)
    s.sendall(f"GET /api/v1{path} HTTP/1.1\r\nHost: {host}\r\nOrigin: {origin or b.at}\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: {base64.b64encode(os.urandom(16)).decode()}\r\nSec-WebSocket-Protocol: binary\r\nCookie: {cookie}\r\n\r\n".encode())
    s.settimeout(10); r = b""
    try:
        while b"RFB 003" not in r and (x := s.recv(4096)): r += x
    except OSError: pass
    s.close(); return r


def vms(cuts=4, rest=False):
    """Virtual machines: made, changed, shown, ended properly, and never without their disks. The machine runs ArkNAS itself."""
    class Big(PC): mem = 6144
    p = Big("03", "vms", [("DRIVEA", 12000)]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); b = Browser(p); pw = "long enough"
    b("POST", "/auth/setup", {"name": "anna", "password": pw})
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar"); must(p.do("array import --from /run/config")); must(p.do("array start")); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs xfs"))
    print(b("PUT", "/shares/domains", {"name": "domains", "placement": {"primary": "pool:cache"}})[0], b("PUT", "/shares/Films", {"name": "Films", "placement": {"primary": "array"}})[0])

    def sign():
        nonlocal b
        for _ in range(60):
            b = Browser(p); s, r = b("POST", "/auth/login", {"name": "anna", "password": pw})
            if s == 200: return
            time.sleep(1)
    def look(test=lambda d: True, seconds=120):
        d = {}
        for _ in range(seconds):
            s, d = b("GET", "/vms")
            if s == 401: sign()
            if s == 200 and test(d): return d
            time.sleep(1)
        print("not as expected:", json.dumps(d)[:3000], v("journalctl -b -u arknas-manager -u arknas-vms -o cat | tail -15")); return d
    of = lambda d, n: next((m for m in d.get("machines", []) if m["name"] == n), {"state": "gone"})
    state = lambda n, *st: lambda d: of(d, n)["state"] in st
    def alive(seconds=600):  # on GitHub it runs three levels deep
        """The system in the machine answers on the network."""
        for _ in range(seconds // 3):
            r = v("for i in $(ip neigh show dev virbr0 | cut -d' ' -f1 | grep 192); do curl -sk -m 2 https://$i/api/v1/auth; done")
            if '"server"' in r: return True
            time.sleep(3)
        return False
    s, r = b("PUT", "/vms/settings", {"enabled": True}); check(s == 409, f"without a pool they can't be switched on {s} {r}")
    s, r = b("PUT", "/vms/settings", {"enabled": True, "pool": "cache", "stop_seconds": 180}); d = look(lambda d: d["state"] == "running"); check(s == 200 and d["state"] == "running" and "192.168.122.1/" in v("ip -4 addr show virbr0"), f"the service runs, with the server's own network {s} {d['state']} {d.get('why')}")
    v("mkdir -p /mnt/user/domains/ark; S=/dev/$(lsblk -ndo NAME,SERIAL,SIZE,TRAN | grep usb | cut -d' ' -f1 | head -1); dd if=$S of=/mnt/user/domains/ark/disk1.img bs=4M conv=sparse; chown 99:100 /mnt/user/domains/ark/disk1.img", 600); print(v("ls -las /mnt/user/domains/ark"))
    s, m = b("GET", "/vms/new?os=linux"); m.update(name="ark", memory_mb=1536, start=True, folders=[{"outside": "/mnt/user/Films", "tag": "films", "fast": True}]); m["disks"][0].update(file="/mnt/user/domains/ark/disk1.img", bus="usb"); m["disks"][0].pop("new_gb")
    s, r = b("PUT", "/vms/machines", m); check(s == 200 and r["machine"]["id"] and r["machine"]["networks"][0]["mac"], f"a machine with a disk that is there {s} {r if s != 200 else ''}"); m = r["machine"]; me = "/vms/machines/" + m["id"]
    if rest: b("POST", me + "/start"); look(state("ark", "running"))
    else:
        s, r = b("POST", me + "/start"); d = look(state("ark", "running")); check(s == 200 and alive(), f"it starts, and its system answers {s} {r}")
        s, r = b("GET", me + "/use"); check(s == 200 and r["memory_bytes"] > 1 << 26 and r["read_bytes"] > 0, f"what it uses {s} {r}")
        r = rfb(b, me + "/screen"); check(b"RFB 003" in r, f"its screen {r[-60:]}"); r = rfb(b, me + "/screen", "https://elsewhere.example"); check(b" 403 " in r, f"which other pages can't open {r[:40]}")
        m["memory_mb"] = 1280; s, r = b("PUT", "/vms/machines", m); check(s == 200 and of(look(), "ark")["changed"], f"its memory is changed while it runs, for its next start {s}")
        v("rm -f /var/log/libvirt/qemu/x"); t = time.time(); s, r = b("POST", me + "/stop"); d = look(state("ark", "stopped")); log = v("grep -a 'shutting down' /var/log/libvirt/qemu/ark.log | tail -1"); check(s == 200 and of(d, "ark")["state"] == "stopped" and "reason=shutdown" in log, f"it shuts down properly, in {time.time() - t:.0f} s {log}")
        check(v("stat -c '%u:%g' /mnt/user/domains/ark/disk1.img") == "99:100", "its disk belongs to the share again " + v("stat -c '%u:%g %a' /mnt/user/domains/ark/disk1.img")); time.sleep(8); check(of(look(), "ark")["state"] == "stopped", "and it stays off")
        b("POST", me + "/start"); look(state("ark", "running")); check("1310720" in v("virsh dumpxml ark | grep '<memory'") and alive(), "it starts with the other memory")
        r = p.do("array stop"); d = look(state("ark", "waiting")); check(not r and of(d, "ark")["state"] == "waiting", f"it ends when the array does, because it uses a folder there: {r} {of(d, 'ark').get('why')}"); must(p.do("array start")); d = look(state("ark", "running")); check(of(d, "ark")["state"] == "running" and alive(), "and is back with it")
        r = p.do("pool close cache"); log = v("grep -a 'shutting down' /var/log/libvirt/qemu/ark.log | tail -1"); d = look(lambda d: d["state"] == "waiting"); check(not r and "reason=shutdown" in log and "no" in v("mountpoint -q /mnt/cache || echo no"), f"a pool can be closed, and the machine is shut down first {r} {log}")
        must(p.do("pool open cache")); d = look(state("ark", "running")); check(of(d, "ark")["state"] == "running", "and it starts again with the pool")

    # One as Windows wants it.
    s, w = b("GET", "/vms/new?os=windows"); w.update(name="Win 11 (test)", memory_mb=512); w["disks"][0].update(file="/mnt/user/domains/win/disk1.img", new_gb=5); s, r = b("PUT", "/vms/machines", w); check(s == 200, f"a machine with Secure Boot, a security chip and a new disk {s} {r if s != 200 else ''}"); w = r["machine"]; him = "/vms/machines/" + w["id"]
    s, r = b("POST", him + "/start"); time.sleep(5); d = look(state(w["name"], "running")); x = v(f"ls /mnt/cache/.arknas-vms/nvram /mnt/cache/.arknas-vms/tpm/{w['id']}; stat -c %s /mnt/user/domains/win/disk1.img"); check(s == 200 and "secure.fd" in x and "tpm2" in x and str(5 << 30) in x, f"it starts, and its chip and settings are on the pool {s} {r} {x}")
    s, r = b("PUT", "/vms/machines", {**w, "name": "ark"}); check(s == 409, f"a name can't be used twice {r}"); s, r = b("PUT", "/vms/text", {"id": w["id"], "text": b("GET", him)[1]["text"].replace("<acpi/>", "<nonsense/>")}); check(s == 409, f"a wrong description is refused {str(r)[:200]}")
    s, r = b("DELETE", him + "?disks=1"); check(s == 409, f"one that runs can't be removed {r}"); b("POST", him + "/end"); look(state(w["name"], "stopped")); s, r = b("DELETE", him + "?disks=1"); check(s == 200 and not r["files"] and not v(f"ls -d /mnt/user/domains/win /mnt/cache/.arknas-vms/tpm/{w['id']} 2>/dev/null"), f"removed with its disk {s} {r}")
    s, r = b("GET", "/vms/devices"); check(s == 200 and any("disks" in d.get("busy", "") for d in r) and any("network" in d.get("busy", "") for d in r), f"the server's devices {[(d['name'], d.get('busy', '')[:40]) for d in r]}")

    # The card that many machines from Unraid have.
    s, q = b("GET", "/vms/new?os=linux"); q.update(name="old", memory_mb=256, video="qxl", firmware="bios", disks=[]); s, r = b("PUT", "/vms/machines", q); s2, r2 = b("POST", "/vms/machines/" + r["machine"]["id"] + "/start") if s == 200 else (0, r); check(s2 == 200, f"one with a qxl card {s} {s2} {r2}"); b("POST", "/vms/machines/" + r["machine"]["id"] + "/end") if s == 200 else None; look(state("old", "stopped"))

    # Restarts and power cuts.
    t = time.time(); b("POST", "/system/restart"); time.sleep(10); p.v.up(600); d = look(state("ark", "running")); check(of(d, "ark")["state"] == "running" and alive(), f"after a restart of the server it starts by itself, after {time.time() - t:.0f} s")
    bad = ""
    for i in range(cuts):
        time.sleep(random.uniform(0, 25)); p.v.kill(); p.on(); d = look(state("ark", "running"), 180)
        if of(d, "ark")["state"] != "running" or not alive(): bad = f"{i} {d}"; break
    check(not bad, f"and after {cuts} power cuts {bad}"); s, r = b("PUT", "/vms/settings", {"enabled": False}); d = look(lambda d: d["state"] == "off"); check(d["state"] == "off" and not v("pgrep qemu-system"), "switched off"); check(not v("systemctl --failed --no-legend"), "nothing has failed " + v("systemctl --failed --no-legend")); p.v.off()


def browse():
    """Which disks are asked when somebody looks through shares: counted by the kernel, for a share on all disks."""
    p = PC("03", "browse"); p.on(); v = lambda c, t=300: p.v.ssh(c, timeout=t)
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar")
    must(p.do("settings set --check off --scrub never --trim never --sleep never")); must(p.do("array import --from /run/config")); must(p.do("array start"))
    names = [s["name"].replace(" ", "") for s in p.look()["slots"] if s.get("mounted")]; must(p.do("share set Films --primary array --secondary none --mover off"))
    # 60 folders with 5 files each, spread over the disks, as after years of use.
    v("\n".join(f"mkdir -p /mnt/{n}/Films/F{i:02d}; for x in 1 2 3 4 5; do echo {i} > /mnt/{n}/Films/F{i:02d}/$x.mkv; done" for i in range(60) for n in [names[i % len(names)]]))
    must(p.do("array stop")); must(p.do("array start")); time.sleep(100)  # nothing is in memory now, and XFS has ended its log
    real = dict(reversed(l.split()) for l in v("lsblk -dno NAME,SERIAL").splitlines() if "T03S" in l); at = {n: real[f"T03S0{n[4:]}"] for n in names}
    count = lambda: {n: sum(map(int, v(f"awk '{{print $1, $5}}' /sys/block/{d}/stat").split())) for n, d in at.items()}; print(at, count())
    wrote = lambda: {n: int(v(f"awk '{{print $5}}' /sys/block/{d}/stat")) for n, d in at.items()}
    def asked(what, cmd):
        v("sync"); time.sleep(6); a = count(); time.sleep(6); q = count(); w = wrote(); r = v(cmd); time.sleep(6); b = count(); z = wrote()
        d = {n: b[n] - q[n] for n in names}; print(f"{what}: {d}, of that written {({n: z[n] - w[n] for n in names})}, before that at rest {({n: q[n] - a[n] for n in names})}: {r[:80]!r}"); return d
    d = asked("the first look at a share", "ls -l /mnt/user/Films | wc -l"); check(any(d.values()), "the first look reads the disks")
    d = asked("a second look", "ls -l /mnt/user/Films | wc -l"); check(not any(d.values()), f"a second look asks no disk {d}")
    one = names[7 % len(names)]
    d = asked(f"the first look into a folder that is only on {one}", "ls -l /mnt/user/Films/F07 | wc -l"); check(not any(c for n, c in d.items() if n != one), f"a folder asks only the disk it's on {d}")
    d = asked("reading a file there", "cat /mnt/user/Films/F07/3.mkv"); check(not any(c for n, c in d.items() if n != one), f"a file asks only the disk it's on {d}")
    d = asked("a file that doesn't exist", "ls /mnt/user/Films/F07/none 2>&1"); check(not any(c for n, c in d.items() if n != one), f"neither does a name that isn't there {d}")
    asked("looking through all folders", "ls -lR /mnt/user/Films | wc -l"); d = asked("and again", "ls -lR /mnt/user/Films | wc -l; find /mnt/user/Films -name '*.mkv' -size +1k | wc -l"); check(not any(d.values()), f"looking through everything again asks no disk {d}")
    v("systemctl restart arknas-storage; sleep 20"); d = asked("after a restart of the daemon", "ls -lR /mnt/user/Films | wc -l"); check(not any(d.values()), f"nor after a restart of the daemon {d}")
    d = asked("a new file", "echo new > /mnt/user/Films/F07/new.mkv; sync"); print("a new file:", d)
    p.v.off()


def guard():
    """What somebody could try who writes in a share, makes containers or machines, or finds a signed-in browser."""
    class Big(PC): mem = 5120
    p = Big("03", "guard", [("DRIVEA", 6000), ("DRIVEB", 900), ("DRIVEC", 900)]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); b = Browser(p); pw = "long enough"
    b("POST", "/auth/setup", {"name": "annabella", "password": pw})
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar; printf words > /run/key"); must(p.do("array import --from /run/config")); must(p.do("array start"))
    must(p.do("pool create fastpool --disk DRIVEA --erase DRIVEA --fs btrfs")); must(p.do("pool create vault --disk DRIVEB --erase DRIVEB --fs xfs --encrypt --key-file /run/key"))
    reg = Images(p); reg.make("web", "one"); v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}; sleep 1")
    print(b("PUT", "/shares/HolidayFilms", {"name": "HolidayFilms", "placement": {"primary": "pool:fastpool", "secondary": "array", "mover": "to-secondary"}})[0], b("PUT", "/shares/appdata", {"name": "appdata", "placement": {"primary": "pool:fastpool"}})[0], b("PUT", "/docker/settings", {"enabled": True, "pool": "fastpool"})[0], b("PUT", "/vms/settings", {"enabled": True, "pool": "fastpool"})[0])
    def wait(path, test, seconds=90):
        for _ in range(seconds):
            s, d = b("GET", path)
            if s == 200 and test(d): return d
            time.sleep(1)
        print("not as expected:", json.dumps(d)[:1500], v("journalctl -b -u arknas-manager -o cat | tail -15")); return d
    def done(r):
        s, x = r
        if s != 200: return f"{s} {x}"
        for _ in range(120 if x.get("task") else 0):
            s, t = b("GET", "/tasks/" + x["task"]["id"])
            if s == 200 and t["state"] not in ("waiting", "running"): return t.get("error", "")
            time.sleep(.5)
        return ""
    of = lambda d, n: next((a for a in d["apps"] if a["name"] == n), {"state": "gone"}); wait("/docker", lambda d: d["state"] == "running"); wait("/vms", lambda d: d["state"] == "running")
    img = "127.0.0.1:5000/web"; web = {"name": "web", "image": img, "network": "bridge", "restart": "crash", "start": True, "order": 5, "folders": [{"outside": "/mnt/fastpool/appdata/web", "inside": "/config"}, {"outside": "/mnt/user/HolidayFilms", "inside": "/films"}], "command": "sh -c 'echo password123; touch /config/mark; exec httpd -f -p 80 -h /'", "options": "--env TOKEN=tok123"}
    r = done(b("PUT", "/docker/apps", {"app": web})); d = wait("/docker", lambda d: of(d, "web")["state"] == "running"); check(not r and "mark" in v("ls /mnt/fastpool/appdata/web") and not v("mount | grep arknas/box; ls /run/arknas/box 2>/dev/null"), f"a container gets its own folders, and nothing is left outside {r}")
    v("touch /mnt/user/HolidayFilms/later; mkdir /mnt/user/HolidayFilms/dir"); check("later" in v("docker exec web ls /films"), "and sees what comes later")

    # Links in the place of folders.
    v("docker stop web; rm -r /mnt/fastpool/appdata/web; ln -s /etc/arknas /mnt/fastpool/appdata/web"); r = v("docker start web"); check("link" in r and "web" not in v("docker ps --format '{{.Names}}'"), "a container doesn't get where a link leads to: " + r[:300])
    r = v(f"docker run --rm -v /mnt/fastpool/appdata/web:/x {img} ls /x"); check("link" in r and "users.toml" not in r, "nor one that's started by hand " + r[:300]); r = done(b("PUT", "/docker/apps", {"app": {**web, "name": "other", "folders": [{"outside": "/mnt/fastpool/appdata/web/new", "inside": "/x"}]}})); time.sleep(5); check(of(b("GET", "/docker")[1], "other")["state"] != "running" and not v("ls -d /etc/arknas/new 2>/dev/null"), f"no folder is made there {r[:300]}"); b("DELETE", "/docker/apps/other")
    s, m = b("GET", "/vms/new?os=linux"); m.update(name="evil", memory_mb=256); m["disks"][0].update(file="/mnt/fastpool/appdata/web/disk.img", new_gb=1); s, r = b("PUT", "/vms/machines", m); ok = s != 200
    if not ok: ok = b("POST", "/vms/machines/" + r["machine"]["id"] + "/start")[0] != 200
    check(ok and not v("ls /etc/arknas/disk.img 2>/dev/null"), f"nor a machine's disk {s} {str(r)[:200]}"); v("rm /mnt/fastpool/appdata/web"); r = done(b("POST", "/docker/apps/web/start")); check(not r and "mark" in v("ls /mnt/fastpool/appdata/web"), f"with a real folder it starts again {r}")
    v("mkdir -p /mnt/fastpool/HolidayFilms/x/y /run/out/y; echo new > /mnt/fastpool/HolidayFilms/x/y/z; echo ok > /mnt/fastpool/HolidayFilms/fine; for d in /mnt/disk?; do mkdir -p $d/HolidayFilms; ln -s /run/out $d/HolidayFilms/x; done"); r = v("arknas mover start", 300); check(not v("find /run/out -type f") and "new" == v("cat /mnt/fastpool/HolidayFilms/x/y/z") and "ok" == v("cat /mnt/disk?/HolidayFilms/fine"), "the mover doesn't follow them either: " + r[:300]); v("rm /mnt/disk?/HolidayFilms/x")

    # Machines and disks.
    def try_disk(dev):
        s, m = b("GET", "/vms/new?os=linux"); m.update(name="evil", memory_mb=256, disks=[{"file": dev, "kind": "disk", "bus": "virtio", "format": "raw", "boot": 1}]); s, r = b("PUT", "/vms/machines", m)
        if s == 200: i = r["machine"]["id"]; s, r = b("POST", f"/vms/machines/{i}/start"); b("POST", f"/vms/machines/{i}/end"); time.sleep(2); b("DELETE", "/vms/machines/" + i)
        return s, str(r)[:160]
    stick = v("for d in /dev/disk/by-id/usb-*; do case $d in *part*) ;; *) echo $d; break;; esac; done"); dm = v("for d in /dev/mapper/*; do case $d in */control) ;; *) echo $d; break;; esac; done"); nmd = v("ls /dev/nmd*p1 /dev/nmd* 2>/dev/null | head -1")
    for what, dev in (("the stick", stick), ("an opened encrypted drive", dm), ("the drive below it", v("ls /dev/disk/by-id/*DRIVEB | head -1")), ("a disk of the array", nmd)):
        s, r = try_disk(dev) if dev else (0, "not found"); check(s == 409 and "storage" in r, f"a machine doesn't get {what}, {dev}: {s} {r}")
    s, r = try_disk(v("ls /dev/disk/by-id/*DRIVEC | head -1")); check(s == 200, f"but it gets a free drive {s} {r}")
    evil = b("GET", "/vms/new?os=linux")[1]; evil.update(name="evil", memory_mb=256, disks=[]); s, r = b("PUT", "/vms/machines", evil); i = r["machine"]["id"]; txt = b("GET", "/vms/machines/" + i)[1]["text"]
    s, r = b("PUT", "/vms/text", {"id": i, "look": True, "text": txt.replace("</devices>", "<hostdev mode='subsystem' type='usb'><source><vendor id='0x46f4'/><product id='0x0001'/></source></hostdev></devices>")}); print("machine text:", s, str(r)[:400]); s, r = b("PUT", "/vms/text", {"id": i, "look": True, "text": txt.replace("</domain>", "<qemu:commandline xmlns:qemu='http://libvirt.org/schemas/domain/qemu/1.0'><qemu:arg value='-S'/></qemu:commandline></domain>")}); check(s == 200 and r.get("risks"), f"what options of its own could do is said before it's saved {s} {str(r)[:250]}"); b("DELETE", "/vms/machines/" + i)

    # Groups.
    f = "services:\n  a:\n    image: " + img + "\n    command: httpd -f -p 80\n"
    s, r = b("POST", "/docker/stacks/grp/risks", {"compose": f + "    privileged: true\n    pid: host\n"}); check(s == 200 and len(r.get("risks") or []) >= 2, f"what a group could do is said before {s} {r}")
    s, r = b("POST", "/docker/stacks/grp/risks", {"compose": f + "    configs: [c]\nconfigs:\n  c:\n    file: /etc/shadow\n"}); check(s == 200 and any("/etc/shadow" in x for x in r.get("risks") or []), f"also that it gets files of the server {s} {str(r)[:250]}"); s, r = b("PUT", "/docker/stacks/grp", {"compose": "include:\n  - /etc/arknas/users.toml\n" + f}); check(s != 200 and "hash" not in str(r) and "annabella" not in str(r), f"and they aren't shown {s} {str(r)[:250]}")
    r = done(b("PUT", "/docker/stacks/grp", {"compose": f, "start": True})); d = wait("/docker", lambda d: d["stacks"] and d["stacks"][0]["state"] == "running"); check(not r and d["stacks"][0]["state"] == "running", f"a usual one runs {r}")

    # A container with a long wait after it doesn't keep a pool from being closed.
    slow = {**web, "name": "slow", "order": 1, "wait_seconds": 600, "folders": [{"outside": "/mnt/fastpool/appdata/slow", "inside": "/config"}]}; s, r = b("PUT", "/docker/apps", {"app": slow}); done((s, r)); must(p.do("pool close fastpool")); must(p.do("pool open fastpool")); d = wait("/docker", lambda d: of(d, "slow")["state"] == "running", 180); time.sleep(6); d = b("GET", "/docker")[1]; w = of(d, "web")
    t = time.time(); r = p.do("pool close fastpool"); t = time.time() - t; check(not r and t < 60 and "seconds" in w.get("why", ""), f"a pool closes while the next container waits, in {t:.0f} s {r} {w['state']} {w.get('why')}"); must(p.do("pool open fastpool")); wait("/docker", lambda d: of(d, "slow")["state"] == "running", 180)

    # People.
    s, r = b("PUT", "/users/vera", {"role": "viewer", "password": pw + "2", "own_password": "wrong"}); s2, _ = b("PUT", "/users/vera", {"role": "viewer", "password": pw + "2", "own_password": pw}); check(s == 403 and s2 == 200, f"a user is only made with one's own password {s} {s2}")
    c = Browser(p); c("POST", "/auth/login", {"name": "vera", "password": pw + "2"}); s, r = c("GET", "/docker/apps/web"); x = json.dumps(r); check(s == 200 and "password123" not in x and "tok123" not in x, f"who may only look doesn't see what is in a command {s} {r if s != 200 else r['app'].get('command')}")
    e = Browser(p)
    for k in range(700): e("POST", "/auth/login" + "x" * 5 if k % 2 else "/auth/login", {"name": "x" * 90, "password": "y" * 900, "z" * 5000: 1} if k % 7 == 0 else {"name": f"n{k}", "password": "w"})
    time.sleep(2)
    s, _ = Browser(p)("POST", "/auth/login", {"name": "annabella", "password": pw}); print("sign in after the flood:", s)

    # The report, after the server got a name.
    b("PUT", "/system/name", {"name": "attic-nas"}); s, r = b("GET", "/system/report"); low = r.lower() if isinstance(r, str) else ""; serial = v("cat /sys/class/net/e*/address").split()[0]; bad = [w for w in ("annabella", "holidayfilms", "fastpool", "drivea", "driveb", "10.0.2.", "tok123", "password123", serial, "attic-nas") if w in low]
    check(s == 200 and "log:" in low and not bad, f"the report has no names {s} {bad} {len(low)}"); [print(l[:300]) for l in low.split("\n") if any(w in l for w in bad)]
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); p.v.off()


def takeover():
    """Everything of a made-up Unraid system is taken over through the pages: stick, array, pool, users, shares, settings, containers with a volume, and a machine."""
    import struct
    class Big(PC): mem = 4608
    p = Big("03", "takeover", [("POOLA", 3000)]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); b = Browser(p); pw = "long enough"
    b("POST", "/auth/setup", {"name": "anna", "password": pw})
    reg = Images(p); reg.make("web", "one"); v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}; sleep 1")

    # What Unraid would have left.
    d = W + "/unraid"; sh(f"rm -rf {d} {W}/key.img; mkdir -p {d}/stick {d}/docker {d}/libvirt; cp -r {p.dir}/config {d}/stick/config; truncate -s 100M {W}/key.img")
    def put(at, s):
        os.makedirs(os.path.dirname(f"{d}/{at}"), exist_ok=True); open(f"{d}/{at}", "wb").write(s if isinstance(s, bytes) else s.encode())
    c = "stick/config/"; uid = "a1b2c3d4-1111-2222-3333-444455556666"; img = "127.0.0.1:5000/web"
    put("stick/changes.txt", "# Version 7.1.4 2025-06-18\n"); put(c + "Pro.key", "a licence"); put(c + "shadow", "root:secret:1::::::\n")
    put(c + "ident.cfg", 'NAME="Barn"\r\ntimeZone="Europe/Oslo"\r\nWORKGROUP="HOMEGROUP"\r\nUSE_NTP="yes"\r\nNTP_SERVER1="time.example.org"\r\n')
    put(c + "share.cfg", 'shareMoverSchedule="20 4 * * 1"\r\n'); put(c + "plugins/dynamix/dynamix.cfg", '[parity]\nmode="2"\nday="6"\nhour="30 2"\nwrite="NOCORRECT"\n')
    put(c + "pools/cache.cfg", 'diskFsType="btrfs"\r\ndiskFsProfile="single"\r\ndiskId="QEMU_HARDDISK_POOLA"\r\n')
    for s in ("system", "appdata", "domains"): put(c + f"shares/{s}.cfg", 'shareUseCache="only"\r\nshareCachePool="cache"\r\nshareExport="-"\r\n')
    put(c + "shares/Films.cfg", 'shareComment="For all"\r\nshareUseCache="no"\r\nshareExport="e"\r\nshareSecurity="private"\r\nshareWriteList="ben"\r\n')
    put(c + "passwd", "root:x:0:0:Console and webGui login account:/root:/bin/bash\nben:x:1001:100:Ben:/:/bin/false\n"); put(c + "smbpasswd", f"ben:1001:{'X' * 32}:8846F7EAEE8FB117AD06BDD830B7586C:[U          ]:LCT-65000000:\n")
    put(c + "docker.cfg", 'DOCKER_ENABLED="yes"\r\nDOCKER_IMAGE_FILE="/mnt/user/system/docker/docker.img"\r\n'); put(c + "domain.cfg", 'SERVICE="enable"\r\nIMAGE_FILE="/mnt/user/system/libvirt/libvirt.img"\r\nDOMAINDIR="/mnt/user/domains/"\r\n')
    tm = lambda n, more: put(c + f"plugins/dockerMan/templates-user/my-{n}.xml", f'<?xml version="1.0"?>\n<Container version="2"><Name>{n}</Name><Repository>{img}</Repository>{more}<PostArgs>httpd -f -p 80 -h /</PostArgs></Container>')
    tm("web", '<Network>proxynet</Network><Config Name="p" Target="80" Default="" Mode="tcp" Type="Port">8081</Config><Config Name="c" Target="/config" Default="" Mode="rw" Type="Path">/mnt/user/appdata/web</Config><Config Name="d" Target="/data" Default="" Mode="rw" Type="Path">webdata</Config>'); tm("gone", "<Network>bridge</Network>")
    put(c + "plugins/compose.manager/projects/My App/docker-compose.yml", f"services:\r\n  a:\r\n    image: {img}\r\n    command: httpd -f -p 80 -h /\r\n    volumes:\r\n      - store:/data\r\nvolumes:\r\n  store:\r\n"); put(c + "plugins/compose.manager/projects/My App/name", "My App"); put(c + "plugins/compose.manager/projects/My App/autostart", "true")
    put(c + "plugins/user.scripts/scripts/clean/script", "#!/bin/bash\necho hello\n"); put(c + "wireguard/wg0.conf", "PrivateKey=abc")
    box = lambda i, name, labels, vols, nets: put(f"docker/containers/{i}/config.v2.json", json.dumps({"Name": "/" + name, "Config": {"Image": img, "Labels": labels}, "MountPoints": {a: {"Type": "volume", "Name": n, "Destination": a} for a, n in vols.items()}, "NetworkSettings": {"Networks": nets}}))
    box("1", "web", {"net.unraid.docker.managed": "dockerman"}, {"/data": "webdata"}, {"proxynet": {"IPAddress": "172.30.5.2", "Gateway": "172.30.5.1", "IPPrefixLen": 24}}); box("2", "my-app-a-1", {"com.docker.compose.project": "myapp"}, {"/data": "myapp_store"}, {})
    put("docker/unraid-autostart", "web 3\n"); put("docker/volumes/webdata/_data/kept", "files of web"); put("docker/volumes/myapp_store/_data/kept", "files of myapp")
    name = "ArkTest\0".encode("utf-16le"); var = struct.pack("<HBBI", 0x55aa, 0x3f, 0, 3) + bytes(8 + 16 + 4) + struct.pack("<II", len(name), 4) + bytes(range(16)) + name + b"kept"
    store = bytearray(b"\xff" * 131072); store[0:100] = bytes(100); store[40:44] = b"_FVH"; store[48:50] = struct.pack("<H", 72); store[88:92] = struct.pack("<I", 0xdfb8); store[92:94] = b"\x5a\xfe"; store[100:100 + len(var)] = var
    put(f"libvirt/qemu/nvram/{uid}_VARS-pure-efi.fd", bytes(store))
    put("libvirt/qemu/Ark.xml", f"""<domain type='kvm'><name>Ark</name><uuid>{uid}</uuid><metadata><vmtemplate xmlns="unraid" name="Linux" icon="linux.png" os="linux"/></metadata><memory unit='KiB'>262144</memory><currentMemory unit='KiB'>262144</currentMemory><vcpu placement='static'>1</vcpu>
<os><type arch='x86_64' machine='pc-q35-3.1'>hvm</type><loader readonly='yes' type='pflash'>/usr/share/qemu/ovmf-x64/OVMF_CODE-pure-efi.fd</loader><nvram>/etc/libvirt/qemu/nvram/{uid}_VARS-pure-efi.fd</nvram></os><features><acpi/><apic/></features><cpu mode='host-passthrough' check='none'/>
<devices><emulator>/usr/local/sbin/qemu</emulator><disk type='file' device='disk'><driver name='qemu' type='raw' cache='writeback'/><source file='/mnt/user/domains/Ark/vdisk1.img'/><target dev='hdc' bus='virtio'/><boot order='1'/></disk><interface type='bridge'><mac address='52:54:00:aa:bb:cc'/><source bridge='virbr0'/><model type='virtio-net'/></interface><graphics type='vnc' port='-1' autoport='yes' websocket='-1' listen='0.0.0.0'><listen type='address' address='0.0.0.0'/></graphics><video><model type='qxl'/></video></devices></domain>""")
    p.v.qmp("blockdev-add", **{"driver": "raw", "node-name": "key", "file": {"driver": "file", "filename": W + "/key.img"}})
    r = p.v.qmp("device_add", driver="usb-storage", bus="x.0", port="2", drive="key", id="keydev", serial="OLDSTICK")
    if "error" in r: raise RuntimeError(r)
    time.sleep(5); sh(f"tar -C {d} -cf {W}/unraid.tar ."); p.v.put(W + "/unraid.tar", "/run/unraid.tar")
    r = v("""set -e; cd /run; mkdir -p u t; tar -C u -xf unraid.tar
dev() { lsblk -ndo NAME,SERIAL | awk -v s=$1 '$2==s {print $1}'; }
for x in OLDSTICK POOLA; do d=$(dev $x); blockdev --setrw /dev/$d; printf '2048,\\n' | sfdisk -q /dev/$d; udevadm settle; blockdev --setrw /dev/${d}1; declare $x=/dev/${d}1; done
mkfs.vfat -F 32 -n UNRAID $OLDSTICK >/dev/null; mount $OLDSTICK t; cp -r u/stick/. t/; umount t
mkfs.btrfs -q -f $POOLA; mount $POOLA t; mkdir -p t/system/docker t/system/libvirt t/appdata/web t/domains/Ark; echo 'old settings' > t/appdata/web/old; truncate -s 200M t/domains/Ark/vdisk1.img; truncate -s 300M t/system/docker/docker.img; truncate -s 200M t/system/libvirt/libvirt.img
mkfs.btrfs -q t/system/docker/docker.img; mkfs.btrfs -q t/system/libvirt/libvirt.img; mkdir i
for x in docker libvirt; do mount -o loop t/system/$x/$x.img i; cp -r u/$x/. i/; [ $x = docker ] || { mkdir i/qemu/autostart; ln -s /etc/libvirt/qemu/Ark.xml i/qemu/autostart/Ark.xml; }; umount i; done
sha256sum t/system/*/*.img | sed 's, t/, /mnt/cache/,' > sums; umount t; for x in OLDSTICK POOLA; do d=$(dev $x); blockdev --setro /dev/${d}1 /dev/$d; done; rm -rf u; echo made""", 300)
    if not r.endswith("made"): raise RuntimeError(r)
    before = v("sha256sum /dev/$(lsblk -ndo NAME,SERIAL | awk '$2==\"OLDSTICK\" {print $1}')")

    def done(r, seconds=180):
        s, x = r
        if s != 200: return f"{s} {x}"
        for _ in range(seconds * 2 if (x or {}).get("task") else 0):
            s, k = b("GET", "/tasks/" + x["task"]["id"])
            if s == 200 and k["state"] not in ("waiting", "running"): return k.get("error", "")
            time.sleep(.5)
        return ""
    def plan(x):
        s, r = b("POST", "/array/plans", x, 120)
        if s != 200: return f"{s} {r}"
        s, o = b("POST", "/array/plans/" + r["token"])
        for _ in range(120):
            if s not in (200, 202) or o["state"] != "running": break
            s, o = b("GET", f"/array/operations/{o['id']}?wait=5", None, 30)
        return "" if s == 200 and o["state"] == "done" else f"{s} {o}"
    def wait(path, test, seconds=120):
        for _ in range(seconds):
            s, d = b("GET", path)
            if s == 200 and test(d): return d
            time.sleep(1)
        print("not as expected:", json.dumps(d)[:1500], v("journalctl -b -u arknas-manager -o cat | tail -15")); return d
    by = lambda l, n: next((x for x in l if x["name"] == n), {})

    # The stick.
    s, c = b("GET", "/takeover"); check(s == 200 and len(c["sticks"]) == 1 and not c.get("from"), f"the stick is found, and nothing is read before it's asked for {s} {c.get('sticks')}")
    s, r = b("POST", "/takeover", {"part": "sda1; x"}); check(s == 409, f"only a stick of Unraid can be read {s} {r}")
    s, c = b("POST", "/takeover", {"part": c["sticks"][0]["part"]}); ok = s == 200 and c["server"] == "Barn" and c["version"] == "7.1.4" and c["array"] and [x["name"] for x in c["pools"]] == ["cache"] and not c["pools"][0]["here"] and [x["name"] for x in c["users"]["users"]] == ["ben"] and {"Films", "appdata"} <= {x["name"] for x in c["shares"]["shares"]}
    check(ok, f"it's read: {s} {json.dumps(c)[:1500] if not ok else c['from']}"); check("storage isn't there" in c["docker"]["why"] and "storage isn't there" in c["vms"]["why"], f"containers have to wait for their storage: {c['docker'].get('why')}")
    r = v(f"cd {c['from']}/..; ls -ld . config/shadow config/wireguard/wg0.conf; find . -name '*.key'; mount | grep unraid"); check(".key" not in r and "drwx------" in r and len(re.findall(r"root +0 ", r)) == 2 and " on " not in r, f"licence, passwords and keys stay on the stick: {r}")

    # Storage.
    r = plan({"command": "array import", "from": c["from"]}) or plan({"command": "array start"}) or plan({"command": "pool import", "from": c["from"]}); check(not r, f"array and pool are taken over {r}")
    s, c = b("GET", "/takeover"); ok = s == 200 and not c["docker"].get("why") and not c["vms"].get("why") and c["pools"][0]["here"] and c["docker"]["pool"] == "cache" == c["vms"]["pool"]; web, gone, grp, ark = by(c["docker"]["apps"], "web"), by(c["docker"]["apps"], "gone"), by(c["docker"]["groups"], "myapp"), by(c["vms"]["machines"], "Ark")
    check(ok and web.get("used") and web["start"] and gone and not gone["used"] and grp.get("used") and grp["start"] and ark.get("start"), f"now also containers and machines are seen {s} {json.dumps(c['docker'])[:1200]} {json.dumps(c['vms'])[:800]}")
    print(json.dumps({k: c[k] for k in ("settings", "network", "scripts", "others", "plugins") if k in c})[:2500])

    # People, shares, settings.
    s1, _ = b("POST", "/users/import", {"from": c["from"], "take": True}); s2, _ = b("POST", "/shares/import", {"from": c["from"], "take": True}); u = b("GET", "/users")[1]["users"]; sh_ = b("GET", "/shares")[1]["shares"]
    check(s1 == s2 == 200 and by(u, "ben").get("shares") and by(sh_, "Films")["smb"]["write"] == ["ben"] and by(sh_, "appdata")["placement"]["primary"] == "pool:cache", f"users and shares are taken over {s1} {s2} {by(u, 'ben')} {by(sh_, 'Films')}")
    s, r = b("POST", "/takeover/take", {"settings": [x["key"] for x in c["settings"] if x["key"]]}, 90); x = b("GET", "/array/settings")[1]; m = b("GET", "/system/settings")[1]; n = v("hostname; readlink /etc/localtime")
    check(s == 200 and "barn" in n and "Oslo" in n and m["time_servers"] == ["time.example.org"] and x["smb"]["workgroup"] == "HOMEGROUP" and x["mover"]["weekday"] == "monday" and x["mover"]["at"] == "04:20" and x["parity_check"]["every"] == "week" and x["parity_check"]["weekday"] == 6, f"settings are taken over {s} {r} {n} {m} {x['mover']} {x['parity_check']}")
    c = b("GET", "/takeover")[1]; check(not [y for y in c["settings"] if y["key"]], f"then there's nothing left of them {c['settings']}")

    # Containers.
    r = done(b("POST", "/takeover/take", {"docker": True, "pool": "cache"}, 90)); k = wait("/docker", lambda d: d["state"] == "running"); check(not r and k["state"] == "running" and "proxynet" in json.dumps(b("GET", "/docker/settings")[1]), f"Docker is switched on, with Unraid's network {r}")
    r = done(b("POST", "/takeover/take", {"apps": ["web"], "groups": ["myapp"]}, 90)); k = wait("/docker", lambda d: by(d["apps"], "web").get("state") == "running" and by(d["stacks"], "myapp").get("state") == "running"); check(not r and by(k["apps"], "web").get("state") == "running" and by(k["stacks"], "myapp").get("state") == "running", f"the containers run {r}")
    r = v("curl -s -m 5 http://localhost:8081/data/kept; curl -s -m 5 http://localhost:8081/config/old; docker exec $(docker ps -qf label=com.docker.compose.project=myapp) cat /data/kept; docker inspect -f '{{json .NetworkSettings.Networks}}' web; docker volume ls -q"); check("files of web" in r and "old settings" in r and "files of myapp" in r and "proxynet" in r and "172.30.5." in r, f"with their files, also those in volumes: {r}")
    v("docker exec web sh -c 'echo changed > /data/kept'"); r = done(b("POST", "/takeover/take", {"apps": ["web"]}, 90)); check("changed" in v("docker exec web cat /data/kept"), f"asking again changes nothing {r[:200]}")

    s, r = b("POST", "/docker/stacks/grp/risks", {"compose": f"services:\n  a:\n    image: {img}\n    configs: [c]\nconfigs:\n  c:\n    file: /etc/shadow\n"}); check(s == 200 and any("/etc/shadow" in x for x in r.get("risks") or []), f"that a group gets files of the server is said before {s} {str(r)[:250]}")
    s, r = b("POST", "/takeover/take", {"scripts": ["clean"]}); x = b("GET", "/scripts")[1]["scripts"]; check(s == 200 and len(x) == 1 and x[0]["name"] == "clean" and x[0]["off"] and by(b("GET", "/takeover")[1]["scripts"], "clean").get("here"), f"a script is taken over, and doesn't run by itself {s} {r} {x}")

    # The machine.
    r = done(b("POST", "/takeover/take", {"vms": True, "pool": "cache"}, 90)); wait("/vms", lambda d: d["state"] == "running"); s, r2 = b("POST", "/takeover/take", {"machines": ["Ark"]}, 90); k = wait("/vms", lambda d: by(d["machines"], "Ark")); m = by(k["machines"], "Ark"); f = f"/mnt/cache/.arknas-vms/nvram/{uid}_VARS.fd"
    count = lambda: (int(v(f"stat -c %s {f}") or 0), v(f"LC_ALL=C grep -aobP 'A\\x00r\\x00k\\x00T\\x00e\\x00s\\x00t' {f}"))
    a = count(); check(not r and s == 200 and m.get("id") == uid and m.get("start") and a[0] == 540672 and a[1], f"a machine is taken over with what its firmware noted {r} {s} {r2} {a}")
    if m.get("state") != "running": print(b("POST", f"/vms/machines/{uid}/start"))
    k = wait("/vms", lambda d: by(d["machines"], "Ark").get("state") == "running", 60); time.sleep(20); k = by(b("GET", "/vms")[1]["machines"], "Ark"); txt = b("GET", "/vms/machines/" + uid)[1].get("text", ""); a = count(); check(k.get("state") == "running" and a[1] and "pc-q35-3.1" not in txt and "52:54:00:aa:bb:cc" in txt, f"it runs, and its firmware accepts them {k} {a}")

    # Nothing of Unraid's was changed, and nothing stays behind.
    b("POST", f"/vms/machines/{uid}/end"); check(v("sha256sum -c --quiet /run/sums && echo right") == "right" and v("sha256sum /dev/$(lsblk -ndo NAME,SERIAL | awk '$2==\"OLDSTICK\" {print $1}')") == before, "Unraid's stick and images are the same as before")
    r = v("losetup -l --noheadings | grep cache; mount | grep 'private/unraid'"); check(not r, f"nothing of them is still open {r}"); must(p.do("pool close cache")); must(p.do("pool open cache")); k = wait("/docker", lambda d: by(d["apps"], "web").get("state") == "running"); check(by(k["apps"], "web").get("state") == "running", "the pool closes, and all goes on when it's back")
    s, r = b("DELETE", "/takeover"); s2, c = b("GET", "/takeover"); check(s == 200 and not c.get("from") and not v("ls -d /run/arknas/manager/private/unraid* 2>/dev/null"), f"the copy is deleted when it's finished {s} {r}")
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); p.v.off()


def trial(fs="btrfs"):
    """Trial mode on a made-up Unraid system with a pool and an array: real files, Unraid's own images without any download, refusals, restarts, the way back, and staying."""
    class Big(PC): mem = 4608
    p = Big("03", "trial", [("POOLA", 3000), ("SPARE", 600)]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); b = Browser(p); pw = "long enough"
    b("POST", "/auth/setup", {"name": "anna", "password": pw})
    reg = Images(p, 5000 if fs == "btrfs" else 5020); reg.make("web", "one"); v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}; sleep 1"); img = "127.0.0.1:5000/web"
    d = W + "/trial"; sh(f"rm -rf {d}; mkdir -p {d}; cp -r {p.dir}/config {d}/config")
    def put(at, s): os.makedirs(os.path.dirname(f"{d}/{at}"), exist_ok=True); open(f"{d}/{at}", "w").write(s)
    c = "config/"; put("changes.txt", "# Version 7.1.4 2025-06-18\n"); put(c + "ident.cfg", 'NAME="Barn"\r\n')
    put(c + "pools/cache.cfg", f'diskFsType="{fs}"\r\ndiskFsProfile="single"\r\ndiskId="QEMU_HARDDISK_POOLA"\r\n')
    for s in ("system", "appdata"): put(c + f"shares/{s}.cfg", 'shareUseCache="only"\r\nshareCachePool="cache"\r\nshareExport="-"\r\n')
    put(c + "docker.cfg", 'DOCKER_ENABLED="yes"\r\nDOCKER_IMAGE_FILE="/mnt/user/system/docker/docker.img"\r\n'); put(c + "domain.cfg", 'SERVICE="enable"\r\nIMAGE_FILE="/mnt/user/system/libvirt/libvirt.img"\r\n')
    put(c + "plugins/dockerMan/templates-user/my-web.xml", f'<?xml version="1.0"?>\n<Container version="2"><Name>web</Name><Repository>{img}</Repository><Network>bridge</Network><PostArgs>httpd -f -p 80 -h /</PostArgs><Config Name="p" Target="80" Default="" Mode="tcp" Type="Port">8081</Config><Config Name="c" Target="/config" Default="" Mode="rw" Type="Path">/mnt/user/appdata/web</Config><Config Name="d" Target="/data" Default="" Mode="rw" Type="Path">webdata</Config></Container>')
    put(c + "plugins/compose.manager/projects/My App/docker-compose.yml", f"services:\n  a:\n    image: {img}\n    command: httpd -f -p 80 -h /\n    volumes:\n      - store:/data\nvolumes:\n  store:\n"); put(c + "plugins/compose.manager/projects/My App/name", "My App"); put(c + "plugins/compose.manager/projects/My App/autostart", "true")
    # Docker itself makes the file, as Unraid's would: with images, volumes, containers that start by themselves, and a network.
    sh(f"tar -C {d} -cf {W}/trial.tar ."); p.v.put(W + "/trial.tar", "/run/trial.tar")
    make, leave = ("mkfs.btrfs -q -f /dev/${d}1; mount /dev/${d}1 t", "umount t") if fs == "btrfs" else ("modprobe zfs; rmdir t; zpool create -f -o ashift=12 -R /run/z -m /mnt/cache cache /dev/${d}1; ln -s /run/z/mnt/cache t", "rm t; mkdir t; zpool export cache")
    r = v(f"""exec 2>&1; set -e; trap 'echo "line $LINENO: $BASH_COMMAND"; journalctl -u old -o cat | tail -5' ERR; cd /run; mkdir -p u t i; tar -C u -xmf trial.tar; d=$(lsblk -ndo NAME,SERIAL | awk '$2=="POOLA" {{print $1}}')
blockdev --setrw /dev/$d; printf '2048,\\n' | sfdisk -q /dev/$d; udevadm settle; blockdev --setrw /dev/${{d}}1; cp -r u stick; {make}
mkdir -p t/system/docker t/appdata/web t/stick; echo 'old settings' > t/appdata/web/old; cp -r u/. t/stick/; truncate -s 900M t/system/docker/docker.img; mkfs.btrfs -q t/system/docker/docker.img; mount -o loop t/system/docker/docker.img i
systemctl start containerd; systemd-run -q --unit old dockerd --data-root /run/i --exec-root /run/old --pidfile /run/old.pid -H unix:///run/old.sock --storage-driver overlay2 --containerd /run/containerd/containerd.sock
export DOCKER_HOST=unix:///run/old.sock; for x in $(seq 60); do docker version >/dev/null 2>&1 && break; sleep 1; done
docker pull -q {img}; docker network create --subnet 203.0.113.0/24 theirs >/dev/null
docker run -d --name web --restart always --label net.unraid.docker.managed=dockerman -v /run/t/appdata/web:/config -v webdata:/data {img} sleep 100000 >/dev/null; docker exec web sh -c 'echo files of web > /data/kept'
docker volume create --label com.docker.compose.project=myapp --label com.docker.compose.volume=store myapp_store >/dev/null; docker run -d --name myapp-a-1 --label com.docker.compose.project=myapp -v myapp_store:/data {img} sleep 100000 >/dev/null; docker exec myapp-a-1 sh -c 'echo files of myapp > /data/kept'
docker run -d --name byhand --restart always {img} sleep 100000 >/dev/null; echo 'web' > i/unraid-autostart
docker kill web myapp-a-1 byhand >/dev/null; systemctl stop old; sleep 2; umount i; sync; sha256sum t/system/docker/docker.img | sed 's, t/, /mnt/cache/,' > sums; cat t/system/docker/docker.img > /dev/null; {leave}; blockdev --setro /dev/${{d}}1 /dev/$d; rm -rf u; echo made""", 400)
    if not r.endswith("made"): raise RuntimeError(r)
    reg.tags.clear()  # from now on nothing can be loaded: whatever runs, runs from Unraid's images
    b("GET", "/system")
    def done(r, seconds=240):
        s, x = r
        if s != 200: return f"{s} {x}"
        for _ in range(seconds * 2 if (x or {}).get("task") else 0):
            s, k = b("GET", "/tasks/" + x["task"]["id"])
            if s == 200 and k["state"] not in ("waiting", "running"): return k.get("error", "")
            time.sleep(.5)
        return ""
    def plan(x):
        s, r = b("POST", "/array/plans", x, 120)
        if s != 200: return f"{s} {r}"
        s, o = b("POST", "/array/plans/" + r["token"])
        for _ in range(120):
            if s not in (200, 202) or o["state"] != "running": break
            s, o = b("GET", f"/array/operations/{o['id']}?wait=5", None, 30)
        return "" if s == 200 and o["state"] == "done" else f"{s} {o}"
    def wait(path, test, seconds=120):
        for _ in range(seconds):
            s, d = b("GET", path)
            if s == 200 and test(d): return d
            time.sleep(1)
        print("not as expected:", json.dumps(d)[:1500], v("journalctl -b -u arknas-manager -u arknas-docker -o cat | tail -25")); return d
    by = lambda l, n: next((x for x in l if x["name"] == n), {}); same = lambda: v("sha256sum -c --quiet /run/sums && echo right") == "right"
    runs = lambda d: by(d["apps"], "web").get("state") == "running" and by(d["stacks"], "myapp").get("state") == "running"

    # Before the pool is taken over, the settings come from a copy of the stick.
    sh(f"tar -C {d} -cf {W}/trial.tar ."); s, r = b("POST", "/trial"); check(s == 409, f"a trial needs Unraid's settings {s} {r}")
    must(p.do("pool import --from /run/stick/config"))
    for _ in range(30):
        s, c = b("POST", "/takeover", {"folder": "/mnt/cache/stick"}, 60)
        if s == 200: break
        time.sleep(1)
    check(s == 200 and c["version"] == "7.1.4" and not c["docker"].get("why") and not c["docker"]["images"], f"the settings are read {s} {str(c)[:600]}")
    s, t = b("POST", "/trial"); check(s == 200 and t["on"] and not t["images"] and "since" in t["trial"], f"the trial begins {s} {t}")
    r = plan({"command": "array import", "from": c["from"]}) or plan({"command": "array start"}); check(not r, f"the array is used as always {r}")
    v("mkdir -p /mnt/disk1/Own; echo real > /mnt/disk1/Own/file; sync"); check(v("cat /mnt/user/Own/file") == "real", "files are written for real")

    # What would close the way back.
    for x in ({"command": "pool create", "pool": "new", "drives": ["SPARE"], "erase_drives": ["SPARE"], "fs": "btrfs"}, {"command": "pool add", "pool": "cache", "drives": ["SPARE"]}, {"command": "disk add", "slot": "disk 3", "disk": "SPARE"}, {"command": "disk unassign", "slot": "disk 1"}, {"command": "config new"}, {"command": "disk format", "slot": "disk 1"}):
        s, r = b("POST", "/array/plans", x); check(s == 409 and "trial mode" in str(r), f"{x['command']} is refused {s} {str(r)[:160]}")
    for m, w, x in (("PUT", "/vms/settings", {"enabled": True, "pool": "cache"}), ("POST", "/takeover/take", {"vms": True, "pool": "cache"}), ("POST", "/system/start/copy", {"drive": "SPARE", "erase": "SPARE"}), ("POST", "/domain/join", {"realm": "ad.example.com", "user": "x", "password": "y"}), ("POST", "/zfs/datasets", {"in": "cache/Films", "name": "own", "password": "long enough", "compression": "lz4"})):
        s, r = b(m, w, x); check(s == 409 and "trial mode" in str(r), f"{w} is refused {s} {str(r)[:160]}")
    k = p.do("pool create new --disk SPARE --erase SPARE --fs btrfs"); check("trial mode" in str(k), f"on the command line too {str(k)[:200]}")

    # Containers, from Unraid's images.
    s, c = b("GET", "/takeover"); check(c["docker"]["images"] and by(c["docker"]["apps"], "web").get("used"), f"Unraid's images can be used {str(c['docker'])[:500]}")
    r = done(b("POST", "/takeover/take", {"docker": True, "pool": "cache"}, 90)); k = wait("/docker", lambda d: d["state"] == "running"); check(not r and k["state"] == "running", f"Docker runs on them {r}")
    check(v("docker ps -aq") == "" and img in v("docker images") and "theirs" not in v("docker network ls"), f"with the images, but without Unraid's own containers: {v('docker ps -a; docker images; docker network ls')}")
    s, r = b("POST", "/takeover/take", {"apps": ["web"]}, 90); check(s == 409 and "appdata" in str(r) and "system" not in str(r), f"containers wait for the settings of their shares {s} {r}"); b("POST", "/shares/import", {"from": c["from"], "take": True})
    r = done(b("POST", "/takeover/take", {"apps": ["web"], "groups": ["myapp"]}, 90)); k = wait("/docker", runs); check(not r and runs(k), f"the containers run without any download {r}")
    see = lambda: v("curl -s -m 5 http://localhost:8081/data/kept; curl -s -m 5 http://localhost:8081/config/old; docker exec $(docker ps -qf label=com.docker.compose.project=myapp) cat /data/kept"); r = see(); check("files of web" in r and "old settings" in r and "files of myapp" in r, f"with their files {r}")
    v("docker exec web sh -c 'echo new > /data/new; echo new > /config/new'; sync"); check(v("cat /mnt/cache/appdata/web/new") == "new", f"they write to their folders {v('ls -l /mnt/*/appdata/web')}"); check(same(), "and Unraid's image file doesn't change")
    s, c = b("GET", "/takeover"); check(s == 200 and by(c["docker"]["apps"], "web").get("here") and not c["docker"].get("why"), f"the page still knows what there was {s} {c['docker'].get('why')}")
    s, r = b("PUT", "/docker/settings", {"pool": "other"}); check(s == 409, f"Docker stays on its pool {s} {r}")

    # Restarts, and a power cut.
    p.sure("array stop"); p.do("pool close cache"); check("cache" not in v("mount") and not v("losetup -l --noheadings | grep -E 'docker|trial'"), f"the pool can be closed {v('mount | grep cache; losetup -l')}"); must(p.do("pool open cache")); must(p.do("array start")); k = wait("/docker", runs); check(runs(k) and v("docker exec web cat /data/new") == "new", "and all goes on when it's back")
    v("cp /run/sums /etc/arknas/sums; arknas-system settings save; sync"); p.v.kill(); p.on(); b = Browser(p); b("POST", "/auth/login", {"name": "anna", "password": pw}); v("cp /etc/arknas/sums /run/sums")
    if b("GET", "/array")[1].get("state") != "started": p.do("array start")
    k = wait("/docker", runs, 180); check(runs(k) and b("GET", "/trial")[1]["on"] and v("docker exec web cat /data/new") == "new" and same(), f"after a power cut, the trial goes on with everything {b('GET', '/trial')}")

    # Back to Unraid.
    r = done(b("POST", "/trial/end")); s, t = b("GET", "/trial"); check(not r and t["on"] and "ended" in t["trial"] and not t["images"], f"the trial ends {r} {t}")
    r = v("ls -A /mnt/cache | grep arknas; dmsetup ls; losetup -l --noheadings | grep -E 'docker|trial'; systemctl is-active arknas-docker"); check("arknas" not in r.replace("arknas-docker", "") and "inactive" in r and "docker.img" not in r, f"nothing of it stays behind {r}")
    check(same(), "Unraid's image file is the same"); check(v("cat /mnt/cache/appdata/web/new") == "new", "and files in folders stay")
    s, r = b("PUT", "/docker/settings", {"enabled": True}); check(s == 409, f"nothing begins by itself after that {s} {r}")
    v("mkdir -p /run/t; mount -o loop,ro,rescue=nologreplay /mnt/cache/system/docker/docker.img /run/t"); r = v("ls /run/t/containers | wc -l; cat /run/t/volumes/webdata/_data/kept; ls /run/t/volumes/webdata/_data; umount /run/t"); check(r.split()[0] == "3" and "files of web" in r and "new" not in r, f"Unraid finds its containers and volumes as they were {r}")

    # As Unraid would: its file is used there, so the old changes must not be used again.
    for _ in range(30):
        s, c = b("POST", "/takeover", {"folder": "/mnt/cache/stick"}, 60)
        if s == 200: break
        time.sleep(1)
    s, t = b("POST", "/trial"); check(s == 200 and "ended" not in t["trial"], f"it can begin again {s} {t}"); r = done(b("POST", "/takeover/take", {"docker": True, "pool": "cache"}, 90)); k = wait("/docker", runs); check(not r and runs(k) and "files of web" in see(), f"and the containers are back {r}")
    b("PUT", "/docker/settings", {"enabled": False}); wait("/docker", lambda d: d["state"] == "off"); v("mkdir -p /run/t; mount -o loop /mnt/cache/system/docker/docker.img /run/t; echo from Unraid > /run/t/volumes/webdata/_data/kept; umount /run/t; sync"); b("PUT", "/docker/settings", {"enabled": True}); k = wait("/docker", runs); check(runs(k) and "from Unraid" in see(), f"when Unraid has used its file meanwhile, its new contents count {see()}")

    # Staying.
    v("docker exec web sh -c 'echo mine > /data/mine'; sha256sum /mnt/cache/system/docker/docker.img > /run/sums"); reg.make("web", "two"); v(f"systemd-run -q --unit reg2 systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}; sleep 1")
    r = done(b("POST", "/trial/keep")); s, t = b("GET", "/trial"); check(not r and not t["on"] and not t["images"], f"ArkNAS is kept {r} {t}")
    k = wait("/docker", runs); r = v("docker exec web cat /data/mine /version"); check(runs(k) and r.split() == ["mine", "two"] and "files of myapp" in see(), f"containers have own images now, with everything that they kept {r} {see()}"); r = v("ls -d /mnt/cache/.arknas-trial 2>/dev/null; dmsetup ls | grep trial; losetup -l --noheadings | grep docker"); check(not r and same(), f"and Unraid's file isn't used any more, or changed {r}")
    s, r = b("POST", "/array/plans", {"command": "pool create", "pool": "new", "drives": ["SPARE"], "erase_drives": ["SPARE"], "fs": "btrfs"}); check("trial mode" not in str(r), f"nothing is blocked any more {s} {str(r)[:200]}")
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); p.v.off()


def back(first=False):
    """Whether the server may go back to Unraid, and what happens when the disks were used there meanwhile. With a number, only the first."""
    p = PC("03", "back", [("POOLA", 600), ("POOLB", 600)]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); pw = "long enough"; b = Browser(p)
    b("POST", "/auth/setup", {"name": "anna", "password": pw})
    must(p.do("pool create own --disk POOLA --erase POOLA --fs btrfs")); sh(f"tar -C {p.dir} -cf {W}/c.tar config"); p.v.put(W + "/c.tar", "/run/c.tar"); v("mkdir /mnt/own/old; tar -C /mnt/own/old -xf /run/c.tar; sync")
    def ask():
        nonlocal b
        if b("GET", "/pools")[0] == 401: b = Browser(p); b("POST", "/auth/login", {"name": "anna", "password": pw})
        
        for _ in range(60):  # the pool is opened a moment after the start
            s, r = b("POST", "/takeover", {"folder": "/mnt/own/old"}, 60)
            if s == 200: break
            time.sleep(1)
        s, r = b("GET", "/takeover/back"); return s, r if s == 200 else {"answer": str(r), "why": [], "first": [], "look": []}
    s, r = b("GET", "/takeover/back"); check(s == 409, f"it needs Unraid's stick {s} {r}")
    s, r = ask(); check(r["answer"] == "yes", f"while nothing is taken over, yes {r}")
    must(p.do("array import --from /mnt/own/old/config")); must(p.do("array start")); must(p.do("settings set --autostart yes --check off"))
    s, r = ask(); check(r["answer"] == "yes" and any("pool own" in x for x in r["look"]), f"with the array taken over and used, yes {r}")
    p.do("parity check"); s, r = ask(); print("while checking:", r["answer"], r["why"]); p.do("parity cancel")
    p.v.kill(); p.on(); s, r = ask(); check(r["answer"] in ("first", "no") and "parity check" in str(r), f"after a power cut, parity has to be checked first {r}")
    "parity" in str(p.look().get("work")) or p.sure("parity check"); p.ended(); p.wait(lambda a: a["state"] == "started"); s, r = ask(); check(r["answer"] == "yes", f"and then, yes again {r}")

    if first: p.v.off(); return

    # Nobody used the disks meanwhile.
    news = lambda: v("journalctl -b -u arknas-storage -o cat | grep -i 'another system'"); state = lambda: json.loads(v("arknas array status --json"))["state"]
    p.sure("array stop"); time.sleep(6); p.v.kill(); p.on(); p.wait(lambda a: a["state"] == "started", 60); check(state() == "started" and not news(), f"after a clean stop, the array starts by itself {state()} {news()}")
    p.sure("array stop"); time.sleep(3)
    # As Unraid would: start, which mounts the disks, and stop. Nothing is written by anybody.
    r = v("""for s in T03S01 T03S02; do d=$(lsblk -ndo NAME,SERIAL | awk -v s=$s '$2==s {print $1}'); blockdev --setrw /dev/$d /dev/${d}1; mkdir -p /run/m; mount /dev/${d}1 /run/m && findmnt -no FSTYPE,OPTIONS /run/m; umount /run/m; blockdev --setro /dev/${d}1 /dev/$d; done; sync"""); print(r)
    r = v("arknas array start 2>&1 </dev/null"); check("used by another system" in r, f"it's noticed that another system has used the disks: {r[:900]}")
    time.sleep(3); p.v.kill(); p.on(); time.sleep(20); check(state() == "stopped" and "used by another system" in news(), f"and the array doesn't start by itself {state()} {news()[:600]}")
    must(p.do("array start")); a = json.loads(v("arknas array status --json")); check(a["state"] == "started" and a.get("unclean"), f"its owner can start it, and a parity check is due {a['state']} {a.get('unclean')}")
    p.sure("array stop"); time.sleep(6); p.v.kill(); p.on(); p.wait(lambda a: a["state"] == "started", 60); check(state() == "started", f"then all is as usual {state()}")

    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); p.v.off()


def power():
    """The battery backup, with one that is made up: at this server, and at another computer. And groups of containers with a second file."""
    import socketserver, threading
    said = {"ups.status": "OL CHRG", "battery.charge": "100", "battery.runtime": "3600", "ups.load": "20", "ups.model": "Made up"}; asked = []
    class Nut(socketserver.StreamRequestHandler):
        def handle(self):
            for l in self.rfile:
                l = l.decode().strip(); asked.append(l)
                if not said: return
                self.wfile.write(("ERR UNKNOWN-UPS\n" if l != "LIST VAR ups" else "BEGIN LIST VAR ups\n" + "".join(f'VAR ups {k} "{x}"\n' for k, x in said.items()) + "END LIST VAR ups\n").encode())
    class Many(socketserver.ThreadingTCPServer): allow_reuse_address = daemon_threads = True
    n = Many(("127.0.0.1", 0), Nut); threading.Thread(target=n.serve_forever, daemon=True).start()
    p = PC("03", "ups", [("POOLA", 900)]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); pw = "long enough"; b = Browser(p)
    b("POST", "/auth/setup", {"name": "anna", "password": pw})
    def until(test, seconds=60):
        for _ in range(seconds):
            s, x = b("GET", "/ups")
            if s == 200 and test(x): return x
            time.sleep(1)
        print("not as expected:", x, v("journalctl -b -u arknas-manager -u arknas-ups -u arknas-ups-driver -o cat | tail -25")); return x
    s, x = b("GET", "/ups"); check(s == 200 and x["settings"]["mode"] == "off" and "usbhid-ups" in x["drivers"] and not v("pgrep -a upsd; pgrep -a ups; ss -Hltn sport = 3493"), f"at first there's none, and nothing runs for it {s} {x}")
    one = {"charge_percent": 30, "minutes_left": 5, "after_minutes": 0, "cut": False, "share": False}

    # One at USB that isn't there.
    s, x = b("PUT", "/ups", {"mode": "usb", **one}); x = until(lambda x: x.get("why"), 30); check(s == 200 and x.get("why") and not x.get("state"), f"it's said if none is connected {s} {x.get('why')}")
    def told(what, seconds):
        for _ in range(seconds):
            r = json.dumps(b("GET", "/notices")[1])
            if what in r: return r
            time.sleep(1)
        return r
    r = told("doesn't answer", 270); check("doesn't answer" in r and "battery backup" in r, f"and people are told {r[:400]}")
    r = v("ps -o user= -C upsd; systemctl show -p NRestarts arknas-ups; ss -Hltn sport = 3493"); check("127.0.0.1:3493" in r and "0.0.0.0:3493" not in r and "root" not in r, f"its service has no rights, and only this server may ask {r}")

    # One at USB, made up by NUT's own program for that.
    write = lambda **k: v("cat > /run/arknas/ups/auto.new <<'X'\n" + "".join(f"{a.replace('_', '.')}: {c}\n" for a, c in k.items()) + "X\nmv /run/arknas/ups/auto.new /run/arknas/ups/auto")
    write(ups_status="OL", battery_charge="97", battery_runtime="2400", ups_load="25", ups_realpower_nominal="600", ups_model="Pretend")
    s, _ = b("PUT", "/ups", {"mode": "usb", "driver": "dummy-ups", **one, "share": True}); x = until(lambda x: x.get("state")); st = x.get("state") or {}; check(s == 200 and st.get("charge_percent") == 97 and st.get("watts") == 150 and not st["battery"], f"its values are seen {s} {st}")
    r = v("ss -Hltn sport = 3493"); check("0.0.0.0:3493" in r, f"other computers may ask if that's wanted {r}")
    r = v("systemctl restart arknas-manager; sleep 3; systemctl show -p ActiveEnterTimestampMonotonic arknas-ups arknas-manager"); x = until(lambda x: x.get("state")); t_ = [int(a) for a in re.findall(r"=(\d+)", r)]; check(bool(x.get("state")) and t_[0] < t_[1], f"it goes on when the manager starts anew {t_}")

    # One at another computer.
    s, r = b("PUT", "/ups", {"mode": "network", "host": "10.0.2.2", "port": n.server_address[1], "name": "wrong", **one}); x = until(lambda x: x.get("why"), 30); check("no UPS named" in x.get("why", ""), f"a wrong name is said {x.get('why')}")
    s, r = b("PUT", "/ups", {"mode": "network", "host": "10.0.2.2", "port": n.server_address[1], **one}); x = until(lambda x: x.get("state")); check((x.get("state") or {}).get("model") == "Made up" and not v("pgrep -a upsd; ss -Hltn sport = 3493"), f"one at another computer is seen, and nothing runs here {x}")

    # The power fails.
    sh(f"tar -C {p.dir} -cf {W}/c.tar config"); p.v.put(W + "/c.tar", "/run/c.tar"); v("tar -C /run -xf /run/c.tar"); must(p.do("array import --from /run/config")); must(p.do("array start")); must(p.do("settings set --autostart yes --check off"))
    said.update({"ups.status": "OB DISCHRG", "battery.charge": "80", "battery.runtime": "1800"}); x = until(lambda x: (x.get("state") or {}).get("battery")); r = told("The power has failed", 60); check("The power has failed" in r and p.v.p.poll() is None, f"when the power fails, people are told, and the server goes on {r[:300]}")
    said.update({"ups.status": "OL"}); x = until(lambda x: not x["state"]["battery"]); check(not x.get("ending"), "when it's back in time, nothing happens")
    said.update({"ups.status": "OB", "battery.charge": "29"}); t0 = time.time()
    try: p.v.p.wait(timeout=240); r = True
    except Exception: r = False
    check(r, f"when the battery gets low, the server switches itself off, here in {time.time() - t0:.0f} s"); said.update({"ups.status": "OL", "battery.charge": "40"})
    p.on(); b = Browser(p); b("POST", "/auth/login", {"name": "anna", "password": pw}); a = p.wait(lambda a: a["state"] == "started", 90); a = json.loads(v("arknas array status --json")); check(a["state"] == "started" and not a.get("unclean") and "recovery" not in v("journalctl -k -b -o cat | grep -i 'starting recovery'").lower(), f"everything had been closed in order {a['state']} {a.get('unclean')}")
    x = until(lambda x: x.get("state")); check(bool(x.get("state")) and not x.get("ending"), "and it's watched again")

    # A silent one, while there's no power. At this server this time, with the last command to it.
    write = lambda **k: v("cat > /run/arknas/ups/auto.new <<'X'\n" + "".join(f"{a.replace('_', '.')}: {c}\n" for a, c in k.items()) + "X\nmv /run/arknas/ups/auto.new /run/arknas/ups/auto"); v("mkdir -p /run/arknas/ups"); write(ups_status="OL", battery_charge="97")
    s, _ = b("PUT", "/ups", {"mode": "usb", "driver": "dummy-ups", **one, "cut": True}); until(lambda x: x.get("state")); write(ups_status="OB", battery_charge="90"); until(lambda x: (x.get("state") or {}).get("battery"), 90)
    v("systemctl stop arknas-ups")
    try: p.v.p.wait(timeout=240); r = True
    except Exception: r = False
    check(r, "a silent one without power is taken for an empty one"); l = open(p.v.log, errors="replace").read()[-6000:] if hasattr(p.v, "log") else ""; print("the last it said:", l[-1500:])


def tunnel(late=False):
    """The VPN: what each device reaches and what it doesn't, also next to Docker, after a restart, and one from Unraid."""
    p = PC("03", "vpn", [("POOLA", 900)]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); pw = "long enough"; b = Browser(p)
    b("POST", "/auth/setup", {"name": "anna", "password": pw})
    def around():  # a phone outside, a printer at home that doesn't know the VPN, and a page in the internet
        r = v("""mkdir -p /run/www; echo page > /run/www/index.html
for x in "phone veth-o 198.51.100" "printer lan9 192.0.2" "inet veth-i 203.0.113"; do set -- $x; ip netns add $1; ip link add $2 type veth peer name e0 netns $1; ip addr add $3.1/24 dev $2; ip link set $2 up; ip -n $1 addr add $3.2/24 dev e0; ip -n $1 link set e0 up; ip -n $1 link set lo up; done
for n in printer inet; do ip netns exec $n busybox httpd -p 80 -h /run/www; done; curl -s -m 5 http://192.0.2.2/; curl -s -m 5 http://203.0.113.2/"""); assert r.split() == ["page", "page"], r
    def join(text, all_=False):
        if all_: text = re.sub("AllowedIPs = .*", "AllowedIPs = 0.0.0.0/0", text)
        v("ip netns exec phone wg-quick down /run/phone/wgp.conf 2>/dev/null; mkdir -p /run/phone; cat > /run/phone/wgp.conf <<'X'\n" + re.sub("DNS = .*\n", "", text).strip() + "\nX\nchmod 600 /run/phone/wgp.conf"); r = v("ip netns exec phone wg-quick up /run/phone/wgp.conf 2>&1")
        if "rror" in r: print(r)
    def sees():
        r = v("""n() { ip netns exec phone "$@"; }; for i in 1 2 3; do n ping -c1 -W2 10.253.0.1 >/dev/null && break; done
n curl -sk -m 5 -o /dev/null -w '%{http_code} ' https://10.253.0.1/; for x in 192.0.2.2 203.0.113.2 10.253.0.1:8081; do n curl -s -m 4 -o /dev/null -w '%{http_code} ' http://$x/; done"""); return dict(zip(("server", "home", "internet", "container"), (x == "200" for x in r.split())))
    tidy = lambda: v("ip link show wg0 2>&1 | head -1; nft list tables | grep -v 'arknas_firewall$'; iptables -S DOCKER-USER 2>/dev/null | grep wg0")
    s, x = b("GET", "/vpn"); r = tidy(); check(s == 200 and not x["on"] and "does not exist" in r and "arknas" not in r, f"at first it's off, and there's nothing of it {s} {x} {r}")
    # Docker first. It forbids everything that isn't for containers.
    must(p.do("pool create cache --disk POOLA --erase POOLA --fs btrfs")); b("PUT", "/docker/settings", {**b("GET", "/docker/settings")[1], "enabled": True, "pool": "cache"}, 90)
    reg = Images(p); reg.make("web", "one"); v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}")
    for _ in range(60):
        if b("GET", "/docker")[1].get("state") == "running": break
        time.sleep(1)
    s, r = b("PUT", "/docker/stacks/grp", {"name": "grp", "start": True, "compose": "services:\n  a:\n    image: 127.0.0.1:5000/web\n    command: httpd -f -p 80 -h /\n    ports: ['8081:80']\n", "override": "services:\n  a:\n    labels: {extra: yes-it-is}\n"}, 90)
    for _ in range(90):
        if v("curl -s -m 3 -o /dev/null -w '%{http_code}' http://127.0.0.1:8081/etc/passwd") == "200": break
        time.sleep(1)
    r = v("docker inspect -f '{{json .Config.Labels}}' $(docker ps -q) 2>&1; iptables -S FORWARD | head -1"); check("yes-it-is" in r, f"a group's second file counts {s} {r[:500]}"); print(r[-60:]); v("docker exec $(docker ps -q) sh -c 'echo page > /index.html' 2>&1")
    around(); on = {"on": True, "address": "10.253.0.1/24", "port": 51820, "reach": "198.51.100.1"}
    if late: b("PUT", "/vpn", on)
    dev = lambda n, may: b("PUT", "/vpn/devices/" + n, {"may": may, "new": True, "own_password": pw})
    if not late:
     s, r = b("PUT", "/vpn", {**on, "address": "172.17.9.1/24"}); check(s == 409 and "already in the network" in str(r), f"a network that's used is refused {s} {r}")
     s, x = b("PUT", "/vpn", on); check(s == 200 and x["on"] and not x.get("why"), f"it's switched on {s} {x}")
     s, r = b("PUT", "/vpn/devices/Phone", {"may": "server", "new": True, "own_password": "wrong"}); check(s == 403 and not b("GET", "/vpn")[1]["devices"], f"a new device needs one's own password {s}")
     s, x = dev("Phone", "server"); text = x.get("text", ""); join(text); r = sees(); check(s == 200 and x.get("picture") and r == {"server": True, "home": False, "internet": False, "container": True}, f"a device reaches the server and its containers {s} {r}")
     join(text, True); r = sees(); check(r == {"server": True, "home": False, "internet": False, "container": True}, f"and no more, also if it tries {r}")
     b("PUT", "/vpn/devices/Phone", {"may": "network"}); r = sees(); check(r == {"server": True, "home": True, "internet": False, "container": True}, f"another may reach the home's network {r}")
     b("PUT", "/vpn/devices/Phone", {"may": "all"}); r = sees(); check(all(r.values()), f"or everything {r}")
     d = b("GET", "/vpn")[1]; k = v("cat /etc/arknas/vpn.toml; stat -c %a /etc/arknas/vpn.toml; wg show wg0 | head -3"); keys = re.findall(r'(?:key|shared) = "([^"]+)"', k); check(d["devices"][0].get("last") and d["devices"][0]["from"] == "198.51.100.2" and d["devices"][0]["received_bytes"] > 1000 and len(keys) == 2 and not any(x in json.dumps(d) for x in keys) and "\n600" in k, f"it's seen who is connected, and no key {d['devices']}")
     # From outside, nobody cuts their own connection.
     r = v("""cat > /run/c.sh <<'X'
c() { ip netns exec phone curl -sk -m 10 -b /run/jar -c /run/jar -H 'Sec-Fetch-Site: same-origin' -H 'Content-Type: application/json' "$@"; echo; }; u=https://10.253.0.1/api/v1
c -X POST $u/auth/login -d '{"name":"anna","password":"long enough"}'; c -X PUT $u/vpn -d '{"on":false,"address":"10.253.0.1/24","port":51820}'; c -X DELETE $u/vpn/devices/Phone; c -X PUT $u/vpn/devices/Phone -d '{"may":"all","off":true}'
X
bash /run/c.sh"""); check(r.count("lock yourself out") == 3 and b("GET", "/vpn")[1]["on"], f"who is connected by it can't cut that {r[:700]}")
     # Restarts of the service, of Docker, and of the server.
     v("systemctl restart arknas-manager arknas-docker; sleep 25"); r = sees(); check(r["server"] and r["home"] and r["internet"], f"it goes on when services start anew {r}")
    s, x = dev("Laptop", "network"); laptop = x["text"]; p.off() if hasattr(p, "off") else p.v.off(); p.on(); b = Browser(p); b("POST", "/auth/login", {"name": "anna", "password": pw}); around(); time.sleep(15); join(laptop, True); r = sees(); check(r["server"] and r["home"] and not r["internet"], f"and after a restart of the server {r}")
    b("PUT", "/vpn/devices/Laptop", {"may": "network", "off": True}); r = sees(); check(not any(r.values()), f"one that is switched off reaches nothing {r}")
    b("PUT", "/vpn/devices/Laptop", {"may": "network"}); r = sees(); check(r["server"], f"and then again {r}"); s, x = b("DELETE", "/vpn/devices/Laptop"); r = sees(); check(s == 200 and not any(r.values()), f"one that is removed neither {r}")
    s, x = b("DELETE", "/vpn/devices/Phone"); s, x = b("PUT", "/vpn", {**on, "on": False}); r = tidy(); check(s == 200 and "does not exist" in r and "arknas" not in r and "wg0 " not in r, f"switched off, nothing of it is left {r}")
    # One that Unraid had.
    sh(f"tar -C {p.dir} -cf {W}/c.tar config"); p.v.put(W + "/c.tar", "/run/c.tar"); k = v("""mkdir -p /mnt/cache/old; cd /mnt/cache/old; tar -xf /run/c.tar; mkdir -p config/wireguard/peers; umask 77; a=$(wg genkey); p=$(wg genkey); s=$(wg genpsk)
printf '[Interface]\r\n#Home\r\nPrivateKey=%s\r\nAddress=10.253.0.1\r\nListenPort=51999\r\nPostUp=touch /run/bad\r\n\r\n[Peer]\r\n#Old phone\r\nPublicKey=%s\r\nPresharedKey=%s\r\nAllowedIPs=10.253.0.2/32\r\n' "$a" "$(echo $p | wg pubkey)" "$s" > config/wireguard/wg0.conf
printf 'Endpoint:0="198.51.100.1"\r\nNetwork:0="10.253.0.0/24"\r\n' > config/wireguard/wg0.cfg
printf '[Interface]\nPrivateKey = %s\nAddress = 10.253.0.2/32\n\n[Peer]\nPublicKey = %s\nPresharedKey = %s\nEndpoint = 198.51.100.1:51999\nAllowedIPs = 10.253.0.0/24, 192.0.2.0/24\n' "$p" "$(echo $a | wg pubkey)" "$s" | tee config/wireguard/peers/peer-x-wg0-1.conf; sync""")
    s, c = b("POST", "/takeover", {"folder": "/mnt/cache/old"}, 60); r = v("find /run/arknas/manager/private/unraid -path '*wireguard*' -type f -size +0 -name '*.conf'"); check(s == 200 and c.get("vpn") and not c["vpn"]["here"] and not r, f"Unraid's VPN is seen, and its keys aren't copied {s} {c.get('vpn')} {r}")
    s, r = b("POST", "/takeover/take", {"vpn": True}, 60); join(k); x = b("GET", "/vpn")[1]; r2 = sees(); check(s == 200 and x["on"] and x["port"] == 51999 and x["devices"][0]["name"] == "Old phone" and x["devices"][0]["may"] == "network" and r2["server"] and r2["home"] and not v("ls /run/bad 2>/dev/null"), f"its devices go on working {s} {r} {x} {r2}")
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); p.v.off()


def guests(late=False):
    """Drives that belong to nothing, and shares of other computers: plugged in, opened, changed, pulled out, and never changed unasked."""
    p = PC("03", "guests", [("POOLA", 900), ("OLDXFS", 400), ("OLDEXT", 200), ("WINDOWS", 200), ("STICK", 200), ("MAC", 200), ("LOCKED", 200)]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); pw = "long enough"; b = Browser(p)
    b("POST", "/auth/setup", {"name": "anna", "password": pw})
    sh(f"tar -C {p.dir} -cf {W}/c.tar config"); p.v.put(W + "/c.tar", "/run/c.tar"); v("tar -C /run -xf /run/c.tar"); must(p.do("settings set --check off --sleep never")); must(p.do("array import --from /run/config")); must(p.do("array start")); must(p.do("pool create cache --disk POOLA --erase POOLA --fs btrfs"))
    for d in glob.glob(os.path.dirname(os.path.abspath(__file__)) + "/debs/*.deb"): p.v.put(d, "/run/" + os.path.basename(d).split("_")[0] + ".deb")
    v("mkdir -p /run/c; mkdir -p /run/c/usr/bin; install -m755 /run/smbclient.py /run/c/usr/bin/smbclient; for d in exfatprogs ntfs-3g libntfs-3g89t64; do dpkg -x /run/$d.deb /run/c; done")
    p.v.put(os.path.dirname(os.path.abspath(__file__)) + "/debs/mac.xz", "/run/mac.xz")
    dev = lambda s: v(f"lsblk -dno NAME,SERIAL | awk '$2==\"{s}\" {{print $1}}'").strip()
    pull = lambda *ss: v("; ".join(f"echo 1 > /sys/block/{dev(s)}/device/delete" for s in ss))
    plug = lambda: v("for h in /sys/class/scsi_host/*/scan; do echo '- - -' > $h; done; udevadm settle; sleep 2")
    def look(): return b("GET", "/guests")[1]
    def of(fs, x=None): return next((y for d in (x or look())["drives"] for y in d["parts"] if y["filesystem"] == fs), {})
    def until(test, seconds=45):
        for _ in range(seconds):
            x = look()
            if test(x): return x
            time.sleep(1)
        print("not as expected:", json.dumps(x)[:3000], v("journalctl -b -u arknas-storage -o cat | tail -15")); return x
    def do(m, path, body=None): s, r = b(m, "/guests" + path, body, 100); return s, r if s == 200 else r.get("error", r)
    opened = lambda fs, write=False, sure=False: do("POST", f"/drives/{of(fs)['id']}/open", {"write": write, "sure": sure}); closed = lambda fs: do("POST", f"/drives/{of(fs)['id']}/close")

    # Somebody else's drives. Two of them were never closed.
    r = v(f"""export LD_LIBRARY_PATH=$(echo /run/c/usr/lib/*-gnu):$(echo /run/c/lib/*-gnu) PATH=$PATH:/run/c/usr/sbin:/run/c/sbin; mkdir -p /run/m; set -e
f() {{ d=/dev/$(lsblk -dno NAME,SERIAL | awk -v s=$1 '$2==s {{print $1}}'); blockdev --setrw $d; echo ",,$2" | sfdisk -q --label ${{3:-gpt}} $d; udevadm settle; blockdev --setrw ${{d}}1; }}
f OLDXFS L; mkfs.xfs -q ${{d}}1; mount -t xfs ${{d}}1 /run/m; echo first > /run/m/file; umount /run/m; mount -t xfs ${{d}}1 /run/m; echo second > /run/m/two; sync -f /run/m; mkdir /run/m/dirty
f OLDEXT L; mkfs.ext4 -q -L "My old/../ disk" ${{d}}1; mkdir /run/n; mount -t ext4 ${{d}}1 /run/n; echo ext > /run/n/file; sync -f /run/n; echo more > /run/n/more; sync -f /run/n
f WINDOWS 7 dos; mkntfs -q -Q -L Windows ${{d}}1; f STICK 7 dos; mkfs.exfat -L Holiday ${{d}}1 >/dev/null; d=/dev/$(lsblk -dno NAME,SERIAL | awk '$2=="MAC" {{print $1}}'); blockdev --setrw $d; xz -dc /run/mac.xz > $d
f LOCKED L; echo -n secret | cryptsetup luksFormat -q --pbkdf pbkdf2 ${{d}}1 -; echo fine""", 200); assert r.endswith("fine"), r
    all_ = ["OLDXFS", "OLDEXT", "WINDOWS", "STICK", "MAC", "LOCKED"]; pull(*all_); v("umount -l /run/m /run/n; sleep 1"); plug()
    if not late:
        sums = lambda *ss: v("for s in %s; do d=$(lsblk -dno NAME,SERIAL | awk -v s=$s '$2==s {print $1}'); sha256sum < /dev/$d; done" % " ".join(ss or all_)); before = sums()
        s, x = b("GET", "/guests"); names = {y["filesystem"]: y["settings"]["name"] for d in x["drives"] for y in d["parts"]}; check(s == 200 and set(names) == {"xfs", "ext4", "ntfs", "exfat", "hfsplus", "encrypted"} and len(x["drives"]) == 6 and not x["problems"], f"drives that belong to nothing are found, and no others {s} {names}")
        check(names["ext4"] == "My_old_.._disk" or re.fullmatch(r"[\w.+-]+", names["ext4"]) and ".." not in names["ext4"] and "__" not in names["ext4"], f"a strange label becomes a usable name {names['ext4']}")
        r = v("mount | grep /mnt/disks/; " + "; ".join(f"blockdev --getro /dev/{dev(s)}" for s in all_)); check(r.split() == ["1"] * 6, f"nothing is opened by itself, and nothing can be written {r}"); v("mkdir /mnt/disks/x; true")
        check(not v("ls /mnt/disks 2>&1 | grep x$"), "nobody can write in the empty folders")
        # All are opened to read.
        rs = [opened(f) for f in ("xfs", "ext4", "ntfs", "exfat", "hfsplus")]; x = look(); r = v("cat /mnt/disks/*/file; for d in /mnt/disks/*; do touch $d/new 2>&1; done | grep -vc Read-only; mount | grep /mnt/disks/"); check(all(s == 200 for s, _ in rs) and {"ext", "first", "mac"} <= set(r.split("\n")), f"all of them open {[r for s, r in rs if s != 200]} {r}")
        check("\n0\n" in r and all(y["at"] and not y["write"] for d in x["drives"] for y in d["parts"] if y["filesystem"] != "encrypted"), "and nothing on them can be changed")
        s, r = opened("encrypted"); check(s == 409 and "encrypted" in r, f"an encrypted one isn't opened {s} {r}")
        for f in ("xfs", "ext4", "ntfs", "exfat", "hfsplus"): s, r = closed(f); s == 200 or print(f, r)
        check(sums() == before and not v("mount | grep /mnt/disks/; ls /mnt/disks"), "not one byte on them is different afterwards, also on those that had never been closed")
        # Changes.
        s, r = opened("xfs", True); s2, r2 = opened("hfsplus", True); check(s == 409 and "parity" in r and s2 == 409, f"a risk is told, and a Mac's drive isn't changed {s} {r} {s2} {r2}")
    rs = [opened(f, True, True) for f in ("xfs", "ext4", "ntfs", "exfat")]; check(all(s == 200 for s, _ in rs), f"others can be opened for changes {[r for s, r in rs if s != 200]}")
    r = v("cat /mnt/disks/*/two /mnt/disks/*/more; for d in /mnt/disks/*; do runuser -u nobody -- sh -c \"echo new > '$d/new'\" 2>&1; stat -c '%U:%G %a' $d/new; done; mount | grep -c '/mnt/disks.*nosuid,nodev'"); print(r); check("shared:users 777" in r and "nobody:nogroup" in r and "\n5" in r and "second" in r and "more" in r, "containers and people may write on those that know no owners")
    if not late: v("systemd-run -q --unit hold sh -c 'exec sleep 1000 < /mnt/disks/Holiday/new'; sleep 1"); s, r = closed("exfat"); check(s == 409 and "sleep" in r, f"what is used isn't closed, and it's said by whom {s} {r}"); v("systemctl stop hold")
    rs = [closed(f) for f in ("xfs", "ext4", "ntfs", "exfat")]; r = v("; ".join(f"blockdev --getro /dev/{dev(s)}" for s in all_)); check(all(s == 200 for s, _ in rs) and r.split() == ["1"] * 6, f"after that, nothing can be written any more {rs if any(s != 200 for s, _ in rs) else ''} {r}")
    # By itself, with a share and a container.
    reg = Images(p); reg.make("web", "one"); v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}")
    b("PUT", "/docker/settings", {**b("GET", "/docker/settings")[1], "enabled": True, "pool": "cache"}, 90); smb = {"export": "yes", "security": "public", "read": [], "write": [], "time_machine": False, "time_machine_size": "0", "names": "auto"}
    s, r = do("PUT", f"/drives/{of('exfat')['id']}", {"name": "Photos", "auto": True, "write": True, "smb": smb}); check(s == 200, f"its settings are kept {s} {r if s != 200 else ''}")
    for _ in range(60):
        if b("GET", "/docker")[1].get("state") == "running": break
        time.sleep(1)
    s, r = b("PUT", "/docker/apps", {"app": {"name": "web", "image": "127.0.0.1:5000/web:latest", "network": "bridge", "restart": "crash", "start": True, "order": 1, "folders": [{"outside": "/mnt/disks/Photos", "inside": "/photos"}]}}, 90)
    run = lambda: v("docker inspect -f '{{.State.Running}}' web 2>&1"); time.sleep(20); why = next((a.get("why") for a in b("GET", "/docker")[1]["apps"]), None); check(run() != "true" and "isn't open" in (why or ""), f"a container waits for its drive {run()} {why}")
    pull("STICK"); time.sleep(8); plug(); x = until(lambda x: of("exfat", x).get("at")); check(of("exfat", x).get("at") == "/mnt/disks/Photos" and of("exfat", x)["write"], "it's opened when it's plugged in")
    for _ in range(60):
        if run() == "true": break
        time.sleep(1)
    check(run() == "true" and "new" in v("docker exec web ls /photos"), "and the container starts"); smbc = lambda c, share="Photos", u="-N": v(f"cd /run; LD_LIBRARY_PATH=$(echo /run/c/usr/lib/*-gnu) timeout 60 /run/c/usr/bin/smbclient '//127.0.0.1/{share}' {u} -c '{c}' 2>&1", 90)
    time.sleep(5); r = smbc("put /etc/hostname from-afar; ls"); check("from-afar" in r and "new" in r, f"people use it over the network {r}")
    v("systemctl restart arknas-storage; sleep 12"); p.ready(); x = look(); check(of("exfat", x).get("at") and of("exfat", x)["write"] and run() == "true", "it stays open when the service starts anew")
    if late: p.v.off(); return
    # It's pulled out in the middle of something.
    v("systemd-run -q --unit busy sh -c 'while :; do head -c 3000000 /dev/urandom > /mnt/disks/Photos/big || exit; done'; sleep 3"); pull("STICK"); x = until(lambda x: x["problems"] and not v("mount | grep /mnt/disks/Photos")); time.sleep(12); r = smbc("ls")
    check("unplugged while" in str(x["problems"]) and not v("mount | grep /mnt/disks/; ls /mnt/disks") and run() != "true" and "changes may be missing" in str(x["problems"]) and ("BAD_NETWORK" in r or "REFUSED" in r or "error(111)" in r), f"pulled out while it's used: everything lets go of it {x['problems']} {run()} {r[:200]}")
    for _ in range(90):
        r = json.dumps(b("GET", "/notices")[1])
        if "unplugged while" in r: break
        time.sleep(2)
    check("unplugged while" in r, "and people are told"); plug(); x = until(lambda x: of("exfat", x).get("at")); r = v("cat /mnt/disks/Photos/new; ls /mnt/disks/Photos"); check(of("exfat", x).get("at") and "new" in r and not x["problems"], f"and it's back when it's plugged in again {r}")
    s, r = closed("exfat"); time.sleep(25); x = look(); check(s == 200 and not of("exfat", x).get("at") and run() != "true", f"closed by somebody, it stays closed, and the container ended {s} {r if s != 200 else ''}")
    v("systemctl restart arknas-storage; sleep 25"); p.ready(); check(not of("exfat").get("at"), "also when the service starts anew")

    s, r = opened("xfs", True, True); check(s == 200, f"a second one is open when the server is switched off {s} {r if s != 200 else ''}")
    # It's switched off with all of that still open.
    t = time.time(); v("systemctl poweroff")
    try: p.v.p.wait(timeout=400); r = True
    except Exception: r = False
    check(r, f"the server switches itself off all the same, in {time.time() - t:.0f} s"); p.on(); b = Browser(p); b("POST", "/auth/login", {"name": "anna", "password": pw})
    r = v("journalctl -k -b -o cat | grep -i 'starting recovery'"); x = until(lambda x: of("exfat", x).get("at"), 90); check(not r and of("exfat", x).get("at") and not of("xfs", x).get("at"), f"and afterwards, what should be open is open again {r}")
    s, _ = opened("xfs"); r = v("cat /mnt/disks/*/file; dmesg | grep -i 'ing recovery'"); s2, _ = closed("xfs"); s3, _ = opened("xfs", True, True); r += v("dmesg | grep -i 'ing recovery'"); check(s == s2 == s3 == 200 and "first" in r and "ing recovery" not in r.lower(), f"and the disk had been closed in order {s} {r}")
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); p.v.off()


def wall(late=False):
    """The firewall: what the home, the internet, and containers reach, also after restarts, and that nobody locks themselves out."""
    p = PC("03", "wall", [("POOLA", 900)]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); pw = "long enough"; b = Browser(p); d = os.path.dirname(os.path.abspath(__file__)) + "/debs/"
    b("POST", "/auth/setup", {"name": "anna", "password": pw}); must(p.do("pool create cache --disk POOLA --erase POOLA --fs btrfs"))
    def around():  # a computer at home, and one in the internet, which comes through the router
        v("""for n in home router out; do ip netns add $n; ip -n $n link set lo up; done
ip link add lan9 type bridge; ip addr add 192.168.77.1/24 dev lan9; ip link set lan9 up
for n in home:2 router:254; do ip link add v-${n%:*} type veth peer name e0 netns ${n%:*}; ip link set v-${n%:*} master lan9 up; ip -n ${n%:*} addr add 192.168.77.${n#*:}/24 dev e0; ip -n ${n%:*} link set e0 up; done
ip -n router link add e1 type veth peer name e0 netns out; ip -n router addr add 198.51.100.1/24 dev e1; ip -n router link set e1 up; ip -n out addr add 198.51.100.2/24 dev e0; ip -n out link set e0 up; ip -n out route add default via 198.51.100.1
ip netns exec router sysctl -qw net.ipv4.ip_forward=1; ip route add 198.51.100.0/24 via 192.168.77.254; iptables -I FORWARD -i lan9 -o lan9 -j ACCEPT 2>/dev/null
systemd-run -q --unit own busybox httpd -f -p 9999 -h /etc/apt; sleep 2""")
    names = {80: "web", 443: "safe", 22: "ssh", 445: "smb", 2049: "nfs", 20048: "mountd", 8081: "bridged", 8090: "host", 9999: "own"}
    def sees(who):
        r = v(f"""for x in {' '.join(map(str, names))}; do ip netns exec {who} timeout 3 busybox nc -w 2 192.168.77.1 $x < /dev/null >/dev/null 2>/run/e && echo $x; done; true"""); return {names[int(x)] for x in r.split()}
    b("PUT", "/docker/settings", {**b("GET", "/docker/settings")[1], "enabled": True, "pool": "cache"}, 90); reg = Images(p); reg.make("web", "one"); v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}")
    def ready():
        for _ in range(90):
            if v("docker ps -q | wc -l") == "2": break
            time.sleep(1)
        v("docker exec -d host /mcast")
    for _ in range(60):
        if b("GET", "/docker")[1].get("state") == "running": break
        time.sleep(1)
    for a in ({"name": "bridged", "network": "bridge", "ports": [{"outside": 8081, "inside": 80, "protocol": "tcp"}], "command": "httpd -f -p 80 -h /"}, {"name": "host", "network": "host", "command": "httpd -f -p 8090 -h /"}): s, r = b("PUT", "/docker/apps", {"app": {"image": "127.0.0.1:5000/web:latest", "restart": "crash", "start": True, "order": 1, **a}}, 90); s in (200, 202) or print(s, r)
    for _ in range(60):
        if v("docker ps -q | wc -l") == "2": break
        time.sleep(1)
    p.v.put(d + "mcast", "/run/mcast"); v("chmod 755 /run/mcast; docker cp /run/mcast host:/mcast"); ready(); around()
    smb = {"export": "yes", "security": "public", "read": [], "write": [], "time_machine": False, "time_machine_size": "0", "names": "auto"}
    b("PUT", "/shares/Films", {"name": "Films", "placement": {"primary": "pool:cache"}, "smb": smb, "nfs": {"export": "yes", "security": "public", "read": [], "write": []}}); time.sleep(12)
    usual = {"web", "safe", "ssh", "smb", "nfs", "mountd", "bridged", "host"}
    if not late:
        s, x = b("GET", "/firewall"); check(s == 200 and not x["off"] and not x["everyone"] and "192.168.77.0/24" in x["home"], f"it's on without doing anything {s} {x.get('home')}")
        h, o = sees("home"), sees("out"); check(h == usual, f"from home, all that the server offers can be reached, and nothing else {h}"); check(o == {"bridged", "host"}, f"from the internet, only containers {o}")
        t = time.time(); r = v("ip netns exec home busybox nc -w 9 192.168.77.1 9999 </dev/null 2>&1; echo"); t = time.time() - t; check(t < 5, f"who tries a closed port from home is told at once {t:.1f} s {r}")
        r = v("rpcinfo -p 127.0.0.1 | awk '{print $4, $5}' | sort -u; ip netns exec home ping -c1 -W2 192.168.77.1 | grep -c ' 0% packet'; mkdir -p /run/n; nsenter --net=/run/netns/home mount -t nfs -o vers=3,nolock,soft,timeo=50 192.168.77.1:/mnt/user/Films /run/n 2>&1; touch /run/n/three; umount /run/n; ls /mnt/user/Films"); print(r); ps_ = {int(x.split()[0]) for x in r.split("\n") if re.fullmatch(r"\d+ \w+", x)}; check(ps_ <= {111, 2049, 20048, 20049, 20050} and 20050 in ps_ and "three" in r and "\n1\n" in r, f"NFS's old version works too, with ports that are known {ps_}")
        r = v("docker exec host ls /mcast; timeout 6 ip netns exec home /run/mcast 192.168.77.2 2>&1"); check("me 192.168.77.1:1900" in r, f"programs in containers still find televisions and the like {r}")
        put = lambda **k: b("PUT", "/firewall", {"off": False, "everyone": False, **k})
        s, r = put(ports=[{"port": 9999, "protocol": "tcp", "what": "Mine"}]); h, o = sees("home"), sees("out"); check(s == 200 and h == usual | {"own"} and o == {"bridged", "host"}, f"a port of one's own can be opened for the home {s} {h} {o}")
        s, r = put(networks=["198.51.100.2"]); o = sees("out"); check(s == 200 and o == usual, f"another network can count as home {s} {o}")
        r = v("""c() { ip netns exec out curl -sk -m 10 -b /run/jar -c /run/jar -H 'Sec-Fetch-Site: same-origin' -H 'Content-Type: application/json' "$@"; echo; }; u=https://192.168.77.1/api/v1
    c -X POST $u/auth/login -d '{"name":"anna","password":"long enough"}'; c -X PUT $u/firewall -d '{"off":false,"everyone":false}'; c $u/firewall"""); check("your own computer (198.51.100.2)" in r and '"networks":["198.51.100.2/32"]' in r.replace(" ", ""), f"nobody locks themselves out {r[-900:-500]}")
        s, r = put(everyone=True); o = sees("out"); check(s == 200 and o == usual, f"everybody can be let in {o}"); s, r = put(); o = sees("out"); check(o == {"bridged", "host"}, f"and kept out again {o}")
        s, r = put(networks=["0.0.0.0/0"]); check(s == 409, f"but not by mistake {r}")
        s, r = b("PUT", "/vpn", {"on": True, "address": "10.253.0.1/24", "port": 51820, "reach": "198.51.100.1"}); time.sleep(11); r = v("nft list table inet arknas_firewall | grep 51820"); check(s == 200 and "accept" in r, f"the VPN's port opens with the VPN {r}")
    # Restarts.
    v("systemctl restart arknas-docker; sleep 5"); ready(); time.sleep(12); h, o = sees("home"), sees("out"); check(h == usual and o == {"bridged", "host"}, f"after a restart of Docker, its containers are still reached {h} {o}")
    if late: p.v.off(); return
    v("nft flush ruleset"); time.sleep(13); o = v("nft list table inet arknas_firewall | grep -c 'policy drop'"); check(o == "1", "it comes back if something removes it")
    v("systemctl kill -s KILL arknas-manager; sleep 1"); o = v("nft list table inet arknas_firewall | grep -c 'policy drop'"); check(o == "1", "it stays while the service is gone"); time.sleep(5)
    v("arknas-manager firewall-off"); time.sleep(12); h = sees("out"); s, x = b("GET", "/firewall"); check("own" in h and x.get("paused"), f"whoever sits at the server can switch it off {h} {x.get('paused')}")
    p.v.off(); p.on(); v("ls >/dev/null"); r = v("nft list table inet arknas_firewall | grep -c 'policy drop'"); b = Browser(p); b("POST", "/auth/login", {"name": "anna", "password": pw})
    for _ in range(90):
        if v("docker ps -q 2>/dev/null | wc -l") == "2": break
        time.sleep(1)
    around(); time.sleep(12); h, o = sees("home"), sees("out"); check(r == "1" and h == usual and o == {"bridged", "host"}, f"after a restart of the server it's on again {r} {h} {o}")
    s, x = put(off=True); o = v("nft list table inet arknas_firewall 2>&1 | head -1"); check(s == 200 and "No such" in o and "own" in sees("out"), f"it can be switched off for good {o}")
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); p.v.off()


def tail():
    """Tailscale, with a control server of our own: signing in, what other devices reach, restarts, signing out, and that nothing stays."""
    p = PC("03", "tail", [("POOLA", 900)]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); pw = "long enough"; b = Browser(p); d = os.path.dirname(os.path.abspath(__file__)) + "/debs/"
    port = 8700 + p.v.port % 50; H = W + "/head"; sh(f"pkill -f '{H}/[c]onf'; rm -rf {H}; mkdir -p {H}")
    open(H + "/derp", "w").write("regions:\n  900:\n    regionid: 900\n    regioncode: none\n    regionname: None\n    nodes:\n      - name: 900a\n        regionid: 900\n        hostname: derp.invalid\n        ipv4: 192.0.2.250\n")
    open(H + "/policy", "w").write(json.dumps({"groups": {}, "acls": [{"action": "accept", "src": ["*"], "dst": ["*:*"]}], "autoApprovers": {"routes": {"192.168.77.0/24": ["anna@"]}, "exitNode": ["anna@"]}}))
    open(H + "/conf.yaml", "w").write(f"""server_url: http://10.0.2.2:{port}
listen_addr: 127.0.0.1:{port}
metrics_listen_addr: 127.0.0.1:{port + 100}
grpc_listen_addr: 127.0.0.1:{port + 200}
noise: {{private_key_path: {H}/noise}}
prefixes: {{v4: 100.64.0.0/10, v6: "fd7a:115c:a1e0::/48", allocation: sequential}}
derp: {{server: {{enabled: false}}, urls: [], paths: [{H}/derp], auto_update_enabled: false}}
disable_check_updates: true
database: {{type: sqlite, sqlite: {{path: {H}/db}}}}
policy: {{mode: file, path: {H}/policy}}
dns: {{magic_dns: false, base_domain: tail.example, override_local_dns: false, nameservers: {{global: []}}}}
unix_socket: {H}/sock
unix_socket_permission: "0700"
logtail: {{enabled: false}}
""")
    head = subprocess.Popen([d + "headscale", "-c", H + "/conf.yaml", "serve"], stdout=open(H + "/log", "w"), stderr=subprocess.STDOUT); hs = lambda *a: subprocess.run([d + "headscale", "-c", H + "/conf.yaml", "-o", "json", *a], capture_output=True, text=True); time.sleep(4)
    r = hs("users", "create", "anna"); head.poll() is None or print(open(H + "/log").read()[-2000:]); r.returncode and print(r)
    join = lambda url: hs("auth", "register", "--user", "anna", "--auth-id", url.split("/")[-1])
    b("POST", "/auth/setup", {"name": "anna", "password": pw}); must(p.do("pool create cache --disk POOLA --erase POOLA --fs btrfs"))
    b("PUT", "/docker/settings", {**b("GET", "/docker/settings")[1], "enabled": True, "pool": "cache"}, 90); reg = Images(p); reg.make("web", "one"); v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}")
    for _ in range(60):
        if b("GET", "/docker")[1].get("state") == "running": break
        time.sleep(1)
    b("PUT", "/docker/apps", {"app": {"name": "web", "image": "127.0.0.1:5000/web:latest", "restart": "crash", "start": True, "order": 1, "network": "bridge", "ports": [{"outside": 8081, "inside": 80, "protocol": "tcp"}], "command": "httpd -f -p 80 -h /"}}, 90)
    def around():  # a laptop elsewhere, a printer at home, and a page in the internet
        v("""mkdir -p /run/www /run/lap; echo page > /run/www/index.html
for x in "laptop veth-o 198.51.100" "printer lan9 192.168.77" "inet veth-i 203.0.113"; do set -- $x; ip netns add $1; ip link add $2 type veth peer name e0 netns $1; ip addr add $3.1/24 dev $2; ip link set $2 up; ip -n $1 addr add $3.2/24 dev e0; ip -n $1 link set e0 up; ip -n $1 link set lo up; done
ip -n inet addr add 198.18.0.5/32 dev lo; ip route add 198.18.0.5 via 203.0.113.2; ip -n laptop route add default via 198.51.100.1; sysctl -qw net.ipv4.ip_forward=1; iptables -t nat -I POSTROUTING -s 198.51.100.0/24 -d 10.0.2.0/24 -j MASQUERADE; iptables -I FORWARD -i veth-o -d 10.0.2.2 -j ACCEPT; iptables -I FORWARD -o veth-o -s 10.0.2.2 -j ACCEPT
for n in printer inet; do ip netns exec $n busybox httpd -p 80 -h /run/www; done
systemd-run -q --unit laptop ip netns exec laptop /run/arknas/extra/tailscale/usr/sbin/tailscaled --state=/etc/laptop --statedir=/run/lap --socket=/run/lap/s --tun=ts1 --port=0; sleep 3""")
    lap = lambda c, t=60: v(f"ip netns exec laptop tailscale --socket=/run/lap/s {c} 2>&1", t)
    def until(test, seconds=60):
        for _ in range(seconds):
            s, x = b("GET", "/tailscale")
            if s == 200 and test(x): return x
            time.sleep(1)
        print("not as expected:", x, v("journalctl -b -u arknas-manager -u arknas-tailscale -o cat | tail -25"), open(H + "/log").read()[-1500:]); return x
    def sees(ip):
        r = v(f"""n() {{ ip netns exec laptop "$@"; }}; for i in 1 2 3 4 5; do n ping -c1 -W2 {ip} >/dev/null && break; done
n curl -sk -m 5 -o /dev/null -w '%{{http_code}} ' https://{ip}/; for x in {ip}:8081/version 192.168.77.2 198.18.0.5; do n curl -s -m 4 -o /dev/null -w '%{{http_code}} ' http://$x; done"""); return dict(zip(("server", "container", "home", "internet"), (x == "200" for x in r.split())))
    left = lambda: v("ip link show tailscale0 2>&1 | head -1; pgrep -a -f '[t]ailscaled.*tailscale0'; iptables-save | grep -i 'ts-'; nft list ruleset 2>/dev/null | grep -i 'ts-\\|tailscale\\|41641'; ip rule | grep 52")
    pack_(p, b, "tailscale", sorted(glob.glob(OUT + "/packages/tailscale-*.pkg"))[-1]); s, x = b("GET", "/tailscale"); r = left(); check(s == 200 and not x["on"] and x["state"] == "off" and "does not exist" in r and "\n" not in r, f"at first it's off, and there's nothing of it {s} {r}")
    on = {"on": True, "server": f"http://10.0.2.2:{port}", "networks": [], "exit": False, "accept": False, "names": False}
    s, x = b("PUT", "/tailscale", on); x = until(lambda x: x.get("sign_in")); u = x.get("sign_in", ""); time.sleep(12); check(x["state"] == "sign-in" and u.startswith(on["server"]) and b("GET", "/tailscale")[1].get("sign_in") == u, f"it gives a page to sign in, and keeps to it {s} {u}")
    r = join(u); x = until(lambda x: x["state"] == "connected"); ip = (x.get("ips") or [""])[0]; check(x["state"] == "connected" and ip.startswith("100.64."), f"after that it's connected {r.stdout[:100]} {r.stderr[:200]} {x}")
    around(); v(f"systemd-run -q --unit lapup ip netns exec laptop tailscale --socket=/run/lap/s up --login-server={on['server']} --accept-routes --hostname=laptop"); u = ""
    for _ in range(30):
        u = json.loads(lap("status --json") or "{}").get("AuthURL") or ""
        if u: break
        time.sleep(1)
    r = join(u); x = until(lambda x: any(y["name"] == "laptop" and y["online"] for y in x["devices"])); y = next((y for y in x["devices"] if y["name"] == "laptop"), {}); check(x["suffix"] == "tail.example" and x["online"] and x["listed"] and not x["lock"]["on"] and x["lock"]["own"] and y.get("dns") == "laptop.tail.example" and len(y.get("ips", [])) == 2, f"it tells everything about the network and the device {x}"); r = sees(ip); check(r == {"server": True, "container": True, "home": False, "internet": False} and any(y["name"] == "laptop" for y in x["devices"]), f"another device reaches the server and its containers, and no more {r} {x['devices']}")
    s, _ = b("PUT", "/tailscale", {**on, "networks": ["home"], "exit": True}); time.sleep(15); r = sees(ip); check(s == 200 and r["home"] and r["server"] and not r["internet"], f"it reaches the home's network if that's allowed {s} {r}")
    check(v("cat /proc/sys/net/ipv6/conf/all/forwarding") == "1" and "doesn't pass on" not in str(b("GET", "/tailscale")[1].get("notes")), "whoever goes to the internet through it can use both kinds of addresses")
    lap(f"set --exit-node={ip}"); time.sleep(3); r = sees(ip); check(r["internet"] and r["home"], f"and the internet {r} {lap('status') if not r['internet'] else ''}"); lap("set --exit-node=")
    r = v(f"""c() {{ ip netns exec laptop curl -sk -m 10 -b /run/jar -c /run/jar -H 'Sec-Fetch-Site: same-origin' -H 'Content-Type: application/json' "$@"; echo; }}; u=https://{ip}/api/v1
c -X POST $u/auth/login -d '{{"name":"anna","password":"long enough"}}'; c -X PUT $u/tailscale -d '{{"on":false}}'; c -X POST $u/tailscale/sign-out"""); check(r.count("lock yourself out") == 2, f"who is connected by it can't cut that {r[-500:]}")
    s, _ = b("PUT", "/tailscale", {**on, "server": "https://other.example"}); check(s == 409, "another server only after signing out"); b("PUT", "/tailscale", on); time.sleep(12); r = sees(ip); check(r == {"server": True, "container": True, "home": False, "internet": False}, f"and what was allowed can be taken back {r}")
    reach_(b, v, lap, until, sees, ip, on)
    v("systemctl restart arknas-manager"); time.sleep(8); b = Browser(p); b("POST", "/auth/login", {"name": "anna", "password": pw}); check(sees(ip)["server"], "it goes on when the service starts anew")
    r = v("cat /etc/arknas/tailscale/state | head -c 80; stat -c '%a %U' /etc/arknas/tailscale /etc/arknas/tailscale/state"); check("700 root\n600 root" in r, f"only the system reads its key {r[-40:]}")
    must(p.do("settings set --autostart no")); time.sleep(3); p.v.kill(); p.on(); b = Browser(p); b("POST", "/auth/login", {"name": "anna", "password": pw}); x = until(lambda x: x["state"] == "connected", 90); check(x["state"] == "connected" and x["ips"][0] == ip, f"after a power cut it's the same device, without signing in again {x['state']} {x.get('ips')}")
    around(); time.sleep(5); r = sees(ip); check(r["server"], f"and is reached again {r}")
    s, x = b("POST", "/tailscale/sign-out"); x = until(lambda x: x["state"] == "sign-in"); r = sees(ip); check(s == 200 and x["state"] == "sign-in" and not r["server"], f"signed out, nobody reaches it by that {s} {x['state']} {r}")
    v("systemctl stop laptop"); s, x = b("PUT", "/tailscale", {**on, "on": False}); time.sleep(12); r = left(); check(s == 200 and "does not exist" in r and "tailscaled" not in r and "41641" not in r and "ts-" not in r and "52" not in r, f"switched off, nothing of it is left {s} {r}")
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); p.v.off(); head.terminate()


def afar():
    """The power fails while nobody is at home: people are told, and unlock the storage with a phone over the VPN."""
    p = PC("03", "afar", [("POOLA", 900)]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); pw = "long enough"; b = Browser(p)
    b("POST", "/auth/setup", {"name": "anna", "password": pw})
    v("printf 'my passphrase' > /run/key"); must(p.do("pool create safe --disk POOLA --erase POOLA --fs btrfs --encrypt --key-file /run/key")); v("echo kept > /mnt/safe/file; sync")
    b("PUT", "/vpn", {"on": True, "address": "10.253.0.1/24", "port": 51820, "reach": "198.51.100.1"}); s, r = b("PUT", "/vpn/devices/Phone", {"may": "server", "new": True, "own_password": pw}); conf = r["text"]
    def wait(test, seconds=240):
        for _ in range(seconds // 3):
            s, n = b("GET", "/notices"); l = {x["title"]: x for x in sorted(n["notices"], key=lambda x: x["id"])} if s == 200 else {}
            if test(l): return l
            time.sleep(3)
        print("not as expected:", l); return l
    def on():
        nonlocal b; p.on(); b = Browser(p)
        for _ in range(30):  # the pages may come a little later than SSH
            if b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200: break
            time.sleep(3)
    p.v.kill(); on()
    l = wait(lambda l: any("waiting for its key" in t for t in l)); cut = next((x for t, x in l.items() if "went off" in t), None); lock = next((x for t, x in l.items() if "waiting for its key" in t), None)
    check(cut and cut["level"] == "warning" and lock and "safe" in lock["title"] and len(l) == 2, f"after a power cut people are told that it happened, and what waits {l}")
    v("""ip netns add phone; ip link add veth-o type veth peer name e0 netns phone; ip addr add 198.51.100.1/24 dev veth-o; ip link set veth-o up; ip -n phone addr add 198.51.100.2/24 dev e0; ip -n phone link set e0 up; ip -n phone link set lo up; mkdir -p /run/phone
cat > /run/phone/wgp.conf <<'X'\n""" + re.sub("DNS = .*\n", "", conf).strip() + """\nX\nchmod 600 /run/phone/wgp.conf; ip netns exec phone wg-quick up /run/phone/wgp.conf 2>&1""")
    r = v("""c() { ip netns exec phone curl -sk -m 60 -b /run/jar -c /run/jar -H 'Sec-Fetch-Site: same-origin' -H 'Content-Type: application/json' "$@"; echo; }; u=https://10.253.0.1/api/v1; ls /mnt/safe/file 2>&1
c -X POST $u/auth/login -d '{"name":"anna","password":"long enough"}'; c $u/unlock; c -X POST $u/unlock -d '{"key":"wrong one"}'; c -X POST $u/unlock -d '{"key":"my passphrase"}'; cat /mnt/safe/file""", 200)
    check(r.endswith("kept") and '"waiting":["pool safe"]' in r and "No such file" in r, f"the phone unlocks it over the VPN, and only with the right passphrase {r[-900:]}")
    l = wait(lambda l: any("waiting for its key" in t and not x["lasts"] for t, x in l.items()), 240); check(any("waiting for its key" in t and not x["lasts"] for t, x in l.items()), "and that's over then")
    v("systemctl restart arknas-manager"); time.sleep(20); old = {x["id"] for x in b("GET", "/notices")[1]["notices"]}; check(old, "they're kept"); p.v.off(); on()
    # Earlier ones are kept over a restart, so only new ones count.
    fresh = lambda l: {t: x for t, x in l.items() if x["id"] not in old}
    l = fresh(wait(lambda l: any("waiting for its key" in t for t in fresh(l)))); check(l and not any("went off" in t for t in l), f"after an ordinary restart nobody is worried {list(l)}")
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); p.v.off()


def maker():
    """The program that writes the stick: it offers only sticks, checks the image, and what it has written starts a server."""
    import functools, http.server, threading
    d = os.path.dirname(os.path.abspath(__file__)) + "/debs/"; img = "/out/new/arknas-stick.img"; img = img if os.path.exists(img) else "/out/arknas/arknas-stick.img"
    p = PC("03", "maker", [("POOLA", 9000)]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); must(p.do("pool create cache --disk POOLA --erase POOLA --fs xfs"))
    h = http.server.ThreadingHTTPServer(("127.0.0.1", p.v.port + 300), functools.partial(type("H", (http.server.SimpleHTTPRequestHandler,), {"log_message": lambda *a: None}), directory=os.path.dirname(img))); threading.Thread(target=h.serve_forever, daemon=True).start()
    v(f"cd /mnt/cache && curl -sS -o arknas-stick.img http://10.0.2.2:{p.v.port + 300}/{os.path.basename(img)}", 600); h.shutdown()
    p.v.put(d + "arknas-stick.img.sig", "/mnt/cache/arknas-stick.img.sig"); p.v.put(d + "arknas-stick", "/mnt/cache/arknas-stick"); v("chmod 755 /mnt/cache/arknas-stick; mount -o remount,exec /mnt/cache")
    for i, (n, mb, rem) in enumerate((("good", 8000, True), ("disk", 8000, False), ("tiny", 1000, True))):
        sh(f"rm -f {W}/mk-{n}.img; truncate -s {mb}M {W}/mk-{n}.img"); p.v.qmp("blockdev-add", **{"driver": "raw", "node-name": "mk" + n, "file": {"driver": "file", "filename": f"{W}/mk-{n}.img"}})
        r = p.v.qmp("device_add", driver="usb-storage", bus="x.0", port=str(i + 2), drive="mk" + n, id="mkd" + n, serial="MK" + n.upper(), removable=rem)
        if "error" in r: raise RuntimeError(r)
    time.sleep(8); run = lambda a, t=900: v(f"cd /mnt/cache; printf '{a}' | ./arknas-stick 2>&1 | tr '\\r' '\\n' | grep -v '[0-9]%.*left'; true", t)
    r = run("q\\n"); check("genuine" in r and "no stick" in r, f"a drive that the system has locked isn't offered {r[-500:]}")
    devs = {n: v(f"lsblk -dno NAME,SERIAL | awk '$2==\"MK{n.upper()}\" {{print $1}}'").strip() for n in ("good", "disk", "tiny")}; v("; ".join(f"blockdev --setrw /dev/{x}" for x in devs.values()))
    r = v("cd /mnt/cache; ./arknas-stick -list"); l = {x.split(":")[0]: x.split(": ")[-1] for x in r.splitlines()}; print(r); own = v("findmnt -no SOURCE /run/arknas/stick 2>/dev/null || blkid -L ARKNAS").strip().split("/")[-1].rstrip("0123456789")
    check(l[devs["good"]] == "can be used" and "not a stick" in l[devs["disk"]] and all(w != "can be used" for k, w in l.items() if k not in (devs["good"], devs["tiny"])), f"of all drives only the sticks are offered, and not the one that this server runs from ({own})")
    r = run("1\\nyes\\n"); check("nothing was changed" in r.lower() and "too small" in r and sh(f"head -c 5000000 {W}/mk-good.img | tr -d '\\0' | wc -c").strip() == "0", f"only the word erase begins it {r[-300:]}")
    v("mkdir -p /mnt/cache/bad; cp --reflink=auto /mnt/cache/arknas-stick.img* /mnt/cache/arknas-stick /mnt/cache/bad/; printf x | dd of=/mnt/cache/bad/arknas-stick.img bs=1 seek=900000000 conv=notrunc 2>/dev/null", 300); r = v("cd /mnt/cache/bad; printf '1\\nerase\\n' | ./arknas-stick -image /mnt/cache/bad/arknas-stick.img 2>&1 | tail -c 300", 300); check("damaged or was changed" in r, f"a changed image isn't written {r[-120:]}")
    v(f"printf 'label: gpt\\n,\\n' | sfdisk -q /dev/{devs['good']}; udevadm settle; blockdev --setrw /dev/{devs['good']} /dev/{devs['good']}1; mkfs.vfat -n OLDSTUFF /dev/{devs['good']}1; mkdir -p /media/old; mount /dev/{devs['good']}1 /media/old; echo x > /media/old/x")
    t = time.time(); r = run("1\\nerase\\n", 1800); size = os.path.getsize(img); check("is ready" in r and "/media/old" in r and sh(f"cmp -n {size} {img} {W}/mk-good.img && echo same; true").strip() == "same", f"it writes the stick in {time.time() - t:.0f} s, with another computer's table of partitions gone {r[-200:]}")
    check(not v(f"wipefs -n /dev/{devs['good']} | grep -i gpt") and sh(f"tr -d '\\0' < {W}/mk-disk.img | wc -c").strip() == "0", "and nothing else"); v("sync"); p.v.off()
    from vm import KEY
    sh(f"MTOOLS_SKIP_CHECK=1 mcopy -o -i {W}/mk-good.img@@1M {KEY}.pub ::/setup/authorized_keys"); n = VM(f"{W}/mk-good.img", name="made", mem=3072); t = n.up(600); check(t is not None and "arknas" in n.ssh("cat /etc/issue.d/arknas.issue; uname -r").lower(), f"a server starts from it, in {t} s"); n.off()


def scripts():
    """The owner's own scripts: by hand, by a plan, with storage, ended when it's closed, and after restarts."""
    p = PC("03", "scripts", [("DRIVEA", 900)]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); b = Browser(p); pw = "long enough"
    b("POST", "/auth/setup", {"name": "anna", "password": pw})
    must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs"))
    def put(pwd=pw, **k): return b("PUT", "/scripts", {"script": {"when": "hand", "storage": False, **k}, "own_password": pwd})
    def sign():
        nonlocal b; b = Browser(p); return b("POST", "/auth/login", {"name": "anna", "password": pw})
    def until(i, test, seconds=90):
        for _ in range(seconds):
            s, x = b("GET", "/scripts/" + i)
            if s == 401: sign()
            if s == 200 and test(x): return x
            time.sleep(1)
        print("not as expected:", x, v("journalctl -b -u arknas-manager -o cat | tail")); return x
    s, _ = put("wrong", name="a", text="echo"); check(s == 403 and not b("GET", "/scripts")[1]["scripts"], f"a script needs one's own password {s}")
    s, x = put(name="Says it", text="#!/bin/bash\r\necho hello from $(id -un) in $PWD; echo bad >&2; exit 4\r\n"); i = x["id"]; s2, r = b("POST", f"/scripts/{i}/start"); x = until(i, lambda x: (x.get("last") or {}).get("ended")); l = b("GET", f"/scripts/{i}/runs/0/log")[1]
    check(s == s2 == 200 and x["last"]["code"] == 4 and not x["last"].get("cut") and x["last"]["by"] == "anna" and "hello from root in /root" in l and "bad" in l, f"it runs, and says how it went {x.get('last')} {l!r}")
    check("arknas-script" not in json.dumps(b("GET", "/notices")[1]) and not v("systemctl --failed --plain --no-legend | grep script"), "a script that fails is no fault of the server")
    s, x = put(name="Minutes", when="* * * * *", text="date +%M >> /run/minutes"); s, o = put(name="Switched off", when="* * * * *", off=True, text="touch /run/never"); s, d = put(name="Disks", when="storage", storage=True, text="cd /mnt/cache; (while :; do date >> f; sleep 1; done) & wait")
    time.sleep(130); r = v("cat /run/minutes; ls /run/never 2>&1").split("\n"); check(2 <= len(r) - 1 <= 3 and len(set(r)) == len(r) and "No such" in r[-1], f"a plan runs once a minute, and one that's off doesn't {r}")
    s, r = b("POST", f"/scripts/{d['id']}/start"); x = until(d["id"], lambda x: x["running"]); s2, r2 = b("POST", f"/scripts/{d['id']}/start"); v("systemctl restart arknas-manager"); time.sleep(5); sign(); x2 = until(d["id"], lambda x: x["running"]); check(x["running"] and s2 == 409 and x2["running"] and x2["last"]["began"] == x["last"]["began"], f"it runs only once, and goes on when the service is restarted {s} {r} {s2} {r2}")
    t = time.time(); r = p.do("pool close cache"); t = time.time() - t; x = until(d["id"], lambda x: not x["running"], 10); s, e = b("POST", f"/scripts/{d['id']}/start"); check(not r and not x["running"] and x["last"].get("cut") and s == 409, f"it's ended when its storage is closed, in {t:.0f} s, and doesn't start again {r} {x} {e}")
    must(p.do("pool open cache")); x = until(d["id"], lambda x: x["running"]); check(x["running"] and x["last"]["by"] == "plan", f"it starts by itself when storage is open again {x}")
    s, r = b("POST", f"/scripts/{d['id']}/stop"); x = until(d["id"], lambda x: not x["running"], 10); check(s == 200 and not x["running"] and not v("pgrep -f 'sleep [1]$'"), f"it can be ended, with all that it has started {s} {r}")
    s, r = b("DELETE", f"/scripts/{o['id']}"); put(name="Boot", when="boot", text="touch /run/booted"); p.v.kill(); p.on(); sign(); l = [x["name"] for x in b("GET", "/scripts")[1]["scripts"]]
    for _ in range(60):
        if v("ls /run/booted 2>/dev/null"): break
        time.sleep(1)
    check(s == 200 and l == ["Boot", "Disks", "Minutes", "Says it"] and v("ls /run/booted 2>/dev/null"), f"after a power cut all are there, and the one for the start has run {l}")
    x = until(d["id"], lambda x: x["running"]); check(x["running"], "the one for storage too"); r = v("ls -la /etc/arknas/scripts /var/lib/arknas-scripts | grep -v '^total'; runuser -u nobody -- cat /etc/arknas/scripts/*.toml 2>&1 | head -2"); check("denied" in r or "No such" in r, f"nobody else can read them {r[-300:]}")
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); p.v.off()


def show():
    """Not a check: a computer with some of everything, to look at its pages. It ends with "touch /run/enough" there."""
    p = PC("03", "show", [("DRIVEA", 900), ("DRIVEB", 900), ("DRIVEC", 900), ("DRIVED", 700)]); p.on(); v = lambda c, t=300: p.v.ssh(c, timeout=t); b = Browser(p)
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar")
    if "new" not in args:
        print(b("POST", "/auth/setup", {"name": "anna", "password": "long enough"}))
        must(p.do("array import --from /run/config")); must(p.do("array start"))
        must(p.do("pool create cache --disk DRIVEA --disk DRIVEB --erase DRIVEA --erase DRIVEB --fs btrfs")); must(p.do("pool create vault --disk DRIVEC --erase DRIVEC --fs zfs"))
        b("PUT", "/users/ben", {"comment": "Ben", "role": "viewer", "password": "long enough", "shares": True, "own_password": "long enough"})
        for n, x in {"Films": {"comment": "For the living room", "placement": {"primary": "array"}, "smb": {"export": "yes", "security": "secure", "write": ["ben"]}}, "Documents": {"placement": {"primary": "pool:cache", "secondary": "array", "mover": "to-secondary"}, "smb": {"export": "yes", "security": "private", "write": ["ben"]}}}.items(): print(b("PUT", "/shares/" + n, {"name": n, **x})[0])
        v("for i in 1 2 3 4; do head -c 20000000 /dev/urandom > /mnt/user/Documents/$i.bin; done")
    print("ready", flush=True)
    while not v("ls /run/enough 2>/dev/null; true", 60): time.sleep(5)
    p.v.off()


def des(key, block):
    """DES, as VNC wants it for passwords. Written apart from ours, so that both check each other."""
    ip = [58 + 2 * r - 8 * c for r in (0, 1, 2, 3) for c in range(8)] + [57 + 2 * r - 8 * c for r in (0, 1, 2, 3) for c in range(8)]
    pc1 = [57,49,41,33,25,17,9,1,58,50,42,34,26,18,10,2,59,51,43,35,27,19,11,3,60,52,44,36,63,55,47,39,31,23,15,7,62,54,46,38,30,22,14,6,61,53,45,37,29,21,13,5,28,20,12,4]
    pc2 = [14,17,11,24,1,5,3,28,15,6,21,10,23,19,12,4,26,8,16,7,27,20,13,2,41,52,31,37,47,55,30,40,51,45,33,48,44,49,39,56,34,53,46,42,50,36,29,32]
    pp = [16,7,20,21,29,12,28,17,1,15,23,26,5,18,31,10,2,8,24,14,32,27,3,9,19,13,30,6,22,11,4,25]
    box = [
        "e4d12fb83a6c5907" "0f74e2d1a6cb9538" "41e8d62bfc973a50" "fc8249175b3ea06d", "f18e6b34972dc05a" "3d47f28ec01a69b5" "0e7ba4d158c6932f" "d8a13f42b67c05e9",
        "a09e63f51dc7b428" "d709346a285ecbf1" "d6498f30b12c5ae7" "1ad069874fe3b52c", "7de3069a1285bc4f" "d8b56f03472c1ae9" "a690cb7df13e5284" "3f06a1d8945bc72e",
        "2c417ab6853fd0e9" "eb2c47d150fa3986" "421bad78f9c5630e" "b8c71e2d6f09a453", "c1af92680d34e75b" "af427c9561de0b38" "9ef528c3704a1db6" "432c95fabe17608d",
        "4b2ef08d3c975a61" "d0b7491ae35c2f86" "14bdc37eaf680592" "6bd814a7950fe23c", "d2846fb1a93e50c7" "1fd8a374c56b0e92" "7b419ce206adf358" "21e74a8dfc90356b"]
    bits = lambda b: [x >> (7 - i) & 1 for x in b for i in range(8)]; pick = lambda b, l: [b[i - 1] for i in l]
    k = pick(bits(key), pc1); c, d = k[:28], k[28:]; b = pick(bits(block), ip); l, r = b[:32], b[32:]
    for n in range(16):
        s = 1 if n in (0, 1, 8, 15) else 2; c, d = c[s:] + c[:s], d[s:] + d[:s]; sub = pick(c + d, pc2); out = []
        e = [r[(4 * i + j - 1) % 32] ^ sub[6 * i + j] for i in range(8) for j in range(6)]
        for i in range(8):
            q = e[6 * i:6 * i + 6]; v = int(box[i][(q[0] * 2 + q[5]) * 16 + q[1] * 8 + q[2] * 4 + q[3] * 2 + q[4]], 16); out += [v >> 3 & 1, v >> 2 & 1, v >> 1 & 1, v & 1]
        l, r = r, [a ^ x for a, x in zip(l, pick(out, pp))]
    b = r + l; o = [0] * 64
    for i, x in enumerate(ip): o[x - 1] = b[i]
    return bytes(int("".join(map(str, o[i:i + 8])), 2) for i in range(0, 64, 8))


def doors():
    """A program on another computer shows a machine's screen, if that was switched on, and only with the password."""
    import socket
    p = PC("03", "doors", [("DRIVEA", 3000)]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); b = Browser(p); pw = "long enough"
    b("POST", "/auth/setup", {"name": "anna", "password": pw}); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs xfs"))
    b("PUT", "/shares/domains", {"name": "domains", "placement": {"primary": "pool:cache"}}); b("PUT", "/vms/settings", {"enabled": True, "pool": "cache", "stop_seconds": 5}); b("PUT", "/firewall", {**b("GET", "/firewall")[1].get("settings", {}), "on": True})
    def state(i, want, seconds=120):
        for _ in range(seconds):
            s, d = b("GET", "/vms"); m = next((m for m in d.get("machines", []) if m["id"] == i), {}) if s == 200 else {}
            if m.get("state") == want: return m
            time.sleep(1)
        return m
    for _ in range(90):
        if b("GET", "/vms")[1].get("state") == "running": break
        time.sleep(1)
    s, q = b("GET", "/vms/new?os=linux"); q.update(name="one", memory_mb=256, disks=[]); s, r = b("PUT", "/vms/machines", q); i = r["machine"]["id"]; me = "/vms/machines/" + i; b("POST", me + "/start"); check(state(i, "running").get("state") == "running", f"the machine runs {s}")
    v("ip netns add other; ip link add veth-o type veth peer name e0 netns other; ip addr add 198.51.100.1/24 dev veth-o; ip link set veth-o up; ip -n other addr add 198.51.100.2/24 dev e0; ip -n other link set e0 up")
    at = p.v.port + 400; tun = subprocess.Popen(["ssh", "-i", KEY, "-p", str(p.v.port), "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-o", "LogLevel=ERROR", "-N", "-L", f"127.0.0.1:{at}:198.51.100.1:5907", "root@127.0.0.1"]); time.sleep(3)
    def dial(word):
        """What a VNC program gets: its picture's size, or why not."""
        s = socket.create_connection(("127.0.0.1", at), 10); s.settimeout(15)
        def need(n):
            r = b""
            while len(r) < n:
                x = s.recv(n - len(r))
                if not x: raise EOFError(r)
                r += x
            return r
        try:
            need(12); s.sendall(b"RFB 003.008\n"); k = need(need(1)[0])
            if k != b"\x02": return f"kinds {k}", s
            s.sendall(b"\x02"); a = need(16); key = bytes(int(f"{x:08b}"[::-1], 2) for x in word.encode()[:8].ljust(8, b"\0")); s.sendall(des(key, a[:8]) + des(key, a[8:]))
            if need(4) != b"\0\0\0\0": return "refused", s
            s.sendall(b"\x01"); h = need(24); return f"{int.from_bytes(h[:2], 'big')}x{int.from_bytes(h[2:4], 'big')}", s
        except (OSError, EOFError) as e: return f"nothing {type(e).__name__}", s
    r, s = dial("secret12"); s.close(); check(r.startswith("nothing"), f"before it's switched on nobody gets in {r}")
    bad = [b("PUT", me + "/outside", x)[0] for x in ({"on": True, "port": 80, "password": "secret12"}, {"on": True, "port": 5907, "password": "abc"})]; s, r = b("PUT", me + "/outside", {"on": True, "port": 5907, "password": "secret12"}); check(s == 200 and not set(bad) & {200}, f"it's switched on, with a password that can't be short {bad} {s} {r}"); time.sleep(12)
    n = v("nft list ruleset | grep -c 5907; ss -Hltn sport = :5907"); check(not n.startswith("0") and ":5907" in n, f"the firewall lets it through {n}")
    r, s = dial("secret12"); check(re.fullmatch(r"\d+x\d+", r) and r != "0x0", f"with the password there is a picture: {r}")
    s.sendall(b"\0\0\0\0" + bytes([32, 24, 0, 1, 0, 255, 0, 255, 0, 255, 16, 8, 0, 0, 0, 0]) + b"\x02\0\0\x01\0\0\0\0" + b"\x03\0" + bytes([0, 0, 0, 0, 0, 16, 0, 16])); g = b""
    try:
        while len(g) < 400: g += s.recv(4096)
    except OSError: pass
    check(len(g) >= 400, f"and its contents come {len(g)} bytes"); r, x = dial("wrong123"); x.close(); check(r == "refused", f"a wrong password doesn't work {r}")
    o, x = b("GET", me + "/outside"); check(x["password"] != "secret12" or s, f"the settings {x}"); s2, x = b("PUT", me + "/outside", {**x, "on": False}); time.sleep(4); s.settimeout(5)
    try:
        while (y := s.recv(65536)): pass
        gone = True
    except socket.timeout: gone = False
    except OSError: gone = True
    r, y = dial("secret12"); y.close(); check(s2 == 200 and gone and r.startswith("nothing"), f"switched off it ends at once, also for those who are connected {s2} {gone} {r}")
    b("PUT", me + "/outside", {"on": True, "port": 5907, "password": "secret12"}); time.sleep(4)
    l = [dial("wrong123") for _ in range(6)]; [y.close() for _, y in l]; r, y = dial("secret12"); y.close(); check(not re.fullmatch(r"\d+x\d+", r), f"after many wrong ones nobody gets in for a minute {[z[0] for z in l]} {r}"); time.sleep(65); r, y = dial("secret12"); y.close(); check(bool(re.fullmatch(r"\d+x\d+", r)), f"and then it works again {r}")
    p.v.kill(); p.on(); b = Browser(p); b("POST", "/auth/login", {"name": "anna", "password": pw}); tun.kill(); v("ip addr add 198.51.100.1/24 dev lo"); b("POST", me + "/start"); state(i, "running")
    tun = subprocess.Popen(tun.args); time.sleep(15); r, y = dial("secret12"); y.close(); check(bool(re.fullmatch(r"\d+x\d+", r)), f"and after a power cut too {r}"); tun.kill()
    b("POST", me + "/end"); state(i, "stopped"); s, r = b("DELETE", me); time.sleep(12); check(s == 200 and not v("ss -Hltn sport = :5907") and v("grep -c secret12 /etc/arknas/vms/screens.toml; true").strip() in ("0", ""), f"a removed machine leaves no open port {s} {r}")
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); p.v.off()


def homes():
    """The page with everything that runs, at a port of its own: for everybody, and for the administrator."""
    p = PC("03", "homes", [("DRIVEA", 2500)]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); b = Browser(p); pw = "long enough"
    b("POST", "/auth/setup", {"name": "anna", "password": pw}); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs"))
    reg = Images(p); reg.make("web", "one"); v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}")
    b("PUT", "/firewall", {**b("GET", "/firewall")[1].get("settings", {}), "on": True}); b("PUT", "/docker/settings", {**b("GET", "/docker/settings")[1], "enabled": True, "pool": "cache"}, 90)
    for _ in range(90):
        if b("GET", "/docker")[1].get("state") == "running": break
        time.sleep(1)
    for n, port, web in (("films", 8081, "http://[IP]:[PORT:80]/"), ("tools", 8082, "http://[IP]:[PORT:80]/"), ("database", 0, "")):
        a = {"name": n, "image": "127.0.0.1:5000/web:latest", "network": "bridge", "restart": "crash", "start": True, "order": 1, "web": web, "command": "httpd -f -p 80 -h /" if port else "", "ports": [{"outside": port, "inside": 80, "protocol": "tcp"}] if port else []}; print(b("PUT", "/docker/apps", {"app": a}, 90)[0])
    plain = lambda path="/api/v1/home", h="http": (lambda r: (r[-3:], r[:-3]))(v(f"curl -sk -m 10 -w '%{{http_code}}' -H 'Host: box:8800' {h}://127.0.0.1:8800{path}"))
    def names(want, all=False, seconds=90):
        for _ in range(seconds):
            s, r = b("GET", "/home/all") if all else (lambda c, t: (int(c), json.loads(t or "{}")))(*plain()); l = [x["title"] for x in r.get("apps", [])] if s == 200 else [s]
            if l == want: return True
            time.sleep(1)
        print("not as expected", l); return False
    check(names(["films", "tools"]), "everybody sees those with a page, without signing in"); c, r = plain(); check('"http://box:8081/"' in r and "database" not in r and "8800" not in r, f"with their addresses {r[:300]}")
    c, r = plain("/"); c2, r2 = plain("/", "https"); check(c == c2 == "200" and "/lasting/home-" in r and r == r2, f"the page itself comes both ways {c} {c2}"); check(names(["database", "films", "tools"], True), "the administrator sees all")
    l = {x: plain(x, h)[0] for h in ("http", "https") for x in ("/api/v1/docker", "/api/v1/system", "/api/v1/users", "/index.html", "/api/v1/home/../docker")}; l["admin"] = plain("/admin")[0]; l["all"] = plain("/api/v1/home/all", "https")[0]; check(l.pop("admin") == "307" and l.pop("all") == "401" and set(l.values()) <= {"404", "307"}, f"nothing else can be reached there {l}")
    check("8800" in v("nft list ruleset"), "the firewall lets it through"); s, u = b("GET", "/docker/use", None, 60); check(s == 200 and set(u) == {"films", "tools", "database"} and all(x["memory_bytes"] > 0 for x in u.values()), f"what each container uses {u}")
    s, d = b("GET", "/docker"); check(all(a["id"] and a["mac"] for a in d["apps"]), "their numbers and addresses")
    b("POST", "/docker/apps/films/stop"); check(names(["tools"]), "one that stops disappears by itself"); b("POST", "/docker/apps/films/start"); check(names(["films", "tools"]), "and comes back")
    x = b("GET", "/home/all")[1]["settings"]; s, r = b("PUT", "/home/settings", {**x, "title": "Our house", "groups": ["Second", "First"], "apps": [{"name": "tools", "hidden": True}, {"name": "films", "group": "First", "title": "Cinema"}, {"name": "database", "group": "Second"}]})
    check(s == 200 and names(["Cinema"]) and names(["database", "Cinema", "tools"], True), f"arranged, and one hidden {s}"); c, r = plain("/api/v1/home/icon/tools"); check("tools" not in plain()[1] and c == "404" and "Our house" in plain()[1], "nobody else learns of it")
    bad = [b("PUT", "/home/settings", {**x, **y})[0] for y in ({"port": 443}, {"port": 8081}, {"apps": [{"name": "films", "page": "javascript:alert(1)"}]}, {"groups": ["a", "a"]})]; check(set(bad) <= {409, 400}, f"wrong settings are refused {bad}")
    x = b("GET", "/home/all")[1]["settings"]; b("PUT", "/home/settings", {**x, "sign_in": True}); check(plain()[0] == "401" and b("GET", "/home")[0] == 200, "it can be only for people with an account"); b("PUT", "/home/settings", {**x, "port": 8900}); time.sleep(6); check(v("curl -s -o /dev/null -m 5 -w '%{http_code}' http://127.0.0.1:8900/") == "200" and not v("ss -Hltn sport = :8800"), "it moves to another port"); time.sleep(10); check("8900" in v("nft list ruleset") and "8800" not in v("nft list ruleset"), "and the firewall with it")
    b("PUT", "/home/settings", {**x, "port": 8800}); p.v.kill(); p.on(); b = Browser(p); b("POST", "/auth/login", {"name": "anna", "password": pw}); v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}")
    check(names(["database", "Cinema", "tools"], True, 180) and names(["Cinema"]), "after a power cut it's as it was arranged"); b("PUT", "/home/settings", {**x, "on": False}); time.sleep(6); check(not v("ss -Hltn sport = :8800"), "switched off, the port is closed"); r = v("systemctl --failed --no-legend"); check(not r, f"nothing has failed {r}"); k = v(FAULTS); check(k == "", f"no kernel faults {k}"); p.v.off()


def chips():
    """What a machine's firmware and security chip remember comes back with a backup of the settings."""
    import base64
    p = PC("03", "chips", [("DRIVEA", 3000)]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); b = Browser(p); pw = "long enough"
    b("POST", "/auth/setup", {"name": "anna", "password": pw}); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs xfs"))
    b("PUT", "/shares/domains", {"name": "domains", "placement": {"primary": "pool:cache"}}); b("PUT", "/vms/settings", {"enabled": True, "pool": "cache", "stop_seconds": 5})
    def until(want, i=None, seconds=150):
        for _ in range(seconds):
            s, d = b("GET", "/vms"); m = next((m for m in d.get("machines", []) if m["id"] == i), {}) if s == 200 else {}
            if (m if i else d).get("state") == want: return True
            time.sleep(1)
        print("not as expected", m, d.get("why")); return False
    until("running"); s, q = b("GET", "/vms/new?os=windows"); q.update(name="win", memory_mb=512, start=False, disks=[]); s, r = b("PUT", "/vms/machines", q); i = r["machine"]["id"]; me = "/vms/machines/" + i
    s, r = b("POST", me + "/start"); check(until("running", i), f"a machine with a security chip runs {s} {r}"); time.sleep(20); b("POST", me + "/end"); until("stopped", i)
    home = "/mnt/cache/.arknas-vms"; sums = lambda: [l.split()[0] for l in v(f"sha256sum {home}/nvram/{i}* {home}/tpm/{i}/tpm2/tpm2-00.permall 2>/dev/null; true").splitlines() if "/mnt" in l]; was = sums(); check(len(was) == 2, f"its two files {was}")
    backup = lambda: b.raw("POST", "/system/backup", {"password": pw}); s, head, blob = backup(); check(s == 200 and "x-without" not in head and blob.startswith(b"ArkNAS backup 1"), f"a backup with them {s} {len(blob)} {head}")
    v(f"rm -rf {home}/nvram/* {home}/tpm/*"); s, r = b("POST", "/system/restore", {"password": pw, "backup": base64.b64encode(blob).decode(), "take": True}); print(s, r); time.sleep(15); p.v.up(); p.ready(); b = Browser(p)
    for _ in range(60):
        if b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200: break
        time.sleep(1)
    r = until("running"), v("ls /etc/arknas/vms/chips"), sums(); check(r[0] and len(r[1].split()) == 2 and not r[2], f"after the restart they wait in the settings {r}")
    v("mount --bind /bin/false /usr/bin/swtpm"); s, r = b("POST", me + "/start"); now = sums(); check(now == was, f"before the machine starts they're back, byte for byte {s} {now}"); v("umount /usr/bin/swtpm")
    s, r = b("POST", me + "/start"); check(until("running", i) and v("ls -d /etc/arknas/vms/chips; true").strip() in ("", "ls: cannot access '/etc/arknas/vms/chips': No such file or directory"), f"it starts with them, and nothing waits any more {s} {r}")
    b("POST", me + "/end"); until("stopped", i); must(p.do("pool close cache")); s, head, _ = backup(); check(s == 200 and head.get("x-without") == "win", f"with a closed pool it says what's missing {s} {head.get('x-without')}")
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); p.v.off()


class Line:
    """A terminal in a browser."""
    def __init__(self, b, at, seen=True):
        import base64, socket, ssl
        c = ssl.create_default_context(); c.check_hostname = False; c.verify_mode = ssl.CERT_NONE; host = b.at[8:]; h, port = host.split(":")
        self.s = c.wrap_socket(socket.create_connection((h, int(port)), 10)); self.s.settimeout(20); cookie = "; ".join(f"{k.name}={k.value}" for k in b.jar)
        self.s.sendall(f"GET /api/v1/terminals/{at} HTTP/1.1\r\nHost: {host}\r\nOrigin: {b.at}\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: {base64.b64encode(os.urandom(16)).decode()}\r\nCookie: {cookie}\r\n\r\n".encode())
        self.b = b""
        while b"\r\n\r\n" not in self.b:
            if not (x := self.s.recv(4096)): break
            self.b += x
        h, _, self.b = self.b.partition(b"\r\n\r\n"); self.code = int(h.split()[1]); self.got, self.again, self.end, self.moved, self.seen, self.n, self.open = "", None, None, False, seen, 0, True
        self.s.settimeout(.1)

    def pump(self):
        """Reads what has come."""
        try:
            while self.open:
                if x := self.s.recv(1 << 17): self.b += x; self.take()
                else: self.open = False
        except TimeoutError: pass
        except OSError: self.open = False

    def take(self):
        while len(self.b) > 1:
            n = self.b[1] & 127; at = 2
            if n > 125: w = 2 if n == 126 else 8; n = int.from_bytes(self.b[2:2 + w], "big"); at += w
            if len(self.b) < at + n: return
            op, d, self.b = self.b[0] & 15, self.b[at:at + n], self.b[at + n:]
            if op == 9: self.send(None, d, 10)
            if op != 2: continue
            t = d[1:].decode(errors="replace")
            if d[0] == 0:
                self.got = (self.got + t)[-400000:]; self.n += n - 1
                if self.seen: self.send(2, str(n - 1))
            elif d[0] == 1: self.again = t
            elif d[0] == 2: self.end = t
            elif d[0] == 3: self.moved = True

    def send(self, kind, d, op=2):
        d = (d.encode() if isinstance(d, str) else d); d = d if kind is None else bytes([kind]) + d; k = os.urandom(4); n = len(d); self.s.settimeout(20)
        self.s.sendall(bytes([0x80 | op]) + (bytes([0x80 | n]) if n < 126 else bytes([0xfe]) + n.to_bytes(2, "big")) + k + bytes(c ^ k[i % 4] for i, c in enumerate(d))); self.s.settimeout(.1)

    def until(self, f, seconds=30):
        end = time.time() + seconds
        while not f():
            if time.time() > end or not self.open: return bool(f())
            self.pump()
        return True

    def __call__(self, cmd, seconds=30):
        """Types a command, and returns what it writes."""
        a, z = os.urandom(4).hex(), os.urandom(4).hex(); self.got = ""  # written in halves, so the typed line itself doesn't count
        self.send(0, f"echo {a[:4]}''{a[4:]}; {cmd}; echo {z[:4]}''{z[4:]}\r"); self.until(lambda: z in self.got, seconds)
        o = re.sub(r"\x1b(\[[?0-9;]*[ -/]*[@-~]|\][^\x07]*\x07|[()][A-Z0-9]|[=>])", "", self.got); return (o.split(a)[-1] if a in o else o).split(z)[0].replace("\r\n", "\n").replace("\r", "").strip()


def terminal(short=False):
    """The command line in the browser, for the server and for containers, and SSH with its switch."""
    p = PC("03", "terminal", [("DRIVEA", 2500)]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); b = Browser(p); pw = "long enough"; size = {"cols": 100, "rows": 30}
    b("POST", "/auth/setup", {"name": "anna", "password": pw})
    def sign():
        nonlocal b
        for _ in range(240):
            b = Browser(p)
            if b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200: return
            time.sleep(1)
        raise RuntimeError("the pages don't answer")
    def open_(path="/terminals", **k):
        s, r = b("POST", path, size); t = Line(b, r["id"], **k) if s == 200 else None; return (t, r) if t else (s, r)
    t, r = open_(); check(t and t.until(lambda: "# " in t.got + (t.again or "")), f"then there is a command line: {t and (t.got or t.again)!r}")
    o = t("id -u; tty; stty size; echo $TERM; pwd; grep NoNew /proc/self/status; hostname"); print(o); check(o.startswith("0\n/dev/pts/") and "30 100\nxterm-256color\n/root\nNoNewPrivs:\t0" in o, "it's root's, without our service's limits")
    t.send(1, '{"cols":132,"rows":40}'); time.sleep(.5); check(t("stty size") == "40 132", "it follows the window's size")
    t.got = ""; t.send(0, "sleep 500\r"); time.sleep(1); t.send(0, "\x03"); check(t("echo on") == "on", "Ctrl + C ends a program")
    # top throws away what is typed while it ends, so the next line waits for the prompt.
    t.got = ""; t.send(0, "top\r"); ok = t.until(lambda: "Tasks" in t.got and "\x1b[" in t.got); t.got = ""; t.send(0, "q"); back = t.until(lambda: "# " in t.got); o = t("echo on"); check(ok and back and o == "on", f"a program that uses the whole screen {ok} {back} {o!r}")
    if short: p.v.off(); return
    at = time.time(); o = t("seq 1500000", 90); check(o.endswith("1499999\n1500000"), f"a lot of text: {t.n >> 20} MB in {time.time() - at:.1f} s")
    q = Line(b, r["id"], seen=False); check(t.until(lambda: t.moved) and q.until(lambda: q.again is not None) and "1500000" in q.again, "another window can go on with it, and the first one is told"); t = q
    t.n = 0; t.send(0, "seq 9000000\r"); t.until(lambda: False, 4); n = t.n; check(300000 < n < 900000, f"a browser that can't follow isn't flooded: {n} bytes"); t.seen = True; t.send(2, str(n)); t.until(lambda: False, 1); t.send(0, "\x03"); check(t("echo on").endswith("on"), "and goes on when it can, also after Ctrl + C in the middle")
    t.send(0, "(sleep 6; echo it went on) \r"); time.sleep(1); t.s.close(); time.sleep(8); t = Line(b, r["id"]); check(t.until(lambda: "it went on" in (t.again or "")), "without a connection it goes on, and one can come back")
    t("nohup sleep 777 >/dev/null 2>&1 & sleep 778 & true"); t.send(3, ""); t.until(lambda: t.end is not None); time.sleep(5); o = v("pgrep -fa 'sleep 77[78]'; systemctl list-units --no-legend 'arknas-terminal*'; pgrep -c -f 'bash -l'"); check(t.end is not None and "sleep 777" in o and "778" not in o and "arknas-terminal" not in o, f"closing ends it, but not what was told to stay {t.end!r} {o}"); v("pkill sleep")
    t, r = open_(); t("true"); t.send(0, "exit\r"); check(t.until(lambda: t.end == "") and Line(b, r["id"]).code == 404, "exit ends it")
    s, r = b("POST", "/terminals", size); t = Line(b, r["id"]); check(s == 200 and t("echo on") == "on", "another one opens"); v("systemctl kill -s KILL arknas-manager; sleep 8"); check(v("systemctl list-units --no-legend 'arknas-terminal*'") == "", "if our service dies, no open command line is left behind")
    check("long enough" not in v("journalctl -b"), "the log has no password")
    t, _ = open_(); t("true"); b("PUT", "/system/settings", {"terminal": False}); check(t.until(lambda: t.end is not None, 40) and open_()[0] == 409, "switched off, it ends, and no other opens"); b("PUT", "/system/settings", {"terminal": True})

    must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs")); b("PUT", "/docker/settings", {"enabled": True, "pool": "cache"}); t = 0
    while b("GET", "/docker")[1].get("state") != "running" and t < 120: time.sleep(1); t += 1
    print(v("""cd /run; mkdir -p i/bin; cp /bin/busybox i/bin/; tar -C i -c bin | docker import - bare; ln -s busybox i/bin/sh; tar -C i -c bin | docker import - box
docker run -d --name box --hostname inside box /bin/busybox sleep 99999; docker run -d --name bare bare /bin/busybox sleep 99999"""))
    t, r = open_("/docker/apps/box/terminal"); o = t("/bin/busybox hostname; echo $TERM; /bin/busybox stty size; /bin/busybox cat /proc/1/cmdline"); check("inside\nxterm-256color\n30 100" in o and "99999" in o, f"a container's own command line {o!r}")
    t.send(1, '{"cols":90,"rows":20}'); time.sleep(1); check(t("/bin/busybox stty size") == "20 90", "its size follows too"); n = v("docker top box | wc -l"); t.send(3, ""); t.until(lambda: t.end is not None); time.sleep(4); m = v("docker top box | wc -l"); check((n, m) == ("3", "2"), f"closing leaves no shell in the container {n} {m}")
    t, r = open_("/docker/apps/bare/terminal"); check(t.until(lambda: t.end is not None) and "no shell" in t.end, f"one without a shell says so {t.end!r}"); s, r = open_("/docker/apps/none/terminal"); check(s == 409 and "none" in r["error"], f"one that isn't there {r}")
    v("docker stop -t 1 box"); s, r = open_("/docker/apps/box/terminal"); check(s == 409 and "not running" in r["error"], f"one that doesn't run {r}")

    # SSH. From here on the terminal is the way in.
    s, x = b("GET", "/ssh"); check(s == 200 and x["on"] and x["running"] and x["port"] == 22 and not x["password"] and len(x["keys"]) == 1, f"SSH is on because of the stick's key {x}")
    k = v("ssh-keygen -q -t ed25519 -N '' -C phone -f /run/k; cat /run/k.pub"); s, x = b("POST", "/ssh/keys", {"key": k, "own_password": pw}); check(s == 200 and x["keys"][1]["name"] == "phone", f"another key {s} {x}")
    s, r = b("POST", "/ssh/keys", {"key": v("cat /run/k"), "own_password": pw}); check(s == 409 and "private half" in r["error"], f"the private half is refused {r}"); fp = v("ssh-keygen -lf /etc/arknas/ssh/ssh_host_ed25519_key.pub"); check(x["print"] in fp, "the fingerprint is the server's")
    t, _ = open_(); go = lambda port, more="": t(f"ssh -i /run/k -p {port} -o ConnectTimeout=5 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR {more} root@127.0.0.1 'echo in-$((40+2))' </dev/null 2>&1 | cat")
    r = go(22); s, x = b("PUT", "/ssh", {"port": 2222, "own_password": pw}); q = go(2222), go(22), t("nft list ruleset 2>/dev/null | grep -c 2222"); check(s == 200 and r == "in-42" and q[0] == "in-42" and "refused" in q[1], f"another port {s} {r} {q}"); time.sleep(8); check(int(t("nft list ruleset 2>/dev/null | grep -c 2222") or 0) > 0, "the firewall lets it through for the home")
    s, r = b("PUT", "/ssh", {"port": 443, "own_password": pw}); check(s == 409 and "pages" in r["error"], f"not the pages' port {r}")
    t("printf '#!/bin/sh\\necho \"$(cat /run/w)\"\\n' > /run/ask; chmod +x /run/ask; echo 'a word for ssh' > /run/w"); by = lambda: t("SSH_ASKPASS=/run/ask SSH_ASKPASS_REQUIRE=force ssh -p 2222 -o NumberOfPasswordPrompts=1 -o PubkeyAuthentication=no -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR root@127.0.0.1 'echo in-$((40+2))' </dev/null 2>&1 | cat")
    r = by(); s, x = b("PUT", "/ssh", {"password": True, "own_password": pw}); s1, x = b("PUT", "/ssh", {"password": True, "new_password": "a word for ssh", "own_password": pw}); q = by(); check("denied" in r and s == 409 and s1 == 200 and q == "in-42", f"a password only when it's allowed: {r} / {s} {s1} / {q}")
    t("echo nothing like it > /run/w"); r = by(); t("echo a word for ssh > /run/w"); check("denied" in r, f"another one is refused {r}")
    t("sync"); p.v.kill(); up, ready = VM.up, PC.ready; VM.up = lambda self, *a, **k: 1; PC.ready = lambda self: None; put, VM.put = VM.put, lambda *a, **k: None; p.on(); VM.put = put; sign(); t, _ = open_(); t("printf '#!/bin/sh\\necho \"$(cat /run/w)\"\\n' > /run/ask; chmod +x /run/ask; echo 'a word for ssh' > /run/w"); r = by(), go(22); check(r[0] == "in-42" and "refused" in r[1], f"after a power cut it's the same {r}")
    s, x = b("PUT", "/ssh", {"password": False, "own_password": pw}); r = by(), t("grep ^root: /etc/shadow | cut -d: -f2; ls /etc/arknas/ssh"); check(s == 200 and "denied" in r[0] and "$" not in r[1] and "password" not in r[1], f"without it, root has no password any more {r}")
    for q in x["keys"][:1]: s, x = b("POST", "/ssh/keys/remove", {"print": q["print"]})
    s1, r = b("POST", "/ssh/keys/remove", {"print": x["keys"][0]["print"]}); check(s == 200 and len(x["keys"]) == 1 and s1 == 409, f"the last key stays while SSH is on {r}")
    s, x = b("PUT", "/ssh", {"on": False, "own_password": pw}); r = go(2222), go(22); check(s == 200 and not x["running"] and all("refused" in q for q in r), f"off {r}"); t("sync; arknas-system settings save")
    b("POST", "/system/restart"); time.sleep(20); sign(); s, x = b("GET", "/ssh"); t, _ = open_(); r = t("systemctl is-active ssh; systemctl --failed --no-legend"); check(not x["on"] and not x["running"] and len(x["keys"]) == 1 and r == "inactive", f"it stays off after a restart, and the removed key of the stick doesn't come back {x} {r}")
    t("sync; arknas-system settings save"); p.v.kill(); sh(f"cat {KEY}.pub > {W}/again; echo '# once more' >> {W}/again; MTOOLS_SKIP_CHECK=1 mcopy -o -i {p.stick}@@1M {W}/again ::/setup/authorized_keys"); p.on(); sign(); s, x = b("GET", "/ssh"); check(x["on"] and x["running"] and x["port"] == 2222 and len(x["keys"]) == 2, f"whoever has the stick can open it again with a key {x}")
    b("PUT", "/ssh", {"port": 22, "own_password": pw}); VM.up, PC.ready = up, ready; check(p.v.up(60) is not None, "and gets in")
    v("printf 'port = \"x' > /etc/arknas/ssh.toml; arknas-system settings save; sync"); p.v.kill(); check(p.v is not None and p.on() is not None, "with broken settings a key still opens it"); print(v("journalctl -b -u arknas-apply -o cat"))
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); p.v.off()


def start_(name, spares):
    """A started array with someone signed in, for the parts below."""
    p = PC("03", name, spares); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); b = Browser(p); pw = "long enough"
    answer_(b, "/auth") # the pages start a few seconds after the rest, under emulation
    s, r = b("POST", "/auth/setup", {"name": "anna", "password": pw}); check(s == 200, f"signed in {s} {r if s != 200 else ''}")
    return p, v, b, pw


def answer_(b, path, seconds=60):
    """Waits until the pages answer again, after their service started anew, and gives that answer."""
    end = time.time() + seconds; s, r = b("GET", path)
    while s == 0 and time.time() < end: time.sleep(1); s, r = b("GET", path)
    return s, r


def poll(f, seconds=60, every=1):
    end = time.time() + seconds; r = f()
    while not r and time.time() < end: time.sleep(every); r = f()
    return r


# Emulated drives always say that they're awake. With this in smartctl's place they sleep until somebody reads or writes.
SLEEPY = r"""#!/bin/bash
for d; do :; done
n=${d##*/}; f=/run/sleepy/$n; now=$(awk '{print $1, $5}' /sys/block/$n/stat 2>/dev/null)
[ -e $f ] && [ "$(cat $f)" != "$now" ] && rm -f $f
case " $* " in
  *" standby,now "*) echo "$now" > $f; exit 0;;
  *" -n standby,3 "*) [ -e $f ] && { echo "Device is in STANDBY mode, exit(3)"; exit 3; };;
esac
exec /run/sleepy/real "$@"
"""


def spin():
    """Sizes of shares, whole disks for chosen people, drives that sleep when somebody wants it, and all their readings."""
    p, v, b, pw = start_("spin", [("DRIVEA", 900)]); p.v.ssh("true")
    for d in glob.glob(os.path.dirname(os.path.abspath(__file__)) + "/debs/*.deb"): p.v.put(d, "/run/" + os.path.basename(d).split("_")[0] + ".deb")
    v("mkdir -p /run/c; mkdir -p /run/c/usr/bin /run/c/usr/lib/x-gnu; install -m755 /run/smbclient.py /run/c/usr/bin/smbclient")
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar")
    must(p.do("settings set --check off --scrub never --trim never --sleep never --mover-every never")); must(p.do("array import --from /run/config")); must(p.do("array start")); must(p.do("pool create fast --disk DRIVEA --erase DRIVEA --fs btrfs"))
    # sizes
    s, r = b("PUT", "/shares/Films", {"name": "Films", "placement": {"primary": "array", "allocation": "most-free"}, "smb": {"export": "yes", "security": "private"}}); check(s == 200, f"a share {s} {r if s != 200 else ''}")
    v("for i in 1 2 3 4 5 6; do mkdir -p /mnt/user/Films/$i; head -c 7000000 /dev/urandom > /mnt/user/Films/$i/f; done; sync")
    of = lambda n="Films": next(x for x in b("GET", "/shares")[1]["shares"] if x["name"] == n)
    x = of(); check("size" not in x and x["free_bytes"] > 1e8, f"a size is only there when somebody asked, but the free space always is {x.get('size')} {x['free_bytes']}")
    s, r = b("POST", "/shares/sizes", {"shares": ["Films"]}); x = poll(lambda: (lambda x: x if x.get("size", {}).get("ended") and not x["size"].get("now") else None)(of())); du = int(v("du -sck /mnt/disk*/Films /mnt/fast/Films 2>/dev/null | tail -1 | cut -f1")) << 10
    check(s == 200 and x and x["size"]["files"] == 6 and x["size"]["bytes"] == du and sum(o["bytes"] for o in x["size"]["on"]) == du, f"counted, and it's what du says: {x and x['size']} {du}")
    check(b("POST", "/shares/sizes", {"shares": ["No"]})[0] == 409 and b("POST", "/shares/sizes/stop")[0] == 200, "an unknown share is refused, and counting can be stopped")
    # whole disks
    disk = x["on"][0]; s, r = b("PUT", "/array/settings", {"direct": [{"name": disk, "write": ["ben"], "read": []}]}); check(s in (400, 422) and "ben" in r["error"], f"only for people who exist {s} {r}")
    s, r = b("PUT", "/users/ben", {"password": "ben's password", "shares": True, "own_password": pw}); s2, r2 = b("PUT", "/users/eve", {"password": "eve's password", "shares": True, "own_password": pw}); check(s == s2 == 200, f"two people {s} {s2}")
    smb = lambda u, share, c: v(f"cd /run; LD_LIBRARY_PATH=$(echo /run/c/usr/lib/*-gnu) timeout 60 /run/c/usr/bin/smbclient '//127.0.0.1/{share}' {u} -c '{c}' 2>&1", 90); ben, eve = "-U \"ben%ben's password\"", "-U \"eve%eve's password\""
    r = smb(ben, disk, "ls"); check("Films" not in r, f"nobody sees a whole disk before {r[:120]}")
    s, r = b("PUT", "/array/settings", {"direct": [{"name": disk, "write": ["ben"], "read": []}, {"name": "fast", "write": [], "read": ["ben"]}]}); time.sleep(3); r = smb(ben, disk, "ls; cd Films; put /etc/hostname note"); check(s == 200 and "Films" in r and v(f"cat /mnt/{disk}/Films/note"), f"then ben sees it and can write {s} {r[:300]}")
    r = smb(eve, disk, "ls") + smb("-N", disk, "ls"); check(r.count("DENIED") == 2, f"and nobody else {r[:300]}"); r = smb(ben, "fast", "ls; put /etc/hostname x"); check("DENIED" in r or "WRITE_PROTECT" in r, f"the pool can only be read {r[:200]}")
    r = p.do("array stop"); check(not r and "[" + disk + "]" not in v("cat /run/arknas/lan/smb.conf"), f"the array still stops, and the disk isn't offered then {r}"); must(p.do("array start")); check(poll(lambda: "Films" in smb(ben, disk, "ls"), 20), "it's back with the array")
    s, r = b("DELETE", "/users/ben"); s, r = b("GET", "/array/settings"); check(r["direct"] == [] and "[" + disk + "]" not in v("cat /run/arknas/lan/smb.conf"), f"when ben is removed, it ends {r['direct']}")
    # sleeping by hand
    open(W + "/sleepy", "w").write(SLEEPY); v("mkdir -p /run/sleepy; cp $(which smartctl) /run/sleepy/real"); p.v.put(W + "/sleepy", "/run/sleepy/smartctl"); v("chmod +x /run/sleepy/smartctl; mount --bind /run/sleepy/smartctl $(readlink -f $(which smartctl))")
    ds = lambda: {d["id"]: d for d in b("GET", "/drives")[1]}; ids = {d.get("name"): i for i, d in ds().items()}; print(ids)
    one = ids["disk 2"]; v("sync"); time.sleep(3); s, r = b("POST", "/drives/spin", {"drives": [one], "asleep": True}); ok = poll(lambda: ds()[one]["power"] == "asleep", 20); dev = ds()[one]["device"]
    check(s == 200 and not r["stay"] and ok and "STANDBY" in v(f"smartctl -n standby,3 -i /dev/{dev}; true"), f"a drive sleeps when somebody wants it {s} {r} {ds()[one]['power']} {ds()[one].get('restless')}"); time.sleep(15); check(ds()[one]["power"] == "asleep", "and it isn't woken by us")
    s, r = b("POST", "/drives/spin", {"drives": [one], "asleep": False}); ok = poll(lambda: ds()[one]["power"] == "awake", 20); d = ds()[one]; check(s == 200 and ok and d["wakes"] and "pages" in d["wakes"][-1].get("who", ""), f"and wakes up again {s} {d['wakes']}")
    s, r = b("POST", "/drives/spin", {"drives": [], "asleep": True}); ok = poll(lambda: sum(d["power"] == "asleep" for d in ds().values()) >= 4, 30); check(s == 200 and ok and "precious" == v("echo precious > /mnt/user/Films/p; sync; cat /mnt/user/Films/p"), f"all of them, and files are still there when somebody wants one {s} {r} {[(d.get('name'), d['power']) for d in ds().values()]}")
    # A check of drives this small is over too soon to be met here. TestSpin has that they stay awake then.
    check(b("POST", "/drives/spin", {"drives": ["nobody"], "asleep": True})[0] == 404, "an unknown drive")
    # readings and limits
    import urllib.parse
    s, r = b("GET", f"/drives/{urllib.parse.quote(one)}/readings"); check(s == 200 and r["values"] and any(x.get("says") for x in r["values"]), f"all readings {s} {[(x.get('id'), x['name'], x['raw']) for x in r.get('values', [])]}")
    t = ds()[one].get("celsius"); lim = [30, 100]; s, r = b("PUT", "/array/settings", {"disks": {"too_hot_of": {one: lim}}}); check(s == 200 and r["disks"]["too_hot_of"] == {one: lim} and r["disks"]["too_hot"]["hdd"], f"limits for one drive {s}")
    a = poll(lambda: ds()[one]["alerts"], 10); v("systemctl restart arknas-storage"); p.ready(); a = poll(lambda: ds().get(one, {}).get("alerts"), 120); check(a and "hot" in a[0]["text"] and not any(d["alerts"] for i, d in ds().items() if i != one), f"it's too hot at {t} °C for this one only {a}")
    check(b("PUT", "/array/settings", {"disks": {"too_hot_of": {one: [60, 50]}}})[0] in (400, 422), "limits in the wrong order are refused")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def fine():
    """What the owner sets once: description, power, lines for Samba, ZFS's memory, and where logs go."""
    p, v, b, pw = start_("fine", [("DRIVEA", 900)])
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar"); must(p.do("settings set --check off --mover-every never")); must(p.do("array import --from /run/config")); must(p.do("array start")); must(p.do("pool create fast --disk DRIVEA --erase DRIVEA --fs zfs"))
    s, r = b("PUT", "/system/settings", {"description": "In the cellar", "power_button": "nothing", "power_mode": "saving"}); check(s == 200 and b("GET", "/auth")[1]["description"] == "In the cellar", f"a description {s} {r}")
    v("sleep 1"); check("HandlePowerKey=ignore" in v("cat /run/systemd/logind.conf.d/arknas.conf") and "ignore" in v("busctl get-property org.freedesktop.login1 /org/freedesktop/login1 org.freedesktop.login1.Manager HandlePowerKey"), "the switch does nothing")
    p.v.qmp("system_powerdown"); time.sleep(8); check(v("echo here") == "here", "also when it's pressed")
    s, r = b("GET", "/system/power"); check(s == 200 and isinstance(r["modes"], list) and len(r["mhz"]) >= 0, f"a processor without such switches is no mistake {r}")
    b("PUT", "/system/settings", {"power_button": "shutdown"}); check("poweroff" in v("sleep 1; busctl get-property org.freedesktop.login1 /org/freedesktop/login1 org.freedesktop.login1.Manager HandlePowerKey"), "and it's as usual again")
    check(b("PUT", "/system/settings", {"power_mode": "warp"})[0] == 422 or b("PUT", "/system/settings", {"power_mode": "warp"})[0] == 400, "an unknown way is refused")
    # Samba
    b("PUT", "/shares/Films", {"name": "Films", "placement": {"primary": "array"}, "smb": {"export": "yes", "security": "secure"}}) # or it doesn't run
    s, r = b("PUT", "/network/smb-extra", {"text": "max log size = 77"}); check(s == 403 and r["code"] == "password", f"extra lines need the password {s} {r}")
    s, r = b("PUT", "/network/smb-extra", {"text": "no such thing = 1", "own_password": pw}); check(s == 409 and "no such thing" in r["error"], f"wrong ones are refused {s} {r}")
    s, r = b("PUT", "/network/smb-extra", {"text": "max log size = 77"}); check(s == 200 and poll(lambda: "max log size = 77" in v("testparm -s /run/arknas/lan/smb.conf 2>/dev/null"), 30), f"right ones count {s} {r}")
    s, r = b("PUT", "/array/settings", {"smb": {"multichannel": False}}); time.sleep(2); check("server multi channel support = No" in v("testparm -s /run/arknas/lan/smb.conf 2>/dev/null") and r["smb"]["enabled"], f"one connection {s}"); b("PUT", "/array/settings", {"smb": {"multichannel": True}})
    # ZFS
    of = lambda: int(v("cat /sys/module/zfs/parameters/zfs_arc_max")); big = lambda: int(v("awk '/^c_max/ {print $3}' /proc/spl/kstat/zfs/arcstats")); first = big(); total = int(v("awk '/MemTotal/ {print $2}' /proc/meminfo")) << 10
    s, r = b("PUT", "/array/settings", {"pools": {"zfs_memory_percent": 10}}); check(s == 200 and abs(of() - total // 10) < total // 50 and big() == of(), f"ZFS gets a tenth {of()} of {total}, before {first}"); check(b("PUT", "/array/settings", {"pools": {"zfs_memory_percent": 99}})[0] in (400, 422), "too much is refused")
    s, r = b("PUT", "/array/settings", {"filesystem": "btrfs"}); check(s == 200 and r["filesystem"] == "btrfs" and b("PUT", "/array/settings", {"filesystem": "ntfs"})[0] in (400, 422), f"the filesystem for new disks {s}")
    # logs
    import socket
    l = socket.create_server(("127.0.0.1", 5200 + p.v.port % 10)); got = []
    def take():
        while True:
            c, _ = l.accept()
            for x in c.makefile("r", errors="replace"): got.append(x)
    threading.Thread(target=take, daemon=True).start(); w = lambda: b("POST", "/logs/write")
    sysd = b("GET", "/system/folder")[1]["now"]; lg = sysd + "/logs"; check(sysd == "/mnt/fast/system", f"the system folder is on the pool {sysd}")
    s, r = b("PUT", "/logs/settings", {"keep": True, "receive": True, "send": "tcp", "to": "10.0.2.2", "port": l.getsockname()[1]}); check(s == 200 and r["folder"] == lg, f"logs are kept in the system folder, sent and taken {s} {r}")
    v("logger -t mytest -p user.err 'this is for everybody'"); check(poll(lambda: any("this is for everybody" in x and x.startswith("<11>1 ") and " mytest " in x for x in got), 20), f"another computer gets it {got[-1:]}"); host = v("hostname"); day = "$(date +%F)"
    check(poll(lambda: (w(), "error mytest: this is for everybody" in v(f"cat {lg}/{host}/{day}.log 2>/dev/null"))[1], 20) and "Linux version" in v(f"grep -m1 'Linux version' {lg}/{host}/{day}.log"), "it's written when asked, from the start on")
    v("logger -t mytest 'this one waits'"); time.sleep(8); check("this one waits" not in v(f"cat {lg}/{host}/{day}.log"), "storage waits for the next batch"); check(poll(lambda: (w(), "this one waits" in v(f"cat {lg}/{host}/{day}.log"))[1], 20), "until it's asked")
    v("logger -n 127.0.0.1 -P 514 -d -t router 'no address left'; logger -n 127.0.0.1 -P 514 -T -t router 'and one more'"); check(poll(lambda: (w(), "no address left" in (t := v(f"cat {lg}/127.0.0.1/{day}.log 2>/dev/null")) and "one more" in t)[1], 20), "and so is what others send"); check("514" in v("nft list ruleset") and v(f"stat -c %u:%g {lg}/{host}/{day}.log") == "0:0", "the firewall lets them in, and the files are root's")
    r = p.do("array stop"); check(not r, f"the array still stops {r}"); r = p.do("pool close fast"); check(not r, f"and the pool closes {r}"); v("logger -t mytest 'written without storage'"); w(); time.sleep(5); s, r = b("GET", "/logs/settings"); check(r.get("keep_why"), f"it waits meanwhile {r.get('keep_why')}"); must(p.do("pool open fast")); must(p.do("array start")); check(poll(lambda: (w(), "written without storage" in v(f"cat {lg}/{host}/{day}.log 2>/dev/null"))[1], 40), "nothing is lost")
    v("systemctl restart arknas-manager"); time.sleep(8); v("logger -t mytest 'after a restart'"); check(poll(lambda: (w(), "after a restart" in v(f"cat {lg}/{host}/{day}.log"))[1], 30) and v(f"grep -c 'this is for everybody' {lg}/{host}/{day}.log") == "1", "no line twice after a restart of the service")
    # the system folder moves, with what is in it
    v(f"mkdir -p /mnt/fast/.arknas/history && echo old > /mnt/fast/.arknas/history/old.hist"); v("systemctl restart arknas-manager"); time.sleep(8)
    check(poll(lambda: v(f"cat {sysd}/history/old.hist 2>/dev/null") == "old" and v("ls -d /mnt/fast/.arknas 2>/dev/null") == "", 90), "what an earlier version kept is taken into it")
    for bad in ("/mnt/fast/Films", "/mnt/fast/arknas/system", "/mnt/nopool/system", "/etc/system"):
        s, r = b("PUT", "/system/folder", {"folder": bad}); check(s >= 400, f"{bad} isn't taken: only the share system, which is never shared {s} {r.get('error')}")
    s, r = b("PUT", "/system/folder", {"folder": sysd}); check(s == 200 and r["folder"] == sysd and not r["moving"] and any(x["name"] == "logs" for x in r["items"]), f"the pool is chosen, and it shows what is in it {s} {r}")
    v("systemctl restart arknas-manager"); time.sleep(8); x = b("GET", "/system/folder")[1]; check(x["folder"] == sysd and x["now"] == sysd, f"the choice stays after a restart {x}")
    # The log of a run is kept in the system folder when the server shuts down, not on the stick.
    v("logger -t mytest 'the last words'"); b("POST", "/system/restart"); time.sleep(25); p.v.up(900); p.ready()
    for _ in range(120):
        b = Browser(p)
        if b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200: break
        time.sleep(1)
    s, r = b("GET", "/logs/runs"); was = next((x for x in r.get("runs", []) if x["how"] != "now" and x["kept"]), {}); size = v(f"stat -c %s {lg}/runs.bin")
    s2, r2 = b("GET", f"/logs?run={was.get('id', 'none')}&find=the+last+words"); check(s == 200 and was.get("lines", 0) > 0 and size == str(20 << 20) and s2 == 200 and "the last words" in json.dumps(r2), f"the last run's log is in the system folder {size} {was} {s2} {str(r2)[:300]}")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def files():
    """The file browser, repairing rights, and the programs that come with the system."""
    import urllib.parse, ssl, http.client
    p, v, b, pw = start_("files", [("DRIVEA", 1500)])
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar"); must(p.do("settings set --check off --mover-every never")); must(p.do("array import --from /run/config")); must(p.do("array start")); must(p.do("pool create fast --disk DRIVEA --erase DRIVEA --fs btrfs"))
    b("PUT", "/shares/Films", {"name": "Films", "placement": {"primary": "array", "allocation": "most-free"}}); b("PUT", "/shares/Quick", {"name": "Quick", "placement": {"primary": "pool:fast"}})
    v("mkdir -p /mnt/user/Films/a/b; for i in 1 2 3 4 5 6 7 8; do head -c 3000000 /dev/urandom > /mnt/user/Films/a/b/$i; done; truncate -s 300M /mnt/user/Films/a/hole; echo end >> /mnt/user/Films/a/hole; ln -s /etc/shadow /mnt/user/Films/a/link; echo hello > /mnt/user/Films/note.txt; chown 1234:5 /mnt/user/Films/a/b/1; chmod 600 /mnt/user/Films/a/b/1; sync")
    q = urllib.parse.quote; ls = lambda d: b("GET", "/files?path=" + q(d)); names_ = lambda d: [e["name"] for e in ls(d)[1].get("entries", [])]
    s, r = ls("/mnt"); check(s == 200 and {"user", "disk1", "fast"} <= {e["name"] for e in r["entries"]} and "addons" not in str(r), f"all storage is listed {[e['name'] for e in r['entries']]}")
    s, r = ls("/mnt/user/Films/a/b"); check(len(r["entries"]) == 8 and all(e.get("on", "").startswith("disk") for e in r["entries"]), f"and it says on which disk each file is {[e.get('on') for e in r['entries']]}")
    check(".arknas" not in str(ls("/mnt/fast")[1]) and ls("/etc")[0] == 409 and ls("/mnt/user/Films/a/link")[0] == 409, "nothing else can be seen")
    def job(**o):
        s, r = b("POST", "/files/jobs", o)
        if s != 200: return {"state": s, **r}
        return poll(lambda: next((j for j in b("GET", "/files/jobs")[1] if j["id"] == r["id"] and j.get("ended")), None), 120, .5) or {}
    sums = lambda d: v(f"cd '{d}' && find . -type f | sort | xargs sha256sum | sha256sum"); one = sums("/mnt/user/Films/a")
    j = job(what="copy", **{"from": ["/mnt/user/Films/a"]}, to="/mnt/user/Quick", clash="skip"); check(j.get("state") == "done" and not j["bad"] and sums("/mnt/user/Quick/a") == one and j["bytes"] > 3e8, f"a folder is copied to another share {j}")
    check(int(v("du -sm /mnt/fast/Quick/a/hole | cut -f1")) < 5 and v("readlink /mnt/user/Quick/a/link") == "/etc/shadow" and v("stat -c '%u:%g %a' /mnt/user/Quick/a/b/1") == "1234:5 600", "holes, links and rights are the same")
    j = job(what="copy", **{"from": ["/mnt/user/Films/a"]}, to="/mnt/disk1/Films", clash="replace"); check(j["state"] == 409 and "over themselves" in j["error"], f"a share and its own disk can't be mixed {j}")
    j = job(what="move", **{"from": ["/mnt/user/Quick/a"]}, to="/mnt/user/Films", clash="skip"); check(j["state"] == "done" and j["skipped"] == 10 and "a" in names_("/mnt/user/Quick"), f"what is there already stays {j}")
    j = job(what="move", **{"from": ["/mnt/user/Quick/a"]}, to="/mnt/user/Films", clash="replace"); check(j["state"] == "done" and not j["bad"] and names_("/mnt/user/Quick") == [] and sums("/mnt/user/Films/a") == one, f"or is replaced {j}")
    t = time.time(); j = job(what="move", **{"from": ["/mnt/user/Films/a"]}, to="/mnt/user/Films", clash="skip"); check(j["state"] == 409, "into the same folder is refused"); b("POST", "/files/folder", {"path": "/mnt/user/Films", "name": "new"}); j = job(what="move", **{"from": ["/mnt/user/Films/a"]}, to="/mnt/user/Films/new", clash="skip"); check(j["state"] == "done" and not j["bad"] and sums("/mnt/user/Films/new/a") == one, f"within a share it only gets another place {j}")
    s, r = b("POST", "/files/rename", {"path": "/mnt/user/Films/note.txt", "name": "Nöte 1.txt"}); check(s == 200 and "Nöte 1.txt" in [e["name"] for e in r["entries"]], f"a new name {s}")
    s, r = b("GET", "/files/text?path=" + q("/mnt/user/Films/Nöte 1.txt")); s2, r2 = b("PUT", "/files/text", {**r, "text": "changed\n"}); s3, _ = b("PUT", "/files/text", {**r, "text": "again\n"}); check(s == s2 == 200 and s3 == 409 and v("cat '/mnt/user/Films/Nöte 1.txt'") == "changed", f"text can be changed, but not over somebody else's change {s} {s2} {s3}")
    def raw(m, path, body=None, n=None):
        c = ssl.create_default_context(); c.check_hostname = False; c.verify_mode = ssl.CERT_NONE; k = http.client.HTTPSConnection(b.at[8:], context=c, timeout=300)
        k.request(m, "/api/v1" + path, body, {"Sec-Fetch-Site": "same-origin", "Cookie": "; ".join(f"{x.name}={x.value}" for x in b.jar), **({"Content-Length": str(n)} if n else {})}); r = k.getresponse(); return r.status, dict(r.getheaders()), r.read()
    big = os.urandom(1 << 20) * 120; s, _, r = raw("POST", "/files/upload?path=" + q("/mnt/user/Films/big one.bin"), big, len(big)); check(s == 200 and hashlib.sha256(big).hexdigest() in v("sha256sum '/mnt/user/Films/big one.bin'") and v("stat -c '%u:%g %a' '/mnt/user/Films/big one.bin'") == "99:100 666", f"a large file is sent {s} {r[:100]}")
    s, _, r = raw("POST", "/files/upload?path=" + q("/mnt/user/Films/big one.bin"), b"x", 1); check(s == 409 and b'"there"' in r, f"it isn't replaced without asking {s}")
    s, h, r = raw("GET", "/files/content?path=" + q("/mnt/user/Films/big one.bin")); check(s == 200 and r == big and "attachment" in h["Content-Disposition"], f"and fetched again {s} {len(r)}")
    import io, zipfile
    s, h, r = raw("GET", "/files/content?path=" + q("/mnt/user/Films/new")); z = zipfile.ZipFile(io.BytesIO(r)); check(s == 200 and z.testzip() is None and len(z.namelist()) == 12 and ".zip" in h["Content-Disposition"], f"a folder comes as an archive {s} {z.namelist()}")
    j = job(what="look", **{"from": ["/mnt/user/Films"]}); k = job(what="repair", **{"from": ["/mnt/user/Films"]}); l = job(what="look", **{"from": ["/mnt/user/Films"]}); check(j["changed"] > 5 and k["changed"] == j["changed"] and l["changed"] == 0 and v("stat -c '%u:%g %a' /mnt/user/Films/new/a/b/1") == "99:100 666" and v("stat -c %a /etc/shadow") in ("640", "600", "0"), f"rights are counted and repaired {j['changed']} {k['changed']} {l['changed']}")
    # the server stops storage while something is copied
    check(v("head -c 100000000 /dev/urandom > /mnt/user/Films/huge && sync && echo written") == "written", "a large file is written"); where = v("stat -c '%n %s' /mnt/disk*/Films/huge /mnt/fast/Films/huge 2>/dev/null; true"); s, r = b("POST", "/files/jobs", {"what": "move", "from": ["/mnt/user/Films/huge"], "to": "/mnt/fast/Quick", "clash": "skip"}); e = p.do("array stop"); js = b("GET", "/files/jobs")[1][0]; check(not e and js["state"] in ("stopped", "done"), f"storage stops at once {js['state']} {js.get('why')} {e}"); must(p.do("array start")); check((v("stat -c %s /mnt/user/Films/huge 2>/dev/null; true") == "100000000") != (v("stat -c %s /mnt/fast/Quick/huge 2>/dev/null; true") == "100000000") and "arknas-part" not in v("ls -a /mnt/fast/Quick"), "and the file is at one place, completely " + where + " " + json.dumps(js)[:400] + " " + v("stat -c '%n %s' /mnt/user/Films/huge /mnt/fast/Quick/huge 2>&1; ls -a /mnt/fast/Quick; true"))
    j = job(what="remove", **{"from": ["/mnt/user/Films/new"]}); check(j["state"] == "done" and not j["bad"] and "new" not in names_("/mnt/user/Films") and v("test -s /etc/shadow && echo yes") == "yes", f"and removed {j}")
    # archives of other kinds, through bsdtar
    v("mkdir -p /mnt/user/Quick/arc/in; echo one > /mnt/user/Quick/arc/in/1.txt; head -c 2000000 /dev/urandom > /mnt/user/Quick/arc/in/2.bin; sync"); was = sums("/mnt/user/Quick/arc/in")
    for k in (".7z", ".tar.zst", ".tar.gz"):
        j = job(what="pack", **{"from": ["/mnt/user/Quick/arc/in"]}, to="/mnt/user/Quick/arc", name="x" + k); f = "/mnt/user/Quick/arc/x" + k
        check(j.get("state") == "done" and not j["bad"] and v(f"bsdtar -tf '{f}' | sort | tr '\\n' ' '") == "in/ in/1.txt in/2.bin" and v(f"stat -c '%u:%g' '{f}'") == "99:100", f"a {k} archive is made {j} {v(f'bsdtar -tf {f} 2>&1 | head -3')}")
        s, r = b("GET", "/files/inside?path=" + q(f)); check(s == 200 and sorted(e["name"] for e in r["entries"]) == ["in", "in/1.txt", "in/2.bin"] and next(e["bytes"] for e in r["entries"] if e["name"] == "in/2.bin") == 2000000, f"what is in it is listed {s} {r}")
        j = job(what="unpack", **{"from": [f]}, to="/mnt/user/Quick/arc", name="out" + k.replace(".", "-"), clash="skip"); check(j.get("state") == "done" and not j["bad"] and sums(f"/mnt/user/Quick/arc/out{k.replace('.', '-')}/in") == was, f"and unpacked again {j}")
    j = job(what="unpack", **{"from": ["/mnt/user/Quick/arc/x.7z"]}, to="/mnt/user/Quick/arc", only=["in/2.bin"], inside="in", clash="skip"); check(j.get("state") == "done" and not j["bad"] and v("stat -c %s /mnt/user/Quick/arc/2.bin") == "2000000" and not v("ls /mnt/user/Quick/arc/1.txt 2>/dev/null; true"), f"or only what was chosen in it {j}")
    s, r = b("GET", "/files/inside?path=" + q("/mnt/user/Films/note.txt")); check(s == 409, f"what is no archive can't be looked into {s} {r}")
    # files that are there twice, putting a move back, and text in files
    v("cp /mnt/user/Quick/arc/in/2.bin /mnt/user/Films/twin.bin; sync"); j = job(what="twins", **{"from": ["/mnt/user/Quick", "/mnt/user/Films"]}, least_bytes=1000000)
    check(j.get("state") == "done" and any({"/mnt/user/Films/twin.bin", "/mnt/user/Quick/arc/in/2.bin"} <= set(t["paths"]) for t in j.get("twins", [])), f"files that are there twice are found {str(j)[:600]}")
    j = job(what="move", **{"from": ["/mnt/user/Quick/arc/in/1.txt"]}, to="/mnt/user/Films", clash="skip"); s, r = b("POST", f"/files/jobs/{j.get('id')}/back"); k = poll(lambda: next((x for x in b("GET", "/files/jobs")[1] if r and x["id"] == r[0]["id"] and x.get("ended")), None), 60, .5) or {}
    check(j.get("undo") and s == 200 and k.get("state") == "done" and v("cat /mnt/user/Quick/arc/in/1.txt") == "one" and "1.txt" not in names_("/mnt/user/Films"), f"a move is put back {j} {s} {r} {k}")
    s, r = b("POST", "/files/find", {"path": "/mnt/user/Films", "text": "CHANGED"}); h = poll(lambda: (lambda x: x if not x["busy"] else None)(b("GET", f"/files/find/{r['id']}")[1]), 60, .5) or {}
    check(s == 200 and [(x["path"], x.get("line_at")) for x in h.get("list", [])] == [("/mnt/user/Films/Nöte 1.txt", 1)], f"text is found in files {s} {h}")
    # programs
    s, r = b("GET", "/docker/store"); check(s == 200 and len(r["apps"]) > 30 and not r["share"], f"the list of programs {s} {len(r['apps'])}"); b("PUT", "/shares/appdata", {"name": "appdata", "placement": {"primary": "pool:fast"}}); check(b("GET", "/docker/store")[1]["share"], "with a place for their settings")
    b("PUT", "/docker/settings", {"enabled": True, "pool": "fast"}); poll(lambda: b("GET", "/docker")[1].get("state") == "running", 120)
    for n in ("immich", "paperless"):
        s, r = b("GET", "/docker/store/" + n); s2, r2 = b("POST", f"/docker/stacks/{n}/risks", r.get("stack")); check(s == s2 == 200 and not r2.get("risks"), f"{n} is understood by Compose {s} {s2} {r2 if s2 != 200 else r2.get('risks')}")
    reg = Images(p); reg.make("seerr", "one"); v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}; sleep 1")
    s, r = b("GET", "/docker/store/seerr"); a = {**r["app"], "image": "127.0.0.1:5000/seerr:latest", "command": "httpd -f -p 5055 -h /"}; s, r = b("PUT", "/docker/apps", {"app": a}); state = lambda: next((x["state"] for x in b("GET", "/docker")[1]["apps"] if x["name"] == "seerr"), ""); check(poll(lambda: state() == "running", 120) and v("stat -c '%u:%g' /mnt/user/appdata/seerr") == "99:100" and v("docker exec seerr sh -c 'touch /app/config/x && id -u'") == "99", f"one is added, and can write its settings {s} {state()}")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r)
    if os.environ.get("ARKNAS_HOLD"):  # to look at the pages by hand, until /work/go-on is there
        print(f"held: https://127.0.0.1:{p.v.port + 100}/ anna / {pw}", flush=True); poll(lambda: os.path.exists("/work/go-on"), 4 * 3600, 5); os.path.exists("/work/go-on") and os.remove("/work/go-on")
    p.v.off()


def zfs():
    """ZFS datasets and snapshots, running programs, devices; and what went wrong in the tests fine and files."""
    import urllib.parse; q = urllib.parse.quote
    p, v, b, pw = start_("zfs", [("DRIVEA", 2000), ("DRIVEB", 900)])
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar"); must(p.do("settings set --check off --mover-every never")); must(p.do("array import --from /run/config")); must(p.do("array start")); must(p.do("pool create fast --disk DRIVEA --erase DRIVEA --fs zfs")); must(p.do("pool create other --disk DRIVEB --erase DRIVEB --fs btrfs"))
    for n, x in {"Films": "pool:fast", "Two words": "pool:fast", "Umläute": "pool:fast", "Plain": "pool:other"}.items(): s, r = b("PUT", "/shares/" + q(n), {"name": n, "placement": {"primary": x}, **({"smb": {"export": "yes", "security": "secure"}} if n == "Films" else {})}); check(s == 200, f"the share {n} {r if s != 200 else ''}")
    sets = lambda: {d["name"]: d for d in b("GET", "/zfs")[1]["datasets"]}; ds = sets(); check({"fast", "fast/Films", "fast/Two words"} == set(ds) and ds["fast/Two words"]["share"] == "Two words" and v("stat -c '%u:%g %a' '/mnt/fast/Two words' /mnt/fast/Films /mnt/fast/Umläute") == "99:100 777\n99:100 777\n99:100 777", f"shares are datasets of their own, where the name allows it {list(ds)}")
    s, r = b("POST", "/shares/" + q("Two words") + "/rename", {"to": "Three"}); check(s == 200 and "fast/Three" in sets() and v("ls /mnt/fast") == "Films\nThree\nUmläute", f"one is renamed {s} {r if s != 200 else ''}")
    v("echo one > /mnt/user/Films/a; mkdir /mnt/user/Films/d; echo two > /mnt/user/Films/d/b; sync")
    s, r = b("POST", "/zfs/snapshots", {"dataset": "fast/Films", "name": "first"}); check(s == 200 and r[0]["name"] == "fast/Films@first" and not r[0]["auto"], f"a snapshot {s} {r}")
    v("echo other > /mnt/user/Films/a; rm -r /mnt/user/Films/d; sync"); s, r = b("GET", "/files?path=" + q("/mnt/fast/Films/.zfs/snapshot/first")); check(s == 200 and {"a", "d"} == {e["name"] for e in r["entries"]}, f"it can be looked at {s} {r.get('error')}")
    def job(**o):
        s, r = b("POST", "/files/jobs", o)
        if s != 200: return {"state": s, **r}
        return poll(lambda: next((j for j in b("GET", "/files/jobs")[1] if j["id"] == r["id"] and j.get("ended")), None), 120, .5) or {}
    j = job(what="copy", **{"from": ["/mnt/fast/Films/.zfs/snapshot/first/d"]}, to="/mnt/user/Films", clash="skip"); check(j["state"] == "done" and not j["bad"] and v("cat /mnt/user/Films/d/b") == "two", f"a folder is taken out of it {j}")
    j = job(what="remove", **{"from": ["/mnt/fast/Films/.zfs/snapshot/first/d"]}); check(j["state"] == 409 or j.get("bad"), f"nothing in it can be removed {j['state']} {j.get('error')}")
    b("POST", "/zfs/snapshots", {"dataset": "fast/Films", "name": "second"}); s, r = b("POST", "/zfs/snapshots/back", {"name": "fast/Films@first"}); check(s == 409 and r["code"] == "newer", f"going back says that a newer one is lost {s} {r}")
    s, r = b("POST", "/zfs/snapshots/back", {"name": "fast/Films@first", "newer": True}); check(s == 200 and v("cat /mnt/user/Films/a /mnt/user/Films/d/b") == "one\ntwo", f"it's as it was {s} {r.get('error')}")
    s, r = b("DELETE", "/shares/Films"); check(s == 409 and v("cat /mnt/user/Films/a") == "one", f"a share with files stays {s} {r.get('error')}"); s, r = b("POST", "/zfs/datasets/remove", {"name": "fast/Films"}); check(s == 409 and "share" in r["error"], f"also here {r.get('error')}")
    b("POST", "/zfs/snapshots", {"dataset": "fast/Three", "name": "x"}); s, r = b("DELETE", "/shares/Three"); check(s == 409 and "snapshots" in r["error"], f"an empty one with snapshots too {r.get('error')}"); b("POST", "/zfs/snapshots/remove", {"names": ["fast/Three@x"]}); s, r = b("DELETE", "/shares/Three"); check(s == 200 and "fast/Three" not in sets() and "Three" not in v("ls /mnt/fast"), f"then it goes {s}")
    # datasets by hand
    s, r = b("POST", "/zfs/datasets", {"in": "fast/Films", "name": "Old ones", "compression": "zstd", "quota_bytes": 1 << 28, "record_size_bytes": 1 << 20}); d = sets()["fast/Films/Old ones"]["settings"]; check(s == 200 and d == {"compression": "zstd", "quota_bytes": 1 << 28, "record_size_bytes": 1 << 20} and v("head -c 1000 /dev/zero > '/mnt/user/Films/Old ones/x' && stat -c %s '/mnt/fast/Films/Old ones/x'") == "1000", f"a dataset in a share {s} {d}")
    s, r = b("PUT", "/zfs/datasets", {"name": "fast/Films/Old ones", "settings": {**d, "compression": "lz4", "quota_bytes": 0}}); check(s == 200 and sets()["fast/Films/Old ones"]["settings"]["quota_bytes"] == 0, f"it's changed {s}")
    s, r = b("PUT", "/zfs/datasets", {"name": "fast/Films", "change_rule": True, "rule": {"hours": 2, "days": 3, "weeks": 0, "months": 0, "children": True}}); snaps = lambda d: [x for x in b("GET", "/zfs/snapshots?dataset=" + q(d))[1] if x["auto"]]; check(s == 200 and poll(lambda: len(snaps("fast/Films")) == 1 and len(snaps("fast/Films/Old ones")) == 1, 100, 5), f"a schedule makes the first ones {s}")
    v("timedatectl set-ntp no; for i in 1 2 3 4; do date -s '+1 hour'; sleep 62; done", 400); n = len(snaps("fast/Films")); check(2 <= n <= 4 and b("GET", "/zfs/snapshots?dataset=fast/Films")[1][-1]["name"].endswith("@first"), f"later ones replace them, and the others stay {n}")
    s, r = b("POST", "/zfs/datasets/remove", {"name": "fast/Films/Old ones"}); check(s == 200 and "fast/Films/Old ones" not in sets() and not v("ls '/mnt/fast/Films/Old ones' 2>/dev/null; true"), f"a dataset is removed {s} {r.get('error')}")
    must(p.do("pool close fast")); check(sets() == {}, "a closed pool isn't listed"); must(p.do("pool open fast")); check("fast/Films" in sets() and sets()["fast/Films"]["rule"]["days"] == 3, "and is there again with its schedule")
    b("PUT", "/docker/settings", {"enabled": True, "pool": "fast"}); poll(lambda: b("GET", "/docker")[1].get("state") == "running", 120); check(poll(lambda: all(not d.get("system") for n, d in sets().items() if "docker" not in n) and sets()["fast/arknas-docker"].get("system"), 30), "Docker's own are marked")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def inner():
    """Running programs, devices and drivers; and what went wrong in the tests fine and files."""
    import urllib.parse; q = urllib.parse.quote
    p, v, b, pw = start_("inner", [("DRIVEA", 2000), ("DRIVEB", 900)])
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar"); must(p.do("settings set --check off --mover-every never")); must(p.do("array import --from /run/config")); must(p.do("array start")); must(p.do("pool create fast --disk DRIVEA --erase DRIVEA --fs zfs")); must(p.do("pool create other --disk DRIVEB --erase DRIVEB --fs btrfs"))
    for n, x in {"Umläute": "pool:fast", "Plain": "pool:other"}.items(): must(None if b("PUT", "/shares/" + q(n), {"name": n, "placement": {"primary": x}, "smb": {"export": "yes", "security": "secure"}})[0] == 200 else n)
    def job(**o):
        s, r = b("POST", "/files/jobs", o)
        if s != 200: return {"state": s, **r}
        return poll(lambda: next((j for j in b("GET", "/files/jobs")[1] if j["id"] == r["id"] and j.get("ended")), None), 120, .5) or {}
    if "only" not in sys.argv:  # only: just the moves between shares
        b("PUT", "/docker/settings", {"enabled": True, "pool": "fast"}); poll(lambda: b("GET", "/docker")[1].get("state") == "running", 120)
        reg = Images(p); reg.make("busy", "one"); v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}; sleep 1"); b("PUT", "/docker/apps", {"app": {"name": "busy", "image": "127.0.0.1:5000/busy:latest", "command": "sh -c 'while :; do :; done'", "start": True}}); poll(lambda: any(x["state"] == "running" for x in b("GET", "/docker")[1]["apps"]), 120)
        b("GET", "/system/programs"); time.sleep(3); s, r = b("GET", "/system/programs"); must(None if s == 200 else str(r) + v("journalctl -b -o cat -u arknas-manager -n 40")); top = r["programs"][0]; check(s == 200 and top["of"] == "container" and top["owner"] == "busy" and 50 < top["cpu_percent"] < 130 and any(x["of"] == "service" and x["owner"] == "arknas-storage" for x in r["programs"]), f"programs, the busiest first {top}")
        s, r = b("GET", "/system/devices"); r["drivers"] = b("GET", "/system/drivers")[1]["drivers"]; check(s == 200 and any(d["busy"] and d.get("driver") and d["kind"] == "pci" for d in r["devices"]) and any(x["name"].startswith("md_") and x["foreign"] for x in r["drivers"]) and any(x["devices"] and x.get("description") for x in r["drivers"]), f"devices and drivers {s} {len(r['devices'])} {len(r['drivers'])} {[d['name'] for d in r['devices']][:8]}")
        # corrected since the tests fine and files
        s, r = b("PUT", "/network/smb-extra", {"text": "max log size = 77", "own_password": pw}); check(s == 200 and poll(lambda: "max log size = 77" in v("testparm -s /run/arknas/lan/smb.conf 2>/dev/null"), 30), f"right Samba lines count {s} {r}")
        s, r = b("PUT", "/array/settings", {"smb": {"multichannel": False}}); time.sleep(2); check("server multi channel support = No" in v("testparm -s /run/arknas/lan/smb.conf 2>/dev/null") and r["smb"]["enabled"], f"one connection {s}")
        v("mkdir /mnt/user/Plain/h; truncate -s 300M /mnt/user/Plain/h/hole; echo end >> /mnt/user/Plain/h/hole; ln -s /etc/shadow /mnt/user/Plain/h/link; echo x > /mnt/user/Plain/h/f; chown 1234:5 /mnt/user/Plain/h/f; chmod 600 /mnt/user/Plain/h/f; sync"); j = job(what="copy", **{"from": ["/mnt/user/Plain/h"]}, to="/mnt/user/Umläute", clash="skip"); r = v("cd /mnt/user/Umläute/h; sync; du -sm hole | cut -f1; readlink link; stat -c '%u:%g %a' f; cmp hole /mnt/user/Plain/h/hole && echo same").split("\n"); check(int(r[0]) < 5 and r[1:] == ["/etc/shadow", "1234:5 600", "same"], f"holes, links and rights are the same {r}")
    # a move that is cut off by closing the pool. The disk is slowed down, so that it's surely in the middle
    v("head -c 250000000 /dev/urandom > /mnt/user/Plain/huge; sync; sha256sum < /mnt/user/Plain/huge > /run/huge; d=$(readlink -f $(ls /dev/disk/by-id/*DRIVEB | head -1)); for u in arknas-shares arknas-manager; do systemctl set-property --runtime $u \"IOReadBandwidthMax=$d 20M\"; done; echo 3 > /proc/sys/vm/drop_caches")
    again = {"what": "move", "from": ["/mnt/user/Plain/huge"], "to": "/mnt/user/Umläute", "clash": "skip"}; s, r = b("POST", "/files/jobs", again); now = lambda: next(j for j in b("GET", "/files/jobs")[1] if j["id"] == r["id"]); check(s == 200 and poll(lambda: now()["bytes"] > 0, 20, .2) and not now().get("ended"), f"a move is in the middle {now()}")
    t = time.time(); e = p.do("pool close other"); t = time.time() - t; js = now(); must(p.do("pool open other")); check(not e and t < 10 and js["state"] == "stopped" and js.get("why"), f"closing the pool ends it at once {t:.1f} s {js['state']} {js.get('why')} {e}")
    check(v("sha256sum < /mnt/other/Plain/huge | cmp - /run/huge && echo same; ls -A /mnt/fast/Umläute | grep -e huge -e arknas-part; true") == "same", f"the file is still where it was, whole, and nothing half is left {v('ls -lA /mnt/other/Plain /mnt/fast/Umläute')}")
    v("for u in arknas-shares arknas-manager; do systemctl set-property --runtime $u IOReadBandwidthMax=; done"); j = job(**again); check(j["state"] == "done" and v("sha256sum < /mnt/fast/Umläute/huge | cmp - /run/huge && echo same; ls -A /mnt/other/Plain | grep huge; true") == "same", f"started again it's moved completely {j['state']} {j.get('why')}")
    # a move between shares goes where the other share belongs, and only there
    v("mkdir -p /mnt/user/Plain/m/n; echo 1 > /mnt/user/Plain/m/n/1; echo 2 > /mnt/user/Plain/m/2"); j = job(what="move", **{"from": ["/mnt/user/Plain/m"]}, to="/mnt/user/Umläute", clash="skip"); check(j["state"] == "done" and not j["bad"] and v("cat /mnt/fast/Umläute/m/n/1 /mnt/fast/Umläute/m/2; ls -d /mnt/other/Plain/m /mnt/other/Umläute 2>/dev/null; true") == "1\n2", f"a folder moves to another share {j}")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def boot():
    """Boot options with one try."""
    import urllib.parse; q = urllib.parse.quote
    p, v, b, pw = start_("boot", [("DRIVEA", 4000), ("DRIVEB", 4000)])
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar"); must(p.do("settings set --check off --mover-every never")); must(p.do("array import --from /run/config")); must(p.do("array start")); must(p.do("pool create fast --disk DRIVEA --erase DRIVEA --fs xfs")); must(p.do("pool create tank --disk DRIVEB --erase DRIVEB --fs zfs"))
    def sign():
        nonlocal b
        for _ in range(100):
            try:
                b = Browser(p); s, r = b("POST", "/auth/login", {"name": "anna", "password": pw})
                if s == 200: return True
            except Exception: pass
            time.sleep(3)
    line = lambda: v("cat /proc/cmdline"); seen = lambda: b("GET", "/system/boot")[1]; boots = lambda: v("cat /proc/sys/kernel/random/boot_id")
    def again(tries=1):
        """Restarts, and waits until it ran for the last of so many starts."""
        old = boots(); v("sync; systemd-run -q --on-active=1 systemctl reboot"); end = time.time() + 900
        while time.time() < end:
            time.sleep(5)
            try: now = p.v.ssh("cat /proc/sys/kernel/random/boot_id", timeout=10).strip()
            except Exception: continue
            if len(now) == 36 and now != old: return sign()
    x = seen(); check(x["state"] == "" and x["running"] == "" and len(x["cores"]) == 6 and x["settings"]["cores"] == "", f"nothing is changed at first {x['state']} {x['running']}")
    for bad in ({"more": "init=/bin/sh"}, {"cores": "0"}, {"cores": "0-5"}, {"more": "arknas.slot=b"}, {"devices": [{"at": "0000:00:1f.2", "is": "8086:2922"}]}, {"use": ["x"]}): s, r = b("PUT", "/system/boot", bad); check(s == 409, f"{bad} is refused {s} {r.get('error')}")
    s, r = b("PUT", "/system/boot", {"use": ["usb-awake"], "cores": "4,5", "more": "arktest=1"}); check(s == 200 and r["state"] == "waiting" and "arktest" not in line(), f"new options wait for the next start {s} {r.get('state')} {r.get('error')}")
    check(again() and "isolcpus=managed_irq,domain,4-5" in line() and "arktest=1" in line() and "arknas.opts=1" in line() and v("cat /sys/devices/system/cpu/isolated") == "4-5", f"they are tried {line()}")
    check(poll(lambda: seen()["state"] == "", 400, 5), f"and kept when the server runs well {seen()['state']}")
    check(again() and "arktest=1" in line() and "arknas.opts=0" in line(), "also after the next start")
    # kept devices: the graphics chip, with the right number and a wrong one
    d = v("cat /sys/bus/pci/devices/0000:00:01.0/vendor /sys/bus/pci/devices/0000:00:01.0/device").replace("0x", "").replace("\n", ":"); r = v(f"arknas-system options try arknas.hold=0000:00:01.0@{d},0000:00:1f.3@1234:5678 2>&1; true"); check(not r and again() and v("cat /sys/bus/pci/devices/0000:00:01.0/driver_override /sys/bus/pci/devices/0000:00:1f.3/driver_override; ls /sys/bus/pci/devices/0000:00:01.0/driver 2>&1 | head -1").split("\n")[:2] == ["vfio-pci", "(null)"], f"a kept device gets no driver {d} {r} {v('cat /sys/bus/pci/devices/0000:00:01.0/driver_override')}")
    s, r = b("PUT", "/system/boot", {}); check(s == 200 and again() and v("cat /sys/devices/system/cpu/isolated") == "" and poll(lambda: seen()["state"] == "", 400, 5), f"and everything is undone {line()}")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def cores():
    """Snapshots of machines, and cores for machines."""
    p, v, b, pw = start_("cores", [("DRIVEA", 4000), ("DRIVEB", 4000)])
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar"); must(p.do("settings set --check off --mover-every never")); must(p.do("array import --from /run/config")); must(p.do("array start")); must(p.do("pool create fast --disk DRIVEA --erase DRIVEA --fs xfs")); must(p.do("pool create tank --disk DRIVEB --erase DRIVEB --fs zfs"))
    # machines
    for n, x in (("domains", "fast"), ("tanked", "tank")): b("PUT", "/shares/" + n, {"name": n, "placement": {"primary": "pool:" + x}})
    b("PUT", "/shares/slow", {"name": "slow", "placement": {"primary": "array"}}); b("PUT", "/vms/settings", {"enabled": True, "pool": "fast", "stop_seconds": 5, "folder": "/mnt/user/domains", "discs": "/mnt/user/isos"}); check(poll(lambda: b("GET", "/vms")[1].get("state") == "running", 120), "machines can run")
    def machine(name, f, fmt):
        x = b("GET", "/vms/new?os=linux")[1]; x.update(name=name, memory_mb=256, cpus=2, disks=[{"file": f, "kind": "disk", "bus": "virtio", "format": fmt, "boot": 1, "new_gb": 1}], networks=[], tpm=False); s, r = b("PUT", "/vms/machines", x); must(None if s == 200 else r); return r["machine"]["id"]
    put = lambda f, t: v(f"printf '{t}' | dd of={f} bs=1M seek=3 conv=notrunc status=none; sync"); get = lambda f: v(f"dd if={f} bs=1M skip=3 count=1 status=none | head -c 5 | tr -d '\\0'")
    for name, f, fs in (("one", "/mnt/user/domains/one/disk.img", "XFS"), ("two", "/mnt/user/tanked/two/disk.img", "ZFS"))["only" in sys.argv:]:  # only: just the room of a snapshot on ZFS
        i = machine(name, f, "raw"); put(f, "first"); v(f"head -c 300000000 /dev/urandom | dd of={f} bs=1M seek=100 conv=notrunc status=none; sync"); used = lambda: int(v("sync; df -B1 --output=used /mnt/fast | tail -1" if fs == "XFS" else "sync; zpool sync; zpool list -Hpo alloc tank")); n = used(); one = v(f"sha256sum < {f}")
        s, r = b("POST", f"/vms/machines/{i}/snapshots", {"name": "before", "comment": "", "whole": False}, wait=120); check(s == 200 and len(r["snapshots"]) == 1 and used() - n < 60 << 20, f"a snapshot on {fs} needs no room {s} {r if s != 200 else r['snapshots'][0]} {used() - n}")
        if "only" in sys.argv: return p.v.off()
        put(f, "other"); check(get(f) == "other" and v(f"sha256sum < {f}") != one, "the disk is changed"); s, r = b("POST", f"/vms/machines/{i}/snapshots/before/back", wait=120); check(s == 200 and v(f"sha256sum < {f}") == one and v(f"stat -c '%s' {f}") == str(1 << 30), f"going back gives exactly the former one {s} {r.get('error')}")
        s, _ = b("POST", f"/vms/machines/{i}/start", wait=60); st = lambda: next(m["state"] for m in b("GET", "/vms")[1]["machines"] if m["id"] == i); check(s == 200 and poll(lambda: st() == "running", 30), "the machine runs")
        s, r = b("POST", f"/vms/machines/{i}/snapshots", {"name": "while", "comment": "", "whole": False}, wait=120); check(s == 200 and r["snapshots"][0]["ran"] and st() == "running", f"one while it runs {s} {r.get('error')} {st()}"); check(b("POST", f"/vms/machines/{i}/snapshots/before/back")[0] == 409, "but going back needs it to be off")
        b("POST", f"/vms/machines/{i}/end"); s, r = b("DELETE", f"/vms/machines/{i}/snapshots/while"); check(s == 200 and len(r["snapshots"]) == 1, "one is removed"); check(b("DELETE", f"/vms/machines/{i}")[0] == 409, "a machine with snapshots isn't removed alone")
        if fs == "XFS": x = b("GET", f"/vms/machines/{i}/snapshots")[1]["snapshots"][0]; check(0 <= x.get("alone_bytes", 0) < 60 << 20, f"its own part is known {x.get('alone_bytes')}")
    # cores
    s, r = b("PUT", "/system/cores", {"rows": [{"kind": "vm", "id": i, "threads": "2,3"}]}); check(s == 200 and any(x["id"] == i and x["threads"] == "2-3" for x in r["rows"]) and "cpuset='2'" in v(f"virsh dumpxml two | grep vcpupin"), f"cores for a machine {s} {r.get('error')}")
    check(b("PUT", "/system/cores", {"rows": [{"kind": "vm", "id": i, "threads": "9"}]})[0] == 409, "only those that exist")
    s, _ = b("DELETE", f"/vms/machines/{i}?disks=1"); check(s == 200 and not v("ls /mnt/tank/.arknas-vms/snapshots 2>/dev/null; true"), f"a machine goes with its disks and snapshots {s}")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def badstart():
    """A boot option with which the system can't start: the server comes back by itself."""
    p, v, b, pw = start_("badstart", []); s, r = b("PUT", "/system/boot", {"more": "module_blacklist=usb_storage arktest=2"}); check(s == 200, f"a wrong option {s}")
    old = v("cat /proc/sys/kernel/random/boot_id"); v("sync; systemd-run -q --on-active=1 systemctl reboot"); end = time.time() + 900; now = ""
    while time.time() < end and (len(now) != 36 or now == old):
        time.sleep(5)
        try: now = p.v.ssh("cat /proc/sys/kernel/random/boot_id", timeout=10).strip()
        except Exception: pass
    def sign():
        nonlocal b
        try: b = Browser(p); return b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200
        except Exception: return False
    line = v("cat /proc/cmdline"); check(poll(sign, 200, 4) and "arktest" not in line and "arknas.opts=0" in line, f"the server comes back with the former ones {line}"); x = b("GET", "/system/boot")[1]; check(x["state"] == "failed" and "arktest=2" in x["settings"]["more"] and x["running"] == "", f"and says so {x['state']} {x['running']}"); check(poll(lambda: "boot options" in str(b("GET", "/notices")[1]), 260, 5), "also in a message")
    p.v.off()


def reach():
    """Wi-Fi, a proxy to the internet, and the keyboard of the console."""
    import http.server, threading
    p, v, b, pw = start_("reach", [("DRIVEA", 6000)]); d = os.path.dirname(os.path.abspath(__file__)) + "/debs/"
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar"); must(p.do("settings set --check off --mover-every never")); must(p.do("array import --from /run/config")); must(p.do("array start")); must(p.do("pool create fast --disk DRIVEA --erase DRIVEA --fs xfs"))
    def sign():
        nonlocal b
        for _ in range(60):
            try:
                b = Browser(p)
                if b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200: return True
            except Exception: pass
            time.sleep(2)
    # Wi-Fi, with two emulated cards. One is the network in the house.
    def air(word="correct horse"):
        v(f"""modprobe mac80211_hwsim radios=2; sleep 3; ip netns add house 2>/dev/null; setsid ip netns exec house sleep infinity > /dev/null 2>&1 < /dev/null & sleep 1; iw phy phy1 set netns name house || iw phy phy1 set netns $(pgrep -f 'sleep infinity' | tail -1)
            printf 'network={{\\n ssid="Café 5"\\n mode=2\\n frequency=2412\\n key_mgmt=WPA-PSK\\n proto=RSN\\n pairwise=CCMP\\n psk="{word}"\\n}}\\n' > /run/ap.conf; ip netns exec house ip addr add 198.51.100.1/24 dev wlan1; ip netns exec house ip link set wlan1 up; ip netns exec house wpa_supplicant -B -i wlan1 -c /run/ap.conf -D nl80211; sleep 4""")
    air(); n = lambda: b("GET", "/network")[1]; card = next((c for c in n()["cards"] if c.get("wifi")), {}); check(card.get("name") == "wlan0", f"the wireless card is there {card}")
    s, r = b("GET", "/network/wifi?card=" + card["mac"], wait=90); check(s == 200 and any(a["name"] == "Café 5" and a["works"] and not a["open"] and a["percent"] > 50 for a in r["networks"]), f"it hears the network {s} {r}")
    cable = next(c["mac"] for c in n()["cards"] if not c.get("wifi")); dhcp = {"ipv4": "dhcp", "ipv6": "auto"}; conf = lambda **w: {"links": [{"cards": [cable], "bridge": False, "vlans": [], "address": dhcp}, {"cards": [card["mac"]], "bridge": False, "vlans": [], "address": {"ipv4": "static", "ipv4_address": "198.51.100.2/24", "ipv6": "none"}, "wifi": w}], "dns": [], "search": [], "routes": []}
    c = conf(name="Café 5", password="correct horse"); c["links"][1]["bridge"] = True; s, r = b("PUT", "/network", c); check(s == 409 and "Virtual machines" in r["error"], f"machines can't join it {r.get('error')}")
    ping = lambda: "1 received" in v("ping -c 1 -W 2 198.51.100.1; true"); s, r = b("PUT", "/network", conf(name="Café 5", password="wrong password")); check(s == 200, f"a wrong password {s}"); time.sleep(15); check(not ping() and not next(c for c in n()["cards"] if c.get("wifi"))["plugged"], "doesn't connect"); b("POST", "/network/undo"); time.sleep(3)
    s, r = b("PUT", "/network", conf(name="Café 5", password="correct horse", country="DE")); check(s == 200 and poll(ping, 60, 2), f"the right one does {s} {r.get('error')} {v('journalctl -b -u arknas-wifi@wlan0 -o cat | tail -5')}"); s, k = b("POST", "/network/keep", {"key": r["key"]}); x = n(); w = x["config"]["links"][1]["wifi"]
    check(s == 200 and w.get("known") and "password" not in w and next(c for c in x["cards"] if c.get("wifi"))["network"] == "Café 5", f"it's kept, and the password isn't shown {w}"); check(v("ps ax -o args | grep -c 'correct hors[e]'; stat -c %a /run/arknas-wifi/*.conf; grep -rl 'correct hors[e]' /run/systemd /etc/systemd") == "0\n600", "nobody else on the server sees it")
    if "only" in sys.argv: return p.v.off()  # only: just Wi-Fi up to here
    check("10.0.2.2" in v("ip route get 1.1.1.1"), "the cable is used first")
    s, r = b("PUT", "/network", conf(name="Café 5")); check(s == 200 and poll(ping, 60, 2), f"without a new password the known one stays {s} {r.get('error')}"); b("POST", "/network/undo")
    # the keyboard
    key = lambda: v("dumpkeys -C /dev/tty1 2>/dev/null | grep -m1 '^keycode  21 '"); ks = b("GET", "/system/keyboards")[1]; s, r = b("PUT", "/system/settings", {"keyboard": "de"}); check(s == 200 and len(ks) == 37 and "z" in key().split()[3], f"a German keyboard {s} {len(ks)} {key()}"); check(b("PUT", "/system/settings", {"keyboard": "xx"})[0] == 400, "only those that exist")
    # the proxy
    asked = []
    class H(http.server.BaseHTTPRequestHandler):
        def do_GET(self): asked.append((self.path, self.headers.get("Proxy-Authorization"))); self.send_response(404); self.end_headers()
        do_CONNECT = do_GET
        def log_message(self, *a): pass
    h = http.server.ThreadingHTTPServer(("127.0.0.1", p.v.port + 300), H); threading.Thread(target=h.serve_forever, daemon=True).start()
    s, r = b("PUT", "/system/proxy", {"server": f"10.0.2.2:{p.v.port + 300}", "tls": False, "user": "me", "password": "it's secret", "known": False, "direct": ["straight.example"]}); check(s == 200 and r["known"] and "password" not in r, f"a proxy {s} {r}")
    b("PUT", "/system/settings", {"updates": "http://updates.example.org/arknas"}); b("POST", "/system/update/look"); check(poll(lambda: any(a.startswith("http://updates.example.org/arknas") and c == "Basic " + __import__("base64").b64encode(b"me:it's secret").decode() for a, c in asked), 60), f"updates are looked for through it {asked[:3]}")
    asked.clear(); b("PUT", "/system/settings", {"updates": "http://straight.example/arknas"}); b("POST", "/system/update/look"); time.sleep(5); check(not asked, f"others directly {asked}")
    b("PUT", "/docker/settings", {"enabled": True, "pool": "fast"}); check(poll(lambda: b("GET", "/docker")[1].get("state") == "running", 120) and "HTTPS_PROXY=http://me:it%27s%20secret@10.0.2.2" in v("tr '\\0' '\\n' < /proc/$(pidof dockerd)/environ") and v("stat -c %a /run/arknas/proxy.env") == "600", f"Docker knows it {v('cat /run/arknas/proxy.env | head -2')}")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def realm():
    """An Active Directory domain; and whether Wi-Fi and the keyboard are the same after a restart."""
    p, v, b, pw = start_("realm", [("DRIVEA", 6000)]); d = os.path.dirname(os.path.abspath(__file__)) + "/debs/"
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar"); must(p.do("settings set --check off --mover-every never")); must(p.do("array import --from /run/config")); must(p.do("array start")); must(p.do("pool create fast --disk DRIVEA --erase DRIVEA --fs xfs"))
    def sign():
        nonlocal b
        for _ in range(60):
            try:
                b = Browser(p)
                if b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200: return True
            except Exception: pass
            time.sleep(2)
    # Wi-Fi, with two emulated cards. One is the network in the house.
    def air(word="correct horse"):
        v(f"""modprobe mac80211_hwsim radios=2; sleep 3; ip netns add house 2>/dev/null; setsid ip netns exec house sleep infinity > /dev/null 2>&1 < /dev/null & sleep 1; iw phy phy1 set netns name house || iw phy phy1 set netns $(pgrep -f 'sleep infinity' | tail -1)
            printf 'network={{\\n ssid="Café 5"\\n mode=2\\n frequency=2412\\n key_mgmt=WPA-PSK\\n proto=RSN\\n pairwise=CCMP\\n psk="{word}"\\n}}\\n' > /run/ap.conf; ip netns exec house ip addr add 198.51.100.1/24 dev wlan1; ip netns exec house ip link set wlan1 up; ip netns exec house wpa_supplicant -B -i wlan1 -c /run/ap.conf -D nl80211; sleep 4""")
    air(); cs = b("GET", "/network")[1]["cards"]; mac = lambda w: next(c["mac"] for c in cs if bool(c.get("wifi")) == w); ping = lambda: "1 received" in v("ping -c 1 -W 2 198.51.100.1; true"); key = lambda: v("dumpkeys -C /dev/tty1 2>/dev/null | grep -m1 '^keycode  21 '"); b("PUT", "/system/settings", {"keyboard": "de"})
    s, r = b("PUT", "/network", {"links": [{"cards": [mac(False)], "bridge": False, "vlans": [], "address": {"ipv4": "dhcp", "ipv6": "auto"}}, {"cards": [mac(True)], "bridge": False, "vlans": [], "address": {"ipv4": "static", "ipv4_address": "198.51.100.2/24", "ipv6": "none"}, "wifi": {"name": "Café 5", "password": "correct horse"}}], "dns": [], "search": [], "routes": []}); must(None if s == 200 and poll(ping, 60, 2) else r); b("POST", "/network/keep", {"key": r["key"]})
    # a domain
    p.v.put(d + "dc.tar.xz", "/run/dc.tar.xz", 600); v("mkdir /mnt/fast/dc; tar -C /mnt/fast/dc -xJf /run/dc.tar.xz; rm /run/dc.tar.xz; ip netns add dc; ip link add ve0 type veth peer name ve1 netns dc; ip addr add 203.0.113.2/24 dev ve0; ip link set ve0 up; ip -n dc addr add 203.0.113.1/24 dev ve1; ip -n dc link set ve1 up; ip -n dc link set lo up; mount -o remount,exec,suid /mnt/fast; mount --bind /dev /mnt/fast/dc/dev; mount -t proc p /mnt/fast/dc/proc; echo nameserver 203.0.113.1 > /mnt/fast/dc/etc/resolv.conf; echo '203.0.113.1 dc1.ad.example.com dc1' > /mnt/fast/dc/etc/hosts", 600)
    dc = lambda c, t=300: v(f"ip netns exec dc unshare --uts sh -c 'hostname dc1; exec chroot /mnt/fast/dc {c}' 2>&1", t)
    r = dc("samba-tool domain provision --realm=AD.EXAMPLE.COM --domain=AD --server-role=dc --dns-backend=SAMBA_INTERNAL --adminpass=Passw0rd.1 --host-ip=203.0.113.1 --option=\"interfaces=lo ve1\" --option=\"bind interfaces only=yes\""); check("DOMAIN SID" in r, f"the domain of the test is made {r[-400:]}")
    v("systemd-run -q --unit dc ip netns exec dc unshare --uts sh -c 'hostname dc1; exec chroot /mnt/fast/dc samba -F --no-process-group'; sleep 12"); r = dc("samba-tool user add ben Passw0rd.2") + dc("samba-tool user add eve Passw0rd.3") + dc("samba-tool group add \"Film people\"") + dc("samba-tool group addmembers \"Film people\" ben"); print(r)
    def unraid(sid):  # as Samba's idmap_hash.c, which Unraid uses
        a, b2, c2, rid = (int(x) for x in re.search(r"S-1-5-21-(\d+)-(\d+)-(\d+)-(\d+)", sid).groups()); h = a ^ b2 ^ c2; return ((((h & 0xFFF00000) >> 20) + ((h & 0xFFF00) >> 8) + (h & 0xFF)) & 0xFFF) << 19 | rid & 0x7FFFF
    join = {"realm": "ad.example.com", "user": "Administrator", "password": "Passw0rd.1"}; s, r = b("POST", "/domain/join", join, wait=120); check(s == 409 and "name server" in r["error"], f"without its name server it isn't found {s} {r.get('error')}")
    v("resolvectl dns ve0 203.0.113.1; resolvectl domain ve0 '~example.com'"); s, r = b("POST", "/domain/join", {**join, "password": "nope"}, wait=120); check(s == 409 and "password" in r["error"], f"a wrong password {s} {r.get('error')}"); check(b("GET", "/domain")[1]["short"] == "", "nothing is changed")
    s, r = b("POST", "/domain/join", join, wait=180); check(s == 200 and r["short"] == "AD", f"the server joins {s} {r}")
    s, r = b("PUT", "/shares/Films", {"name": "Films", "placement": {"primary": "pool:fast"}, "smb": {"export": "yes", "security": "private", "write": ["@AD\\Film people"], "read": []}}); check(s == 200, f"a group of it may use a share {s} {r.get('error')}"); check(poll(lambda: b("GET", "/domain")[1]["works"], 90, 3), f"the domain answers {b('GET', '/domain')[1]}")
    s, r = b("GET", "/domain/names", wait=60); check(s == 200 and "AD\\ben" in r["people"] and "@ad\\film people" in [x.lower() for x in r["groups"]] and not any("krbtgt" in x for x in r["people"]), f"its people and groups {s} {r.get('people')} {r.get('groups')}")
    for x in glob.glob(d + "*.deb"): p.v.put(x, "/run/" + os.path.basename(x).split("_")[0] + ".deb")
    v("mkdir -p /run/c; mkdir -p /run/c/usr/bin /run/c/usr/lib/x-gnu; install -m755 /run/smbclient.py /run/c/usr/bin/smbclient; echo hello > /run/hello")
    smb = lambda who, c, share="Films": v(f"cd /run; LD_LIBRARY_PATH=$(echo /run/c/usr/lib/*-gnu) timeout 60 /run/c/usr/bin/smbclient '//127.0.0.1/{share}' -U '{who}' -c '{c}' 2>&1; true")
    r = smb("AD\\ben%Passw0rd.2", "put hello; ls"); st = v("stat -c '%u %G %a' /mnt/user/Films/hello"); check("hello" in r and "NT_STATUS" not in r and st == f"{unraid(dc('samba-tool user show ben --attributes=objectSid'))} users 666", f"Ben of the group writes there {r[-200:]} {st}")
    r = smb("AD\\eve%Passw0rd.3", "ls"); check("ACCESS_DENIED" in r, f"Eve doesn't {r[-100:]}"); r = smb("AD\\ben%wrong", "ls"); check("ACCESS_DENIED" in r, f"nor a wrong password {r[-100:]}")
    # Linux's own client gives the same error for a wrong password as for a share that isn't allowed. Samba's says which it is, and would show a guest the list.
    shares = lambda who: v(f"cd /run; LD_LIBRARY_PATH=$(echo /run/c/usr/lib/*-gnu) timeout 60 /run/c/usr/bin/smbclient -L 127.0.0.1 -U '{who}' 2>&1; true")
    good, bad = shares("AD\\ben%Passw0rd.2"), shares("AD\\ben%wrong"); check("Films" in good and "Films" not in bad and "session setup failed" in bad, f"and a wrong password isn't taken for a guest {bad[-200:]}")
    b("PUT", "/users/carl", {"password": "carls password", "shares": True, "own_password": pw}); b("PUT", "/shares/Own", {"name": "Own", "placement": {"primary": "pool:fast"}, "smb": {"export": "yes", "security": "private", "write": ["carl"], "read": []}}); time.sleep(3); host = b("GET", "/system")[1]["name"].upper(); r = smb(host + "\\carl%carls password", "put hello; ls", "Own"); check("hello" in r and "NT_STATUS" not in r, f"users of the server still work {r[-200:]}")
    # after a restart
    v("systemctl stop dc; umount /mnt/fast/dc/proc /mnt/fast/dc/dev"); p.v.off(); p.on(); sign(); air(); check(poll(ping, 60, 2), "after a restart, Wi-Fi connects by itself"); check("z" in key().split()[3], "the keyboard is the same"); must(p.do("array start")) if p.look()["state"] == "stopped" else None
    v("ip netns add dc; ip link add ve0 type veth peer name ve1 netns dc; ip addr add 203.0.113.2/24 dev ve0; ip link set ve0 up; ip -n dc addr add 203.0.113.1/24 dev ve1; ip -n dc link set ve1 up; ip -n dc link set lo up; resolvectl dns ve0 203.0.113.1; resolvectl domain ve0 '~example.com'; mount -o remount,exec,suid /mnt/fast; mount --bind /dev /mnt/fast/dc/dev; mount -t proc p /mnt/fast/dc/proc; systemd-run -q --unit dc ip netns exec dc unshare --uts sh -c 'hostname dc1; exec chroot /mnt/fast/dc samba -F --no-process-group'; sleep 15")
    for x in glob.glob(d + "*.deb"): p.v.put(x, "/run/" + os.path.basename(x).split("_")[0] + ".deb")
    v("mkdir -p /run/c; mkdir -p /run/c/usr/bin /run/c/usr/lib/x-gnu; install -m755 /run/smbclient.py /run/c/usr/bin/smbclient"); check(poll(lambda: "hello" in smb("AD\\ben%Passw0rd.2", "ls"), 90, 5) and v("stat -c '%u %G %a' /mnt/user/Films/hello") == st, "so does the domain, with the same numbers")
    s, r = b("POST", "/domain/leave", {"realm": "", "user": "Administrator", "password": "Passw0rd.1"}, wait=120); check(s == 200 and r["short"] == "", f"the server leaves {s} {r}"); check(poll(lambda: "NT_STATUS" in smb("AD\\ben%Passw0rd.2", "ls"), 30, 2) and "hello" in smb("carl%carls password", "ls", "Own"), f"then its people can't come in, and others still can {b('GET', '/shares')[1]['problems']}")
    r = v("systemctl stop dc; systemctl reset-failed dc; systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def inside():
    """The server starts from an internal drive, and the stick stays the way back."""
    p, v, b, pw = start_("inside", [("DRIVEA", 900), ("SMALL", 2000), ("INNER", 5000)])
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar"); must(p.do("settings set --check off --mover-every never")); must(p.do("array import --from /run/config")); must(p.do("array start")); must(p.do("pool create fast --disk DRIVEA --erase DRIVEA --fs xfs"))
    def sign():
        nonlocal b
        for _ in range(60):
            try:
                b = Browser(p)
                if b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200: return True
            except Exception: pass
            time.sleep(2)
    see = lambda: b("GET", "/system/start")[1]; x = see(); old = v("sed 's/.*arknas.id=\\([0-9a-f]*\\).*/\\1/' /proc/cmdline"); check(not x["inside"] and not x["copied"], f"it starts from the stick {x}")
    s, r = b("GET", "/system/start/drives", wait=60); check(s == 200 and {"INNER", "SMALL"} == {q["serial"] for q in r}, f"only free drives are offered {s} {[q['serial'] for q in r]}")
    check(b("POST", "/system/start/copy", {"drive": "INNER", "erase": "", "first": False})[0] == 400 and b("POST", "/system/start/copy", {"drive": "DRIVEA", "erase": "DRIVEA", "first": False})[0] == 409, "not without its number, and none of a pool")
    def work(serial, first=False):
        s, r = b("POST", "/system/start/copy", {"drive": serial, "erase": serial, "first": first}, wait=60)
        return poll(lambda: next((w for w in [see().get("work")] if w and w.get("ended")), None), 900, 3) if s == 200 else {"error": r}
    r = work("SMALL"); check("too small" in str(r.get("error")), f"a small one is refused {r}")
    r = work("INNER"); check(r and not r.get("error") and r["percent"] == 100, f"the system is copied {r}")
    b("PUT", "/shares/Later", {"name": "Later", "placement": {"primary": "pool:fast"}}); time.sleep(8); v("sync"); p.v.off()
    p.first = "INNER"; p.on(); sign(); x = see(); line = v("cat /proc/cmdline"); check(x["inside"] and "arknas.from=ahci" in line and old not in line, f"it starts from there, with the stick plugged in {x} {line[:200]}")
    check(any(q["name"] == "Later" for q in b("GET", "/shares")[1]["shares"]), "with what was changed after the copy"); check(p.look()["state"] in ("started", "working"), f"and the array {p.look()['state']}")
    check(poll(lambda: v("ls /etc/arknas/former-start 2>/dev/null; true") == "", 400, 5), "the stick learns that its settings are old"); s, r = b("GET", "/system/start/drives", wait=60); check("INNER" not in [q["serial"] for q in r], "the drive itself isn't offered")
    b("PUT", "/shares/Inner", {"name": "Inner", "placement": {"primary": "pool:fast"}}); time.sleep(8); v("sync"); p.v.off()
    p.out = True; p.on(); sign(); check(see()["inside"] and any(q["name"] == "Inner" for q in b("GET", "/shares")[1]["shares"]), "it also starts without the stick, and keeps settings")
    # the pool with the system folder gets the log, so its drive isn't one of the others
    logs = v("for d in /mnt/*/system; do [ -d $d ] && lsblk -nso NAME,TYPE $(findmnt -no SOURCE -T $d | head -1) 2>/dev/null; done | awk '$2==\"disk\"{print $1}'").replace("└─", "").split(); check(len(set(logs)) <= 1, f"the log is on one drive at most {logs}")
    me = see()["device"]; stat = lambda: {d: int(v(f"awk '{{print $1}}' /sys/block/{d}/stat")) for d in v("for d in /sys/block/sd*; do echo ${d##*/}; done").split()}
    def reads(do):  # which other drives are really read, when Linux remembers nothing of them
        T = "/sys/kernel/tracing"; v(f"mountpoint -q {T} || mount -t tracefs tracefs {T}; echo 1 > {T}/events/block/block_rq_issue/enable; echo 3 > /proc/sys/vm/drop_caches"); n = stat(); v(f"echo > {T}/trace"); do()
        r = {d: k - n[d] for d, k in stat().items() if d != me and d not in logs and k != n[d]}; who = v(f"cat {T}/trace; echo 0 > {T}/events/block/block_rq_issue/enable")
        for d in r:  # and who did it
            at = v(f"cat /sys/block/{d}/dev").replace(":", ","); print(d, v(f"lsblk -no NAME,SERIAL,FSTYPE /dev/{d}"), *[l for l in who.splitlines() if f" {at} " in l][:12], sep="\n")
        return r
    x = {"waiting": reads(lambda: time.sleep(16)), "saving": reads(lambda: v("touch /etc/arknas/x; sleep 20; rm /etc/arknas/x; sleep 20")), "asking": reads(see)}; check(not any(x.values()), f"neither saving settings nor the page reads other drives {x}"); p.v.off()
    p.firmware = "uefi"; p.first = ""; p.on(); sign(); check(see()["inside"] and see()["uefi"], "also with UEFI"); p.v.off()
    p.out = False; p.on(); sign(); x = see(); a = p.look(); check(not x["inside"] and a["state"] == "stopped" and "backup" in str(a["notices"]), f"back on the stick, it asks before it uses the old layout {x['inside']} {a['state']} {str(a['notices'])[:300]}")
    r = work("INNER", True); check(r and not r.get("error") and not r.get("note"), f"the drive can be made anew {r}"); r = v("efibootmgr; true"); check("ArkNAS" in r and r.split("BootOrder: ")[1][:4] == re.search(r"Boot(\w{4})\* ArkNAS", r).group(1), f"and the computer takes it first {r}")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def catalogue():
    """The list of programs: groups that Compose understands, and a name server at port 53 next to the system's own."""
    p, v, b, pw = start_("catalogue", [("DRIVEA", 2500)]); must(p.do("pool create fast --disk DRIVEA --erase DRIVEA --fs btrfs"))
    b("PUT", "/shares/appdata", {"name": "appdata", "placement": {"primary": "pool:fast"}}); b("PUT", "/docker/settings", {"enabled": True, "pool": "fast"}); poll(lambda: b("GET", "/docker")[1].get("state") == "running", 120)
    s, l = b("GET", "/docker/store"); check(s == 200 and len(l["apps"]) >= 32, f"the list {s} {len(l.get('apps', []))}"); ip = v("ip -4 -o addr show scope global | awk '{print $4}' | cut -d/ -f1 | head -1")
    for a in l["apps"]:
        s, r = b("GET", "/docker/store/" + a["id"])
        if s != 200: check(False, f"{a['id']} {r}")
        elif r.get("stack"): s2, r2 = b("POST", f"/docker/stacks/{a['id']}/risks", r["stack"]); check(s2 == 200 and isinstance(r2.get("risks", []), list), f"{a['id']} is understood by Compose {s2} {r2 if s2 != 200 else r2.get('risks')}")
        if a["id"] == "bookorbit": check(f"ADDRESS=http://{ip}\n" in r["stack"]["env"], "with the server's address")
    if "only" in sys.argv:  # only: the group Marquee, with stand-ins for its two images
        reg = Images(p); reg.make("stand", "one"); v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}; sleep 1")
        for n in ("Video", "Music"): b("PUT", "/shares/" + n, {"name": n, "placement": {"primary": "pool:fast"}})
        x = b("GET", "/docker/store/marquee")[1]["stack"]; import re; x["compose"] = re.sub(r"image: \S+", "image: 127.0.0.1:5000/stand:latest\n    command: sh -c 'while :; do sleep 1; done'", x["compose"]); s, r = b("PUT", "/docker/stacks/marquee", x); ps = lambda: v("docker ps --format '{{.Names}}'").split(); check(s == 200 and poll(lambda: len(ps()) == 2, 120), f"both containers run {s} {r if s != 200 else ''} {ps()} {b('GET', '/docker')[1].get('stacks')}")
        w, o = next(c for c in ps() if "web" in c), next(c for c in ps() if "soundprint" in c)
        check(v(f"docker exec {w} sh -c 'id -u; id -g; touch /config/x /recordings/x /transcode/x && echo can; touch /media/video/x 2>/dev/null || echo not; touch /media/music/x 2>/dev/null || echo not; echo $MARQUEE_PORT'") == "99\n100\ncan\nnot\nnot\n32500", "Marquee writes its own folders, and not your files"); check(v(f"docker exec {o} sh -c 'id -u; touch /models/x && echo can; touch /media/music/x 2>/dev/null || echo not'") == "99\ncan\nnot", "so does Soundprint")
        d = str(b("GET", "/docker")[1]); check(":32500/" in d, "its page is linked"); r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); return p.v.off()
    # libvirt's own name server is there too, when machines can run
    b("PUT", "/shares/domains", {"name": "domains", "placement": {"primary": "pool:fast"}}); b("PUT", "/vms/settings", {"enabled": True, "pool": "fast", "stop_seconds": 5, "folder": "/mnt/user/domains", "discs": "/mnt/user/isos"}); poll(lambda: b("GET", "/vms")[1].get("state") == "running", 120)
    own = v("ss -lntuH 'sport = 53' | awk '{print $5}' | sort -u"); check("127.0.0.53" in own, f"the system has name servers itself {own.split()}")
    reg = Images(p); reg.make("dns", "one"); v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}; sleep 1")
    s, r = b("GET", "/docker/store/pihole"); a = {**r["app"], "image": "127.0.0.1:5000/dns:latest", "command": "sh -c 'while :; do echo here | nc -l -p 53; done'"}; check(not r["taken"] and [x["outside"] for x in a["ports"]][:2] == [53, 53], f"a name server keeps port 53 {r['taken']}")
    s, r = b("PUT", "/docker/apps", {"app": a}); state = lambda: next((x["state"] for x in b("GET", "/docker")[1]["apps"] if x["name"] == "pihole"), ""); check(poll(lambda: state() == "running", 120), f"it runs next to them {s} {state()} {v('ss -lntuH sport = 53')} {v('journalctl -b -o cat -u arknas-manager | tail -3')}")
    import socket; check(poll(lambda: "here" in v(f"timeout 3 bash -c 'head -1 < /dev/tcp/{ip}/53'; true"), 20), f"it answers at {ip}"); check("127.0.0.53" in v("cat /etc/resolv.conf") and v("ss -lnuH 'sport = 53'").count("127.0.0.53") == 1, "the system's own one is untouched")
    r = b("GET", "/docker/store/pihole")[1]; t = {(x["outside"], x["protocol"]): x for x in r["taken"]}; check(t.get((53, "udp"), {}).get("by") == "pihole" and t[(53, "udp")]["free"] == 54 and r["app"]["ports"][1]["outside"] == 53, f"a second one is warned about, and its port isn't changed for it {r['taken']}")
    a2 = {**r["app"], "image": "127.0.0.1:5000/dns:latest"}; s, x = b("PUT", "/docker/apps", {"app": a2}); names = [y["name"] for y in b("GET", "/docker")[1]["apps"]]
    check(s == 409 and "The port 53 UDP is in use by pihole. Choose another one, such as 54." in x.get("error", "") and a2["name"] not in names, f"and it isn't made while the port is taken {s} {x} {names}")
    a2["ports"] = [{**q, "outside": q["outside"] + 1} if q["outside"] == 53 else q for q in a2["ports"]]; s, x = b("PUT", "/docker/apps", {"app": a2})
    check(s == 409 and "8053" in x.get("error", ""), f"each port that is taken is named {s} {x}")
    for port, by in ((8800, "The home page"), (5905, "Screens of virtual machines"), (80, "The server's pages"), (51820, "VPN")):
        s, x = b("PUT", "/docker/apps", {"app": {**a2, "ports": [{"outside": port, "inside": 80, "protocol": "udp" if port == 51820 else "tcp"}]}}); check(s == 409 and f"the server ({by}" in x.get("error", ""), f"port {port} is the server's, also while it's off {s} {x}")
    s, x = b("GET", "/docker/ports"); check(s == 200 and {"tcp 8800", "tcp 5999", "udp 41641", "tcp 445"} <= {f"{q['protocol']} {q['port']}" for q in x}, "the list of ports names the server's own")
    s, x = b("PUT", "/docker/stacks/dns2", {"compose": "services:\n  dns:\n    image: 127.0.0.1:5000/dns:latest\n    ports: [\"53:53/udp\"]\n", "env": "", "start": True}); check(s == 409 and "pihole" in x.get("error", "") and "dns2" not in [y["name"] for y in b("GET", "/docker")[1]["stacks"]], f"a Compose group neither {s} {x}")
    s, x = b("PUT", "/docker/apps", {"app": {**a, "command": a["command"]}, "was": "pihole"}); check(s == 200, f"changing the one that has the port is fine {s} {x}"); poll(lambda: state() == "running", 120)
    b("POST", "/docker/apps/pihole/stop"); poll(lambda: state() == "stopped", 60); a3 = {**a2, "ports": [{"outside": 53, "inside": 53, "protocol": "udp"}]}; s, x = b("PUT", "/docker/apps", {"app": a3}); check(s == 409 and "pihole" in x.get("error", ""), f"also while the other one is stopped {s} {x}")
    b("POST", "/docker/apps/pihole/start"); poll(lambda: state() == "running", 120)
    v("systemctl restart arknas-docker"); poll(lambda: state() == "running", 120); check(state() == "running", "and again after Docker was restarted")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def hole():
    """Names are entered in Pi-hole. A stand-in answers like Pi-hole 6, behind a container with its password."""
    import http.server, socketserver, urllib.parse
    p, v, b, pw = start_("hole", [("DRIVEA", 2500)]); must(p.do("pool create fast --disk DRIVEA --erase DRIVEA --fs btrfs"))
    b("PUT", "/shares/appdata", {"name": "appdata", "placement": {"primary": "pool:fast"}}); b("PUT", "/docker/settings", {"enabled": True, "pool": "fast"}); poll(lambda: b("GET", "/docker")[1].get("state") == "running", 120)
    class H(http.server.BaseHTTPRequestHandler):
        hosts, signed = ["10.9.9.1 router.home.arpa", "10.9.9.9 cam.home.arpa"], 0
        def log_message(s, *a): pass
        def say(s, code, x=None): d = b"" if x is None else json.dumps(x).encode(); s.send_response(code); s.send_header("Content-Length", str(len(d))); s.end_headers(); s.wfile.write(d)
        def do_GET(s): s.any("GET")
        def do_POST(s): s.any("POST")
        def do_PUT(s): s.any("PUT")
        def do_DELETE(s): s.any("DELETE")
        def any(s, m):
            d = s.rfile.read(int(s.headers.get("Content-Length") or 0)); e = urllib.parse.unquote(s.path.partition("/api/config/dns/hosts/")[2])
            if s.path == "/api/auth" and m == "POST": ok = json.loads(d)["password"] == "made up here"; H.signed += ok; return s.say(200 if ok else 401, {"session": {"valid": ok, "sid": "abc" if ok else None}})
            if s.headers.get("X-FTL-SID") != "abc": return s.say(401, {})
            if s.path == "/api/auth": H.signed -= 1; return s.say(204)
            if m == "GET": return s.say(200, {"config": {"dns": {"hosts": H.hosts}}})
            if m == "PUT": H.hosts.append(e); return s.say(201, {})
            if e not in H.hosts: return s.say(404, {"error": {"key": "not_found", "message": "x"}})
            H.hosts.remove(e); s.say(204)
    port = 5200 + p.v.port % 10; web = http.server.ThreadingHTTPServer(("127.0.0.1", port), H); threading.Thread(target=web.serve_forever, daemon=True).start()
    reg = Images(p); reg.make("pihole", "one"); v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}; sleep 1")
    v(f"systemd-run -q --unit far systemd-socket-activate -l 127.0.0.1:{port} /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{port}; sleep 1")
    ip = v("ip -4 -o addr show scope global | awk '{print $4}' | cut -d/ -f1 | head -1"); others = list(H.hosts); mine = lambda: sorted(x for x in H.hosts if x not in others); state = lambda: next((x["state"] for x in b("GET", "/docker")[1]["apps"] if x["name"] == "pihole"), "")
    a = b("GET", "/docker/store/pihole")[1]["app"]; a = {**a, "image": "127.0.0.1:5000/pihole:latest", "command": "sh -c 'while :; do sleep 1; done'", "network": "host", "ports": [], "web": f"http://[IP]:{port}/admin/", "variables": [{**x, "value": "made up here"} if x["name"].endswith("_password") else x for x in a["variables"]]}
    s, r = b("PUT", "/docker/apps", {"app": a}); check(poll(lambda: state() == "running", 120), f"the stand-in runs {s} {r}")
    to = {"to": "http://127.0.0.1:1"}; put = lambda *l, on=True: b("PUT", "/names", {"on": on, "ending": "home.arpa", "names": [{"host": h, **to} for h in l]}); put("tv.home.arpa", "cam.home.arpa", "media.local")
    s, r = b("PUT", "/names/pihole", {"on": True, "app": "pihole", "password": "wrong"}); check(s == 409 and "password" in str(r) and not mine(), f"a wrong password is told {s} {r}")
    s, r = b("PUT", "/names/pihole", {"on": True, "app": "pihole"}, wait=60); check(s == 200 and mine() == [f"{ip} tv.home.arpa"] and r["pihole"]["entered"] == ["tv.home.arpa"] and r["pihole"]["taken"] == ["cam.home.arpa"], f"with the one from the container, the name is there, and nobody else's was changed {s} {r.get('pihole', r)} {H.hosts}")
    check("made up here" not in json.dumps(b("GET", "/names")[1]) and v("stat -c %a $(find / -xdev -name pihole.toml 2>/dev/null | head -1)") == "600", "the password isn't shown, and only the system can read it")
    put("tv.home.arpa", "music.home.arpa"); check(poll(lambda: mine() == sorted([f"{ip} tv.home.arpa", f"{ip} music.home.arpa"]), 40), f"a new name is entered by itself {mine()}")
    b("POST", "/docker/apps/pihole/stop"); poll(lambda: state() == "stopped", 60); put("tv.home.arpa"); check(poll(lambda: "run" in (b("GET", "/names")[1]["pihole"].get("why") or ""), 40), f"it says that Pi-hole doesn't run {b('GET', '/names')[1]['pihole']}")
    b("POST", "/docker/apps/pihole/start"); check(poll(lambda: mine() == [f"{ip} tv.home.arpa"] and not b("GET", "/names")[1]["pihole"].get("why"), 130), f"and removes the name when it's back {mine()}")
    v("systemctl restart arknas-manager arknas-web")
    for _ in range(30):
        b = Browser(p)
        if b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200: break
        time.sleep(1)
    time.sleep(15); check(b("GET", "/names")[1]["pihole"]["on"] and mine() == [f"{ip} tv.home.arpa"], f"it stays after the services were started again {mine()}")
    s, r = b("PUT", "/names/pihole", {"on": False}, wait=60); check(s == 200 and H.hosts == others and not r["pihole"]["on"] and H.signed == 0, f"disconnected, only the others' entries are left, and nobody stays signed in {s} {H.hosts} {H.signed}")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def bundle():
    """Containers that were made one by one are put into a group. They themselves stay as they are."""
    p, v, b, pw = start_("bundle", [("DRIVEA", 2500)]); must(p.do("pool create fast --disk DRIVEA --erase DRIVEA --fs btrfs"))
    b("PUT", "/shares/appdata", {"name": "appdata", "placement": {"primary": "pool:fast"}}); b("PUT", "/docker/settings", {"enabled": True, "pool": "fast"}); poll(lambda: b("GET", "/docker")[1].get("state") == "running", 120)
    reg = Images(p); reg.make("stand", "one"); v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}; sleep 1")
    apps = lambda: {a["name"]: a for a in b("GET", "/docker")[1]["apps"]}; groups = lambda: {n: a.get("group") for n, a in apps().items()}; ids = lambda: v("docker ps --no-trunc --format '{{.Names}} {{.ID}} {{.CreatedAt}}' | sort")
    app = lambda n, **k: {"name": n, "image": "127.0.0.1:5000/stand:latest", "network": "bridge", "restart": "crash", "start": True, "command": "sh -c 'while :; do sleep 1; done'", **k}
    for n in ("photos", "photos-db", "other"): b("PUT", "/docker/apps", {"app": app(n)})
    check(poll(lambda: len(apps()) == 3 and all(a["state"] == "running" for a in apps().values()), 120), f"three containers run {groups()}"); was = ids(); put = lambda **k: b("PUT", "/docker/bundle", k)
    s, r = put(name="My photos", apps=["photos", "photos-db"]); check(s == 200 and groups() == {"photos": "My photos", "photos-db": "My photos", "other": None}, f"two are a group {s} {r} {groups()}")
    check(put(name="my photos", apps=["other"])[0] == 409 and put(name="x", apps=["nothing"])[0] == 409 and put(name="", apps=["other"])[0] == 409, "a name that's taken, a container that isn't there, and no name are refused")
    b("PUT", "/docker/stacks/both", {"name": "both", "start": True, "compose": "services:\n  web:\n    image: 127.0.0.1:5000/stand:latest\n    command: sh -c 'while :; do sleep 1; done'\n"}); check(poll(lambda: any(a.get("stack") == "both" and a["state"] == "running" for a in apps().values()), 120) and put(name="Both", apps=["other"])[0] == 409, "nor may it be called as a Compose group")
    b("DELETE", "/docker/stacks/both"); poll(lambda: len(apps()) == 3, 60); time.sleep(8); check(ids() == was and not any(a["changed"] for a in apps().values()), "no container was made again")
    v("systemctl restart arknas-manager arknas-web")
    for _ in range(30):
        b = Browser(p)
        if b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200: break
        time.sleep(1)
    poll(lambda: len(apps()) == 3, 60); time.sleep(5); check(groups()["photos-db"] == "My photos" and ids() == was, f"it stays after the services were started again {groups()}")
    a = b("GET", "/docker/apps/photos")[1]["app"]; a["variables"] = [{"name": "A", "value": "b"}]; b("PUT", "/docker/apps", {"app": a, "was": "photos"}); check(poll(lambda: v("docker exec photos sh -c 'echo $A'") == "b", 60) and groups()["photos"] == "My photos", "and when a container is changed"); was = ids()
    s, r = put(was="My photos", name="Pictures", apps=["photos", "other"]); check(s == 200 and groups() == {"photos": "Pictures", "other": "Pictures", "photos-db": None}, f"another name, and others in it {s} {groups()}")
    s, r = put(was="Pictures", name="", apps=[]); check(s == 200 and not any(groups().values()) and ids() == was, f"the group is gone, its containers run on {s} {groups()}")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def names():
    """Names such as media.local for programs, passed on by the server itself."""
    p, v, b, pw = start_("names", [("DRIVEA", 2500)]); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs"))
    reg = Images(p); reg.make("web", "one"); v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}; sleep 1")
    b("PUT", "/shares/appdata", {"name": "appdata", "placement": {"primary": "pool:cache"}}); b("PUT", "/docker/settings", {"enabled": True, "pool": "cache"}); poll(lambda: b("GET", "/docker")[1].get("state") == "running", 120)
    state = lambda n="web": next((a["state"] for a in b("GET", "/docker")[1]["apps"] if a["name"] == n), "")
    b("PUT", "/docker/apps", {"app": {"name": "web", "image": "127.0.0.1:5000/web:latest", "network": "bridge", "restart": "crash", "start": True, "web": "http://[IP]:[PORT:80]/", "ports": [{"outside": 8081, "inside": 80, "protocol": "tcp"}], "command": "httpd -f -p 80 -h /"}}); check(poll(lambda: state() == "running", 120), "a program runs")
    get = lambda h, path="/version", how="http", more="": v(f"curl -s -k -m 8 {more} --resolve {h}:80:127.0.0.1 --resolve {h}:443:127.0.0.1 {how}://{h}{path}")
    if "only" in sys.argv:  # only: other endings, and names that are switched off
        ip = v("ip -4 -o addr show scope global | awk '{print $4}' | cut -d/ -f1 | head -1"); v(f"echo '{ip} tv.home.arpa' >> /etc/hosts; echo '203.0.113.9 far.home.arpa' >> /etc/hosts"); web = {"app": "web"}; seen = lambda h: next(x for x in b("GET", "/names")[1]["seen"] if x["host"] == h)
        s, r = b("PUT", "/names", {"on": True, "ending": "home.arpa", "names": [{"host": "tv.home.arpa", **web}, {"host": "far.home.arpa", **web}, {"host": "media.example.org", **web}, {"host": "media.local", **web, "off": True}]})
        check(s == 200 and r["ending"] == "home.arpa" and poll(lambda: get("tv.home.arpa") == "one", 15) and get("media.example.org") == "one" and get("tv.home.arpa", how="https") == "one", f"names with other endings lead to the program {s} {r}")
        c = v("echo | openssl s_client -connect 127.0.0.1:443 -servername tv.home.arpa 2>/dev/null | openssl x509 -noout -ext subjectAltName"); check("tv.home.arpa" in c, "the certificate is for this name " + c)
        check(not seen("tv.home.arpa")["elsewhere"] and seen("far.home.arpa")["elsewhere"], f"it says which names the router leads elsewhere {seen('tv.home.arpa')} {seen('far.home.arpa')}")
        check(get("media.local") != "one" and "Failed" in v("avahi-resolve -4 -n media.local 2>&1"), "a name that is switched off does nothing")
        n = r["names"]; n[3].pop("off"); s, r = b("PUT", "/names", {"on": True, "ending": "home.arpa", "names": n}); check(s == 200 and poll(lambda: get("media.local") == "one", 15) and poll(lambda: "Failed" not in v("avahi-resolve -4 -n media.local 2>&1"), 20), f"switched on, it works {s}")
        s, r = b("PUT", "/names", {"on": False, "ending": "home.arpa", "names": n}); check(s == 200 and len(r["names"]) == 4 and poll(lambda: get("tv.home.arpa") != "one" and get("media.local") != "one", 15), f"all can be switched off, and stay in the list {s}"); check(b("PUT", "/names", {"on": True, "ending": "a b", "names": n})[0] == 409, "an ending that can't be is refused")
        r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); return p.v.off()
    s, r = b("GET", "/names"); check(s == 200 and not r["on"] and "one" != get("media.local"), f"it's off at first {s} {r}")
    s, r = b("PUT", "/names", {"on": True, "names": [{"host": "media.local", "app": "web"}]}); seen = lambda h="media.local": next((x for x in b("GET", "/names")[1]["seen"] if x["host"] == h), {})
    check(s == 200 and poll(lambda: get("media.local") == "one", 15), f"media.local leads to the program {s} {r} {get('media.local')[:200]!r}"); check(get("media.local", how="https") == "one", "also with https")
    check(poll(lambda: seen().get("announced"), 20) and (ip := v("ip -4 -o addr show scope global | awk '{print $4}' | cut -d/ -f1 | head -1")) in v("avahi-resolve -4 -n media.local 2>&1"), f"other devices find it {seen()} {v('avahi-resolve -4 -n media.local 2>&1')}")
    r = v("echo | openssl s_client -connect 127.0.0.1:443 -servername media.local 2>/dev/null | openssl x509 -noout -ext subjectAltName"); check("media.local" in r, "the certificate is for this name " + r)
    r = v("echo | openssl s_client -connect 127.0.0.1:443 -servername localhost 2>/dev/null | openssl x509 -noout -ext subjectAltName"); check("media.local" not in r, "and the server's own one stays as it was")
    check(b("GET", "/auth")[0] == 200 and "ArkNAS" in v("curl -s -k https://127.0.0.1/"), "the server's own pages are where they were")
    host = v("hostname"); s, r = b("PUT", "/names", {"on": True, "names": [{"host": host + ".local", "app": "web"}]}); check(s == 409, f"the server's own name is refused {s} {r}"); s, r = b("PUT", "/names", {"on": True, "names": [{"host": "a b", "app": "web"}]}); check(s in (400, 409, 422), f"and one that isn't a name {s}")
    s, r = b("PUT", "/names", {"on": True, "names": [{"host": "media.local", "app": "web", "https_only": True}, {"host": "tv.home.arpa", "to": "http://127.0.0.1:8081"}]}); time.sleep(4); r = get("media.local", more="-o /dev/null -w '%{http_code} %{redirect_url}'"); check(r.startswith("30") and "https://media.local/version" in r and get("media.local", how="https") == "one", f"only with https {r}")
    r = get("tv.home.arpa"); check(s == 200 and r == "one", f"a name of another kind, and an address {s} {r[:100]!r}")
    b("POST", "/docker/apps/web/stop"); poll(lambda: state() != "running", 60); time.sleep(4); r = get("media.local", how="https", more="-w ' %{http_code}'"); check(r.endswith(("502", "503")) and "web" in r, f"while it's stopped, there is a page that says so {r[-260:]!r}"); b("POST", "/docker/apps/web/start"); check(poll(lambda: get("media.local", how="https") == "one", 60), "and it works again after a start")
    v("systemctl restart arknas-manager arknas-web"); check(poll(lambda: get("media.local", how="https") == "one", 60) and poll(lambda: "media.local" in v("avahi-resolve -4 -n media.local 2>&1") and "Failed" not in v("avahi-resolve -4 -n media.local 2>&1"), 30), "also after the services were started again")
    for _ in range(30):
        b = Browser(p)
        if b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200: break
        time.sleep(1)
    s, r = b("PUT", "/names", {"on": False, "names": [{"host": "media.local", "app": "web"}]}); time.sleep(4); check(s == 200 and get("media.local") != "one" and "Failed" in v("avahi-resolve -4 -n media.local 2>&1") and not v("pgrep -f avahi-publis[h]"), f"switched off, it's gone everywhere {s}")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def renew():
    """New versions from the pages: from a file and from an address, refused if anything is wrong, and back."""
    import functools, http.client, http.server, ssl
    p, v, b, pw = start_("renew", []); O = "/out/renew"; good = glob.glob(O + "/*.update")[0]; nv = json.load(open(O + "/manifest.json"))["version"]
    class H(http.server.SimpleHTTPRequestHandler):
        seen = []; cut = 0
        def log_message(s, *a): pass
        def do_GET(s):
            H.seen.append((s.path, dict(s.headers)))
            if not s.path.endswith(".update"): return super().do_GET()
            # As GitHub does when a slow stick keeps it waiting: the first answer breaks off. It can go on from anywhere.
            f = O + s.path; n = os.path.getsize(f); at = int((s.headers.get("Range") or "bytes=0-")[6:-1]); end = n if H.cut else n * 2 // 3
            s.send_response(206 if at else 200); s.send_header("Content-Length", str(n - at)); s.close_connection = True
            if at: s.send_header("Content-Range", f"bytes {at}-{n - 1}/{n}")
            s.end_headers()
            with open(f, "rb") as x:
                x.seek(at)
                while at < end: d = x.read(min(end - at, 1 << 20)); s.wfile.write(d); at += len(d)
            H.cut = H.cut or at
    port = 5100 + p.v.port % 10; web = http.server.ThreadingHTTPServer(("127.0.0.1", port), functools.partial(H, directory=O)); threading.Thread(target=web.serve_forever, daemon=True).start()
    view = lambda: b("GET", "/system/update", wait=90)[1]
    def send(f, n=None, spoil=False):
        n = n or os.path.getsize(f); h = b.at[8:]; c = ssl.create_default_context(); c.check_hostname = False; c.verify_mode = ssl.CERT_NONE; k = http.client.HTTPSConnection(h, context=c, timeout=1800)
        def body():
            left = n
            with open(f, "rb") as x:
                while left: d = x.read(min(left, 1 << 20)); left -= len(d); yield (d[:-4] + b"XXXX") if spoil and left < n // 2 <= left + len(d) else d
        try: k.request("POST", "/api/v1/system/update/file", body(), {"Content-Length": str(n), "Sec-Fetch-Site": "same-origin", "Cookie": "; ".join(f"{x.name}={x.value}" for x in b.jar)}); r = k.getresponse(); return r.status, json.loads(r.read() or b"null")
        except (OSError, http.client.HTTPException) as e: return 0, str(e)
    x = view(); check(x["running"]["version"] and x["github"] and not x.get("found") and x["confirmed"], f"the present version {x}"); first = x["running"]["build"]
    check(b("PUT", "/system/settings", {"updates": "ftp://x"})[0] >= 400, "a wrong address is refused")
    v("head -c 5000000 /dev/urandom > /run/junk"); sh(f"head -c 5000000 /dev/urandom > {W}/junk"); s, r = send(W + "/junk"); check(s == 409 and not view().get("next"), f"something else is refused {s} {r}")
    s, r = send(good, os.path.getsize(good) // 3); check(s != 200 and not view().get("next"), f"a file that was cut off {s} {r}"); s, r = send(good, spoil=True); check(s != 200 and not view().get("next"), f"and a damaged one {s} {r}")
    t = time.time(); s, r = send(good); check(s == 200 and r["next"] and r["other"]["version"] == nv, f"a good one is installed in {time.time() - t:.0f} s {s} {r}")
    s, r = b("POST", "/system/update/stay", wait=120); check(s == 200 and not r.get("next"), f"and can be put off {s} {r}")
    s, r = b("PUT", "/system/settings", {"updates": f"http://10.0.2.2:{port}"}); s2, r = b("POST", "/system/update/look", wait=60); check(s == s2 == 200 and r["found"]["version"] == nv and "better" in r["found"]["notes"], f"a newer version is found at the address {s} {s2} {r}")
    told = json.dumps(H.seen); check(p.v.ssh("hostname") not in told and v("cat /etc/machine-id") not in told and str(first) not in told, f"and nothing was told about this server {H.seen[-1][1]}"); check(poll(lambda: nv in json.dumps(b("GET", "/notices")[1]), 300, 5), "people are told")
    s, r = b("POST", "/system/update/install"); check(s == 200 and r["busy"], f"it's loaded from there {s} {r}"); check(b("POST", "/system/update/install")[0] == 409, "once at a time"); far, does = set(), set()
    def ready(): x = view(); far.add(x.get("percent", 0)); does.add(x.get("busy")); return not x.get("busy") and x
    x = poll(ready, 900, 2); check(x and x.get("next") and not x.get("why") and max(far) > 0, f"it's ready {x} {sorted(far)[:12]}")
    asked = [h.get("Range") for q, h in H.seen if q.endswith(".update")]; check(asked == [None, f"bytes={H.cut}-"] and "checking what was written" in does, f"the connection broke, and it went on from there {asked} {does}")
    def again():
        nonlocal b
        s, r = b("POST", "/system/restart"); time.sleep(25); p.v.up(900); p.ready()
        for _ in range(120):
            b = Browser(p)
            if b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200: return s
            time.sleep(1)
    s = again(); x = view(); check(x["running"]["version"] == nv and x["other"]["build"] == first, f"after a restart it runs {s} {x}"); x = poll(lambda: (lambda x: x if x["confirmed"] else None)(view()), 600, 5); check(x and x["from"], "it's confirmed, and the settings are the same")
    s, r = b("POST", "/system/update/back", wait=300); check(s == 200 and r["next"], f"back to the earlier one {s} {r}"); again(); x = view(); check(x["running"]["build"] == first and x["other"]["version"] == nv, f"which runs again {x}")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def boxes_(p, v, b, *versions):
    """Docker on the pool cache, and images called web from a small registry."""
    reg = Images(p); [reg.make("web", x) for x in versions]
    v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}")
    b("PUT", "/docker/settings", {**b("GET", "/docker/settings")[1], "enabled": True, "pool": "cache"}, 90); check(poll(lambda: b("GET", "/docker")[1].get("state") == "running", 120), "Docker runs"); return reg


def box_(b, name, **x):
    return b("PUT", "/docker/apps", {"app": {"name": name, "image": "127.0.0.1:5000/web:latest", "network": "bridge", "restart": "crash", "start": True, "order": 1, **x}}, 90)


def state_(b, name):
    s, r = b("GET", "/docker"); return next((a["state"] for a in r.get("apps", []) if a["name"] == name), "gone") if isinstance(r, dict) else f"no answer {s} {r[:200]}"


def boxsave():
    """Backups of what containers have stored, and new versions by plan."""
    p, v, b, pw = start_("boxsave", [("DRIVEA", 2500), ("DRIVEB", 1500)]); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs")); must(p.do("pool create tank --disk DRIVEB --erase DRIVEB --fs xfs"))
    b("PUT", "/shares/appdata", {"name": "appdata", "placement": {"primary": "pool:cache"}}); b("PUT", "/shares/backup", {"name": "backup", "placement": {"primary": "pool:tank"}}); reg = boxes_(p, v, b, "one")
    s, r = box_(b, "notes", command="sh -c 'cat /version > /data/ran; exec sleep 100000'", folders=[{"outside": "/mnt/user/appdata/notes", "inside": "/data"}]); check(poll(lambda: state_(b, "notes") == "running", 90), f"a container with a folder {s} {r if s != 200 else ''}")
    d = "/mnt/user/appdata/notes"; made = f"cd {d} && mkdir -p 'a b/c' && echo first > 'a b/c/text' && ln 'a b/c/text' twin && ln -s 'a b' link && touch -d 2020-02-02 old && chown 33:44 old && chmod 640 old && head -c 60000000 /dev/urandom > big && truncate -s 200M holes && mkfifo pipe; sync"
    v(made); look = f"cd {d} && find . ! -name ran ! -type p -printf '%p %U:%G %m %s %y %l %TY-%Tm-%Td %n\\n' | sort; sha256sum big 'a b/c/text'; stat -c %i 'a b/c/text' twin | uniq | wc -l"; was = v(look)
    s, r = b("PUT", "/docker/backup", {"to": "/mnt/user/appdata/inside", "keep": 2}); check(s >= 400, f"a backup into what is backed up is refused {s} {r}")
    s, r = b("PUT", "/docker/backup", {"to": "/mnt/user/backup/boxes", "keep": 2, "on": True}); check(s == 200 and r["settings"]["keep"] == 2 and any(u["name"] == "notes" and u["in"] for u in r["units"]), f"the plan {s} {json.dumps(r)[:400]}")
    def save():
        n = b("GET", "/docker/backup")[1].get("last", {}).get("began"); s, r = b("POST", "/docker/backup")
        if s not in (200, 202): return {"error": f"{s} {r}"}
        return poll(lambda: (lambda l: l if l and l["began"] != n and l.get("ended") else None)(b("GET", "/docker/backup")[1].get("last")), 300)
    l = save(); check(l and not l.get("error"), f"a backup {l}"); x = b("GET", "/docker/backup")[1]["backups"]; check(len(x) == 1 and x[0]["bytes"] > 60e6, f"it's listed {json.dumps(x)[:400]}"); check(poll(lambda: state_(b, "notes") == "running", 60), "the container runs again"); first = x[0]["id"]
    r = v("ls -lR /mnt/user/backup/boxes | head -20; du -sm /mnt/user/backup/boxes"); check(int(r.split()[-2]) < 150, "empty parts of files take no room: " + r[-300:])
    # A second one takes what didn't change from the first, by a second name: nothing of it is written again.
    v(f"echo second > {d}/new; sync"); l = save(); x = b("GET", "/docker/backup")[1]["backups"]; two = x[0]["id"] if x else ""
    big = lambda i: v(f"stat -c %i /mnt/user/backup/boxes/{i}/*-notes/notes/big")
    check(l and not l.get("error") and len(x) == 2 and big(first) == big(two) and x[0]["written"] < 1e6 and x[0]["bytes"] > 60e6, f"a second backup writes only what changed {json.dumps(x)[:400]}")
    b("DELETE", f"/docker/backup/{two}"); v(f"rm {d}/new"); check(big(first) and v(f"sha256sum < /mnt/user/backup/boxes/{first}/*-notes/notes/big") == v(f"sha256sum < {d}/big"), "removing it leaves the first whole")
    v(f"cd {d} && rm -rf big 'a b' old && echo broken > twin"); s, r = b("POST", "/docker/backup/restore", {"id": first, "unit": "notes"}); t = r.get("task", r)
    ok = poll(lambda: v(look) == was, 180); check(ok, f"brought back exactly {s} {r}" + ("" if ok else "\n" + was + "\n---\n" + v(look))); check(poll(lambda: state_(b, "notes") == "running", 60), "and runs"); r = v("ls /mnt/user/appdata; cat /mnt/user/appdata/notes*/twin | sort -u"); check("broken" in r, "what was there is put aside " + r)
    b("DELETE", "/docker/apps/notes"); poll(lambda: state_(b, "notes") == "gone", 60); v(f"rm -rf {d}"); s, r = b("POST", "/docker/backup/restore", {"id": first, "unit": "notes"}); check(poll(lambda: state_(b, "notes") == "running", 180) and v(look) == was, f"a container that is gone comes back with its folder {s}")
    v("head -c 300000000 /dev/urandom > " + d + "/more; sync"); b("POST", "/docker/backup"); time.sleep(3); p.v.kill(); p.on(); b = Browser(p); poll(lambda: b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200, 60)
    check(poll(lambda: state_(b, "notes") == "running", 240), "after a power cut in the middle the container runs"); x = poll(lambda: (lambda x: x[1].get("backups") if x[0] == 200 and not x[1].get("why") else None)(b("GET", "/docker/backup")), 120); check([y["id"] for y in x or []] == [first], f"a half backup isn't offered {json.dumps(x)[:300]}")
    v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}"); l = [save(), save()]; x = b("GET", "/docker/backup")[1]["backups"]; check(not any(y.get("error") for y in l) and len(x) == 2 and first not in [y["id"] for y in x], f"only the newest two stay {[y['id'] for y in x]} {l}"); r = v("ls -A /mnt/user/backup/boxes"); check(len(r.split()) == 2, "nothing half is left " + r)
    b("POST", "/docker/backup"); time.sleep(1.5); t = time.time(); e = p.do("pool close tank"); t = time.time() - t; print("closing the pool with the backups meanwhile:", round(t), e[:300], b("GET", "/docker/backup")[1].get("last")); check(t < 90, f"a pool can be closed during a backup, or says why not {t:.0f} s {e[:200]}")
    if not e: must(p.do("pool open tank"))
    check(poll(lambda: state_(b, "notes") == "running", 240), "the container runs after that too"); l = poll(lambda: (lambda l: l if l and not l.get("error") else None)(save()), 120, 5); check(l, f"and the next backup works {l}")
    # New versions by plan.
    ran = lambda: v(f"cat {d}/ran"); check(ran() == "one", "the first version runs"); reg.make("web", "two"); at = v("date -d '+75 sec' +%H:%M"); c = b("GET", "/docker/settings")[1]; s, r = b("PUT", "/docker/settings", {**c, "updates": {"on": True, "days": 3, "at": at}}, 60)
    check(s == 200, f"updates are on {s} {r if s != 200 else ''}"); time.sleep(150); check(ran() == "one", "a new version waits for some days"); at = v("date -d '+75 sec' +%H:%M"); b("PUT", "/docker/settings", {**c, "updates": {"on": True, "days": 0, "at": at}}, 60); check(poll(lambda: ran() == "two", 240, 3), "then it's taken by itself"); check(poll(lambda: state_(b, "notes") == "running", 60), "and runs"); print(json.dumps(b("GET", "/notices")[1])[:700])
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def nvidia():
    """Nvidia's real package, made with os/nvidia/build.sh. Without a card, the driver itself has to be the one that says no."""
    p, v, b, pw = start_("nvidia", [("DRIVEA", 3000)]); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs")); b("PUT", "/shares/system", {"name": "system", "placement": {"primary": "pool:cache"}})
    f = glob.glob(OUT + "/packages/*-open.pkg")[0]; check(True, "package " + os.path.basename(f)); port = p.v.port + 300; w = subprocess.Popen([sys.executable, "-m", "http.server", str(port), "-d", OUT], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    s, r = b("PUT", "/system/settings", {"updates": f"http://10.0.2.2:{port}"}); time.sleep(31); s, r = b("POST", "/packages/nvidia/fetch", wait=300); check(s == 200 and r["package"]["kind"] == "open", f"it's fetched {s} {str(r)[:300]}")
    r = poll(lambda: (lambda x: x if x["state"] == "failed" else None)(b("GET", "/packages/nvidia")[1]), 120, 2); log = v("dmesg | tail -15"); check(r and "No such device" in r["why"], f"the reason is the missing card {r and r['why']}")
    check("NVRM" in log and not re.search("Unknown symbol|invalid|taint.*signature|disagrees|required key", log), "the kernel takes the driver: " + log[-900:]); check("nvidia" not in v("lsmod; mount"), "nothing is left of it")
    # What needs no card: programs and libraries find each other, and the parts of the driver fit to the system's.
    v("mkdir -p /run/n; mount -t squashfs -o loop,ro,offset=$(grep -abo -m1 hsqs /mnt/user/system/packages/nvidia-*.pkg | head -1 | cut -d: -f1) /mnt/user/system/packages/nvidia-*.pkg /run/n"); L = "LD_LIBRARY_PATH=/run/n/usr/lib/x86_64-linux-gnu "
    r = v(L + "/run/n/usr/bin/nvidia-smi"); check("couldn't communicate" in r or "No devices" in r, "nvidia-smi runs: " + r[:200]); r = v("cd /run/n/usr/lib/x86_64-linux-gnu; for f in *.so.*; do " + L + "ldd $f 2>&1 | grep 'not found' | sed \"s/^/$f: /\"; done | sort -u"); check(not re.search(r"\s(libnvidia|libcuda|libnvcuvid)\S* => not found", r), "libraries of its own are all there; the rest comes from the container: " + r[:600])
    r = v("for m in nvidia nvidia-modeset nvidia-uvm nvidia-drm; do for d in $(modinfo -b /run/n -F depends $m | tr , ' '); do case $d in nvidia*) ;; *) modprobe $d || echo missing $d;; esac; done; done; lsmod | grep -cE '^(drm|video|drm_ttm_helper|drm_client_lib|drm_display_helper|drm_kms_helper) '"); check(r == "6", f"the system has all that the modules need {r}")
    v("umount /run/n"); w.kill(); s, r = b("DELETE", "/packages/nvidia"); check(s == 200 and r["state"] == "none", f"removed {s}"); p.v.off()


def warm():
    """Temperatures, fans, sleep and waking."""
    PC.more = ["-global", "ICH9-LPC.disable_s3=0"]  # emulated PCs can't sleep otherwise
    try: p, v, b, pw = start_("warm", [("DRIVEA", 900)]); p.more = PC.more
    finally: PC.more = []
    must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs")); b("PUT", "/shares/media", {"name": "media", "placement": {"primary": "pool:cache"}})
    s, r = b("GET", "/system/cooling"); check(s == 200 and r["fans"] == [] and not r["running"], f"a computer without fans {s} {r}"); s, r = b("POST", "/system/cooling/find"); check(s in (200, 202), f"looks for chips {s}"); check(poll(lambda: not any(t["state"] == "running" for t in b("GET", "/tasks")[1]), 120), "that ends")
    h = "/sys/class/hwmon/hwmon0"; v(f"mount -t tmpfs none /sys/class/hwmon; mkdir {h}; cd {h}; echo nct6798 > name; echo 47000 > temp1_input; echo Board > temp1_label; echo 940 > fan1_input; echo 90 > pwm1; echo 5 > pwm1_enable; echo 0 > fan2_input")
    s, r = b("GET", "/system/cooling"); check(s == 200 and len(r["fans"]) == 2 and r["sensors"][0]["celsius"] == 47, f"a chip with fans {json.dumps(r)}"); f, t = r["fans"][0]["key"], r["sensors"][0]["key"]; check(v(f"cat {h}/pwm1_enable") == "5", "nothing was changed by looking")
    s, r = b("PUT", "/system/cooling", {"rules": [{"fan": f, "name": "Front", "by": [t], "cool": 40, "warm": 60, "least": 30}]}); check(s == 200, f"a rule {s} {r if s != 200 else ''}")
    pwm = lambda: int(v(f"cat {h}/pwm1")); half = poll(lambda: 130 <= pwm() <= 175 and v(f"cat {h}/pwm1_enable") == "1", 40, 2); check(half, f"the fan follows the temperature {pwm()} {v('systemctl is-active arknas-fans')}"); check(b("GET", "/system/cooling")[1]["running"], "that is shown")
    v(f"echo 75000 > {h}/temp1_input"); check(poll(lambda: pwm() == 255, 40, 2), f"full speed when it's hot {pwm()}"); v(f"echo 30000 > {h}/temp1_input"); check(poll(lambda: 60 <= pwm() <= 100, 120, 3), f"slow when it's cool {pwm()}"); v(f"rm {h}/temp1_input"); check(poll(lambda: pwm() == 255, 60, 2), "full speed when the sensor is gone"); v(f"echo 45000 > {h}/temp1_input"); poll(lambda: pwm() < 200, 60, 2)
    s, r = b("PUT", "/system/cooling", {"rules": [{"fan": f, "by": ["drives"], "cool": 30, "warm": 50, "least": 30}]}); check(s == 200 and poll(lambda: pwm() < 255 and v("systemctl is-active arknas-fans") == "active", 60, 2), f"drives can decide too {s} {pwm()} {v('journalctl -u arknas-fans -o cat | tail -4')}")
    v("systemctl kill -s KILL arknas-fans"); r = poll(lambda: v(f"cat {h}/pwm1_enable") in ("5", "0") or pwm() == 255, 10, .3); check(r, f"if it crashes, the fans are safe {v(f'cat {h}/pwm1_enable')} {pwm()}"); check(poll(lambda: v("systemctl is-active arknas-fans") == "active" and v(f"cat {h}/pwm1_enable") == "1", 40, 2), "and it begins again")
    s, r = b("PUT", "/system/cooling", {"rules": []}); check(poll(lambda: v(f"cat {h}/pwm1_enable") == "5", 30, 2), f"without rules the motherboard has them back {v(f'cat {h}/pwm1_enable')}")
    # Sleep.
    s, r = b("GET", "/system/sleep"); check(s == 200 and r["can"] and r["cards"], f"this computer can sleep {r}"); s, r = b("PUT", "/system/sleep", {"sleep": True, "after_minutes": 30}); check(s >= 400, f"a plan for sleeping by itself isn't taken {s}"); r = v("for k in IdleAction HandleLidSwitch HandleLidSwitchExternalPower HandleSuspendKey HandleHibernateKey; do busctl get-property org.freedesktop.login1 /org/freedesktop/login1 org.freedesktop.login1.Manager $k; done; systemctl list-timers --all | grep -iE 'sleep|suspend'"); check(r.split() == ["s", '"ignore"'] * 5, f"nothing lets it sleep by itself {r!r}"); v("head -c 50000000 /dev/urandom > /mnt/user/media/f; sync"); sum_ = v("sha256sum /mnt/user/media/f"); boot = v("cat /proc/sys/kernel/random/boot_id")
    asleep = lambda: p.v.qmp("query-status")["return"]["status"] == "suspended"
    s, r = b("POST", "/system/sleep"); check(s in (200, 202, 204) and poll(asleep, 60), f"it sleeps when told to {s} {r}")
    time.sleep(3); p.v.qmp("system_wakeup"); check(poll(lambda: v("cat /proc/sys/kernel/random/boot_id") == boot, 90, 2), "and wakes")
    check(v("echo 3 > /proc/sys/vm/drop_caches; sha256sum /mnt/user/media/f") == sum_ and p.look()["state"] in ("empty", "started") and poll(lambda: b("GET", "/system")[0] == 200, 60, 2), "storage and the pages are as before")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.kill()


def around():
    """Files between array disks, faster writes, blinking, the map of bays, and tuning."""
    p, v, b, pw = start_("around", [("DRIVEA", 900)]); sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar"); must(p.do("settings set --check off")); must(p.do("array import --from /run/config")); must(p.do("array start"))
    ds = [s["name"].replace(" ", "") for s in p.look()["slots"] if s.get("mounted")]; a, z = ds[0], ds[1]; b("PUT", "/shares/films", {"name": "films", "placement": {"primary": "array"}})
    v(f"mkdir -p /mnt/{a}/films/one/'two three'; cd /mnt/{a}/films; for i in $(seq 12); do head -c 2000000 /dev/urandom > \"one/two three/$i\"; done; ln one/'two three'/1 one/twin; chown 1000:100 one/twin; touch -d 2021-03-04 one/'two three'/2; sync"); tree = "cd /mnt/user/films && find . -type f -exec sha256sum {} + | sort; find . -printf '%p %U %m %TY%Tm%Td %n\\n' | grep -v '^\\. ' | sort"; was = v(tree)
    v(f"nohup sh -c 'exec sleep 100000 < \"/mnt/user/films/one/two three/5\"' >/dev/null 2>&1 &")
    def plan(**x):
        s, r = b("POST", "/shift/plan", x)
        if s != 200: return s, r
        return 200, poll(lambda: (lambda r: r if not r.get("now") and (r.get("plan") or r.get("error")) else None)(b("GET", "/shift")[1]), 60)
    s, r = plan(**{"from": [a], "into": [a]}); check(s >= 400 or r.get("error"), f"onto itself is refused {s} {r}"); s, r = plan(**{"from": [a], "into": [z], "paths": ["films"]}); check(s == 200 and r["plan"]["files"] >= 12 and v(tree) == was, f"a plan changes nothing {s} {json.dumps(r)[:600]}")
    check(b("POST", "/shift/start", {"plan": "other"})[0] >= 400, "only the plan that was seen"); s, r = b("POST", "/shift/start", {"plan": r["plan"]["id"]}); check(s == 200, f"it begins {s} {r if s != 200 else ''}"); r = poll(lambda: (lambda r: r if not r.get("now") and r.get("last", {}).get("what") == "disks" else None)(b("GET", "/shift")[1]), 120); check(r and r["last"]["files"] == 12 and r["last"]["stayed"] == 1, f"it says what was done {json.dumps(r)[:500]}")
    left = v(f"cd /mnt/{a}/films 2>/dev/null && find . -type f"); check(v(tree) == was and left.strip() == "./one/two three/5", f"all files are the same in the share, and only the open one stayed: {left!r}"); v("pkill sleep")
    must(p.do("parity check")); h = p.ended(); check(h.get("errors", 0) == 0, f"parity is right {h}")
    dev = {x["name"].replace(" ", ""): re.sub(r"\d+$", "", x["device"]) for x in p.look()["slots"]}
    def how():  # what is read from the other disk while one is written to, in kB
        n = lambda: int(v(f"cat /sys/block/{dev[a]}/stat").split()[2]) // 2
        v("sync; echo 3 > /proc/sys/vm/drop_caches"); x = n(); v(f"mkdir -p /mnt/{z}/films; head -c 20000000 /dev/urandom > /mnt/{z}/films/way; sync; rm /mnt/{z}/films/way; sync"); return n() - x
    r = [how()]
    for w in ("fast", "awake", "usual"): must(p.do(f"settings set --writes {w}")); time.sleep(12); r.append(how())
    check(r[0] < 5000 and r[1] > 10000 and r[2] > 10000 and r[3] < 5000, f"faster writes are switched on and off, seen by what the other disk reads {r}"); must(p.do("settings set --writes fast")); time.sleep(12); v(f"head -c 60000000 /dev/urandom > /mnt/{z}/films/fast; sync"); must(p.do("parity check")); h = p.ended(); check(h.get("errors", 0) == 0, f"and parity stays right with them {h}")
    s, r = b("GET", "/system/bays"); check(s == 200 and len(r["connected"]) >= 5 and all(x["port"] for x in r["connected"]), f"where the drives are plugged in {json.dumps(r['connected'])[:500]}"); d = next(x for x in r["connected"] if "DRIVEA" in x["id"])
    s, r = b("PUT", "/system/bays", {"racks": [{"name": "Front", "rows": 2, "columns": 2, "drives": [d["id"], "", "", ""]}], "notes": {d["id"]: "left one"}}); check(s == 200 and r["racks"][0]["drives"][0] == d["id"], f"a map {s}"); s, r = b("PUT", "/system/bays", {"racks": [{"name": "Front", "rows": 2, "columns": 2, "drives": ["x"]}], "notes": {}}); check(s >= 400, "a wrong one is refused")
    reads = lambda: int(v(f"cat /sys/block/{d['device'].split('/')[-1]}/stat").split()[0]); wrote = lambda: int(v(f"cat /sys/block/{d['device'].split('/')[-1]}/stat").split()[4]); n, w = reads(), wrote(); s, r = b("POST", "/system/bays/light", {"drive": d["id"], "on": True}); time.sleep(6); m = reads(); check(s == 200 and m > n + 10 and wrote() == w, f"it blinks by reading {s} {m - n}"); b("POST", "/system/bays/light", {"drive": d["id"], "on": False}); time.sleep(2); m = reads(); time.sleep(4); check(reads() - m < 5, "and ends")
    key = lambda: v("cat /proc/sys/vm/dirty_ratio /proc/sys/vm/dirty_background_ratio /proc/sys/vm/dirty_expire_centisecs /proc/sys/net/core/rmem_max").split(); was = key(); x = b("GET", "/system/tuning")[1]; s, r = b("PUT", "/system/tuning", {**{k: x[k] for k in ("network", "plain_cards")}, "network": "fast", "write_cache_percent": 35, "write_begin_percent": 5, "write_after_seconds": 50}); now = key(); check(s == 200 and now[:3] == ["35", "5", "5000"] and int(now[3]) > int(was[3]), f"tuning {s} {was} {now}")
    v("sync"); p.v.kill(); p.on(); b = Browser(p); poll(lambda: b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200, 60); check(poll(lambda: key() == now, 60, 2), f"and after a power cut {key()}"); check(b("GET", "/system/bays")[1]["racks"][0]["name"] == "Front", "the map too")
    s, r = b("PUT", "/system/tuning", {"network": "", "plain_cards": [], "write_cache_percent": 0, "write_begin_percent": 0, "write_after_seconds": 0}); check(s == 200 and key() == was, f"the usual values come back {s} {key()}"); r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def plug():
    """Plugins get what was agreed and nothing else. And the package for graphics cards."""
    p, v, b, pw = start_("plug", [("DRIVEA", 2500)]); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs")); [b("PUT", "/shares/" + n, {"name": n, "placement": {"primary": "pool:cache"}}) for n in ("appdata", "system")]; reg = boxes_(p, v, b, "one"); reg.make("curl", "one")
    text = lambda version="1", more="": f'schema = 1\nid = "room"\nname = "Room"\nversion = "{version}"\nauthor = "Sam"\nabout = "Tells the temperature."\nimage = "127.0.0.1:5000/web:latest"\ncommand = "sleep 100000"\ntile = "Room"\n[needs]\napi = ["storage:read"]\nnotices = true\nkeep = true\n{more}\n[[settings]]\nkey = "HOT"\ntitle = "Too hot"\nkind = "number"\nusual = "35"\n'
    s, r = b("POST", "/plugins/look", {"text": "schema = 9"}); check(s >= 400, f"a wrong description {s} {r}"); s, o = b("POST", "/plugins/look", {"text": text()}); check(s == 200 and o["plain"] and not o["grave"] and b("GET", "/plugins")[1] == [], f"shows what it wants, and installs nothing {s} {o.get('plain')}")
    s, r = b("PUT", "/plugins", {**o["plugin"], "values": {"HOT": "30"}}, 60); check(s == 200 and poll(lambda: state_(b, "plugin-room") == "running", 90), f"it runs {s} {r if s != 200 else ''}")
    api = lambda method, path, body=None: v(f"curl -s -m 10 -o /run/ans -w '%{{http_code}} ' --unix-socket /run/arknas-plugins/room/api.sock -X {method} " + (f"-d '{json.dumps(body)}' " if body is not None else "") + f"http://s/api/v1{path}; head -c 300 /run/ans")
    inside = lambda c: v(f"docker exec plugin-room sh -c '{c}' 2>&1 || true"); r = inside("echo $HOT $ARKNAS_API; ls -l $ARKNAS_API; ls /data; touch /data/x && echo kept; cat /proc/self/status | /bin/busybox grep CapEff; ls /sys/class/net"); check(r.startswith("30 /run/arknas/api.sock") and "kept" in r and "CapEff:	0000000000000000" in r and "eth0" not in r, f"what it has inside: {r}")
    r = [api("GET", "/plugin"), api("GET", "/array"), api("PUT", "/plugin/tile", {"lines": [{"name": "Now", "value": "24"}]}), api("POST", "/plugin/notice", {"key": "hot", "title": "Hot", "level": "warning"})]; check([x[:3] for x in r] == ["200", "200", "204", "204"], f"what it may do {r}")
    r = [api("GET", "/docker"), api("GET", "/users"), api("POST", "/array/plans", {"command": "array stop"}), api("PUT", "/plugins", {}), api("GET", "/files?path=/mnt"), api("POST", "/system/restart"), api("GET", "/network/wifi")]; check({x[:3] for x in r} <= {"403", "401", "404"}, f"and what it may not {r}")
    x = b("GET", "/plugins")[1][0]; check(x["tile"]["lines"][0]["value"] == "24" and poll(lambda: "Room: Hot" in json.dumps(b("GET", "/notices")[1]), 60, 3), "its tile and its message arrive")
    s, o2 = b("POST", "/plugins/look", {"text": text("2", 'network = true\nhost = "It needs everything"')}); check(s == 200 and o2["was"] == "1" and len(o2["grave"]) > 0, f"a new version that wants more says so {o2.get('grave')}"); v("sync"); p.v.kill(); p.on(); b = Browser(p); poll(lambda: b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200, 60); check(poll(lambda: state_(b, "plugin-room") == "running", 180) and api("GET", "/plugin")[:3] == "200", "after a power cut it's back with its line to the server")
    s, r = b("DELETE", "/plugins/room", None, 60); check(s == 200 and r == [] and poll(lambda: state_(b, "plugin-room") == "gone", 60) and not v("ls /run/arknas-plugins/room 2>/dev/null"), f"removed with its line {s}"); v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}")
    # The package for graphics cards. Nothing here is Nvidia's.
    def card(): v("mkdir -p /run/nv/nvidia/gpus/0000:09:00.0; printf 'Model: Made Up\\nGPU UUID: GPU-made-up\\nDevice Minor: 0\\n' > /run/nv/nvidia/gpus/0000:09:00.0/information; mount --bind /run/nv /proc/driver; echo 0x10de > /run/nv/maker; for d in /sys/bus/pci/devices/*; do case $(cat $d/class) in 0x03*) mount --bind /run/nv/maker $d/vendor;; esac; done")
    def send(f, spoil=False):
        import http.client, ssl; c = ssl.create_default_context(); c.check_hostname = False; c.verify_mode = ssl.CERT_NONE; k = http.client.HTTPSConnection("127.0.0.1", p.v.port + 100, context=c, timeout=120); d = open(f, "rb").read(); d = d[:-9] + b"X" + d[-8:] if spoil else d
        k.request("POST", "/api/v1/packages/nvidia", d, {"Sec-Fetch-Site": "same-origin", "Cookie": "; ".join(f"{x.name}={x.value}" for x in b.jar)}); r = k.getresponse(); return r.status, json.loads(r.read() or b"null")
    F = OUT + "/fakepkg/"; box_(b, "gpu", options="--gpus all"); time.sleep(8); a = next(x for x in b("GET", "/docker")[1]["apps"] if x["name"] == "gpu"); check(a["state"] != "running" and "Nvidia" in json.dumps(a), f"without the driver a container with a card says why {a['state']} {a.get('why')}")
    s, r = send(F + "other.pkg"); check(s >= 400 and "6.12.0-old" in str(r), f"one for another kernel is refused {s} {r}"); s, r = send(F + "good.pkg", True); check(s >= 400 and b("GET", "/packages/nvidia")[1]["state"] == "none", f"a damaged one too {s} {r}"); card(); s, r = send(F + "good.pkg"); check(s == 200, f"the right one is installed {s} {r}")
    loaded = lambda: b("GET", "/packages/nvidia")[1]["state"] == "loaded"; check(poll(loaded, 60, 2) and v("lsmod | grep -c ^dummy") == "1", f"its module is loaded {b('GET', '/packages/nvidia')[1]}"); check(poll(lambda: any(g.get("percent") == 37 for g in b("GET", "/system")[1].get("graphics") or []), 40, 2), f"the dashboard shows the card {b('GET', '/system')[1].get('graphics')}")
    b("POST", "/docker/apps/gpu/start"); check(poll(lambda: state_(b, "gpu") == "running", 60), f"the container starts {v('journalctl -b -u arknas-docker -o cat | tail -3')}"); g = lambda c: v(f"docker exec gpu sh -c '{c}' 2>&1 || true"); r = g("ls /dev/ | /bin/busybox grep nvidia; /usr/bin/nvidia-smi; cat /usr/lib64/libcuda.so.1; ls /usr/lib64"); check("nvidia0" in r and "nvidiactl" in r and "Made Up 9" in r and "a made-up library" in r, f"with the card, its program and its libraries: {r}")
    v("sync"); p.v.kill(); p.on(); card(); b = Browser(p); poll(lambda: b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200, 60); check(poll(loaded, 120, 2), "after a power cut it's loaded again"); s = poll(lambda: state_(b, "gpu") == "running", 120, 2); check(s, f"and the container runs {[x for x in b('GET', '/docker')[1]['apps'] if x['name'] == 'gpu']}")
    check(v("lsmod | grep -c ^drm_vram_helper") == "1" and v("lsmod | grep -c '^drm_ttm_helper\\|^ttm'") == "2", "what a module needs from the system is loaded first " + v("lsmod | grep drm"))
    port = p.v.port + 300; os.makedirs(W + "/web", exist_ok=True); os.path.exists(W + "/web/packages") or os.symlink(F.rstrip("/"), W + "/web/packages"); w = subprocess.Popen([sys.executable, "-m", "http.server", str(port), "-d", W + "/web"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    s, r = b("PUT", "/system/settings", {"updates": f"http://10.0.2.2:{port}"}); check(s == 200, f"an address for updates {s} {r if s != 200 else ''}"); time.sleep(1); s, r = b("POST", "/packages/nvidia/look"); check(s == 200 and [o["version"] for o in r["offers"]] == ["10.1", "9.9"] and r["newer"] == "10.1", f"versions to choose from {s} {r}")
    s, r = b("PUT", "/packages/nvidia", {"version": "9"}); check(s == 200 and not r.get("newer"), f"the choice counts {s} {r}"); s, r = b("PUT", "/packages/nvidia", {"version": "8"}); s, r = b("POST", "/packages/nvidia/fetch"); check(s >= 400 and "8" in str(r), f"one that isn't there {s} {r}"); b("PUT", "/packages/nvidia", {"version": ""}); s, r = b("POST", "/packages/nvidia/fetch"); check(s == 200 and r["package"]["version"] == "10.1" and (r.get("loaded") == "10.1" or "restart" in r.get("why", "")), f"the newest is fetched, and used as soon as nothing holds the card {s} {r}"); check(state_(b, "gpu") == "running", "the container goes on meanwhile"); w.kill()
    # Containers made without ArkNAS. Docker tries them once at its start, and the driver comes later.
    run = lambda n, policy: v(f"docker run -d --name {n} --restart {policy} --gpus all 127.0.0.1:5000/web:latest sleep 100000 2>&1 | tail -1"); is_ = lambda n: v(f"docker inspect {n} --format '{{{{.State.Status}}}} {{{{.State.ExitCode}}}}'"); r = [run("theirs", "unless-stopped"), run("ended", "unless-stopped"), run("once", "no")]; v("docker stop -t 1 ended"); check([is_(n).split()[0] for n in ("theirs", "ended", "once")] == ["running", "exited", "running"], f"containers made without ArkNAS {r}")
    s, r = b("DELETE", "/packages/nvidia"); check(s == 200 and r["state"] == "none" and not v("lsmod | grep ^dummy"), f"removed {s} {r}"); v("systemctl restart arknas-docker"); check(poll(lambda: is_("theirs") == "exited 128", 120, 2), f"without the driver Docker can't start them {is_('theirs')}"); time.sleep(15); check(is_("theirs") == "exited 128", "and nothing changes that yet")
    was = is_("ended"), is_("once"); s, r = send(F + "good.pkg"); check(s == 200 and poll(lambda: is_("theirs") == "running 0", 60, 2), f"with the driver ArkNAS starts it {s} {is_('theirs')} {v('journalctl -b -u arknas-manager -o cat | tail -5')}"); time.sleep(15); check((is_("ended"), is_("once")) == was and "running" not in str(was), f"one that somebody ended stays off, and one that doesn't start by itself {was} {is_('ended')} {is_('once')}")
    v("docker rm -f gpu"); run("gpu", "no"); r = [(a["state"], a["app"], a.get("foreign")) for a in b("GET", "/docker")[1]["apps"] if a["name"] == "gpu"]; check(r == [("running", False, True)], f"one that was made again without ArkNAS is listed once {r}")
    s, r = b("DELETE", "/packages/nvidia"); r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def header():
    """What the row at the top of the pages needs: the terminal without a password, what the computer is made of, and notices that stay archived."""
    p = PC("03", "header", []); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); b = Browser(p); pw = "long enough"; size = {"cols": 100, "rows": 30}
    b("POST", "/auth/setup", {"name": "anna", "password": pw})
    def sign(name="anna"):
        n = Browser(p); check(poll(lambda: n("POST", "/auth/login", {"name": name, "password": pw})[0] == 200, 120), f"{name} is signed in"); return n
    b = sign(); t = Line(b, b("POST", "/terminals", size)[1]["id"]); t.until(lambda: "# " in t.got + (t.again or "")); check(t("id -u") == "0", "the terminal opens without asking again"); t.send(3, "")
    s, k = b("POST", "/auth/tokens", {"password": pw, "name": "x", "can": ["system:change", "docker:change"], "days": 7}); key = Browser(p, Authorization="Bearer " + k["text"]); s, r = key("POST", "/terminals", size); check(s == 403 and key("GET", "/system")[0] == 200, f"a key opens none {s} {r}")
    b("PUT", "/users/vera", {"role": "viewer", "password": pw, "own_password": pw}); w = sign("vera"); s, r = w("POST", "/terminals", size); check(s == 403, f"somebody who may only look opens none {s} {r}")
    far = Browser(p); far.jar, far.o = b.jar, b.o; far.h = {"Sec-Fetch-Site": "cross-site"}; s, r = far("POST", "/terminals", size); check(s == 403, f"another site's page opens none {s}")

    s, x = b("GET", "/system/about"); print(x); check(s == 200 and x["cpu"]["cores"] and x["memory"]["modules"] and x["memory"]["most_bytes"] and x["kernel"] and x["openssl"] and x["networks"][0]["mtu"] == 1500 and x["model"], "what the computer is made of")
    v("mount --bind /dev/null /sys/class/dmi/id/board_serial 2>/dev/null; echo EX-77 > /run/serial; mount --bind /run/serial /sys/class/dmi/id/board_serial || true"); a, c, d = (n("GET", "/system/about")[1]["board"].get("serial") for n in (b, w, key)); check((a, c, d) == ("EX-77", None, None) or not v("test -e /sys/class/dmi/id/board_serial && echo y"), f"the serial number is for administrators only {a} {c} {d}")

    # The stick stands for a UPS at USB.
    i = v("cat /sys/bus/usb/devices/*/idVendor /sys/bus/usb/devices/*/product | head -40; for d in /sys/bus/usb/devices/*-*; do [ -e $d/idVendor ] && echo ID $(cat $d/idVendor) $(cat $d/idProduct); done"); u = re.findall(r"ID (\w{4}) (\w{4})", i)[0]
    check(b("GET", "/ups")[1]["found"] == [], "nothing is taken for a UPS"); v("sed 's/0463/%s/; s/ffff/%s/' /usr/lib/udev/rules.d/62-nut-usbups.rules > /run/nut.rules; mount --bind /run/nut.rules /usr/lib/udev/rules.d/62-nut-usbups.rules; grep -c 'idProduct' /run/nut.rules" % u)
    v("sed -i 's/ATTR{idVendor}==\"%s\", ATTR{idProduct}==\"0001\"/ATTR{idVendor}==\"%s\", ATTR{idProduct}==\"%s\"/' /run/nut.rules; cat /run/nut.rules > /dev/null" % (u[0], *u)); s, x = b("GET", "/ups"); check(len(x["found"]) >= 1 and x["found"][0]["driver"] == "usbhid-ups", f"one that is connected is offered {x['found']}")

    broken = lambda: next((x for x in b("GET", "/notices")[1]["notices"] if "broken-thing" in x["title"]), None)  # the newest
    v("systemd-run --unit=broken-thing false; true"); check(poll(broken, 300, 3), "a fault is told"); x = broken(); check(not x["archived"], "it's unread")
    check(w("POST", "/notices/archive", {"ids": [x["id"]]})[0] == 403, "who may only look can't archive"); s, r = b("POST", "/notices/archive", {"ids": [x["id"]]}); check(s == 200 and broken()["archived"] and broken()["lasts"], "it's archived, although it's still so")
    v("systemctl restart arknas-manager"); time.sleep(5); check(poll(lambda: (broken() or {}).get("archived"), 60), "also when the service starts again")
    time.sleep(135); n = v("grep -c broken-thing /etc/arknas/notices.json"); check(n == "1", f"it's in the settings {n}"); saves = v("journalctl -b -o cat | grep -c 'settings saved'")
    p.v.kill(); p.on(); b = sign(); x = broken(); check(x and x["archived"], f"after a power cut it's still there, and archived {x}")
    check(poll(lambda: not broken()["lasts"], 400, 5) and broken()["archived"], "what is over then is said so, and stays archived")
    v("systemd-run --unit=broken-thing false; true"); check(poll(lambda: not broken()["archived"], 300, 3) and broken()["id"] != x["id"], "if it happens anew, it's unread"); k = broken()["id"]
    b("POST", "/notices/archive", {"ids": [k]}); v("systemctl reboot"); time.sleep(5); time.sleep(40); b = sign(); x = broken(); check(x and x["id"] == k and x["archived"], f"after a restart in order too, at once {x}")
    r = v("systemctl --failed --no-legend | grep -v broken-thing; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def datasets():
    """What ZFS datasets can do beside snapshots by schedule: folders become datasets while people work and power fails, other names, protected snapshots, copies, and passwords."""
    import urllib.parse; q = urllib.parse.quote
    p, v, b, pw = start_("datasets", [("DRIVEA", 5000)]); must(p.do("settings set --check off --scrub never --trim never --sleep never --mover-every never")); must(p.do("pool create fast --disk DRIVEA --erase DRIVEA --fs zfs"))
    def sign():
        n = Browser(p); check(poll(lambda: n("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200, 120), "signed in again"); return n
    for n in ("Films", "Open"): s, r = b("PUT", "/shares/" + n, {"name": n, "placement": {"primary": "pool:fast"}}); check(s == 200, f"the share {n} {r if s != 200 else ''}")
    sets = lambda: {d["name"]: d for d in b("GET", "/zfs")[1]["datasets"]}
    def convert(dataset, folder, seconds=300):
        s, r = b("POST", "/zfs/folders", {"dataset": dataset, "folder": folder})
        if s != 200: return f"{s} {r}"
        t = poll(lambda: next((t for t in b("GET", "/tasks")[1] if t["kind"] == "zfs folder" and t["about"] == f"{dataset}/{folder}" and t["state"] not in ("waiting", "running") and t["id"] == r["task"]["id"]), None), seconds, 1)
        return "it takes too long" if not t else "" if t["state"] == "done" else t.get("error", t["state"])
    f = "/mnt/user/Films/2020"; v(f"mkdir -p '{f}/a b/ü' {f}/empty && cd {f} && echo one > 'a b/one' && ln 'a b/one' twin && ln -s 'a b/one' link && ln -s /nowhere lost && mkfifo pipe && truncate -s 300M holes && printf end | dd of=holes bs=1 seek=200000000 conv=notrunc 2>/dev/null && head -c 80000000 /dev/urandom > big && chown 33:44 big && chmod 4750 big && touch -d '2001-02-03 04:05:06.789' 'a b/one' empty && chmod 1711 empty; sync")
    v("python3 -c \"import os; os.setxattr('/mnt/fast/Films/2020/big', 'user.note', b'hello'); os.setxattr('/mnt/fast/Films/2020/a b', 'user.x', b'y')\"")
    look = lambda d: v(f"cd {d} && find . -printf '%p %U:%G %m %s %y %l %T+ %n\\n' | sort; find . -type f -print0 | sort -z | xargs -0 sha256sum; stat -c %i 'a b/one' twin | uniq | wc -l; python3 -c \"import os; print([(x, [(k, os.getxattr(x, k)) for k in sorted(os.listxattr(x)) if k.startswith('user.') and 'mergerfs' not in k]) for x in ('big', 'a b')])\"", 300)
    was = look("/mnt/fast/Films/2020"); check("hello" in was and "'y'" in was, "a folder with a bit of everything"); s, r = b("GET", "/zfs/folders?dataset=" + q("fast/Films")); check(s == 200 and r == [{"name": "2020"}], f"it's offered {s} {r}")
    v("mkdir /mnt/user/Films/Umläute"); check([bool(x.get("why")) for x in b("GET", "/zfs/folders?dataset=fast/Films")[1]] == [False, True], "a name that ZFS can't have is said so"); v("rmdir /mnt/user/Films/Umläute")
    v(f"nohup sh -c 'exec sleep 1000 < {f}/big' >/dev/null 2>&1 &"); r = convert("fast/Films", "2020"); check("big" in r and "open" in r, f"refused while a file is open {r}"); v("pkill -x sleep")
    v(f"ln {f}/twin /mnt/user/Films/outside 2>/dev/null || ln /mnt/fast/Films/2020/twin /mnt/fast/Films/outside"); r = convert("fast/Films", "2020"); check("hard link" in r, f"refused if a file has a name elsewhere {r}"); v("rm /mnt/user/Films/outside")
    b("PUT", "/zfs/datasets", {"name": "fast/Films", "settings": {**sets()["fast/Films"]["settings"], "quota_bytes": 150_000_000}}); r = convert("fast/Films", "2020"); check("room" in r, f"refused without room {r}"); b("PUT", "/zfs/datasets", {"name": "fast/Films", "settings": {**sets()["fast/Films"]["settings"], "quota_bytes": 0}})
    check(look("/mnt/fast/Films/2020") == was and not v("zfs list -H -o name | grep arknas-new; true"), "and nothing was changed")
    # somebody writes while it's copied
    v(f"nohup sh -c 'i=0; while [ $i -lt 60 ]; do i=$((i+1)); echo line $i >> {f}/log; echo $i > {f}/file$i; sleep .2; done; touch /run/wrote' >/dev/null 2>&1 &"); r = convert("fast/Films", "2020"); check(r == "", f"a folder becomes a dataset {r}"); poll(lambda: v("ls /run/wrote 2>/dev/null; true"), 60)
    check("fast/Films/2020" in sets() and v(f"grep -c line {f}/log; ls {f}/file* | wc -l") == "60\n60", "what somebody wrote meanwhile is all there " + v(f"grep -c line {f}/log; ls {f}/file* | wc -l")); v(f"rm {f}/log {f}/file*; touch -r /mnt/fast/Films/2020/empty /dev/null"); now = look("/mnt/fast/Films/2020")
    same = lambda a: "\n".join(l for l in a.split("\n") if not l.startswith(". ")); check(same(now) == same(was), "everything else is as it was"); now == was or print("\n".join(l for l in now.split("\n") if l not in was.split("\n")))
    under = lambda d, n: v(f"mkdir -p /run/u && mount --bind {d} /run/u && ls -A /run/u/{n} | wc -l; umount /run/u"); check(under("/mnt/fast/Films", "2020") == "0" and "-" in v("zfs get -H -o value arknas:folder fast/Films/2020") and v("grep -c /run/arknas/zfs /proc/mounts; true") == "0", "the old files are gone, and nothing is left over")
    b("PUT", "/zfs/datasets", {"name": "fast/Films/2020", "change_rule": True, "rule": {"hours": 0, "days": 3, "weeks": 0, "months": 0, "children": False}}); ren = lambda a, t: b("POST", "/zfs/datasets/rename", {"name": a, "to": t})
    s, r = b("PUT", "/docker/backup", {"to": "/mnt/user/Films/2020/boxes", "keep": 2}); s, r = ren("fast/Films/2020", "new"); check(s == 409 and "backup" in r["error"], f"another name is refused if a setting knows the old one {s} {r.get('error')}"); b("PUT", "/docker/backup", {"to": "", "keep": 2})
    s, r = ren("fast/Films", "Movies"); check(s == 409 and "share" in r["error"], f"a share isn't renamed here {r.get('error')}"); s, r = ren("fast/Films/2020", "two words"); check(s == 200 and sets()["fast/Films/two words"]["rule"]["days"] == 3 and same(look("'/mnt/fast/Films/two words'")) == same(was) and v("ls /mnt/user/Films") == "two words", f"then it gets another name, and its schedule follows {s} {r.get('error')}")
    # protected snapshots, copies
    d = "fast/Films/two words"; b("POST", "/zfs/snapshots", {"dataset": d, "name": "one"}); hold = lambda on: b("POST", "/zfs/snapshots/hold", {"names": [d + "@one"], "hold": on}); s, r = hold(True); held = next(x for x in b("GET", "/zfs/snapshots?dataset=" + q(d))[1] if x["name"].endswith("@one")); check(s == 200 and held.get("held"), f"a snapshot is protected {s}")
    s, r = b("POST", "/zfs/snapshots/remove", {"names": [d + "@one"]}); check(s == 409, f"it can't be removed {s} {r.get('error')}"); s, r = b("POST", "/zfs/snapshots/clone", {"name": d + "@one", "in": "fast/Films", "to": "copy"}); check(s == 200 and sets()["fast/Films/copy"].get("origin") == d + "@one" and same(look("/mnt/fast/Films/copy")) == same(was), f"a dataset is made from it {s} {r.get('error')}")
    hold(False); s, r = b("POST", "/zfs/snapshots/remove", {"names": [d + "@one"]}); check(s == 409 and "made from" in r["error"], f"it's needed by that one {r.get('error')}"); s, r = b("POST", "/zfs/datasets/promote", {"name": "fast/Films/copy"}); check(s == 200 and not sets()["fast/Films/copy"].get("origin") and sets()[d].get("origin"), f"now the other way round {s} {r.get('error')}"); s, r = b("POST", "/zfs/datasets/remove", {"name": d}); check(s == 200 and same(look("/mnt/fast/Films/copy")) == same(was), f"and the first one can go {s} {r.get('error')}")
    # passwords
    secret = "very secret words"; s, r = b("POST", "/zfs/datasets", {"in": "fast", "name": "Hidden", "password": secret, "compression": "lz4"}); check(s == 409, f"a whole share can't have a password {s} {r.get('error')}"); s, r = b("POST", "/zfs/datasets", {"in": "fast/Films", "name": "mine", "password": secret, "compression": "lz4"}); check(s == 200 and sets()["fast/Films/mine"].get("encrypted"), f"one in it can {s} {r.get('error')}"); v("echo private > /mnt/user/Films/mine/x; sync")
    lock = lambda: b("POST", "/zfs/datasets/lock", {"name": "fast/Films/mine"}); unlock = lambda k: b("POST", "/zfs/datasets/unlock", {"name": "fast/Films/mine", "key": k}); v("nohup sh -c 'exec sleep 1000 < /mnt/user/Films/mine/x' >/dev/null 2>&1 &"); s, r = lock(); check(s == 409 and "open" in r["error"], f"not locked while a file is open {r.get('error')}"); v("pkill -x sleep"); s, r = lock(); check(s == 200 and sets()["fast/Films/mine"].get("locked") and "mine" not in v("ls /mnt/user/Films"), f"locked {s} {r.get('error')}")
    s, r = unlock("something else"); check(s in (403, 409) and "password" in r["error"], f"not with another password {s} {r.get('error')}"); v("mkdir /mnt/user/Films/mine && echo y > /mnt/user/Films/mine/y"); s, r = unlock(secret); check(s == 409 and "files" in r["error"], f"files that were written there meanwhile aren't hidden {r.get('error')}"); v("rm -r /mnt/user/Films/mine"); s, r = unlock(secret); check(s == 200 and v("cat /mnt/user/Films/mine/x") == "private", f"unlocked {s} {r.get('error')}")
    # small things
    s, r = b("PUT", "/zfs/choices", {"names_begin": "by hand ", "remind_days": 30}); s, r = b("POST", "/zfs/snapshots", {"dataset": "fast/Open"}); check(s == 200 and r[0]["name"].startswith("fast/Open@by hand 20"), f"names begin as chosen {r}"); check(not any(d.get("days_without") for d in sets().values()), "a new pool gets no sign"); t = v("date +%s"); v("timedatectl set-ntp no; date -s '+40 days'"); b = sign(); check(sets()["fast/Films/copy"].get("days_without", 0) >= 39 and not sets()["fast/Open"].get("days_without"), f"after 40 days without a snapshot there's a sign {sets()['fast/Films/copy'].get('days_without')}")
    b("PUT", "/zfs/datasets", {"name": "fast/Films/copy", "hidden": True}); x = sets()["fast/Films/copy"]; check(x.get("hidden") and not x.get("days_without"), "hidden, and quiet"); b("PUT", "/zfs/datasets", {"name": "fast/Films/copy", "hidden": False, "remind_days": 0}); x = sets()["fast/Films/copy"]; check(not x.get("hidden") and not x.get("days_without"), "shown again, without a reminder"); v(f"date -s @{t}"); b = sign()
    # storage is closed, and the power fails, at any moment
    f = "/mnt/user/Films/many"; v(f"mkdir -p {f}; cd {f}; for i in $(seq 150); do mkdir d$i; for j in $(seq 60); do echo $i $j > d$i/f$j; done; done; head -c 700000000 /dev/urandom > big; sync", 600); sums = lambda: v(f"cd {f} && find . -type f -print0 | sort -z | xargs -0 sha256sum | sha256sum; find . | wc -l", 600); good = sums(); check(good.endswith("9152"), f"a folder with many files {good}")
    b("POST", "/zfs/folders", {"dataset": "fast/Films", "folder": "many"}); time.sleep(2); r = p.do("pool close fast"); check(r == "", f"the pool can be closed meanwhile {r}"); must(p.do("pool open fast")); check(sums() == good, "and the folder is complete")
    rnd = random.Random(7); hits = {}
    for i in range(12):
        poll(lambda: "fast" in sets(), 60); poll(lambda: not v("zfs list -H -o name | grep arknas-new; true") and "\tnew" not in v("zfs get -H -r -s local -o name,value arknas:folder fast"), 120, 2)
        if "fast/Films/many" in sets(): # it was finished: from the beginning
            check(poll(lambda: v("zfs get -H -s local -o value arknas:folder fast/Films/many") == "", 120, 2), f"{i}: the old files went after the start"); check(under("/mnt/fast/Films", "many") == "0", "all of them"); v("cd /mnt/fast/Films && mkdir back && cp -a many/. back/ && zfs destroy fast/Films/many && rm -rf many && mv back many && sync", 600)
        before = v("date +%s%N"); b("POST", "/zfs/folders", {"dataset": "fast/Films", "folder": "many"})
        # Half of the cuts come when the dataset has just taken the folder's place.
        if i % 2: v("for i in $(seq 3000); do [ \"$(zfs get -H -o value canmount fast/Films/many 2>/dev/null)\" = on ] && break; sleep .02; done", 120); time.sleep(rnd.random() * (.1 if i % 4 == 1 else 1.5))
        else: time.sleep(rnd.random() * 9)
        state = v("zfs get -H -r -s local -o name,value arknas:folder fast; true").replace("\n", " "); p.v.kill(); p.on(); b = sign(); poll(lambda: "fast" in sets(), 90); kind = "copying" if "new" in state else "cleaning" if state else "done or before"; hits[kind] = hits.get(kind, 0) + 1
        now = sums(); check(now == good, f"cut {i} while {kind}: the folder is complete" + ("" if now == good else f" {now}"))
    check({"copying", "cleaning"} <= set(hits), f"cuts in all parts {hits}"); check(sets()["fast/Films/mine"].get("locked"), "after a start the one with a password is locked"); s, r = unlock(secret); check(s == 200 and v("cat /mnt/user/Films/mine/x") == "private", f"and can be unlocked {s} {r.get('error')}")
    r = v(f"journalctl -o cat | grep -c '{secret}'; grep -rl '{secret}' /etc/arknas /run /var 2>/dev/null | head -3; true"); check(r == "0", f"the password is nowhere {r}"); r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def review():
    """Safe mode for one start, also with a power cut; what is going on before a restart; several shares at once; pictures of people; and what goes to each drive."""
    import urllib.parse; q = urllib.parse.quote
    p, v, b, pw = start_("review", [("DRIVEA", 2500)]); sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar"); must(p.do("settings set --check off --mover-every never --autostart yes")); must(p.do("array import --from /run/config")); must(p.do("array start")); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs"))
    def sign(name="anna"):
        n = Browser(p); check(poll(lambda: n("POST", "/auth/login", {"name": name, "password": pw})[0] == 200, 120), f"{name} is signed in"); return n
    for d in glob.glob(os.path.dirname(os.path.abspath(__file__)) + "/debs/*.deb"): p.v.put(d, "/run/" + os.path.basename(d).split("_")[0] + ".deb")
    v("mkdir -p /run/c; mkdir -p /run/c/usr/bin /run/c/usr/lib/x-gnu; install -m755 /run/smbclient.py /run/c/usr/bin/smbclient")
    # shares
    names = ["Films", "Two words", "v1.5", "Größe & co"]
    for n in names: s, r = b("PUT", "/shares/" + q(n), {"name": n, "comment": "about " + n, "placement": {"primary": "pool:cache"}}); check(s == 200, f"the share {n} {r if s != 200 else ''}")
    for n in names: s, r = b("GET", f"/shares/{q(n)}/empty"); check(s == 200 and r == {"empty": True}, f"{n} is empty {s} {r}")
    b("PUT", "/users/ben", {"role": "viewer", "password": pw, "own_password": pw, "shares": True}); b("PUT", "/users/vera", {"role": "viewer", "password": pw, "own_password": pw})
    all_ = lambda: {x["name"]: x for x in b("GET", "/shares")[1]["shares"]} if isinstance(b("GET", "/shares")[1], dict) else {x["name"]: x for x in b("GET", "/shares")[1]}
    plain = lambda x, **k: {**{i: x[i] for i in ("name", "comment", "placement", "smb", "nfs") if i in x}, **k}; smb = {"export": "yes", "security": "secure"}
    a = all_(); s, r = b("PUT", "/shares", {"shares": [plain(a[n], smb={**a[n]["smb"], **smb}) for n in names]}); a = all_(); check(s == 200 and all(a[n]["smb"]["export"] == "yes" and a[n]["comment"] == "about " + n for n in names), f"several shares change together {s} {r if s != 200 else ''}")
    s, r = b("PUT", "/shares", {"shares": [plain(a["Films"], comment="other"), plain(a["v1.5"], placement={**a["v1.5"]["placement"], "primary": "pool:nothing"})]}); check(s >= 400 and all_()["Films"]["comment"] == "about Films", f"if one can't be, none is {s} {r}")
    s, r = b("PUT", "/shares/access/ben", {"shares": {"Films": "write", "v1.5": "read"}}); x = all_(); check(s == 200 and "ben" in (x["Films"]["smb"].get("write") or []), f"rights of a person in all shares {s} {r if s != 200 else ''} {x['Films']['smb']}"); s, r = b("PUT", "/shares/access/ben", {"shares": {"Films": "no", "missing": "read"}}); check(s >= 400 and "ben" in (all_()["Films"]["smb"].get("write") or []), f"all or nothing {s} {r}"); w = sign("vera"); check(w("PUT", "/shares/access/ben", {"shares": {}})[0] == 403 and w("PUT", "/shares", {"shares": []})[0] == 403, "not for somebody who may only look")
    # what is going on
    check(b("GET", "/system/going") == (200, {"open": [], "jobs": [], "scripts": [], "machines": [], "mover": False}), f"nothing is going on {b('GET', '/system/going')}"); v("echo text > /mnt/user/Films/one.txt")
    v(f"cd /run; export LD_LIBRARY_PATH=$(echo /run/c/usr/lib/*-gnu); nohup sh -c '(echo open one.txt; sleep 40) | /run/c/usr/bin/smbclient //127.0.0.1/Films -U \"ben%{pw}\"' >/run/smb.log 2>&1 </dev/null &"); g = poll(lambda: b("GET", "/system/going")[1]["open"], 20); check(g and g[0]["who"] == "ben" and g[0]["count"] == 1 and "one.txt" in g[0]["files"][0], f"who has a file open {g} {v('cat /run/smb.log')}"); g = w("GET", "/system/going"); check(g[0] == 200 and g[1]["open"] and not g[1]["open"][0].get("files"), f"names of files only for administrators {g}")
    b("PUT", "/scripts", {"script": {"name": "long", "when": "hand", "storage": False, "text": "#!/bin/sh\nsleep 30\n"}, "own_password": pw}); i = b("GET", "/scripts")[1]; i = (i["scripts"] if isinstance(i, dict) else i)[0]["id"]; b("POST", f"/scripts/{i}/start"); g = b("GET", "/system/going")[1]; check(g["scripts"] == ["long"], f"and scripts {g}")
    # drives
    t = lambda: {x["device"]: x for x in b("GET", "/drives/traffic")[1]}; one = t(); v("head -c 50000000 /dev/urandom > /mnt/cache/Films/big; sync"); two = t(); d = v("readlink -f /dev/disk/by-id/*DRIVEA | head -1").split("/")[-1]; check(two[d]["written_bytes"] - one[d]["written_bytes"] > 40_000_000, f"what goes to a drive {one.get(d)} {two.get(d)}"); check([x["errors"] if "errors" in x else 0 for x in b("GET", "/pools")[1][0]["drives"]] == [0], "no errors of a pool's drives")
    # pictures
    import struct, zlib, urllib.request
    def png(w, h):
        c = lambda k, x: struct.pack(">I", len(x)) + k + x + struct.pack(">I", zlib.crc32(k + x)); return b"\x89PNG\r\n\x1a\n" + c(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0)) + c(b"IDAT", zlib.compress(b"".join(b"\0" + bytes([x * 255 // w, y * 255 // h, 90] * 1 for x in range(0)) if False else b"\0" + b"".join(bytes([x * 255 // w, y * 255 // h, 90]) for x in range(w)) for y in range(h)))) + c(b"IEND", b"")
    def send(n, who, body, method="PUT"):
        try: r = n.o.open(urllib.request.Request(n.at + f"/api/v1/users/{who}/picture", method=method, headers={**n.h, "Content-Type": "application/octet-stream"}, data=body), timeout=30); return r.status, r.read(), dict(r.headers)
        except urllib.error.HTTPError as e: return e.code, e.read(), {}
    r = send(b, "ben", png(600, 300)); check(r[0] == 200, f"a picture {r[0]} {r[1][:200]}"); r = send(b, "ben", None, "GET"); check(r[0] == 200 and r[1][:3] == b"\xff\xd8\xff" and len(r[1]) < 40000, f"it's kept small {r[0]} {len(r[1])}"); check(send(b, "ben", b"<svg xmlns='http://www.w3.org/2000/svg'/>")[0] >= 400 and send(b, "ben", png(8, 8)[:60])[0] >= 400, "nothing else is taken"); check(send(w, "ben", png(8, 8))[0] == 403 and send(w, "vera", png(8, 8))[0] == 200, "people change only their own"); check(send(Browser(p), "ben", None, "GET")[0] == 401, "nobody sees it without signing in")
    # safe mode
    reg = boxes_(p, v, b, "one"); s, r = box_(b, "web", command="sleep 100000"); check(poll(lambda: state_(b, "web") == "running", 90), f"a container {s}"); b("PUT", "/scripts", {"script": {"name": "early", "when": "boot", "storage": False, "text": "#!/bin/sh\necho x >> /etc/arknas/early-ran\n"}, "own_password": pw})
    started = lambda: (poll(lambda: p.look()["state"] == "started", 240, 3), v("grep -c user.mergerfs /proc/mounts; ls /mnt/user"))[0]
    def restart(**x):
        s, r = b("POST", "/system/restart", x, 120); check(s == 202, f"restart {x} {s} {r}"); time.sleep(20); p.v.up(600); p.ready(); return sign()
    v("rm -f /etc/arknas/early-ran"); b = restart(safe=True); check(b("GET", "/auth")[1].get("safe"), "safe mode is said"); check(started(), "storage starts as usual"); time.sleep(45); x = b("GET", "/docker")[1]; check(x["state"] == "held" and v("docker ps -q 2>/dev/null | wc -l") == "0" and not v("cat /etc/arknas/early-ran 2>/dev/null; true"), f"no container and no script starts {x['state']} {x.get('why')}")
    v("systemctl restart arknas-manager"); time.sleep(10); b = sign(); check(b("GET", "/docker")[1]["state"] == "held", "also when the service starts again"); s, r = b("POST", "/docker/begin"); check(poll(lambda: b("GET", "/docker")[1]["state"] == "running", 120) and state_(b, "web") != "running", f"Docker starts when somebody wants it, and the container doesn't {s} {state_(b, 'web')}"); s, r = b("POST", "/docker/apps/web/start"); check(poll(lambda: state_(b, "web") == "running", 60), f"it starts by hand {s}")
    p.v.kill(); p.on(); b = sign(); check(started() and poll(lambda: state_(b, "web") == "running", 240, 3) and not b("GET", "/auth")[1].get("safe"), "after a power cut in safe mode the next start is a usual one"); check(poll(lambda: "x" in v("cat /etc/arknas/early-ran 2>/dev/null; true"), 60), "with scripts")
    s, r = b("GET", "/users/more"); check(any(x["name"] == "ben" and x.get("picture") for x in r), f"the picture is still there {r}"); b("DELETE", "/users/ben"); check(not v("ls /etc/arknas/pictures | wc -l").startswith("2"), "it goes with the person " + v("ls /etc/arknas/pictures"))
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def faces():
    """Pictures and descriptions of people come along from an Unraid stick."""
    p, v, b, pw = start_("faces", [("DRIVEA", 2500)]); must(p.do("settings set --check off")); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs"))
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("mkdir -p /mnt/cache/stick/config/plugins/dynamix/users && tar -C /mnt/cache/stick -xf /run/config.tar && printf '# Version 7.1.4 2025-06-18\\n' > /mnt/cache/stick/changes.txt")
    c = "/mnt/cache/stick/config/"; v(f"""printf 'root:x:0:0:Console:/root:/bin/bash\\nben:x:1001:100:Ben in the attic:/:/bin/false\\ncarl:x:1002:100::/:/bin/false\\n' > {c}passwd; printf 'ben:1001:{"X" * 32}:8846F7EAEE8FB117AD06BDD830B7586C:[U          ]:LCT-65000000:\\n' > {c}smbpasswd""")
    v(f"""python3 - <<'X'
import struct, zlib
c = lambda k, x: struct.pack(">I", len(x)) + k + x + struct.pack(">I", zlib.crc32(k + x))
open("{c}plugins/dynamix/users/ben.png", "wb").write(b"\\x89PNG\\r\\n\\x1a\\n" + c(b"IHDR", struct.pack(">IIBBBBB", 48, 48, 8, 2, 0, 0, 0)) + c(b"IDAT", zlib.compress((b"\\0" + bytes([200, 90, 10]) * 48) * 48)) + c(b"IEND", b""))
open("{c}plugins/dynamix/users/carl.png", "wb").write(b"<svg/>")
X""")
    s, r = poll(lambda: (lambda x: x if x[0] == 200 else None)(b("POST", "/takeover", {"folder": "/mnt/cache/stick"}, 60)), 60) or b("POST", "/takeover", {"folder": "/mnt/cache/stick"}, 60); check(s == 200 and r["pictures"] == ["ben"], f"a picture is offered, and nothing that isn't one {s} {r.get('pictures')} {r.get('error')}")
    s, x = b("POST", "/users/import", {"from": r["from"], "take": True}); s, x = b("POST", "/takeover/take", {"pictures": True}); us = b("GET", "/users")[1]; us = us["users"] if isinstance(us, dict) else us
    check(s == 200 and next(u for u in us if u["name"] == "ben")["comment"] == "Ben in the attic" and [u["name"] for u in b("GET", "/users/more")[1] if u.get("picture")] == ["ben"], f"then they're here {s} {x if s != 200 else ''} {us}"); p.v.off()


def copies():
    """Backups with versions: onto a USB drive, over several drives, with a key, to another server; pulled out, cut off, filled up, damaged and brought back."""
    p, v, b, pw = start_("copies", [("DRIVEA", 6000), ("USBONE", 6000), ("USBTWO", 900), ("USBTHREE", 900), ("USBLOCK", 900), ("USBSMALL", 420)])
    must(p.do("settings set --check off --mover-every never --autostart yes")); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs"))
    for n in ("Papers", "Films", "far", "back"): s, r = b("PUT", "/shares/" + n, {"name": n, "placement": {"primary": "pool:cache"}}); s == 200 or check(False, f"the share {n} {r}")
    dev = lambda s: v(f"lsblk -dno NAME,SERIAL | awk '$2==\"{s}\" {{print $1}}'").strip()
    pull = lambda *ss: v("; ".join(f"echo 1 > /sys/block/{dev(s)}/device/delete" for s in ss)); plug = lambda: v("for h in /sys/class/scsi_host/*/scan; do echo '- - -' > $h; done; udevadm settle; sleep 2")
    def see():
        for _ in range(3):
            t = time.time(); s, r = b("GET", "/backup", None, 60)
            if s == 200 and "runs" in r: return r
            print("the list of backups:", s, str(r)[:300], f"after {time.time() - t:.0f} s"); time.sleep(5)
        raise RuntimeError("the list of backups can't be read")
    job = lambda i: next(j for j in see()["jobs"] if j["id"] == i)
    def make(what, **x):
        s, r = b("PUT", "/backup/" + what, x); check(s == 200, f"{what[:-1]} “{x.get('name')}” is made {s} {r if s != 200 else ''}"); return r.get("id", "")
    def ran(i, start=True, seconds=240):
        """Starts a job, and gives its run."""
        n = {r["id"] for r in see()["runs"]}
        if start: s, r = b("POST", f"/backup/jobs/{i}/start"); s == 200 or print("start:", s, r)
        r = poll(lambda: next((r for r in see()["runs"] if r["job"] == i and r["id"] not in n and r.get("ended")), None), seconds)
        if not r: print("no run:", json.dumps(job(i))[:1500], v("journalctl -b -u arknas-manager -o cat | tail -15"))
        return r or {"state": "none"}
    short = lambda r: {k: r.get(k) for k in ("state", "why", "files", "copied_files", "version", "error", "notes", "sent_bytes")}
    log = lambda n=15: v(f"journalctl -b -u arknas-manager -o cat | tail -{n}")
    sums = lambda d: v(f"cd {d} && find . -type f ! -name .arknas* -print0 | sort -z | xargs -0 sha256sum | sha256sum")
    attrs = lambda d: v(f"cd {d} && find . -mindepth 1 -printf '%p %U:%G %m %y %l %TY-%Tm-%Td %TT\\n' | sort") + "\n" + v(f"cd {d} && python3 - <<'X'\nimport os\nfor t, ds, fs in os.walk('.'):\n  for n in sorted(ds + fs):\n    q = os.path.join(t, n)\n    for a in sorted(os.listxattr(q, follow_symlinks=False)): print(ascii(q), a, os.getxattr(q, a, follow_symlinks=False).hex())\nX")
    # The drives
    ds = {d["serial"]: d for d in poll(lambda: len([1 for d in see()["drives"] if d["serial"].startswith("USB")]) == 5 and see()["drives"], 60) or see()["drives"]}
    check({"USBONE", "USBTWO", "USBTHREE", "USBLOCK", "USBSMALL"} <= set(ds) and "DRIVEA" not in ds and all(x.get("why") or x.get("risk") for k, x in ds.items() if not k.startswith("USB")), f"drives that belong to nothing are offered, old array disks with a warning {sorted(ds)}")
    s, r = b("POST", "/backup/drives/prepare", {"serial": "DRIVEA", "model": "QEMU HARDDISK", "label": "no"}); check(s >= 400, f"a drive of a pool is never erased {s} {r}")
    s, r = b("POST", "/backup/drives/prepare", {"serial": "USBONE", "model": "Another model", "label": "One"}); check(s >= 400, f"nor one whose model was given wrong {s} {r}")
    def ready(serial, label, **x):
        s, r = b("POST", "/backup/drives/prepare", {"serial": serial, "model": ds[serial]["model"], "label": label, **x}, 180); check(s == 200, f"{label} is made ready {s} {r if s != 200 else ''}"); return r
    for x, n in (("USBONE", "One"), ("USBTWO", "Two"), ("USBTHREE", "Three"), ("USBSMALL", "Small")): ready(x, n)
    key = ready("USBLOCK", "Safe", encrypt=True).get("key", ""); check(len(key) > 20, "the encrypted one has a key")
    # What is copied: names, rights, links, holes, and two names for one file
    d = "/mnt/user/Papers"; v(f"""cd {d} && mkdir -p 'a b/c' leave && echo first > 'a b/c/text' && ln 'a b/c/text' twin && ln -s 'a b' link && echo old > old && touch -d 2020-02-02 old && chown 33:44 old && chmod 640 old && head -c 30000000 /dev/urandom > big && truncate -s 100M holes && echo x >> holes && echo t > leave/x.tmp && echo k > leave/kept && printf 'ü\\nnew line' > $'odd\\nname ü' && python3 -c "import os, struct; os.setxattr('old', 'user.colour', b'red'); os.setxattr('old', 'system.posix_acl_access', struct.pack('<I', 2) + b''.join(struct.pack('<HHI', *x) for x in ((1, 6, 0xffffffff), (2, 6, 1234), (4, 4, 0xffffffff), (16, 6, 0xffffffff), (32, 0, 0xffffffff))))"; i=0; while [ $i -lt 400 ]; do echo $i > "a b/n$i"; i=$((i+1)); done; sync""", 200)
    one = make("sets", name="Papers", items=[d, "arknas:settings"]); blue = make("places", name="Blue", kind="drive", drives=[{"serial": "USBONE", "name": "One"}])
    j = make("jobs", name="Papers to Blue", set=one, place=blue, on=True, when="", keep={"last": 3}); was, look = sums(d), attrs(d)
    r = ran(j); check(r["state"] == "done" and r["copied_files"] > 400, f"the first backup {short(r)} {log(5) if r['state'] != 'done' else ''}"); at = job(j)["its_folder"]
    check(poll(lambda: not v("mount | grep /mnt/disks/"), 20), "the drive is closed afterwards, so it can be unplugged"); first = r.get("version", "")
    usb = lambda serial, what: v(f"set -e; mkdir -p /run/u; mount -o ro /dev/$(lsblk -rno NAME,PKNAME,TYPE | awk '$2==\"{dev(serial)}\" && $3==\"part\" {{print $1}}') /run/u; trap 'cd /; umount /run/u' EXIT; cd /run/u/arknas-backup; {what}", 120)
    t = usb("USBONE", f"cd {at}/{first}/Papers; ls -A; stat -c '%h %i' twin 'a b/c/text'; stat -c '%b' holes; stat -c '%U:%G %u:%g %a' old; cat old"); print(t)
    check("x.tmp" not in usb("USBONE", f"find {at}/{first} -name '*.tmp'") and "old" in t and re.search("33:44 6[46]0", t) and int(re.findall(r"^\d+$", t, re.M)[-1]) < 2000, "the copy can be read without ArkNAS, with its rights, and holes stay holes")
    check(usb("USBONE", f"ls {at}/{first}/settings") != "", f"the server's settings are in it")
    # Only what changed
    v(f"cd {d} && echo second > 'a b/c/text' && echo new > new && rm 'a b/n7' && sync"); r = ran(j); n2 = r.get("version", ""); check(r["state"] == "done" and 1 <= r["copied_files"] < 40, f"then only what changed is copied {short(r)}")
    t = usb("USBONE", f"stat -c %i {at}/{first}/Papers/big {at}/{n2}/Papers/big | uniq | wc -l; cat '{at}/{first}/Papers/a b/c/text' '{at}/{n2}/Papers/a b/c/text'; ls '{at}/{first}/Papers/a b/n7'; ls '{at}/{n2}/Papers/a b/n7' 2>&1 | grep -c 'No such'"); check(t.split("\n")[0] == "1" and "first\nsecond" in t and t.endswith("1"), f"each version is complete, and what's the same is there once {t}")
    s, x = b("GET", f"/backup/jobs/{j}/versions", None, 60); check(s == 200 and [y["name"] for y in x["versions"]] == sorted([first, n2], reverse=True), f"both versions are shown {s} {str(x)[:300]}")
    import urllib.parse; q = urllib.parse.quote
    s, x = b("GET", f"/backup/jobs/{j}/files?version={first}&path=Papers", None, 60); check(s == 200 and {"a b", "big", "old", "odd\nname ü"} <= {i["name"] for i in x["items"]}, f"one can look into them {s} {str(x)[:300]}")
    for bad in ("../..", "/etc", "Papers/../../..", "Papers/link/../../../.."): s, x = b("GET", f"/backup/jobs/{j}/files?version={first}&path={q(bad)}", None, 60); check(s >= 400, f"but not out of them: {bad} {s} {str(x)[:120]}")
    s, x = b("GET", f"/backup/jobs/{j}/find?text=TEXT", None, 60); check(s == 200 and any(f["path"] == "Papers/a b/c/text" and len(f["in"]) == 2 for f in x["files"]), f"and files can be found {s} {str(x)[:300]}")
    s, x = b("GET", f"/backup/jobs/{j}/file?version={first}&path={q('Papers/a b/c/text')}", None, 60); check(s == 200 and "first" in str(x), f"and one be downloaded {s} {str(x)[:100]}")
    # Back again
    def back(i=j, **w):
        n = {r["id"] for r in see()["runs"]}; s, r = b("POST", f"/backup/jobs/{i}/restore", w, 60)
        if s != 200: return {"state": f"refused {s}", "error": str(r)}
        return poll(lambda: next((r for r in see()["runs"] if r["id"] not in n and r.get("back") and r.get("ended")), None), 200) or {"state": "none"}
    v("sleep 2"); r = back(version=first, paths=["Papers"], to="/mnt/user/back"); t = v("ls -A /mnt/user/back; ls -A /mnt/user/back/*"); dir_ = next((x for x in ("/mnt/user/back/Papers", "/mnt/user/back") if "big" in v(f"ls {x} 2>/dev/null")), "/mnt/user/back")
    check(r["state"] == "done", f"everything is brought into another folder {short(r)}"); a2 = attrs(dir_); miss = sorted(set(look.split("\n")) ^ set(a2.split("\n"))); check(all("leave" in x or ".tmp" in x or re.match(r"\s*\d+ ", x) for x in miss if x), f"with names, owners, rights and times as they were {miss[:8]}"); check(v(f"cd {dir_}; python3 -c \"import os; print(os.getxattr('old', 'user.colour').decode(), b'\\xd2\\x04' in os.getxattr('old', 'system.posix_acl_access'))\"; stat -c %i twin 'a b/c/text' | uniq | wc -l; readlink link") == "red True\n1\na b", "also what else belongs to a file")
    v(f"cd {d}; echo mine > old; rm new"); r = back(version=n2, paths=["Papers/old", "Papers/new"]); t = v(f"cat {d}/old {d}/new"); check(r["state"] == "done" and "mine" in t and t.endswith("new"), f"a file that's different stays, one that's gone comes back {short(r)} {t}"); r = back(version=n2, paths=["Papers/old"], replace=True); check(v(f"cat {d}/old; stat -c '%u:%g %a' {d}/old") in ("old\n33:44 640", "old\n33:44 660"), f"and it's replaced when that was asked for {short(r)}")
    s, r = b("POST", f"/backup/jobs/{j}/restore", {"version": first, "paths": ["Papers"], "to": "/etc"}); check(s >= 400, f"nothing is brought to where the system is {s} {r}"); s, r = b("POST", f"/backup/jobs/{j}/restore", {"version": first, "paths": ["../../x"], "to": "/mnt/user/back"}); check(s >= 400, f"nor from outside {s} {r}")
    # Many changes ask first
    v(f"cd '{d}/a b' && for i in n*; do echo locked > $i.enc && rm $i; done; sync"); r = ran(j); a = job(j)["kept"].get("asks"); check(r["state"] == "asks" and a and "Is that right" in a["text"], f"when most files are gone, somebody is asked {short(r)} {a}")
    r = ran(j, seconds=40); s, x = b("GET", f"/backup/jobs/{j}/versions", None, 60); check(first in [y["name"] for y in x["versions"]], f"and until then no version goes {short(r)} {len(x['versions'])}"); check(poll(lambda: "changes right" in json.dumps(b("GET", "/notices")[1]).lower() or "is that right" in json.dumps(b("GET", "/notices")[1]).lower(), 60), "with a message")
    s, r = b("POST", f"/backup/jobs/{j}/answer", {"yes": True}); check(s == 200 and not job(j)["kept"].get("asks"), f"the answer {s}"); v(f"echo a > {d}/new"); ran(j); v(f"echo b > {d}/new"); r = ran(j); x = b("GET", f"/backup/jobs/{j}/versions", None, 60)[1]; check(len(x["versions"]) == 3 and first not in [y["name"] for y in x["versions"]], f"then the oldest go {[y['name'] for y in x['versions']]}")
    # An empty disk isn't a reason to lose everything
    v(f"mkdir /mnt/cache/.aside; mv {d}/* /mnt/cache/.aside/ 2>/dev/null; sync"); r = ran(j); check(r["state"] in ("asks", "failed"), f"nor is an empty folder taken for the truth {short(r)}"); v(f"mv /mnt/cache/.aside/* {d}/"); b("POST", f"/backup/jobs/{j}/answer", {"yes": True}) if job(j)["kept"].get("asks") else None
    # Damage
    r = ran(j); last = r.get("version", ""); check(r["state"] == "done", f"and it goes on {short(r)}"); v(f"mkdir -p /run/u; for d in /dev/{dev('USBONE')}*; do blockdev --setrw $d; done; mount -o rw /dev/$(lsblk -rno NAME,PKNAME,TYPE | awk '$2==\"{dev('USBONE')}\" && $3==\"part\" {{print $1}}') /run/u; touch /run/u/x && rm /run/u/x; f=/run/u/arknas-backup/{at}/{last}/Papers/big; t=$(stat -c %y $f); printf broken | dd of=$f bs=1 seek=1000000 conv=notrunc 2>&1 | tail -1; touch -d \"$t\" $f; umount /run/u")
    b("POST", f"/backup/jobs/{j}/prove"); pr = poll(lambda: (lambda k: k if k and k["version"] == last and k.get("whole") else None)(job(j)["kept"].get("proof")), 120); check(pr and any("big" in x for x in pr.get("damaged") or []), f"a copy that the drive has changed is found {pr}"); check(poll(lambda: "damaged" in json.dumps(b("GET", "/notices")[1]), 60), "and told")
    r = ran(j); n3 = r.get("version", ""); good = v(f"sha256sum < {d}/big"); check(r["state"] == "done" and usb("USBONE", f"sha256sum < {at}/{n3}/Papers/big") == good, f"the next version has it whole again {short(r)}")
    # Pulled out, and a power cut, in the middle
    v(f"mkdir -p /mnt/user/Films/one /mnt/user/Films/two /mnt/user/Films/three /mnt/user/Films/four; for i in one two three four; do head -c 330000000 /dev/urandom > /mnt/user/Films/$i/film; echo $i > /mnt/user/Films/$i/text; done; sync", 200); films = make("sets", name="Films", items=["/mnt/user/Films"]); f = make("jobs", name="Films to Blue", set=films, place=blue, on=True, when="", when_connected=True, keep={"last": 2})
    def busy(i, mb):  return poll(lambda: ((job(i).get("now") or {}).get("copied_bytes") or 0) > mb * 1e6 or (not job(i).get("doing") and not job(i)["kept"].get("pending")), 120, .2)
    if not job(f).get("doing"): b("POST", f"/backup/jobs/{f}/start")
    busy(f, 60); pull("USBONE"); x = poll(lambda: (lambda k: k if not k.get("doing") and k["kept"].get("last") else None)(job(f)), 90); check(x and x["kept"]["last"]["state"] != "done", f"pulled out while it copies {x and short(x['kept']['last'])}"); check(poll(lambda: not v("ls /mnt/disks 2>/dev/null; mount | grep /mnt/disks/"), 30), "nothing is left open " + v("ls /mnt/disks; mount | grep /mnt/disks/")); sumf = sums("/mnt/user/Films")
    plug(); r = ran(f, False); r = r if r["state"] == "done" else ran(f); check(r["state"] == "done", f"it goes on when the drive is back {short(r)}"); fat = job(f)["its_folder"]; check(usb("USBONE", f"cd {fat}/{r.get('version')}/Films && find . -type f -print0 | sort -z | xargs -0 sha256sum | sha256sum") == sumf, "and the copy is the same")
    v("head -c 400000000 /dev/urandom > /mnt/user/Films/one/film; echo more > /mnt/user/Films/more; sync"); b("POST", f"/backup/jobs/{f}/start"); busy(f, 50); p.v.kill(); p.on(); b2 = Browser(p); check(poll(lambda: b2("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200, 120), "a power cut while it copies"); b.o = b2.o; b.jar = b2.jar; poll(lambda: p.look()["state"] == "started", 200, 3); sumf = sums("/mnt/user/Films")
    r = ran(f, False, 60) if job(f).get("doing") or job(f)["kept"].get("pending") else {"state": "none"}; r = r if r["state"] == "done" else ran(f); t = usb("USBONE", f"ls -A {fat}; cd {fat}/{r.get('version')}/Films && find . -type f -print0 | sort -z | xargs -0 sha256sum | sha256sum"); check(r["state"] == "done" and t.endswith(sumf.split()[0] + "  -") and len(re.findall(r"^20\d\d-", t, re.M)) == 2, f"afterwards a complete one follows, and nothing half is left {short(r)} {t}")
    # Several drives
    three = make("places", name="Two old ones", kind="drives", drives=[{"serial": "USBTWO", "name": "Two"}, {"serial": "USBTHREE", "name": "Three"}]); m = make("jobs", name="Films to several", set=films, place=three, on=True, when="", keep={"last": 2}); pull("USBTHREE"); r = ran(m); check(r["state"] in ("done", "part", "failed") and "Three" in json.dumps(r), f"with one of two drives, its part is done, and the other is named {short(r)}")
    plug(); r = ran(m); r = r if r["state"] == "done" and not r.get("notes") else ran(m); sp = next(x for x in see()["places"] if x["id"] == three).get("spread"); check(r["state"] == "done" and sp and sorted(sum([x["units"] for x in sp["drives"]], [])) and all(x["units"] for x in sp["drives"]), f"with both, the folders are spread over them {short(r)} {json.dumps(sp)[:500]}")
    mat = job(m)["its_folder"]; t = [usb(x, f"find {mat} -name film | sed 's/.*Films.//' | sort -u") for x in ("USBTWO", "USBTHREE")]; check(sorted("\n".join(t).split()) == ["four/film", "one/film", "three/film", "two/film"], f"each folder is on one of them, whole {t}"); sp1 = {u: x["serial"] for x in sp["drives"] for u in x["units"]}; v("echo again > /mnt/user/Films/two/text"); ran(m); sp2 = {u: x["serial"] for x in next(x for x in see()["places"] if x["id"] == three)["spread"]["drives"] for u in x["units"]}; check(sp1 == sp2, "and stays on its drive")
    # Too little room
    small = make("places", name="Little", kind="drive", drives=[{"serial": "USBSMALL", "name": "Small"}]); l = make("jobs", name="Films to little", set=films, place=small, on=True, when="", keep={"last": 2}); r = ran(l); check(r["state"] == "failed" and re.search("room|full|space", r.get("error", "")), f"a drive that's too small says so {short(r)}")
    # With a key
    s, r = b("POST", "/backup/drives/key", {"serial": "USBLOCK", "key": "wrong-wrong-wrong"}); check(s >= 400, f"a wrong key {s} {r}")
    safe = make("places", name="Safe one", kind="drive", encrypt=True, drives=[{"serial": "USBLOCK", "name": "Safe", "encrypted": True}]); c = make("jobs", name="Papers to Safe", set=one, place=safe, on=True, when="", keep={"last": 2}); r = ran(c, seconds=20); check(r["state"] == "none" or "key" in json.dumps(job(c)), f"nothing is copied before its key was saved {short(r)} {job(c)['kept'].get('waits')}")
    s, r = b("POST", f"/backup/places/{safe}/key", {"own_password": "wrong"}); s2, r2 = b("POST", f"/backup/places/{safe}/key", {"own_password": pw}); check(s >= 400 and s2 == 200 and key in json.dumps(r2), f"its key is only shown with one's password {s} {s2}"); pl = next(x for x in see()["places"] if x["id"] == safe); s, x = b("PUT", "/backup/places", {k: pl[k] for k in ("id", "name", "kind", "encrypt", "drives") if k in pl} | {"key_saved": True}); r = ran(c, not job(c)["kept"].get("pending")); check(r["state"] == "done" and "crypto_LUKS" in v(f"lsblk -no FSTYPE /dev/{dev('USBLOCK')}") and not v("ls /dev/mapper | grep -v control"), f"then it's copied, and locked again {s} {short(r)} {v('ls /dev/mapper')}"); check(key not in v("journalctl -b -o cat") and v("stat -c %a /etc/arknas/backup") == "700", "the key isn't in the log")
    # Another server: here it's this one, by its address
    far = {"name": "Attic", "kind": "server", "host": "127.0.0.1", "port": 22, "user": "root", "path": "/mnt/user/far"}; s, r = b("POST", "/backup/server", {"place": far}, 60); check(s == 200 and r["fingerprint"].startswith("SHA256:") and not r["in"] and r["fingerprint"] in v("ssh-keygen -lf <(ssh-keyscan -t ed25519,ecdsa,rsa 127.0.0.1 2>/dev/null) 2>/dev/null; for f in $(ls /etc/ssh/*.pub /etc/arknas/ssh/*.pub 2>/dev/null); do ssh-keygen -lf $f; done"), f"another server says who it is {s} {str(r)[:400]}"); k = r
    v(f"cp /etc/arknas/ssh/authorized_keys /run/ak; echo >> /etc/arknas/ssh/authorized_keys; echo '{k.get('our_key')}' >> /etc/arknas/ssh/authorized_keys"); far["known"] = k.get("known", ""); s, r = b("POST", "/backup/server", {"place": far}, 60); check(s == 200 and r["in"] and r.get("size_bytes"), f"it lets this one in {s} { {x: r.get(x) for x in ('in', 'why', 'rsync', 'free_bytes')} }")
    attic = make("places", **far); w = make("jobs", name="Papers to Attic", set=one, place=attic, on=True, when="", keep={"last": 2}); r = ran(w); wat = job(w)["its_folder"]; t = v(f"ls -A /mnt/user/far/{wat} /mnt/user/far/*/{wat} 2>/dev/null"); base = v(f"find /mnt/user/far -maxdepth 3 -name '{wat}' | head -1"); check(r["state"] == "done", f"a backup to it {short(r)} {t} {log(6) if r['state'] != 'done' else ''}")
    v1 = r.get("version", ""); v(f"echo third > '{d}/a b/c/text'"); r = ran(w); v2 = r.get("version", ""); t = v(f"stat -c %i {base}/{v1}/Papers/big {base}/{v2}/Papers/big | uniq | wc -l; cat '{base}/{v2}/Papers/a b/c/text'; stat -c '%u:%g %a' {base}/{v2}/Papers/old"); check(r["state"] == "done" and t in ("1\nthird\n33:44 640", "1\nthird\n33:44 660") and r["copied_files"] < 40, f"then only what changed {short(r)} {t}"); check(sums(f"{base}/{v2}/Papers") == v(f"cd {d} && find . -type f ! -name '*.tmp' ! -name .arknas* -print0 | sort -z | xargs -0 sha256sum | sha256sum"), "and it's the same there")
    s, x = b("GET", f"/backup/jobs/{w}/versions", None, 60); s2, y = b("GET", f"/backup/jobs/{w}/files?version={v1}&path=Papers", None, 60); check(s == s2 == 200 and len(x["versions"]) == 2 and any(i["name"] == "big" for i in y["items"]), f"one sees what is there {s} {s2}"); v("rm -rf /mnt/user/back/*"); r = back(w, version=v1, paths=["Papers/a b"], to="/mnt/user/back"); t = v("find /mnt/user/back -name text -exec cat {} +"); check(r["state"] == "done" and t == "second", f"and gets it back {short(r)} {t}")
    b("POST", f"/backup/jobs/{w}/prove"); pr = poll(lambda: job(w)["kept"].get("proof"), 120); check(pr and not pr.get("damaged") and not pr.get("error") and pr["files"] > 100, f"it's proved there too {pr}")
    v("ssh-keygen -q -t ed25519 -N '' -f /run/hk"); s, r = b("POST", "/backup/server", {"place": {**far, "known": v("cut -d' ' -f1,2 /run/hk.pub")}}, 60); check(s >= 400 or not r["in"], f"with another key than the confirmed one, nothing is sent {s} {str(r)[:300]}")
    v("iptables -I OUTPUT -o lo -p tcp --dport 22 -j DROP"); r = ran(w, seconds=200); r2 = job(w); check(r["state"] != "done" and r2["kept"].get("good"), f"a server that doesn't answer {short(r)} {r2['kept'].get('waits') or r2['kept'].get('again')}"); v("iptables -D OUTPUT -o lo -p tcp --dport 22 -j DROP"); r = ran(w); check(r["state"] == "done", f"and when it's back {short(r)}")
    # The limit for the internet
    s, r = b("PUT", "/backup/rules", {"internet": {"on": True, "budget_bytes": 5000000, "day": 1, "hours": [], "free": [], "speed_bytes": 0}, "leave": ["*.tmp"]}); pl = {**far, "id": attic, "internet": True}; make("places", **pl); b("POST", "/backup/meter", {"sent_bytes": 5000001}); b("POST", f"/backup/jobs/{w}/start"); time.sleep(6); k = job(w); check(not k.get("doing") and (k["kept"].get("waits") or k["kept"].get("pending")), f"with the month's limit used up, it waits {k['kept'].get('waits')}"); b("POST", "/backup/meter", {"sent_bytes": 0}); r = ran(w, False, 120); check(r["state"] == "done" and r.get("sent_bytes", 0) > 0 and see()["meter"]["sent_bytes"] > 0, f"and then it goes on and is counted {short(r)} {see()['meter']}")
    # First copy by hand
    w2 = make("jobs", name="Films to Attic", set=films, place=attic, on=True, when="", keep={"last": 2}); n = len(see()["runs"]); s, r = b("POST", f"/backup/jobs/{w2}/first", {"serial": "USBONE"}, 60); check(s == 200, f"a first copy by hand {s} {r if s != 200 else ''}"); r = poll(lambda: next((r for r in see()["runs"] if r["job"] == w2 and r.get("ended")), None), 200) or {"state": "none"}; w2at = job(w2)["its_folder"]; t = v(f"mkdir -p /run/u; mount -o ro /dev/$(lsblk -rno NAME,PKNAME,TYPE | awk '$2==\"{dev('USBONE')}\" && $3==\"part\" {{print $1}}') /run/u; ls /run/u /run/u/arknas-first-copy; cp -a /run/u/arknas-first-copy/{w2at} {os.path.dirname(base) or '/mnt/user/far'}/; umount /run/u", 200); check(r["state"] == "done" and w2at in t, f"is on the drive {short(r)} {t}")
    b("PUT", "/backup/rules", {"internet": {"on": False, "budget_bytes": 0, "day": 1, "hours": [], "free": [], "speed_bytes": 0}, "leave": ["*.tmp"]}); r = ran(w2); check(r["state"] == "done" and r["copied_files"] < 3, f"and carried there, nothing has to be sent again {short(r)}")
    # A folder on a pool, by plan, and what can't be
    s, r = b("PUT", "/backup/places", {"name": "Inside", "kind": "folder", "path": "/mnt/user/Papers/x"}); ins = r.get("id"); s2, r2 = b("PUT", "/backup/jobs", {"name": "Into itself", "set": one, "place": ins or "x", "on": True, "keep": {"last": 1}}); check(s >= 400 or s2 >= 400, f"a backup into what is backed up is refused {s} {s2} {r2}")
    s, r = b("GET", "/backup/shares"); check(s == 200 and r["Papers"]["last"] and "Papers to Blue" in r["Papers"]["jobs"] and "back" not in {k for k, x in r.items() if x["jobs"]}, f"shares know whether they're backed up {s} {str(r)[:300]}")
    s9, r9 = b("PUT", "/users/ben", {"role": "viewer", "password": pw, "own_password": pw}); ben = Browser(p); s0 = ben("POST", "/auth/login", {"name": "ben", "password": pw})[0]; s1, _ = ben("GET", "/backup"); s2, _ = ben("GET", f"/backup/jobs/{j}/files?version={n3}&path="); s3, _ = ben("POST", f"/backup/jobs/{j}/start"); check(s0 == 200 and s1 == s2 == s3 == 403, f"only administrators see backups {s0} {s1} {s2} {s3}")
    s, r = b("DELETE", f"/backup/places/{blue}"); check(s >= 400, f"a destination that's needed can't be removed {s} {r}"); s, r = b("DELETE", f"/backup/jobs/{j}"); check(s == 200 and usb("USBONE", f"ls {at} | grep -c ^20") == "3", "a job can, and its versions stay")
    r = v("systemctl --failed --no-legend; " + FAULTS + "; ls /mnt/disks; ls -A /run/arknas/manager/private/backup 2>/dev/null"); check(not r.strip(), "nothing failed, and nothing is left over " + r); p.v.off()


def leftovers():
    """Ends emulated PCs of this lane that an earlier, failed run left behind."""
    subprocess.run(["pkill", "-f", W + "/.*img"]); subprocess.run(["pkill", "-f", "tangd.*" + W + "/tang"]); time.sleep(1)


# Parts in files of their own: part_mine.py has mine(), and so on.
others = {}
for f in sorted(glob.glob(os.path.join(os.path.dirname(os.path.abspath(__file__)), "part_*.py"))):
    n = os.path.basename(f)[5:-3]; others[n] = lambda n=n: getattr(__import__("part_" + n), n)(PC, Browser)
exec(compile(open(os.path.dirname(os.path.abspath(__file__)) + "/part_plug.py").read(), "part_plug.py", "exec"))
import part_docker, part_vms
part_docker.setup(globals())
others.update(docker=None, vms=None, plug=None, dockerparts=part_docker.dockerparts, appformat=part_docker.appformat, gpus=lambda: __import__("part_gpu").gpus(globals()), fetch=lambda: __import__("part_fetch").fetch(globals()), ordermirror=lambda: __import__("part_order").ordermirror(PC, Browser), orderearly=lambda: __import__("part_order").orderearly(PC, Browser), orderdisks=lambda: __import__("part_order").orderdisks(PC, Browser), links=lambda: __import__("part_links").links(globals()), icons=lambda: __import__("part_icons").icons(globals()), looks=lambda: __import__("part_looks").looks(globals()), opened=lambda: __import__("part_attack").opened(globals()), plain=lambda: __import__("part_attack").plain(globals()), sources=lambda: __import__("part_attack").sources(globals()), tongues=lambda: __import__("part_attack").tongues(globals()), stranger=lambda: __import__("part_attack").stranger(globals()), boxin=lambda: __import__("part_attack").inside(globals()), online=lambda: __import__("part_attack").online(globals()), endure=lambda: __import__("part_attack").endure(globals(), int(os.environ.get("MINUTES", 40))), fuzz=lambda: __import__("part_attack").fuzz(globals(), int(os.environ.get("SEED", 2)), int(os.environ.get("ROUNDS", 6))), leave=lambda: __import__("part_leave").leave(globals()), next=lambda: __import__("part_next").next_(globals()), realapps=lambda: __import__("part_realapps").realapps(globals(), sys.argv[2:]), tailbox=lambda: __import__("part_tailbox").tailbox(globals()), zdisks=lambda: __import__("part_zdisks").zdisks(globals()), net=lambda: __import__("part_net").net(globals()), vmmore=lambda: part_vms.machines(globals()), vmbrief=lambda: part_vms.machines(globals(), True), startmenu=lambda: part_vms.menu(globals()), wayin=lambda: part_vms.wayin(globals()))
leftovers()
for x in parts:
    print("=== " + x, flush=True)
    try:
        {**others, "added": added, "python": python, "copies": copies, "header": header, "datasets": datasets, "review": review, "faces": faces, "nvidia": nvidia, "boxsave": boxsave, "warm": warm, "around": around, "plug": plug, "catalogue": catalogue, "hole": hole, "bundle": bundle, "inner": inner, "cores": cores, "badstart": badstart, "reach": reach, "realm": realm, "inside": inside, "boot": boot, "zfs": zfs, "files": files, "fine": fine, "spin": spin, "names": names, "renew": renew, "takeover": takeover, "trial": trial, "trialzfs": lambda: trial("zfs"), "scripts": scripts, "ups": power, "guests": lambda: guests(bool(numbers)), "wall": lambda: wall(bool(numbers)), "tail": tail, "afar": afar, "maker": maker, "doors": doors, "homes": homes, "chips": chips, "terminal": lambda: terminal("new" in sys.argv), "vpn": lambda: tunnel(bool(numbers)), "back": lambda: back(bool(numbers)), "guard": guard, "use": use, "stick": stick, "pools": pools, "changes": lambda: changes((numbers + [0])[0]), "broken": lambda: broken(bool(numbers)), "care": care, "keys": keys, "internal": internal, "recrypt": lambda: recrypt((numbers + [60])[0], (numbers + [60, 1])[1]), "vault": lambda: vault((numbers + [40])[0], (numbers + [40, 1])[1], len(numbers) < 3), "shares": shares, "network": network, "pages": pages, "config": lambda: config((numbers + [8])[0]), "docker": lambda: docker((numbers + [8])[0], "cuts" if "only" in sys.argv else "new" in sys.argv), "nets": nets, "browse": browse, "notices": notices, "vms": lambda: vms((numbers + [4])[0], "only" in sys.argv), "show": show, "mover": lambda: mover((numbers + [150])[0], (numbers + [150, 1])[1]), "cuts": lambda: cuts((numbers + [60])[0], (numbers + [60, 1])[1] if len(numbers) > 1 else 1)}[x]()
    except Exception as e:
        import traceback; check(False, f"{x}: {type(e).__name__}: {e}"); print("\n".join(l[:300] for l in traceback.format_exc().splitlines()[-9:])); leftovers()
finish()
