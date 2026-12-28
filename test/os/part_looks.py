"""What came with 0.2: templates and more settings of containers, the look of the home page, and the plugins for graphics."""
import glob, http.client, json, os, ssl, time


def looks(g):
    for k in ("check", "must", "poll", "start_", "boxes_", "box_", "state_", "Browser", "OUT", "W", "sh", "pack_"): globals()[k] = g[k]
    import urllib.request, urllib.error
    from part_icons import png
    p, v, b, pw = start_("looks", [("DRIVEA", 3000)]); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs"))
    for n in ("appdata", "system"): b("PUT", "/shares/" + n, {"name": n, "placement": {"primary": "pool:cache"}})
    boxes_(p, v, b, "one")
    def raw(method, path, body=None, at=None, **h):
        try: r = b.o.open(urllib.request.Request((at or b.at) + path, method=method, headers={**b.h, "Content-Type": "application/octet-stream", **h}, data=body), timeout=60)
        except urllib.error.HTTPError as e: r = e
        return r.status, r.read(), {k.lower(): x for k, x in r.headers.items()}

    # More settings of a container
    v("mkdir -p /mnt/cache/appdata/full"); more = {"category": "Media", "comment": "All of it", "needs": "A second one", "pages": {"project": "https://example.org/p", "registry": "https://example.org/r"}, "options": "--hostname=inside --user=99:100 --shm-size=128m --dns=192.0.2.53", "cpus": "0",
        "folders": [{"outside": "/mnt/cache/appdata/full", "inside": "/data", "share": True, "usual": "/mnt/user/appdata/full"}], "variables": [{"name": "MODE", "value": "two", "choices": ["one", "two"], "usual": "one"}, {"name": "PASS", "value": "hidden thing", "secret": True}], "mac": "02:42:ac:11:00:42"}
    s, r = box_(b, "full", command="sleep 9999", **more); poll(lambda: state_(b, "full") == "running", 90); x = json.loads(v("docker inspect full"))[0]
    check(s == 200 and x["Config"]["Hostname"] == "inside" and x["Config"]["User"] == "99:100" and x["HostConfig"]["ShmSize"] == 128 << 20 and x["HostConfig"]["Dns"] == ["192.0.2.53"] and x["HostConfig"]["CpusetCpus"] == "0" and any(m["Propagation"] == "rshared" for m in x["Mounts"]), f"each setting arrives {s} {str(r)[:300]}")
    a = b("GET", "/docker/apps/full")[1]["app"]; check(a["category"] == "Media" and a["variables"][0]["choices"] == ["one", "two"] and a["folders"][0]["share"] and a["pages"]["registry"] == "https://example.org/r" and a["needs"] == "A second one", f"and is kept {a}")

    # Its template makes the same one again, and has nothing private
    s, r = b("POST", "/docker/shown", a); t = r.get("template", ""); check(s == 200 and "hidden thing" not in t and "02:42:ac" not in t and "busybox" in t or "image" in t, f"there is a template without secrets {s} {t[:400]}")
    s, r = b("POST", "/docker/template", {"xml": t}); n = r.get("app", {}); check(s == 200 and n["image"] == a["image"] and n["category"] == "Media" and [x["name"] for x in n["variables"]] == ["MODE", "PASS"] and not n["variables"][1].get("value") and n["options"] == a["options"], f"it's read again {s} {str(r)[:400]}")
    s, r = b("PUT", "/docker/apps", {"app": {**n, "name": "second", "start": True, "variables": [n["variables"][0], {**n["variables"][1], "value": "x"}]}}, 60); check(s == 200 and poll(lambda: state_(b, "second") == "running", 60), f"and runs under another name {s} {str(r)[:300]}")
    old = '<?xml version="1.0"?><Container version="2"><Name>old</Name><Repository>arknas-test/one:1</Repository><Network>bridge</Network><Category>Tools:</Category><Registry>https://example.org/hub</Registry><WebUI>http://[IP]:[PORT:80]/</WebUI><Config Name="Page" Target="80" Default="8085" Mode="tcp" Type="Port" Display="always" Required="true">8085</Config><Config Name="Kind" Target="KIND" Default="a|b" Type="Variable" Display="always">b</Config></Container>'
    s, r = b("POST", "/docker/template", {"xml": old}); n = r.get("app", {}); check(s == 200 and n["variables"][0]["choices"] == ["a", "b"] and n["variables"][0]["value"] == "b" and n["pages"]["registry"] and "Tools" in n["category"], f"templates of the community (XML) are read too {s} {str(r)[:400]}")
    s, r = b("POST", "/docker/template", {"xml": "name = 'x'\nimage = '--privileged'\n"}); check(s >= 400 or "corrected" in str(r["notes"]), f"nonsense has to be corrected {s} {str(r)[:200]}")

    # The home page
    box_(b, "site", command="httpd -f -p 80 -h /", web="http://[IP]:[PORT:80]/", ports=[{"outside": 8099, "inside": 80, "protocol": "tcp"}]); poll(lambda: state_(b, "site") == "running", 60)
    look = {"on": True, "dark": True, "back": "picture", "one": "#101533", "two": "#2c1c4d", "angle": 160, "dim": 30, "blur": 4, "accent": "#9db4ff", "tiles": "glass", "round": 16, "clock": "large", "name": "Night sky"}
    s, h = b("GET", "/home/all"); check(s == 200 and "look" not in h and not h.get("picture"), f"at first it follows the theme {s} {h.get('look')}")
    s, r, _ = raw("PUT", "/api/v1/home/background", png(1200, (30, 90, 140))); pic = json.loads(r) if s == 200 else {}; check(s == 200 and pic.get("picture"), f"a picture is taken {s} {r[:200]}")
    s, h = b("PUT", "/home/settings", {**h["settings"], "look": look}); check(s == 200 and h["settings"]["look"] == look and h["look"] == look, f"the look is kept {s} {str(h)[:300]}")
    bad = [b("PUT", "/home/settings", {**h["settings"], "look": {**look, **x}})[0] for x in ({"one": "red"}, {"accent": "#fff;x:url(y)"}, {"back": "url(x)"}, {"blur": 900}, {"tiles": "x"})]; check(all(400 <= x < 500 for x in bad), f"only plain values are taken {bad}")
    bad = {k: raw("PUT", "/api/v1/home/background", x)[0] for k, x in {"text": b"hello", "page": b"<html><script>alert(1)</script>", "drawing": b"<svg xmlns='http://www.w3.org/2000/svg'/>", "half": png(60, (1, 2, 3))[:70]}.items()}; check(all(400 <= x < 500 for x in bad.values()), f"what isn't a picture isn't taken {bad}")
    port = h["settings"]["port"]; out = lambda path, m="GET": v(f"curl -sk -o /run/o -w '%{{http_code}} %{{content_type}}' -X {m} http://127.0.0.1:{port}{path}; echo; head -c 400 /run/o | tr -cd '[:print:]'").split("\n", 1)
    poll(lambda: out("/")[0].startswith("200"), 30); o = out("/api/v1/home"); check(o[0].startswith("200") and '"look"' in o[1] and "site" in o[1], f"somebody without an account gets the page with its look {o}"); check(out("/api/v1/home/background")[0] == "200 image/jpeg" and out("/api/v1/home/background", "PUT")[0][:3] == "404" and out("/api/v1/home/background", "DELETE")[0][:3] == "404", "and its picture, but can't change it")
    s, h = b("PUT", "/home/settings", {**h["settings"], "sign_in": True}); check(out("/api/v1/home/background")[0][:3] == "401", "if the page is only for accounts, so is the picture"); b("PUT", "/home/settings", {**h["settings"], "sign_in": False})
    b("PUT", "/users/ben", {"role": "share", "password": "another one", "own_password": pw}); o = Browser(p); o("POST", "/auth/login", {"name": "ben", "password": "another one"}); check(o("DELETE", "/home/background")[0] in (401, 403) and o("PUT", "/home/settings", {**h["settings"]})[0] in (401, 403), "only an administrator changes it")

    # The plugins for graphics
    time.sleep(31)  # so long it may still think that there is no pool
    for n in ("intel", "amd"):
        f = sorted(glob.glob(f"{OUT}/packages/{n}-*.pkg"))[-1]; s, r = b("GET", f"/packages/{n}"); check(s == 200 and r["state"] == "none", f"{n}: nothing is there at first {s} {r}"); check("not installed" in v(f"{'intel_gpu_top' if n == 'intel' else 'radeontop'} 2>&1; true"), "and the terminal says so")
        s, r = pack_(p, b, n, f, True); check(s >= 400 and b("GET", f"/packages/{n}")[1]["state"] == "none", f"a damaged one is refused {s}")
        s, r = pack_(p, b, n, f); ok = poll(lambda: b("GET", f"/packages/{n}")[1]["state"] == "loaded", 60); check(s == 200 and ok, f"it's installed and in use {s} {str(r)[:300]}")
        r = v(f"d=/run/arknas/extra/{n}; LD_LIBRARY_PATH=$d/usr/lib/x86_64-linux-gnu ldd $d/usr/bin/* $d/usr/lib/x86_64-linux-gnu/dri/*.so | grep 'not found'; vainfo --version 2>&1 | head -3; {'intel_gpu_top -h' if n == 'intel' else 'radeontop -v'} 2>&1 | head -2; ls $d/licences | wc -l; test -s $d/licences/sources.txt && echo named")
        check("not found" not in r and "named" in r and "error while loading" not in r, f"its programs have all that they need {r}"); s, r = b("GET", f"/packages/{n}/cards", wait=60); check(s == 200 and r == [], f"there is no such card in this computer, and it says so {s} {r}")
    check(b("PUT", "/system/graphics/0000:00:1f.0", {"mhz": 500})[0] in (400, 404, 409) and b("PUT", "/system/graphics/..%2F..", {"watts": 5})[0] >= 400, "a limit only for a card that has one")
    check(b("GET", "/audit")[0] == 404, "the list of who did what is gone"); Browser(p)("POST", "/auth/login", {"name": "anna", "password": "wrong"}); r = b("GET", "/logs/view?of=signs")[1]; check(any(not e["sign"]["good"] for e in r["entries"] if e.get("sign")), "who signs in in vain is still in the log")

    # After a restart
    b("POST", "/system/restart"); time.sleep(15); p.v.up()
    def again():
        nonlocal b
        b = Browser(p); return b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200
    poll(again, 90); s, h2 = b("GET", "/home/all"); check(h2["settings"]["look"] == look and h2.get("picture") and raw("GET", "/api/v1/home/background")[2].get("content-type") == "image/jpeg", f"the look and its picture are still there {s} {str(h2)[:300]}")
    check(poll(lambda: all(b("GET", f"/packages/{n}")[1]["state"] == "loaded" for n in ("intel", "amd")), 90, 2), "and so are the plugins")
    s, r = b("DELETE", "/packages/intel"); check(s == 200 and r["state"] == "none" and not v("mount | grep extra/intel; ls /mnt/user/system/packages | grep intel"), f"removed, nothing of one is left {s} {r}"); s, h = b("DELETE", "/home/background"); check(s == 200 and not h.get("picture"), "the picture can be removed")
    r = v("systemctl --failed --no-legend"); check(not r.strip(), "nothing failed " + r); p.v.off()
