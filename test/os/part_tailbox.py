"""Containers as Tailscale devices of their own, with a control server of our own: others reach the container and nothing else of the server."""


def tailbox(S):
    sh, must, check, PC, W, Browser, re, json, time, FAULTS, Images, pack_, os, glob, subprocess, OUT = (S[k] for k in ("sh", "must", "check", "PC", "W", "Browser", "re", "json", "time", "FAULTS", "Images", "pack_", "os", "glob", "subprocess", "OUT"))
    p = PC("03", "tailbox", [("POOLA", 900)]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); pw = "long enough"; b = Browser(p); d = os.path.dirname(os.path.abspath(__file__)) + "/debs/"
    port = 8700 + p.v.port % 50; H = W + "/headbox"; sh(f"pkill -f '{H}/[c]onf'; rm -rf {H}; mkdir -p {H}")
    open(H + "/derp", "w").write("regions:\n  900:\n    regionid: 900\n    regioncode: none\n    regionname: None\n    nodes:\n      - name: 900a\n        regionid: 900\n        hostname: derp.invalid\n        ipv4: 192.0.2.250\n")
    open(H + "/policy", "w").write(json.dumps({"groups": {}, "acls": [{"action": "accept", "src": ["*"], "dst": ["*:*"]}]}))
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
    hs("users", "create", "anna"); join = lambda url: hs("auth", "register", "--user", "anna", "--auth-id", url.split("/")[-1])
    b("POST", "/auth/setup", {"name": "anna", "password": pw}); must(p.do("pool create cache --disk POOLA --erase POOLA --fs btrfs"))
    b("PUT", "/docker/settings", {**b("GET", "/docker/settings")[1], "enabled": True, "pool": "cache"}, 90); reg = Images(p); reg.make("web", "one")
    v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}")
    for _ in range(60):
        if b("GET", "/docker")[1].get("state") == "running": break
        time.sleep(1)
    def until(test, seconds=60):
        x = None
        for _ in range(seconds):
            s, x = b("GET", "/tailscale/containers"); x = {y["container"]: y for y in x.get("containers") or []} if s == 200 else {"error": x}
            if test(x): return x
            time.sleep(1)
        print("not as expected:", x, v("journalctl -b -u arknas-manager -u 'arknas-tailscale*' -o cat | tail -25"), open(H + "/log").read()[-1200:]); return x
    app = {"name": "web", "image": "127.0.0.1:5000/web:latest", "restart": "crash", "start": True, "order": 1, "network": "bridge", "ports": [], "command": "httpd -f -p 80 -h /", "tailscale": "photos"}
    s, r = b("PUT", "/docker/apps", {"app": {**app, "network": "host"}}, 90); check(s >= 400, f"not with the server's own network {s} {str(r)[:120]}")
    s, r = b("PUT", "/docker/apps", {"app": app}, 90); x = until(lambda x: x.get("web", {}).get("state") in ("missing", "stopped")); check(s < 300 and x["web"]["state"] in ("missing", "stopped"), f"without the package it says so {s} {x.get('web')}")
    b("PUT", "/tailscale", {"on": False, "server": f"http://10.0.2.2:{port}", "networks": [], "exit": False, "accept": False, "names": False})
    pack_(p, b, "tailscale", sorted(glob.glob(OUT + "/packages/tailscale-*.pkg"))[-1])
    x = until(lambda x: x.get("web", {}).get("sign_in"), 90); u = x.get("web", {}).get("sign_in", ""); check(u.startswith(f"http://10.0.2.2:{port}/"), f"it waits for somebody to sign in {u}")
    check("does not exist" in v("ip link show tailscale0 2>&1"), "the server itself is no device")
    r = join(u); x = until(lambda x: x.get("web", {}).get("state") == "connected"); w = x.get("web", {}); ip = (w.get("ips") or [""])[0]; check(w.get("state") == "connected" and ip.startswith("100.64.") and w.get("name") == "photos", f"then it's connected {w} {r.stderr[:200]}")
    # A laptop elsewhere
    v("""mkdir -p /run/lap; ip netns add laptop; ip link add veth-o type veth peer name e0 netns laptop; ip addr add 198.51.100.1/24 dev veth-o; ip link set veth-o up; ip -n laptop addr add 198.51.100.2/24 dev e0; ip -n laptop link set e0 up; ip -n laptop link set lo up
ip -n laptop route add default via 198.51.100.1; sysctl -qw net.ipv4.ip_forward=1; iptables -t nat -I POSTROUTING -s 198.51.100.0/24 -d 10.0.2.2 -j MASQUERADE; iptables -I FORWARD -i veth-o -j ACCEPT; iptables -I FORWARD -o veth-o -j ACCEPT
systemd-run -q --unit laptop ip netns exec laptop /run/arknas/extra/tailscale/usr/sbin/tailscaled --state=/etc/laptop --statedir=/run/lap --socket=/run/lap/s --tun=ts1 --port=0; sleep 3
systemd-run -q --unit lapup ip netns exec laptop tailscale --socket=/run/lap/s up --login-server=http://10.0.2.2:%d --hostname=laptop""" % port)
    for _ in range(30):
        u = json.loads(v("ip netns exec laptop tailscale --socket=/run/lap/s status --json") or "{}").get("AuthURL") or ""
        if u: break
        time.sleep(1)
    join(u); time.sleep(8)
    get = lambda a: v(f"for i in 1 2 3 4 5 6; do ip netns exec laptop curl -sk -m 5 -o /dev/null -w '%{{http_code}}' {a} && break; done")
    r = get(f"http://{ip}/version"); check(r.endswith("200"), f"a laptop elsewhere reaches its page {r}")
    r = v(f"ip netns exec laptop curl -sk -m 5 -o /dev/null -w '%{{http_code}}' https://{ip}/; ip netns exec laptop tailscale --socket=/run/lap/s status --json"); check(r.startswith("000") and len(json.loads(r[3:])["Peer"]) == 1, "and nothing of the server's pages, and knows no other device")
    r = v("docker exec web ls / /etc 2>&1; docker inspect web -f '{{.HostConfig.Privileged}} {{.HostConfig.CapAdd}} {{.HostConfig.Devices}} {{json .Mounts}}'"); check("tailscale" not in r and "false [] [] []" in r, f"nothing was put into the container, and it may do no more than before {r[-60:]!r}")
    r = v("stat -c '%a %U' /etc/arknas/tailscale-containers/web /etc/arknas/tailscale-containers/web/state | xargs"); check(r == "700 root 600 root", f"only the system reads its key {r}")
    v("docker restart web"); time.sleep(14); x = until(lambda x: x["web"]["state"] == "connected"); r = get(f"http://{ip}/version"); check(x["web"]["ips"][0] == ip and r.endswith("200"), f"after its restart it's reached again, at the same address {r}")
    v("systemctl restart arknas-manager"); time.sleep(12); b = Browser(p); b("POST", "/auth/login", {"name": "anna", "password": pw}); r = get(f"http://{ip}/version"); check(r == "200" and until(lambda x: "web" in x)["web"]["state"] == "connected", f"it goes on when the service starts anew {r}")
    def none():
        """How many of its programs run still. They get a moment to end."""
        for _ in range(20):
            l = v("pgrep -fa '[t]ailscale-containers'"); r = str(len(l.strip().splitlines()))
            if r == "0": break
            time.sleep(1)
        if r != "0": print(l, v("date; docker ps -a; docker events --since 4m --until 0s --format '{{.Time}} {{.Action}} {{.Actor.Attributes.name}}' | grep -v exec_ | tail -20; systemctl list-units --plain --no-legend arknas-tailscale-\\*"), v("journalctl -b --no-pager -o cat -u arknas-manager | tail -5"))
        return r

    s, r = b("PUT", "/docker/apps", {"was": "web", "app": {**app, "tailscale_web": 80}}, 90); x = until(lambda x: x["web"].get("why") or x["web"].get("web"), 90); check("certificate" in x["web"].get("why", "") or x["web"].get("web"), f"if its page can't have https://, it says why {s} {x['web']}")
    # A change is made in the background, so the new container has to be there first.
    was = v("docker inspect -f '{{.Id}}' web").strip(); b("PUT", "/docker/apps", {"was": "web", "app": app}, 90)
    for _ in range(60):
        r = v("docker inspect -f '{{.Id}} {{.State.Running}}' web; docker ps -aq | wc -l").split()
        if len(r) == 3 and r[0] != was and r[1:] == ["true", "1"]: break
        time.sleep(1)
    until(lambda x: x["web"]["state"] == "connected" and not x["web"].get("why"))
    v("docker stop web"); x = until(lambda x: x["web"]["state"] == "stopped"); r = none(); check(x["web"]["state"] == "stopped" and r == "0", f"it ends with the container {r}"); v("docker start web")
    s, _ = b("DELETE", "/tailscale/containers/web"); check(s >= 400, f"one that's wanted can't be forgotten {s}")
    off = {k: y for k, y in app.items() if k != "tailscale"}; b("PUT", "/docker/apps", {"was": "web", "app": off}, 90); x = until(lambda x: x["web"].get("gone")); s, r = b("DELETE", "/tailscale/containers/web"); check(s == 200 and not r["containers"] and "No such" in v("ls /etc/arknas/tailscale-containers/web 2>&1"), f"switched off and forgotten, nothing is left {s} {r}")
    r = [none(), v("ls /run/arknas/tailscale-containers | wc -l").strip()]; check(r == ["0", "0"], f"no program and no folder either {r}")
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); p.v.off(); head.terminate()
