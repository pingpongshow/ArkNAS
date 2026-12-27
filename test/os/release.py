"""What every release has to pass, also one that only brings corrections: the version that people
have takes it as an update, it confirms itself, the way back works, and a new stick starts.

/old/arknas-stick.img is the stick of the last release. /out/arknas has the new one, made by
"arknas-release finish -test". Its key is trusted only by the start files of that copy, so the
running system is told about it before it installs the update. Apart from that key, what starts
here is what will be released."""
import glob, json, re, sys, time
sys.path.insert(0, "/t")
from vm import *

new = json.load(open("/out/arknas/manifest.json"))
update = glob.glob("/out/arknas/*.update")[0]
SERVICES = "arknas-storage arknas-manager arknas-web"


def ready(v):
    """The services run, and nothing failed."""
    for _ in range(60):
        if v.ssh(f"systemctl is-active {SERVICES} | sort -u") == "active" and "healthy" in v.ssh("journalctl -b -u arknas-health -o cat"):
            break
        time.sleep(5)
    bad = v.ssh("systemctl --failed --no-legend --plain | cut -d' ' -f1")
    return v.ssh(f"systemctl is-active {SERVICES} | sort -u") == "active" and not bad, bad


version = lambda v: v.ssh("sed -n 's/^VERSION_ID=//p' /etc/os-release").strip('"')


def good(v, copy):
    for _ in range(60):
        if f"good copy {copy}" in v.ssh("arknas-system status"):
            return True
        time.sleep(10)
    return False


for fw in sys.argv[1:] or ["bios", "uefi"]:
    print(f"--- {fw.upper()}: from the last release to {new['version']} and back")
    v = VM(new_stick("/old/arknas-stick.img", f"{W}/release-{fw}.img"), firmware=fw, name="release-" + fw)
    if not check(v.up(900), "the last release starts"):
        print(v.console()[-3000:]); v.kill(); continue
    old = version(v); ok, bad = ready(v); check(ok, f"{old} works {bad}")
    v.ssh("echo keep-me > /etc/arknas/hostname; arknas-system settings save; sleep 5")
    v.put(update, "/run/u", 1800)
    check("Installed" not in v.ssh("arknas-system update install /run/u 2>&1", timeout=1800), "it refuses what isn't signed by ArkNAS")
    v.put("/out/arknas/trust.json", "/run/trust.json")
    v.ssh("mount --bind /run/trust.json /usr/share/arknas/trust.json", ok=True)
    r = v.ssh("arknas-system update install /run/u 2>&1; rm /run/u", timeout=1800); check("Installed" in r, "the update installs: " + r.splitlines()[-1])
    v.ssh("systemctl reboot"); time.sleep(20)
    if not check(v.up(900), "it starts again"):
        print(v.console()[-3000:]); v.kill(); continue
    check(version(v) == new["version"] and v.ssh("uname -r") == new["kernel"], f"{new['version']} runs, with the kernel {new['kernel']}")
    check(good(v, "b"), "it confirms itself"); ok, bad = ready(v); check(ok, f"all services run {bad}")
    check(v.ssh("hostname") == "keep-me", "the settings are kept")
    v.ssh("arknas-system update rollback"); v.ssh("systemctl reboot"); time.sleep(20); v.up(900)
    check(version(v) == old and v.ssh("hostname") == "keep-me", f"the way back to {old} works, with the settings"); v.off()

    print(f"--- {fw.upper()}: a new stick")
    v = VM(new_stick("/out/arknas/arknas-stick.img", f"{W}/release-{fw}.img"), firmware=fw, name="release-new-" + fw)
    if not check(v.up(900), "a new stick starts"):
        print(v.console()[-3000:]); v.kill(); continue
    ok, bad = ready(v); check(version(v) == new["version"] and ok, f"all services run {bad}")
    seen = dict(l.split("\t") for l in v.ssh("dpkg-query -W -f '${Package}\t${Version}\n'").splitlines() if "\t" in l)
    said = {p[0]: p[1] for p in json.load(open("/out/arknas/build.json"))["packages"]}
    wrong = [n for n, x in seen.items() if n != "arknas-kernel" and said.get(n) != x]
    check(len(seen) > 100 and not wrong, f"it has the {len(seen)} packages that the list names {wrong[:5]}"); v.off()
finish()
