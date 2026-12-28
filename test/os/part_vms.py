"""Machines, kept cores and the start menu in the emulated PC. To run it, add to the parts in storage.py:
"vmmore": lambda: __import__("part_vms").machines(globals()), "startmenu": lambda: __import__("part_vms").menu(globals())"""
import json, re, time


def _ready(S, name, spares, big=False, more=()):
    """A started array with the pool fast, and somebody signed in. Gives the PC, its shell, its pages and a way to restart it."""
    PC, Browser, W, sh, must, check = S["PC"], S["Browser"], S["W"], S["sh"], S["must"], S["check"]
    class Mine(PC):
        mem = 6144 if big else 3072
    Mine.more = list(more); p = Mine("03", name, spares); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); pw = "long enough"; box = [Browser(p)]
    b = lambda *a, **k: box[0](*a, **k)
    s, r = b("POST", "/auth/setup", {"name": "anna", "password": pw}); check(s == 200, f"signed in {s}")
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar"); must(p.do("settings set --check off --mover-every never")); must(p.do("array import --from /run/config")); must(p.do("array start")); must(p.do(f"pool create fast --disk {spares[0][0]} --erase {spares[0][0]} --fs xfs"))

    def sign():
        for _ in range(100):
            try:
                box[0] = Browser(p); s, _r = b("POST", "/auth/login", {"name": "anna", "password": pw})
                if s == 200: return True
            except Exception: pass
            time.sleep(3)

    def again():
        old = v("cat /proc/sys/kernel/random/boot_id"); v("sync; systemd-run -q --on-active=1 systemctl reboot"); end = time.time() + 900
        while time.time() < end:
            time.sleep(5)
            try: now = p.v.ssh("cat /proc/sys/kernel/random/boot_id", timeout=10).strip()
            except Exception: continue
            if len(now) == 36 and now != old: return sign()
    return p, v, b, box, pw, again


def machines(S, brief=False):
    """What the pages for machines can do: usage, addresses, discs, devices and disks while one runs, hibernating, copies, templates and disks of other programs.
    brief: only that machines of all kinds start and stop, without a system in them. That also works on slow computers."""
    check, poll, FAULTS, Browser, must = S["check"], S["poll"], S["FAULTS"], S["Browser"], S["must"]
    p, v, b, box, pw, again = _ready(S, "vmbrief" if brief else "vmmore", [("DRIVEA", 14000)], True, ["-device", "usb-tablet,bus=x.0,port=3"])
    b("PUT", "/shares/domains", {"name": "domains", "placement": {"primary": "pool:fast"}}); b("PUT", "/shares/isos", {"name": "isos", "placement": {"primary": "pool:fast"}})
    s, r = b("GET", "/vms/settings"); check(s == 200 and r["network"] == "virbr0" and r["end"] == "stop" and not r["hold"], f"the usual settings {s} {r}")
    svc = {"enabled": True, "pool": "fast", "stop_seconds": 60, "folder": "/mnt/user/domains", "discs": "/mnt/user/isos"}; b("PUT", "/vms/settings", svc)
    view = lambda: b("GET", "/vms")[1]; of = lambda n: next((m for m in (view() or {}).get("machines", []) if m["name"] == n), {"state": "gone"}); runs = lambda: poll(lambda: view().get("state") == "running", 180); st = lambda n, *w, t=120: poll(lambda: of(n)["state"] in w and not of(n).get("busy"), t)
    check(runs() and view().get("qemu") and view().get("libvirt"), f"machines can run, and the versions are known {view().get('libvirt')} {view().get('qemu')}")
    nets = v("ip -4 -br addr show virbr0; ip -4 -br addr show virbr1"); check("192.168.122.1/" in nets and "192.168.123.1/" in nets, f"both networks are there {nets}")

    # What one can choose
    s, r = b("GET", "/vms/systems"); check(s == 200 and len(r["systems"]) > 12 and r["templates"] == [], f"systems to choose from {s}")
    bad = [x["key"] for x in r["systems"] if b("GET", "/vms/new?os=" + x["key"])[0] != 200]; check(not bad, f"each has starting values {bad}")
    s, r = b("GET", "/vms/choices"); check(s == 200 and any("q35" in x for x in r["hardware"]) and any("i440fx" in x for x in r["hardware"]) and r["models"], f"versions of the hardware and processors {s} {len(r['hardware'])} {len(r['models'])}"); drives = r["drives"]; check(not any("DRIVEA" in x["file"] or "T03" in x["file"] for x in drives), f"none of the server's own drives is offered {drives}")
    # Each system's values make a machine that QEMU really starts.
    for k in ("windows11", "windows7", "windowsxp", "freebsd", "other"):
        x = b("GET", "/vms/new?os=" + k)[1]; x.update(name="try " + k, memory_mb=256, cpus=1); x["disks"] = [{**d, "file": f"/mnt/user/domains/try/{k}.img", "new_gb": 1} if d["kind"] == "disk" else d for d in x["disks"]]
        s, r = b("PUT", "/vms/machines", x)
        if not check(s == 200, f"a machine for {k} {s} {r if s != 200 else ''}"): continue
        i = r["machine"]["id"]; s, r = b("POST", f"/vms/machines/{i}/start", wait=90); ok = st("try " + k, "running", t=40); time.sleep(3); check(s == 200 and ok and of("try " + k)["state"] == "running", f"and it starts {s} {r if s != 200 else ''} {b('GET', f'/vms/machines/{i}/log')[1][-400:] if not ok else ''}")
        if brief:
            r = S["rfb"](box[0], f"/vms/machines/{i}/screen"); check(b"RFB 003" in r, f"its screen {r[-60:]}"); s, r = b("GET", f"/vms/machines/{i}/use"); check(s == 200 and r["memory_bytes"] > 0, f"what it uses {s} {r}")
        s, r = b("POST", f"/vms/machines/{i}/end"); ok = st("try " + k, "stopped"); check(s == 200 and ok, f"and it's switched off {s} {r}"); s, r = b("DELETE", f"/vms/machines/{i}?disks=1"); check(s == 200, f"and removed {s} {r}")
    if brief:
        check(again() and runs(), "after a restart of the server, machines can run again"); r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off(); return

    # The machine runs ArkNAS itself, so that it has a network and memory worth keeping.
    v("mkdir -p /mnt/user/domains/ark; S=/dev/$(lsblk -ndo NAME,SERIAL,SIZE,TRAN | grep usb | cut -d' ' -f1 | head -1); dd if=$S of=/mnt/user/domains/ark/disk1.img bs=4M conv=sparse; chown 99:100 /mnt/user/domains/ark/disk1.img; head -c 5000000 /dev/urandom > /mnt/user/isos/one.iso; head -c 5000000 /dev/urandom > /mnt/user/isos/two.iso", 900)
    s, m = b("GET", "/vms/new?os=debian"); m.update(name="ark", memory_mb=1536, cpus=2, threads=2, web="http://[address]/", size="1280x720", clipboard=True, keyboard="de"); m["disks"][0].update(file="/mnt/user/domains/ark/disk1.img", bus="usb"); m["disks"][0].pop("new_gb"); m["disks"][1]["file"] = "/mnt/user/isos/one.iso"
    s, r = b("PUT", "/vms/machines", m); check(s == 200, f"a machine with more settings {s} {r if s != 200 else ''}"); m = r["machine"]; me = "/vms/machines/" + m["id"]; back = {k: m.get(k) for k in ("threads", "web", "size", "clipboard", "keyboard", "system")}; check(back == {"threads": 2, "web": "http://[address]/", "size": "1280x720", "clipboard": True, "keyboard": "de", "system": "debian"}, f"they're kept {back}")
    s, r = b("POST", me + "/start", wait=90); check(s == 200 and st("ark", "running"), f"it starts {s} {r} {b('GET', me + '/log')[1][-600:]}")
    k = poll(lambda: (lambda x: x["networks"][0]["addresses"] and x)(of("ark")), 400, 5) or of("ark"); check(k["networks"][0]["addresses"] and k["addresses_from"] == "seen", f"the server sees its address {k.get('networks')} {k.get('addresses_from')}")
    u = poll(lambda: of("ark").get("use"), 30); check(u and u["memory_bytes"] > 1 << 26 and u["read_bytes"] > 0 and "read_rate" in u, f"what it uses stands in the list {u}")
    s, r = b("GET", me + "/log"); check(s == 200 and "qemu" in r, f"its log {s} {str(r)[:80]}")

    # While it runs
    disc = next(x for x in of("ark")["drives"] if x["kind"] == "disc"); t = disc["target"]; inside = lambda: v(f"virsh domblklist ark --details | awk '$3==\"{t}\" {{print $4}}'")
    s, r = b("POST", me + "/disc", {"target": t, "file": ""}); check(s == 200 and inside() in ("", "-") and not next(x for x in of("ark")["drives"] if x["target"] == t)["file"], f"the disc is ejected {s} {r} {inside()}")
    s, r = b("POST", me + "/disc", {"target": t, "file": "/mnt/user/isos/two.iso"}); check(s == 200 and "two.iso" in inside() and "two.iso" in b("GET", me)[1]["text"], f"another is put in, also for the next start {s} {r} {inside()}")
    s, r = b("POST", me + "/disc", {"target": t, "file": "/etc/shadow"}); check(s != 200, f"but no other file of the server {s} {r}")
    usb = next((d["id"] for d in b("GET", "/vms/devices")[1] if d["kind"] == "usb" and not d.get("busy")), ""); s, r = b("POST", me + "/plug", {"usb": usb, "in": True}); check(usb and s == 200 and of("ark")["plugged"] == [usb] and "hostdev" in v("virsh dumpxml ark"), f"a USB device is plugged in {usb} {s} {r}"); s, r = b("POST", me + "/plug", {"usb": usb, "in": False}); check(s == 200 and not of("ark")["plugged"], f"and out {s} {r}")
    was = next(x for x in of("ark")["drives"] if x["kind"] == "disk"); gb = -(-was["bytes"] // 2**30) + 2; s, r = b("POST", me + "/grow", {"target": was["target"], "gb": gb}, wait=60); check(s == 200 and v("stat -c %s /mnt/user/domains/ark/disk1.img") == str(gb << 30) and poll(lambda: str(gb << 30) in v(f"virsh domblkinfo ark {was['target']}"), 20), f"its disk becomes larger {s} {r}"); s, r = b("POST", me + "/grow", {"target": was["target"], "gb": 1}); check(s != 200, f"and never smaller {s}")

    # Hibernating
    answers = lambda: "".join(v(f"curl -sk -m 2 https://{i}/api/v1/auth; true") for i in of("ark")["networks"][0]["addresses"])
    s, r = b("POST", me + "/save"); check(s == 200 and st("ark", "saved", t=300), f"it's hibernated {s} {r} {of('ark').get('failed')} {v('ls -las /mnt/fast/.arknas-vms/save')[-600:]}"); pid = v("pgrep -fc '[q]emu-system.*ark' ; true"); check(pid in ("0", ""), f"and doesn't run any more {pid}")
    s, r = b("POST", me + "/copy", {"name": "no", "whole": False}); check(s != 200, f"meanwhile it isn't copied {s} {r}"); s, r = b("POST", me + "/snapshots", {"name": "no", "comment": "", "whole": False}); check(s != 200, f"and gets no snapshot {s}")
    t0 = time.time(); b("POST", me + "/start"); ok = st("ark", "running", t=200); ip = of("ark")["networks"][0]["addresses"]; alive = poll(lambda: '"server"' in answers(), 60, 2); check(ok and alive and "reason=" not in v("tail -3 /var/log/libvirt/qemu/ark.log | grep crashed; true"), f"it goes on where it was, after {time.time() - t0:.0f} s {ip} {ok} {alive}")
    b("PUT", "/vms/settings", {**svc, "end": "save"}); s, q = b("GET", "/vms/new?os=linux"); isinstance(q, dict) or print("no answer:", s, q, v("systemctl status arknas-manager | head -12; free -m; journalctl -b -u arknas-manager -o cat | tail -15")); q.update(name="plain", memory_mb=256, disks=[], end="stop", start=False); q = b("PUT", "/vms/machines", q)[1]["machine"]; b("POST", f"/vms/machines/{q['id']}/start"); st("plain", "running")
    check(again() and runs() and st("ark", "running", t=300), f"after a restart of the server, the one that was hibernated goes on by itself {of('ark')['state']} {v('journalctl -b -1 -u arknas-manager -o cat | tail -15') if of('ark')['state'] != 'running' else ''}"); check(of("plain")["state"] == "stopped", f"the one with its own choice was shut down {of('plain')['state']}"); check('"server"' in (poll(lambda: answers(), 300, 2) or ""), "its system still answers")
    b("PUT", "/vms/settings", {**svc, "end": "stop"}); b("POST", me + "/save"); st("ark", "saved", t=300); s, r = b("POST", me + "/forget"); check(s == 200 and st("ark", "stopped") and not v("ls -A /mnt/fast/.arknas-vms/save 2>/dev/null; true"), f"a kept state can be forgotten {s} {r}")

    # Copies, templates, disks of other programs
    s, r = b("POST", me + "/copy", {"name": "ark two", "whole": False}, wait=60); check(s == 200 and st("ark two", "stopped", t=300), f"a copy {s} {r} {of('ark two')}"); x, y = b("GET", me)[1]["machine"], b("GET", "/vms/machines/" + of("ark two").get("id", "x"))[1].get("machine", {}); check(y and y["id"] != x["id"] and y["networks"][0]["mac"] != x["networks"][0]["mac"] and y["disks"][0]["file"] != x["disks"][0]["file"] and not v(f"cmp '{x['disks'][0]['file']}' '{y['disks'][0]['file']}'", 600), "has its own number, address and disk with the same content"); b("DELETE", f"/vms/machines/{y.get('id')}?disks=1")
    s, r = b("POST", me + "/template", {"name": "small ark"}); check(s == 200 and [t["name"] for t in r["templates"]] == ["small ark"], f"a template {s} {r if s != 200 else ''}"); s, x = b("GET", "/vms/new?os=template%3Asmall%20ark"); check(s == 200 and x["memory_mb"] == 1536 and not x.get("id") and not x["disks"][0]["file"] and not x["networks"][0].get("mac"), f"gives its values without its files {s}"); s, r = b("DELETE", "/vms/templates/small%20ark"); check(s == 200 and not r["templates"], "and goes again")
    v("cd /mnt/user/domains && head -c 30000000 /dev/urandom > src.raw && truncate -s 1G src.raw && for f in qcow2 vmdk vhdx vdi; do qemu-img convert -O $f src.raw src.$f; done; qemu-img convert -O vpc src.raw src.vhd; xz -0 -k src.qcow2; sha256sum src.* > /run/srcs", 600)
    for f in ("src.raw", "src.qcow2", "src.vmdk", "src.vhdx", "src.vhd", "src.vdi", "src.qcow2.xz"):
        name = "from " + f.replace(".", " "); s, i = b("GET", "/vms/image?file=/mnt/user/domains/" + f); x = b("GET", "/vms/new?os=homeassistant")[1]; x.update(name=name, memory_mb=256); x["disks"][0].update(file=f"/mnt/user/domains/{name}/disk1.img", new_gb=2)
        s2, r = b("POST", "/vms/new", {"machine": x, "from": "/mnt/user/domains/" + f}); ok = poll(lambda: of(name)["state"] == "stopped", 300, 2); same = v(f"cmp -n 1073741824 /mnt/user/domains/src.raw '/mnt/user/domains/{name}/disk1.img' && stat -c %s '/mnt/user/domains/{name}/disk1.img'", 300); check(s == s2 == 200 and ok and same == str(2 << 30), f"a disk as {f} {s} {i} {s2} {r.get('error', '')} {same} {[t.get('error') for t in b('GET', '/vms/tasks')[1]]}"); b("DELETE", f"/vms/machines/{of(name).get('id')}?disks=1")
    check(v("cd /mnt/user/domains && sha256sum -c --quiet /run/srcs && echo same", 300) == "same", "the originals stay as they were")
    v("printf 'KDMV nonsense' > /mnt/user/domains/bad.vmdk; qemu-img create -f qcow2 -b /etc/shadow -F raw /mnt/user/domains/trap.qcow2"); bad = []
    for f in ("bad.vmdk", "trap.qcow2"):
        x = b("GET", "/vms/new?os=linux")[1]; x.update(name="trap", memory_mb=256); x["disks"] = [{**x["disks"][0], "file": "/mnt/user/domains/trap/disk1.img"}]; b("POST", "/vms/new", {"machine": x, "from": "/mnt/user/domains/" + f}); time.sleep(8); bad += [f] if of("trap")["state"] != "gone" else []
    check(not bad and not v("ls /mnt/user/domains/trap 2>/dev/null; true"), f"a broken one, and one that leads to a file of the server, make no machine {bad}")

    # Rights, holding, all at once
    b("PUT", "/users/ben", {"role": "viewer", "password": pw, "own_password": pw}); ben = Browser(p); s0, r0 = ben("POST", "/auth/login", {"name": "ben", "password": pw}); check(s0 == 200, f"another one signs in {s0} {r0}"); x = b("GET", me)[1]["machine"]; s, r = ben("PUT", "/vms/machines", {**x, "qemu": ["-name", "evil"]}); check(s == 403, f"only administrators write lines for QEMU {s} {r}"); s, r = b("PUT", "/vms/machines", {**x, "qemu": ["-global", "isa-fdc.fallback=none"]}); check(s == 200 and b("GET", me)[1]["machine"].get("qemu") == ["-global", "isa-fdc.fallback=none"], f"and they can {s} {r if s != 200 else ''}"); s, r = b("PUT", "/vms/machines", {**b("GET", me)[1]["machine"], "qemu": []}); check(s == 200 and not b("GET", me)[1]["machine"].get("qemu"), "and take them away")
    b("PUT", me + "/start", {"start": True, "order": 1, "wait_seconds": 0}); b("PUT", "/vms/settings", {**svc, "hold": True}); v("systemctl restart arknas-manager"); time.sleep(10); box[0] = Browser(p); b("POST", "/auth/login", {"name": "anna", "password": pw}); runs(); time.sleep(20); check(of("ark")["state"] == "stopped" and view().get("hold"), f"on hold, none starts by itself {of('ark')['state']}"); b("PUT", "/vms/settings", {**svc, "hold": False})
    s, r = b("POST", "/vms/all/start"); check(s == 200 and st("ark", "running") and st("plain", "running"), f"all are started {s} {r}"); poll(lambda: of("ark")["networks"][0]["addresses"], 300, 5); time.sleep(20); s, r = b("POST", "/vms/all/stop"); check(s == 200 and st("ark", "stopped", t=240), f"and asked to shut down {s} {r} {of('ark')['state']}"); b("POST", f"/vms/machines/{q['id']}/end"); st("plain", "stopped")
    # The network that leads nowhere
    x = b("GET", me)[1]["machine"]; x["networks"][0]["to"] = "virbr1"; s, r = b("PUT", "/vms/machines", x); b("POST", me + "/start"); k = poll(lambda: (lambda x: x["networks"][0]["addresses"] and x)(of("ark")), 400, 5); check(s == 200 and k and k["networks"][0]["addresses"][0].startswith("192.168.123."), f"a machine in the network among machines {s} {r if s != 200 else ''} {k and k['networks']} {v('virsh net-dumpxml machines 2>&1; virsh domiflist ark')[:500]}"); check("REJECT" in v("iptables-save | grep virbr1; nft list ruleset | grep -A3 virbr1").upper() or "DROP" in v("nft list ruleset | grep -i virbr1").upper(), "nothing goes out from it"); b("POST", me + "/end"); st("ark", "stopped")
    s, r = b("GET", "/vms/drivers"); check(s == 200 and r["here"] == [], f"no drivers are loaded by themselves {s} {r}")
    s, r = b("DELETE", me + "?disks=1"); check(s == 200 and not v("ls /mnt/user/domains/ark 2>/dev/null; true"), f"it's removed with its disk {s} {r}")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def menu(S):
    """Kept cores on the page of all cores, own boot options with notes, the former ones, and the menu at the start."""
    check, poll, FAULTS = S["check"], S["poll"], S["FAULTS"]
    p, v, b, box, pw, again = _ready(S, "startmenu", [("DRIVEA", 4000)])
    seen = lambda: b("GET", "/system/boot")[1]; line = lambda: v("cat /proc/cmdline"); good = lambda: poll(lambda: seen()["state"] == "", 400, 5)
    x = seen(); check(x["menu"]["memory"] and x["menu"]["usual"] == "" and x["menu"]["wait_seconds"] > 0 and not x.get("former"), f"the menu at first {x.get('menu')}"); check({o["group"] for o in x["all"]} == {"trouble", "machines"}, "options in groups")
    s, r = b("POST", "/system/boot/look", {"use": ["wide-cards"], "own": [{"options": "arktest=1", "note": "a test"}]}); check(s == 200 and "pci=realloc" in r["line"] and "arktest=1" in r["line"] and seen()["settings"]["use"] == [], f"what the next start would use {s} {r}"); s, r = b("POST", "/system/boot/look", {"own": [{"options": "init=/bin/sh", "note": ""}]}); check(s == 200 and r.get("error"), f"and why something isn't possible {r}")
    s, r = b("PUT", "/system/cores", {"rows": [], "kept": "4-5"}); check(s == 200 and r["coming"] == "4-5" and seen()["settings"]["cores"] == "4-5" and seen()["state"] == "waiting", f"cores are kept on the page of all cores {s} {r.get('error') or r.get('coming')}"); s, r = b("PUT", "/system/cores", {"rows": [], "kept": "0-5"}); check(s != 200, f"but never all {s} {r}")
    s, r = b("PUT", "/system/boot", {**seen()["settings"], "use": ["awake-ports"], "own": [{"options": "arktest=1", "note": "for a test"}]}); check(s == 200 and r["settings"]["own"] == [{"options": "arktest=1", "note": "for a test"}], f"own options with notes {s} {r.get('error')}")
    s, r = b("PUT", "/system/boot/menu", {"wait_seconds": 7, "usual": ""}); check(s == 200 and r["menu"]["wait_seconds"] == 7, f"the menu waits longer {s} {r.get('error')}"); s, r = b("PUT", "/system/boot/menu", {"wait_seconds": 0, "usual": ""}); check(s != 200, "and always a little")
    check(again() and "pcie_port_pm=off" in line() and "arktest=1" in line() and v("cat /sys/devices/system/cpu/isolated") == "4-5" and b("GET", "/system/cores")[1]["reserved"] == "4-5", f"the next start has all of it {line()}"); check(good(), "and it's kept"); check("Memtest" in p.v.console() or "safe mode" in p.v.console(), "the menu shows the new entries " + repr([p.v.console()[m.start()-60:m.end()+90] for m in re.finditer("ArkNAS", p.v.console())][-12:]))
    b("PUT", "/system/boot", {**seen()["settings"], "use": ["no-queue"], "own": []}); f = seen().get("former"); check(f and f["use"] == ["awake-ports"] and f["own"][0]["note"] == "for a test", f"the former ones are remembered {f}"); s, r = b("PUT", "/system/boot", f); check(s == 200 and r["settings"]["use"] == ["awake-ports"] and r["state"] in ("", "waiting"), f"and come back {s} {r.get('state')}")
    s, r = b("PUT", "/system/boot/menu", {"wait_seconds": 3, "usual": "safe"}); check(s == 200 and again() and "arknas.safe=1" in line(), f"safe mode by itself {s} {line()}"); k = [b("GET", x) for x in ("/docker", "/vms", "/array")]; check(all(x[0] == 200 for x in k), f"its pages work {[x[0] for x in k]}"); print("safe:", b("GET", "/system/start")[1])
    s, r = b("PUT", "/system/boot/menu", {"wait_seconds": 3, "usual": ""}); check(s == 200 and again() and "arknas.safe=1" not in line(), f"and back to the usual {s} {line()}")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()


def wayin(S):
    """Forgotten password and lost network, as chosen in the menu at the start, with the server's own keyboard."""
    check, poll, FAULTS, Browser = S["check"], S["poll"], S["FAULTS"], S["Browser"]
    p, v, b, box, pw, again = _ready(S, "wayin", [("DRIVEA", 4000)])
    issue = lambda: v("cat /etc/issue.d/arknas-way-in.issue 2>/dev/null")
    def up(entry):  # with the keyboard: down to this entry, and Enter
        old = v("cat /proc/sys/kernel/random/boot_id"); seen = p.v.console().count("ArkNAS: forgotten password"); v("sync; systemd-run -q --on-active=1 systemctl reboot"); end = time.time() + 900
        key = lambda k: (p.v.qmp("send-key", keys=[{"type": "qcode", "data": k}]), time.sleep(0.4))
        if not poll(lambda: p.v.console().count("ArkNAS: forgotten password") > seen, 400, 0.3): return print("no menu:", repr(p.v.console()[-600:]))
        for _ in range(entry): key("down")
        key("ret")
        while time.time() < end:
            time.sleep(5)
            try: now = v("cat /proc/sys/kernel/random/boot_id", 10).strip()
            except Exception: continue
            if len(now) == 36 and now != old: return True
    s, r = Browser(p)("POST", "/auth/forgotten", {"code": "AAAAA-AAAAA", "name": "anna", "password": "another long one"}); check(s == 409 and not issue(), f"usually there's no such way {s} {r}")
    check(up(4) and "arknas.help=password" in v("cat /proc/cmdline"), "forgotten password is chosen in the menu"); m = re.search(r"is  (\S{5}-\S{5})", poll(issue, 120, 3) or ""); check(m, f"the server's screen shows a code {issue()!r}")
    c = Browser(p); check(poll(lambda: c("GET", "/auth")[1].get("forgotten"), 60, 3), "the page offers it"); s, r = c("POST", "/auth/forgotten", {"code": "AAAAA-AAAAA", "name": "anna", "password": "another long one"}); check(s == 403, f"another code isn't taken {s}")
    v("systemctl restart arknas-manager"); time.sleep(5); c = Browser(p); s, r = c("POST", "/auth/forgotten", {"code": m.group(1).lower(), "name": "anna", "password": "another long one"}); check(s == 200 and r["user"] == "anna", f"a new password with the code {s} {r}"); check(not issue(), "and the code is gone")
    s, r = Browser(p)("POST", "/auth/login", {"name": "anna", "password": pw}); check(s != 200, f"the old one isn't good any more {s}"); s, r = Browser(p)("POST", "/auth/forgotten", {"code": m.group(1), "name": "anna", "password": "a third long one"}); check(s == 409, f"it works once {s}")
    s, n = c("GET", "/notices"); check("new password" in str(n), f"it's told {str(n)[:300]}"); a = json.loads(v("arknas array status --json")); check(a["state"] == "started", f"storage is as usual {a['state']}")
    s, r = c("GET", "/firewall"); print("firewall", s, str(r)[:300]); v("printf 'x' > /dev/null"); before = v("ls /etc/arknas"); cfg = c("GET", "/network")[1]; print("network", str(cfg)[:400]); v("test -f /etc/arknas/firewall.toml || echo '# made for the test' > /etc/arknas/firewall.toml; arknas-system settings save")
    old = v("cat /proc/sys/kernel/random/boot_id"); up(5); end = time.time() + 600; gone = False
    while time.time() < end and not gone:
        time.sleep(6)
        try: gone = "arknas.help" not in v("cat /proc/cmdline", 10) and "made for the test" not in v("cat /etc/arknas/firewall.toml 2>/dev/null", 10)
        except Exception: pass
    check(gone, f"the network and the firewall are as after installing, after a second restart {v('cat /proc/cmdline; journalctl -b -u arknas-manager -o cat | tail -15')}")
    c = Browser(p); s, r = poll(lambda: (lambda x: x if x[0] == 200 else None)(c("POST", "/auth/login", {"name": "anna", "password": "another long one"})), 90, 3) or (0, 0); check(s == 200, f"the users stay {s}")
    s, r = c("GET", "/system/config"); check("Network and Firewall" in str(r.get("undo")), f"and it can be undone {s} {str(r)[:300]}")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, "nothing failed " + r); p.v.off()
