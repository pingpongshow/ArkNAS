"""ArkNAS's packages from where every server gets them: GitHub. It needs the internet, and packages that are published there."""
import glob, json, os, time


def fetch(g):
    for k in ("check", "must", "poll", "start_", "boxes_", "box_", "state_", "Browser", "OUT"): globals()[k] = g[k]
    p, v, b, pw = start_("fetch", [("DRIVEA", 3000)]); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs"))
    for n in ("appdata", "system"): b("PUT", "/shares/" + n, {"name": n, "placement": {"primary": "pool:cache"}})
    see = lambda n: b("GET", "/packages/" + n)[1]; at = "/mnt/user/system/packages"
    check(b("GET", "/system/settings")[1].get("updates", "") == "", "no address for updates is set")
    time.sleep(31)  # so long it may still think that there is no pool
    for n in ("tailscale", "intel", "amd"):
        x = see(n); check(x["state"] == "none" and x["from"].startswith("https://github.com/pingpongshow/arknas-plugins/"), f"{n} isn't installed, and can be had {x['state']} {x['from']}")
        s, r = b("POST", f"/packages/{n}/fetch", wait=300); ok = poll(lambda: see(n)["state"] == "loaded", 60); x = see(n)
        check(s == 200 and ok and x["package"]["version"] == x["usual"] == x["loaded"] and not x.get("newer"), f"it's installed from there and in use {s} {x['state']} {x.get('loaded')} {str(r)[:200] if s != 200 else ''}")
    s, r = b("POST", "/packages/intel/look", wait=60); check(s == 200 and not r.get("newer"), f"there is no newer one {s}")

    # A server that was updated has a driver for the former kernel, and maybe no internet at first.
    old = glob.glob(OUT + "/old/nvidia-*.pkg")
    if old:
        k = v("uname -r"); f = old[0]; name = os.path.basename(f); v(f"mkdir -p {at}"); p.v.put(f, f"{at}/{name}", 600); check(k not in name, f"{name} is for another kernel than {k}")
        v("nft add table inet cut; nft add chain inet cut o '{ type filter hook output priority 0; }'; nft add rule inet cut o tcp dport 443 reject; systemctl restart arknas-manager")
        def again():
            nonlocal b
            b = Browser(p); return b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200
        poll(again, 60); x = poll(lambda: (lambda x: x if x["state"] == "other" else None)(see("nvidia")), 60) or see("nvidia"); time.sleep(20)
        check(x["state"] == "other" and x["package"]["kernel"] != k and see("nvidia")["state"] == "other", f"without internet it says that the driver is for another version {x['state']} {x.get('why')}")
        v("nft delete table inet cut"); t = time.time(); x = poll(lambda: (lambda x: x if x.get("package") and x["package"]["kernel"] == k and x["state"] not in ("other", "working") else None)(see("nvidia")), 300, 2) or see("nvidia")
        check(x["package"]["kernel"] == k and "No such device" in x.get("why", ""), f"then the one for this kernel comes by itself after {time.time() - t:.0f} s; only the card is missing here {x['state']} {x['package']['version']} {x.get('why')}")
        r = v("journalctl -u arknas-manager -o cat | grep -i 'graphics cards' | tail -4"); print(r)
        r = v(f"ls {at}"); check(f"nvidia-{k}.pkg" in r and name not in r, f"and only that one is kept {r}")
    boxes_(p, v, b, "one"); box_(b, "zulu", command="sleep 9999"); box_(b, "alpha", command="sleep 9999"); poll(lambda: state_(b, "alpha") == "running", 60)
    if os.environ.get("ARKNAS_ANSWERS"):  # what the pages get, to look at them without a server
        out = {}
        for path in open("/t/gets.txt").read().split():
            try: s, r = b("GET", path, wait=30)
            except Exception as e: print(path, e); continue
            if s == 200: out[path] = r
        json.dump(out, open(os.environ["ARKNAS_ANSWERS"], "w")); print(len(out), "answers kept")
    r = v("systemctl --failed --no-legend"); check(not r, "nothing failed " + r); p.v.off()
