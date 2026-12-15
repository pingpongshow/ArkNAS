"""Restarting with Unraid's stick, while both sticks are plugged in. The stand-in for that stick has ArkNAS's start program, which looks for ArkNAS's stick. So the same system comes up again, and the computer says from which entry of its list it started."""


def next_(S):
    sh, must, check, poll, PC, W, Browser, re, json, time = (S[k] for k in ("sh", "must", "check", "poll", "PC", "W", "Browser", "re", "json", "time"))
    p = PC("03", "next"); p.firmware = "uefi"; pw = "long enough"; u = W + "/old.img"
    sh(f"rm -rf {W}/old {u}; mkdir -p {W}/old/EFI/BOOT; cp -r {p.dir}/config {W}/old/config; printf '# Version 7.1.4 2025-06-18\\n' > {W}/old/changes.txt; printf 'NAME=\"Barn\"\\r\\n' > {W}/old/config/ident.cfg; MTOOLS_SKIP_CHECK=1 mcopy -i {p.stick}@@1M ::/EFI/BOOT/BOOTX64.EFI {W}/old/EFI/BOOT/")
    sh(f"truncate -s 300M {u}; printf 'label: dos\\n2048,,c,*\\n' | sfdisk -q {u}; MTOOLS_SKIP_CHECK=1 mformat -i {u}@@1M -F -v UNRAID -H 2048 -T $(((300-1)*2048)) ::; MTOOLS_SKIP_CHECK=1 mcopy -s -i {u}@@1M {W}/old/* ::/")
    before = sh(f"sha256sum {u}").split()[0]
    p.more = ["-drive", f"if=none,id=old,file={u},format=raw", "-device", "usb-storage,bus=x.0,port=2,drive=old,id=olddev,serial=OLDSTICK"]
    p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); box = [Browser(p)]
    b = lambda *a, **k: box[0](*a, **k)
    s, r = b("POST", "/auth/setup", {"name": "anna", "password": pw}); check(s == 200, f"it starts, and somebody signs in {s}")
    here = lambda: re.search(r"BootCurrent: (\w+)", v("efibootmgr"))[1]; order = lambda: re.search(r"BootOrder: (\S+)", v("efibootmgr"))[1]
    entry = lambda: re.findall(r"Boot(\w{4})\*? Unraid, started from ArkNAS", v("efibootmgr")); was, own = order(), here()
    s, r = b("GET", "/takeover/next"); check(s == 200 and r["can"] and r["stick"], f"it sees that the next start can be with Unraid's stick {s} {r}")
    s, r = b("POST", "/takeover/next"); check(s != 200 and not entry(), f"before its stick was read, nobody can say whether that's safe {s} {r}")
    c = b("GET", "/takeover")[1]; s, r = b("POST", "/takeover", {"part": c["sticks"][0]["part"]}); check(s == 200 and r["server"] == "Barn", f"the stick is read {s} {str(r)[:200]}")
    s, r = b("POST", "/trial"); check(s == 200 and r["on"], f"the trial begins {s} {str(r)[:200]}")
    s, r = b("POST", "/takeover/next"); check(s == 409 and "trial" in str(r) and not entry(), f"it has to be ended first {s} {r}")
    b("POST", "/trial/end"); ended = poll(lambda: "ended" in (b("GET", "/trial")[1].get("trial") or {}), 120); check(ended, "it's ended")
    s, r = b("POST", "/takeover/next"); e = entry(); t = v("efibootmgr"); check(s == 200 and len(e) == 1 and f"BootNext: {e[0]}" in t and order() == was, f"the next start is with it, and the usual order stays {s} {r} {t[:400]}")
    s, r = b("POST", "/takeover/next"); check(s == 200 and len(entry()) == 1, f"choosing it twice makes one entry {s} {entry()}"); e = entry()
    def again():
        box[0] = Browser(p); b("POST", "/auth/login", {"name": "anna", "password": pw}); id_ = v("cat /proc/sys/kernel/random/boot_id"); s, r = b("POST", "/system/restart"); s < 300 or print("no restart:", s, r); time.sleep(20)
        return poll(lambda: (lambda x: len(x) == 36 and x != id_)(v("cat /proc/sys/kernel/random/boot_id")), 400, 5)
    check(again() and here() == e[0], f"the computer started from Unraid's stick: entry {here()}, and it was {own}"); check("BootNext" not in v("efibootmgr") and order() == was, "only this once")
    check(again() and here() != e[0], f"the start after that is as usual: {here()}")
    box[0] = Browser(p); b("POST", "/auth/login", {"name": "anna", "password": pw}); p.v.qmp("device_del", id="olddev"); time.sleep(5); s, r = b("GET", "/takeover/next"); check(s == 200 and not r["can"] and not r["stick"], f"without the stick, it isn't offered {s} {r}")
    check(sh(f"sha256sum {u}").split()[0] == before, "nothing on Unraid's stick was changed"); f = v(S["FAULTS"]); check(f == "", "no kernel faults " + f[:300])
    p.v.off()
