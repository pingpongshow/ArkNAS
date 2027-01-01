"""Graphics cards for programs: a list with a gpu.toml, a container and a group that are set up for a
card, changed to another one, and go on when it's gone. The card is a stand-in: files where the
kernel has those of an AMD card, and a harmless device under its name.

Run: run.sh storage-gpus."""
import io, json, os, tarfile

APPS = {
    "apps/one.toml": 'title = "One"\nkind = "Media"\nabout = "One."\n[app]\nimage = "127.0.0.1:5000/web:latest"\noptions = "--init"\n[[app.devices]]\noutside = "/dev/dri"\n[[app.variables]]\nname = "MODE"\nvalue = "slow"\n',
    "apps/two.toml": 'title = "Two"\nkind = "Media"\nabout = "Two."\n[group]\nno_page = true\nenv = "TZ={zone}\\n"\ncompose = """\nservices:\n  web:\n    image: 127.0.0.1:5000/web:latest\n    environment: [\\"TZ=${TZ}\\"]\n  sound:\n    image: 127.0.0.1:5000/web:latest\n"""\n',
    "gpu.toml": '[[one]]\ncard = "nvidia"\n[[one]]\ncard = "amd"\nimage = "127.0.0.1:5000/webrocm:latest"\ncompute = true\nvalues = { MODE = "fast" }\n[[two]]\ncard = "amd"\n[two.containers.web]\n[two.containers.sound]\nimage = "127.0.0.1:5000/webrocm:latest"\ncompute = true\n',
    "gpu-images.toml": '[[image]]\nnames = ["127.0.0.1:5000/other"]\n[[image.gpu]]\ncard = "amd"\n',
}


def gpus(g):
    for k in ("Images", "check", "must", "poll", "start_", "sh", "FAULTS"): globals()[k] = g[k]
    p, v, b, pw = start_("gpus", [("DRIVEA", 4000)])
    sh(f"tar -C {p.dir} -cf /tmp/gpu-{os.getpid()}.tar config"); p.v.put(f"/tmp/gpu-{os.getpid()}.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar"); must(p.do("array import --from /run/config")); must(p.do("array start")); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs"))
    reg = Images(p); reg.make("web", "one"); reg.make("webrocm", "rocm"); reg.make("other", "other")
    v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}; sleep 1")
    for n in ("appdata", "system"): b("PUT", "/shares/" + n, {"name": n, "placement": {"primary": "pool:cache"}})
    b("PUT", "/docker/settings", {"enabled": True, "pool": "cache"}); check(poll(lambda: b("GET", "/docker")[1].get("state") == "running", 120), "Docker runs")

    def done(r, seconds=240):
        s, x = r
        if s != 200: return f"{s} {x}"
        if not (x or {}).get("task"): return ""
        t = poll(lambda: (lambda s, t: t if s == 200 and t["state"] not in ("waiting", "running") else None)(*b("GET", "/tasks/" + x["task"]["id"])), seconds, .5)
        return "it takes too long" if not t else t.get("error", "")
    ask = lambda n: json.loads(v(f"docker inspect {n}") or "[]")[0]
    def of(n):
        x = ask(n); h = x["HostConfig"]
        return {"image": x["Config"]["Image"].split("/")[-1], "devices": sorted(d["PathOnHost"] for d in h["Devices"] or []), "groups": sorted(h["GroupAdd"] or []), "env": x["Config"]["Env"], "runs": x["State"]["Running"], "id": x["Id"]}

    raw = io.BytesIO()
    with tarfile.open(fileobj=raw, mode="w:gz") as t:
        for n, text in APPS.items(): i = tarfile.TarInfo(n); d = text.encode(); i.size = len(d); t.addfile(i, io.BytesIO(d))
    s, l = b("GET", "/docker/sources"); o = next(x for x in l if x["id"] == "arknas")
    b("PUT", "/docker/sources", [{n: o[n] for n in ("id", "title", "address", "off")}, {"id": "g", "title": "G", "address": "https://example.org/g.tar.gz", "off": False}], 150)
    s, l = b("POST", "/docker/sources/g/file", raw.getvalue(), 60); x = next((x for x in l if x["id"] == "g"), {}) if s == 200 else {}
    check(x.get("apps") == 2 and not x.get("skipped") and not x.get("newer"), f"the list with gpu.toml is read {s} {str(l)[:300]}")

    # Without a card
    s, r = b("GET", "/docker/store/g.one"); check(r["app"]["gpu"] == {"card": "none"} and [o["have"] for o in r["gpus"]["options"]] == [False, False], f"without a card, the processor is chosen {s} {r.get('gpus')} {r['app'].get('gpu')}")

    # The stand-in for a card of AMD
    v("d=/run/pci; mkdir -p $d; cp -a /sys/bus/pci/devices/. $d/; c=$d/0000:aa:00.0; mkdir -p $c/drm/renderD200 $c/drm/card9; echo 0x1002 > $c/vendor; echo 0x030000 > $c/class; mount --bind $d /sys/bus/pci/devices; mkdir -p /dev/dri; mknod /dev/dri/renderD200 c 1 3; mknod /dev/dri/card9 c 1 3; [ -e /dev/kfd ] || mknod /dev/kfd c 1 3; chgrp render /dev/dri/renderD200 /dev/kfd; chgrp video /dev/dri/card9")
    render, video = v("getent group render").split(":")[2], v("getent group video").split(":")[2]
    s, r = b("GET", "/docker/store/g.one"); a = r["app"]
    check(a["gpu"]["card"] == "amd" and a["image"].endswith("webrocm:latest") and r["gpus"]["options"][1]["ready"], f"the server's card is chosen {a}")
    all_ = ["/dev/dri/card9", "/dev/dri/renderD200", "/dev/kfd"]
    r = done(b("PUT", "/docker/apps", {"app": a})); x = of("one")
    check(not r and x["runs"] and x["image"] == "webrocm:latest" and x["devices"] == all_ and x["groups"] == sorted([render, video]) and "MODE=fast" in x["env"] and "MODE=slow" not in x["env"], f"a container gets the card {r} {x}")
    s, c = b("GET", "/docker/gpus?from=g/one"); check(s == 200 and len(c["options"]) == 2 and c["image"].endswith("/web:latest"), f"its page has the choice {s} {c}")
    a = b("GET", "/docker/apps/one")[1]["app"]; r = done(b("PUT", "/docker/apps", {"app": {**a, "gpu": {"card": "none"}, "image": c["image"]}, "was": "one"}))
    y = poll(lambda: (lambda y: y if y["id"] != x["id"] and y["runs"] else None)(of("one")), 60) or of("one")
    check(not r and y["image"] == "web:latest" and not y["devices"] and not y["groups"] and "MODE=slow" in y["env"], f"nothing is left of the card {r} {y}")

    # Containers that weren't made from a list: known by their image, and by gpu-images.toml
    s, c = b("GET", "/docker/gpus?from=&image=127.0.0.1:5000/web"); check(s == 200 and [o["card"] for o in c["options"]] == ["nvidia", "amd"] and c["image"].endswith("/web:latest"), f"an image of the list has its choice {s} {c}")
    s, d = b("GET", "/docker/gpus?image=127.0.0.1:5000/other"); check(s == 200 and [(o["card"], o["ready"]) for o in d["options"]] == [("amd", True)], f"another image that the list knows too {s} {d}")
    s, d = b("GET", "/docker/gpus?image=127.0.0.1:5000/unknown"); check(s == 200 and d["options"] == [], f"and one that it doesn't know has none {s} {d}")
    mine = {"name": "mine", "image": "127.0.0.1:5000/web:latest", "network": "bridge", "restart": "never", "start": False, "options": "--init --gpus=all"}
    r = done(b("PUT", "/docker/apps", {"app": mine})); seen = lambda n: next((x for x in b("GET", "/docker")[1]["apps"] if x["name"] == n), {}); q = seen("mine")
    check("Nvidia" in r and q.get("lacks_card") == "nvidia", f"one for Nvidia's card says that there is none {r} {q}")
    o = {k: w for k, w in c["options"][1].items() if k not in ("note", "have", "ready")}; r = done(b("PUT", "/docker/apps", {"app": {**mine, "image": o["image"], "gpu": o}, "was": "mine" if q else ""})); done(b("POST", "/docker/apps/mine/start")); x = poll(lambda: (lambda x: x if x["runs"] else None)(of("mine")), 60) or of("mine")
    check(not r and x["image"] == "webrocm:latest" and x["devices"] == all_ and not ask("mine")["HostConfig"]["DeviceRequests"] and not seen("mine").get("lacks_card"), f"with another card chosen it runs with that one {r} {x}")

    # A group
    s, r = b("GET", "/docker/store/g.two"); w = r["stack"]; check(w["gpu"]["card"] == "amd", f"a group too {w.get('gpu')}")
    s, k = b("POST", "/docker/compose/look", {**w}); check(s == 200 and not k["problems"] and any(q["image"].endswith("webrocm:latest") for q in k["containers"]), f"what it makes is shown with the card's image {s} {k}")
    r = done(b("PUT", "/docker/stacks/two", {**w, "go": True})); x, y = of("two-web-1"), of("two-sound-1")
    check(not r and x["runs"] and y["runs"] and x["image"] == "web:latest" and x["devices"] == all_[:2] and y["image"] == "webrocm:latest" and y["devices"] == all_ and y["groups"] == sorted([render, video]), f"each container gets what it needs {r} {x} {y}")
    w = b("GET", "/docker/stacks/two")[1]; r = done(b("PUT", "/docker/stacks/two", {**{k: w[k] for k in ("name", "compose", "env", "start")}, "from": "g/two", "go": True}))
    check(not r and b("GET", "/docker/stacks/two")[1].get("gpu", {}).get("card") == "amd", f"a change that doesn't say it leaves the card {r}")

    # The card is gone: they go on with the processor
    v("umount /sys/bus/pci/devices; rm -f /dev/dri/renderD200 /dev/dri/card9 /dev/kfd"); r = done(b("POST", "/docker/stacks/two/start")); y = poll(lambda: (lambda y: y if y["runs"] and not y["devices"] else None)(of("two-sound-1")), 60)
    check(not r and y and y["image"] == "webrocm:latest", f"without its card, the group starts all the same {r} {y}")
    g = next(x for x in b("GET", "/docker")[1]["stacks"] if x["name"] == "two"); check(seen("mine").get("lacks_card") == "amd" and g.get("lacks_card") == "amd" and not seen("one").get("lacks_card"), f"both say that the card isn't there {seen('mine')} {g}")
    r = done(b("PUT", "/docker/stacks/two", {**w, "gpu": {"card": "none"}, "go": True})); y = of("two-sound-1"); check(not r and y["image"] == "web:latest" and y["runs"], f"and none is the usual image again {r} {y}")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r.strip(), "nothing failed " + r); p.v.off()
