"""Network, sharing, logs, devices and the console in the emulated PC, with what each page sets looked up in the system itself."""
import json, re, time


def net(S):
    sh, must, check, poll, W = S["sh"], S["must"], S["check"], S["poll"], S["W"]
    p, v, b, pw = S["start_"]("net", [("DRIVEA", 900)])
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar")
    must(p.do("settings set --check off --mover-every never")); must(p.do("array import --from /run/config")); must(p.do("array start"))
    g = lambda x: b("GET", x)[1]

    # Network
    n = g("/network"); c = n["cards"][0]; s, r = b("GET", "/network/cards/" + c["mac"]); check(s == 200 and r["driver"] == v(f"basename $(readlink /sys/class/net/{c['name']}/device/driver)").strip(), f"a card's driver {s} {r}")
    r = g("/network/routes")["routes"]; check(len([x for x in r if x["to"] in ("default", "0.0.0.0/0", "everything else")]) >= 1, f"its routes {r}")
    r = g("/network/addresses")["addresses"]; check(r and any(x["works"] for x in r), f"its addresses {r}")
    s, r = b("POST", "/network/names/try", {"name": "example.org", "servers": ["10.0.2.250"]}); check(s == 200 and r["servers"] and not r["servers"][0]["works"] and r["servers"][0]["why"], f"a name server that isn't there {s} {r}")
    s, r = b("PUT", "/network", {**n["config"], "descriptions": {c["mac"]: "To the cellar"}}); check(s == 200, f"a description {s} {r}")
    if r and r.get("key"): s, x = b("POST", "/network/confirm", {"key": r["key"]}); check(s in (200, 204), f"kept {s} {x}")
    check(poll(lambda: g("/network")["config"]["descriptions"].get(c["mac"]) == "To the cellar", 30) and v("ping -c1 -W3 10.0.2.2 >/dev/null && echo up").strip() == "up", "it's there, and the network still works")
    s, r = b("PUT", "/network", {**n["config"], "dns": ["not a server"]}); check(s >= 400, f"nonsense is refused {s} {r}")

    # SMB and NFS
    a = g("/array/settings"); b("PUT", "/shares/Films", {"name": "Films", "placement": {"primary": "array"}, "smb": {"export": "yes", "security": "public"}, "nfs": {"export": "yes", "security": "public"}}); s, r = b("PUT", "/array/settings", {"smb": {**a["smb"], "enabled": True, "mac": True, "encrypt": "always", "multichannel": True, "workgroup": "CELLAR"}}); t = v("testparm -s /run/arknas/lan/smb.conf 2>/dev/null")
    check(s == 200 and "workgroup = CELLAR" in t and re.search(r"server smb encrypt = required|smb encrypt = required", t) and "fruit" in t, f"SMB has what was chosen {s} {r if s != 200 else t[:600]}")
    s, r = b("PUT", "/network/smb-extra", {"text": "[global]\nthis is = nonsense", "own_password": pw}); s2, x = b("GET", "/network/smb-extra"); check(s == 200 or s >= 400 and r.get("error"), f"own lines with a mistake {s} {r}"); check(v("testparm -s /run/arknas/lan/smb.conf >/dev/null 2>&1; echo $?").strip() == "0", "and Samba's settings stay usable")
    b("PUT", "/network/smb-extra", {"text": "", "own_password": pw})
    s, r = b("PUT", "/array/settings", {"nfs": {**a["nfs"], "enabled": True, "version_3": False, "threads": 12}}); check(s == 200 and poll(lambda: v("cat /proc/fs/nfsd/threads 2>/dev/null").strip() == "12", 40), f"NFS has 12 threads {s} {r if s != 200 else v('cat /proc/fs/nfsd/threads /proc/fs/nfsd/versions')}")
    r = g("/network/sharing"); check(r["smb"]["running"] and r["nfs"]["running"], f"both run {r}")

    # Logs
    v("logger -t cellar 'the needle 4711'; for i in 1 2 3; do logger -p err -t cellar 'the same fault'; done"); r = g("/logs/parts"); check(r["boots"] and any(x["now"] for x in r["boots"]) and len(r["parts"]) > 5, f"parts of the log {len(r['parts'])}")
    r = poll(lambda: [x for x in (g("/logs/view?find=needle%204711") or {}).get("entries", []) if "needle" in x["text"]], 20, 2); check(r, f"a line is found {r}")
    l = g("/logs/settings"); keep = {k: l[k] for k in ("days", "keep", "keep_runs", "level", "listen", "megabytes", "on_stick", "port", "receive", "send", "share", "stick_until", "to") if k in l}
    s, r = b("PUT", "/logs/settings", {**keep, "send": "udp", "to": "10.0.2.2", "port": 99999}); check(s >= 400, f"a wrong port is refused {s} {r}")
    s, r = b("GET", "/logs/runs"); check(s == 200 and r["runs"], f"logs of the runs {s} {r}")

    # The server and its parts
    r = g("/system/devices"); check(len(r["devices"]) > 5 and any(c["name"] in x.get("nets", []) for x in r["devices"]), f"its devices {len(r['devices'])}")
    nic = next((x for x in r["devices"] if c["name"] in x.get("nets", [])), {}); s, x = b("PUT", "/system/devices/kept", {"devices": [nic.get("id", "")]}); check(s >= 400, f"the network card that is in use can't be given away {s} {x if s >= 400 else ''}")
    r = g("/system/drivers"); check(any(x["name"] == "md_nonraid" or "raid" in x["name"] for x in r["drivers"]) and not r["faults"], f"its drivers {len(r['drivers'])} {r['faults']}")
    for d in ("ext4' or 1", "../x", "xfs"): s, x = b("PUT", "/system/drivers", {"off": [d], "params": []}); check(s >= 400, f"{d} can't be switched off {s} {x if s >= 400 else ''}")
    r = g("/system/clock"); check(r["now"] and r["time_zone"] is not None, f"its clock {r}")
    v("systemd-run --unit=pest sh -c 'while :; do :; done'"); w = poll(lambda: next((x for x in g("/system/programs")["programs"] if x["of"].startswith("pest") or "while :" in x["command"]), None), 20, 2); check(w, f"a program that is busy is seen {w}")
    if w:
        s, r = b("POST", f"/system/programs/{w['pid']}/end", {"since": "2020-01-01T00:00:00Z"}); check(s >= 400 and v(f"kill -0 {w['pid']} && echo yes").strip() == "yes", f"another one with that number isn't ended {s} {r}")
        s, r = b("POST", f"/system/programs/{w['pid']}/end", {"since": w["since"]}); check(s < 300 and poll(lambda: not v(f"kill -0 {w['pid']} 2>/dev/null && echo yes").strip(), 20), f"it's ended {s} {r}")
    s, r = b("POST", "/system/programs/1/end", {"since": next((x["since"] for x in g("/system/programs")["programs"] if x["pid"] == 1), "")}); check(s >= 400, f"the first program can't be {s} {r}")
    r = g("/system/problems"); check(r["looked"], f"a look for problems {r}")

    # Files
    v("mkdir -p /mnt/user/Papers/a; echo hay > /mnt/user/Papers/a/needle-1.txt; chown -R 99:100 /mnt/user/Papers"); s, r = b("POST", "/files/find", {"path": "/mnt/user/Papers", "name": "needle"}); i = (r or {}).get("id"); r = poll(lambda: (lambda x: x if not x["busy"] else None)(g(f"/files/find/{i}")), 30) if s < 300 else r; check(s < 300 and [x["path"] for x in r["list"]] == ["/mnt/user/Papers/a/needle-1.txt"], f"a file is found {s} {r}")
    s, r = b("POST", "/files/find", {"path": "/etc", "name": "shadow"}); check(s >= 400, f"but not in the system {s} {r}")

    # The console
    r = g("/system/keyboards"); de = next((x for x in r if x["code"] == "de"), {}); check({"at": "right of L", "gives": "ö"} in de.get("try", []) and {"at": "right of T", "gives": "z"} in de["try"] and r[0]["code"] == "" and sum(1 for x in r if len(x["try"]) < 3) < len(r) // 4, f"what the keys give {de} of {len(r)}, without: {[x['code'] for x in r if len(x['try']) < 3]}")
    s, r = b("PUT", "/system/settings", {"screen_minutes": 7}); check(s >= 400, f"other times aren't there {s} {r}")
    s, r = b("PUT", "/system/settings", {"screen_minutes": 10, "keep_commands": True, "keyboard": "de"}); check(s == 200 and "/etc/arknas/commands" in v("bash -lc 'echo $HISTFILE'") and "udiaeresis" in v("dumpkeys -C /dev/tty1 | grep 'keycode  26'"), f"it's used at once {s} {v('dumpkeys -C /dev/tty1 | grep -m1 -E \"keycode +26\"')}")
    v("printf 'echo one\\n' > /etc/arknas/commands; chmod 600 /etc/arknas/commands"); v("sync"); p.v.off(); p.on(); b2 = S["Browser"](p); poll(lambda: b2("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200, 90, 2)
    check(v("ls /run/arknas/keep-commands 2>/dev/null").strip() and "echo one" in v("cat /etc/arknas/commands 2>/dev/null"), "and kept over a restart")
    s, r = b2("DELETE", "/system/commands"); check(s in (200, 204) and not v("ls /etc/arknas/commands 2>/dev/null").strip(), f"until they're forgotten {s} {r}")
    r = v("systemctl --failed --no-legend; " + S["FAULTS"]); check(not r, "nothing failed " + r); p.v.off()
