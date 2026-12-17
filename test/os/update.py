"""Installs a good update, then one that is broken on purpose, then damaged ones."""
import sys, time
sys.path.insert(0, "/t")
from vm import *
import glob

one = lambda n: glob.glob(f"/out/{n}/*.update")[0]
# "bios" and "uefi" run everything; "bios-damaged" only the last part.
for arg in sys.argv[1:] or ["bios", "uefi"]:
    fw, _, only = arg.partition("-")
    print(f"--- {fw.upper()}")
    stick = new_stick("/out/arknas/arknas-stick.img")
    build = lambda: v.ssh("grep ^BUILD_ID /etc/os-release")
    second = None
    if only == "services":  # what newer versions add: settings of new services are kept, and an update without pages doesn't stay
        v = VM(stick, firmware=fw, name="update-" + fw); v.up()
        v.ssh("""printf '[[link]]\ncards = ["%s"]\nbridge = true\n[link.address]\nipv4 = "dhcp"\nipv6 = "auto"\n' "$(cat /sys/class/net/e*/address | head -1)" > /etc/arknas/network.toml; printf 'tell_solved = false\n' > /etc/arknas/notify.toml; arknas-system settings save""")
        check("healthy" in v.ssh("journalctl -b -u arknas-health -o cat") or not time.sleep(40) and "healthy" in v.ssh("journalctl -b -u arknas-health -o cat"), "version 1 works, and its pages answer")
        v.put(one("good"), "/run/u", 1800); check("Installed" in v.ssh("arknas-system update install /run/u; rm /run/u", timeout=1800), "a good update installs"); v.ssh("systemctl reboot"); time.sleep(20); v.up()
        for _ in range(40):
            if "good copy b" in v.ssh("arknas-system status"): break
            time.sleep(10)
        second = build(); x = v.ssh("arknas-system status; ip -4 addr show br0; cat /etc/arknas/notify.toml"); check("good copy b" in x and "inet " in x and "tell_solved = false" in x, "it confirms itself, and the network's and notices' settings are kept " + x)
        v.put(one("broken"), "/run/u", 1800); check("Installed" in v.ssh("arknas-system update install /run/u; rm /run/u", timeout=1800), "one without pages installs"); v.ssh("systemctl reboot")
        check(v.wait_console("on trial and isn't working", 2400, 3), "it is tried three times"); time.sleep(30); v.up(900); x = v.ssh("arknas-system status"); check(build() == second and "failed its trial" in x, "the version with pages comes back by itself " + x); v.off(); continue
    if not only:
        v = VM(stick, firmware=fw, name="update-" + fw)
        if not check(v.up(), "version 1 starts"):
            print(v.console()[-3000:]); v.kill(); continue
        v.ssh("echo keep-me > /etc/arknas/hostname; sleep 20")
        first = build()
        v.put(one("good"), "/run/u", 1800)
        print(v.ssh("cd /run; head -c 400000000 u > short; cp u bad; printf XXXX | dd of=bad bs=1 seek=300000000 conv=notrunc 2>/dev/null; echo copied", timeout=600))
        r = v.ssh("arknas-system update install /run/short", timeout=1800)
        check("good copy a" in v.ssh("arknas-system status") and "trial" not in v.ssh("arknas-system status"), f"a cut-off update is refused: {r.splitlines()[-1]}")
        r = v.ssh("arknas-system update install /run/bad; rm -f /run/bad /run/short", timeout=1800)
        check("trial" not in v.ssh("arknas-system status"), f"a damaged update is refused: {r.splitlines()[-1]}")
        r = v.ssh("arknas-system update install /run/u; rm /run/u", timeout=1800)
        check("Installed" in r, "a good update installs")
        v.ssh("systemctl reboot"); time.sleep(20)
        v.up()
        for _ in range(40):
            if "good copy b" in v.ssh("arknas-system status"): break
            time.sleep(10)
        second = build()
        print(v.ssh("arknas-system status; hostname"))
        check(second != first and "good copy b" in v.ssh("arknas-system status"), "version 2 runs after the restart and confirms itself")
        check(v.ssh("hostname") == "keep-me", "the settings are kept")

        v.put(one("broken"), "/run/u", 1800)
        r = v.ssh("arknas-system update install /run/u; rm /run/u", timeout=1800)
        check("Installed" in r, "a properly signed update that doesn't work installs")
        v.ssh("systemctl reboot")
        tries = v.wait_console("on trial and isn't working", 1800, 3)
        check(tries, "it is tried three times")
        time.sleep(30); v.up(900)
        print(v.ssh("arknas-system status"))
        check(build() == second and "failed its trial" in v.ssh("arknas-system status"), "version 2 comes back by itself")
        v.off()

    # A copy that can't even start: the file on the stick is damaged after installing.
    v = VM(stick, firmware=fw, name="update2-" + fw)
    v.up()
    second = build()
    spare = "a" if "good copy b" in v.ssh("arknas-system status") else "b"
    v.put(one("broken"), "/run/u", 1800)
    v.ssh("arknas-system update install /run/u; rm /run/u", timeout=1800)
    v.off()
    off = 1 + 256 + (0 if spare == "a" else 1600)
    sh(f"MTOOLS_SKIP_CHECK=1 mcopy -o -i {stick}@@{off}M /etc/hostname ::/system.squashfs")
    v = VM(stick, firmware=fw, name="update3-" + fw)
    check(v.wait_console("is damaged or not signed", 1800, 3), "a copy with a damaged system file is refused, three times")
    check(v.up(900) and build() == second, "the working version comes back by itself")
    v.off()
finish()
