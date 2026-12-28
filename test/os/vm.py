"""Runs ArkNAS in an emulated PC and controls it over SSH, like an owner would."""
import json, os, socket, subprocess, time, shutil, hashlib

W = os.environ.get("ARKNAS_WORK", "/work/vm")  # two runs at once need separate folders and ports
OUT = os.environ.get("ARKNAS_OUT", "/out")
KEY = W + "/key"
results = []
# With an Intel or AMD host and /dev/kvm the tests run at close to full speed.
KVM = os.path.exists("/dev/kvm") and os.uname().machine == "x86_64"


def check(ok, text):
    results.append(bool(ok))
    print(("PASS  " if ok else "FAIL  ") + text, flush=True)
    return ok


def sh(cmd, **k):
    return subprocess.run(cmd, shell=True, check=True, text=True, capture_output=True, **k).stdout


def sha(p):
    h = hashlib.sha256()
    with open(p, "rb") as f:
        while b := f.read(1 << 22):
            h.update(b)
    return h.hexdigest()


APPS = "https://codeload.github.com/pingpongshow/arknas-apps/tar.gz/HEAD"


def apps_file():
    """The project's list of apps, fetched once an hour, as a server without the internet gets it."""
    f = W + "/apps.tar.gz"
    if not os.path.exists(f) or time.time() - os.path.getmtime(f) > 3600:
        try:
            import urllib.request
            with urllib.request.urlopen(APPS, timeout=60) as r:
                open(f + ".new", "wb").write(r.read())
            os.replace(f + ".new", f)
        except OSError as e:
            print("the list of apps can't be fetched, so the copy that was brought is used:", e)
            if os.path.exists("/work/apps.tar.gz"):
                shutil.copy("/work/apps.tar.gz", f)
    return f if os.path.exists(f) else None


def new_stick(image, path=W + "/stick.img", https=True, apps=True):
    """Copies the stick and puts an SSH key in its setup folder, and the list of apps."""
    os.makedirs(W, exist_ok=True)
    new = image.replace("/out/arknas/", "/out/new/")  # one that isn't meant for everybody yet
    image = new if os.path.exists(new) else image
    if not os.path.exists(KEY):
        sh(f"ssh-keygen -q -t ed25519 -N '' -f {KEY}")
    sh(f"cp --sparse=always {image} {path}")
    sh(f"MTOOLS_SKIP_CHECK=1 mcopy -o -i {path}@@1M {KEY}.pub ::/setup/authorized_keys")
    if https:  # the tests were written for pages with https://, which a new server doesn't have
        sh(f"printf '' > {W}/https.txt; MTOOLS_SKIP_CHECK=1 mcopy -o -i {path}@@1M {W}/https.txt ::/setup/https.txt")
    if apps and apps_file():
        sh(f"MTOOLS_SKIP_CHECK=1 mcopy -o -i {path}@@1M {apps_file()} ::/setup/apps.tar.gz")
    return path


class VM:
    def __init__(self, stick, disks=(), firmware="bios", mem=4096, net=True, name="vm", log_writes="", extra=(), cards=1):
        self.port, self.name, self.log = int(os.environ.get("ARKNAS_PORT", "2222")), name, f"{W}/{name}.log"
        self.qmp_path = f"{W}/{name}.qmp"
        for f in (self.log, self.qmp_path):
            if os.path.exists(f):
                os.remove(f)
        a = ["qemu-system-x86_64", "-machine", "q35", "-cpu", os.environ.get("ARKNAS_CPU", "host" if KVM else "max"), "-accel", "kvm" if KVM else os.environ.get("ARKNAS_ACCEL", "tcg,thread=multi"), "-smp", "6", "-m", str(mem),
             "-display", "none", "-monitor", "none", "-serial", "file:" + self.log, "-qmp", f"unix:{self.qmp_path},server,nowait",
             "-device", "qemu-xhci,id=x", "-device", "i6300esb", "-device", "virtio-rng-pci"]
        if firmware == "uefi":
            shutil.copy("/usr/share/OVMF/OVMF_VARS_4M.fd", f"{W}/{name}.vars")
            a += ["-drive", "if=pflash,format=raw,readonly=on,file=/usr/share/OVMF/OVMF_CODE_4M.fd",
                  "-drive", f"if=pflash,format=raw,file={W}/{name}.vars"]
        node = f"driver=raw,node-name=stick,file.driver=file,file.filename={stick}"
        if log_writes:  # records every write and flush, for the power cut test
            node = (f"driver=blklogwrites,node-name=stick,log-sector-size=512,log-super-update-interval=1,"
                    f"file.driver=raw,file.file.driver=file,file.file.filename={stick},log.driver=raw,log.file.driver=file,log.file.filename={log_writes}")
        if stick:
            a += ["-blockdev", node, "-device", "usb-storage,bus=x.0,port=1,drive=stick,id=stickdev,bootindex=1,removable=on"]
        a += ["-device", "ich9-ahci,id=ahci"]
        for i, d in enumerate(disks):
            a += ["-drive", f"if=none,id=d{i},file={d},format=raw", "-device", f"ide-hd,drive=d{i},bus=ahci.{i},serial=TEST{i:02d}"]
        if net:
            a += ["-netdev", f"user,id=n,hostfwd=tcp:127.0.0.1:{self.port}-:22,hostfwd=tcp:{os.environ.get("ARKNAS_BIND", "127.0.0.1")}:{self.port + 100}-:443", "-device", "e1000e,netdev=n"]
        if cards > 1:  # all in one network, as with a switch
            a = a[:-2]
            a += ["-netdev", "hubport,id=h,hubid=0,netdev=n"]
            for i in range(cards):
                a += ["-netdev", f"hubport,id=h{i},hubid=0", "-device", f"e1000e,id=nic{i},netdev=h{i},mac=52:54:00:aa:00:0{i}"]
        self.p = subprocess.Popen(a + list(extra), stderr=open(f"{W}/{name}.err", "w"))
        self.q = None

    def qmp(self, cmd, **args):
        if not self.q:
            for _ in range(50):
                try:
                    s = socket.socket(socket.AF_UNIX); s.connect(self.qmp_path); break
                except OSError:
                    time.sleep(0.2)
            self.q = s.makefile("rw")
            self.q.readline()
            self._send({"execute": "qmp_capabilities"})
        return self._send({"execute": cmd, "arguments": args} if args else {"execute": cmd})

    def _send(self, m):
        self.q.write(json.dumps(m) + "\n"); self.q.flush()
        while True:
            r = json.loads(self.q.readline())
            if "event" not in r:
                return r

    def ssh(self, cmd, timeout=120, ok=False):
        r = subprocess.run(["ssh", "-i", KEY, "-p", str(self.port), "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null",
                            "-o", "LogLevel=ERROR", "-o", "ConnectTimeout=15", "root@127.0.0.1", cmd],
                           text=True, capture_output=True, timeout=timeout)
        if ok and r.returncode:
            raise RuntimeError(f"{cmd}: {r.stdout}{r.stderr}")
        return (r.stdout + r.stderr).strip()

    def up(self, timeout=600, alone=False):
        """Waits until SSH answers. Returns the seconds it took, or None. With alone, the
        storage daemon is switched off, for tests that use the array driver themselves."""
        t = time.time()
        while time.time() - t < timeout:
            if self.p.poll() is not None:
                return None
            try:
                if self.ssh("echo up", timeout=30).endswith("up"):
                    if alone:
                        # After a restart the daemon would start the array before the test looks.
                        self.ssh("systemctl mask --runtime --now arknas-storage; rmmod md_nonraid nonraid6_pq; [ -e /etc/arknas/storage.toml ] || printf 'schema = 1\\nautostart = false\\n' > /etc/arknas/storage.toml", timeout=120)
                    return max(1, int(time.time() - t))  # 0 would look like never
            except subprocess.TimeoutExpired:
                pass
            time.sleep(3)
        return None

    def console(self):
        if not os.path.exists(self.log):
            return ""  # only just started
        return open(self.log, errors="replace").read().replace("\r", "")

    def wait_console(self, text, timeout=600, count=1):
        t = time.time()
        while time.time() - t < timeout:
            if self.console().count(text) >= count:
                return True
            if self.p.poll() is not None:
                return False
            time.sleep(1)
        return False

    def put(self, src, dst, timeout=600):
        with open(src, "rb") as f:
            subprocess.run(["ssh", "-i", KEY, "-p", str(self.port), "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null",
                            "-o", "LogLevel=ERROR", "root@127.0.0.1", f"cat > {dst}"], stdin=f, check=True, timeout=timeout)

    def kill(self):
        """Pulls the power plug."""
        self.p.kill(); self.p.wait(); self.q = None

    def off(self, timeout=180):
        try:
            self.ssh("systemctl poweroff", timeout=30)
        except subprocess.TimeoutExpired:
            pass
        try:
            self.p.wait(timeout)
        except subprocess.TimeoutExpired:
            self.kill()


def finish():
    print(f"{results.count(True)} passed, {results.count(False)} failed")
    raise SystemExit(0 if results and all(results) else 1)
