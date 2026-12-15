"""Every program of the list with its real image. Each is installed as from the page, has to answer, keeps its files when it's made anew, and is removed again. The images lie in the folder apps next to the tests, as test/os/appimages.py gets them, and are served here under their real addresses."""


def realapps(S, only):
    sh, must, check, poll, W, start_, KEY, json, time, os, subprocess, threading, FAULTS = (S[k] for k in ("sh", "must", "check", "poll", "W", "start_", "KEY", "json", "time", "os", "subprocess", "threading", "FAULTS"))
    import http.server, ssl, re
    online = "online" in only; only = [x for x in only if x != "online"]  # with the real registries
    at = os.environ.get("ARKNAS_APPS", "/work/apps"); tags = {} if online else json.load(open(at + "/tags.json"))
    S["PC"].mem = 8000
    p, v, b, pw = start_("realapps", [("DRIVEA", 60000)]); S["PC"].mem = 3072

    class H(http.server.BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"
        def log_message(s, *a): pass
        def do_GET(s):
            host = s.headers.get("Host", ""); m = re.match(r"/v2/(.+)/(manifests|blobs)/([^/?]+)", s.path); d, f = None, None
            if m: d = tags.get(f"{host}/{m[1]}:{m[3]}", m[3]); f = f"{at}/blobs/{d.split(':')[-1]}"
            ok = s.path == "/v2/" or f and os.path.exists(f); n = os.path.getsize(f) if ok and f else 0
            s.send_response(200 if ok else 404); s.send_header("Content-Length", str(n))
            if ok and f: s.send_header("Content-Type", open(f + ".type").read() if os.path.exists(f + ".type") else "application/octet-stream"); s.send_header("Docker-Content-Digest", "sha256:" + d.split(":")[-1])
            s.end_headers()
            if s.command == "GET" and n:
                with open(f, "rb") as o:
                    while x := o.read(1 << 20): s.wfile.write(x)
        do_HEAD = do_GET
    if not online:
        port = 5400 + p.v.port % 10; web = http.server.ThreadingHTTPServer(("127.0.0.1", port), H); c = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); c.load_cert_chain(at + "/cert.pem", at + "/key.pem"); web.socket = c.wrap_socket(web.socket, server_side=True); threading.Thread(target=web.serve_forever, daemon=True).start()
        p.v.put(at + "/cert.pem", "/run/cert.pem")
        v(f"cat /run/cert.pem >> /etc/ssl/certs/ca-certificates.crt; echo '127.0.0.9 registry-1.docker.io lscr.io ghcr.io' >> /etc/hosts; systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5443 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{port}; iptables -t nat -I OUTPUT -d 127.0.0.9 -p tcp --dport 443 -j REDIRECT --to-ports 5443; sleep 1")
        check(v("curl -s -o /dev/null -w '%{http_code}' https://ghcr.io/v2/") == "200", "the real addresses lead to the images here " + v("curl -sv -m 9 https://ghcr.io/v2/ 2>&1 | tail -5; systemctl status reg --no-pager | tail -4; iptables -t nat -S OUTPUT 2>&1 | head -4"))
    else: check(poll(lambda: v("curl -s -m 9 -o /dev/null -w '%{http_code}' https://ghcr.io/v2/") == "401", 90), "the real registries can be reached")
    must(p.do("pool create fast --disk DRIVEA --erase DRIVEA --fs btrfs"))
    for n in ("appdata", "Media"): b("PUT", "/shares/" + n, {"name": n, "placement": {"primary": "pool:fast"}})
    b("PUT", "/docker/settings", {"enabled": True, "pool": "fast"}); check(poll(lambda: b("GET", "/docker")[1].get("state") == "running", 120), "Docker runs")
    boxes = lambda name, group: v("docker ps -a --format '{{.Names}} {{.State}} {{.Status}}' " + (f"--filter label=com.docker.compose.project={name}" if group else f"--filter name=^{name}$")).splitlines()
    def docks():
        for _ in range(60):
            s, d = b("GET", "/docker")
            if s == 200: return d
            time.sleep(1)
        return {}
    want = {"EULA": "TRUE"}; seen = []
    for a in b("GET", "/docker/store")[1]["apps"]:
        i = a["id"]
        if only and i not in only: continue
        if i == "minecraft" and not only: print("minecraft gets its game from the internet, so it cannot start here"); continue
        t0 = time.time(); s, r = b("GET", "/docker/store/" + i); x, g = r.get("app"), r.get("stack"); name = (x or g)["name"]; v(f"mkdir -p /mnt/user/Media/{i}; chown 99:100 /mnt/user/Media/{i}; chmod 2775 /mnt/user/Media/{i}")
        if x:
            for f in x.get("folders") or []:
                if f.get("required") and not f["outside"]: f["outside"] = f"/mnt/user/Media/{i}"
            for q in x.get("variables") or []:
                if q.get("required") and not q.get("value"): q["value"] = want.get(q["name"], "made up here")
            s, r2 = b("PUT", "/docker/apps", {"app": {**x, "start": True}}, 120)
        else:
            for q in r["asks"]: g["env"] = re.sub(rf"(?m)^{q['name']}=.*$", f"{q['name']}=" + (f"/mnt/user/Media/{i}" if q["kind"] == "folder" else "eng"), g["env"])
            s, r2 = b("PUT", "/docker/stacks/" + name, {**g, "go": True}, 120)
        if s != 200: check(False, f"{i}: it's refused {s} {r2}"); continue
        up = lambda: (lambda l: bool(l) and all(" running " in y and "(health: starting)" not in y and "unhealthy" not in y and "Restarting" not in y for y in l))(boxes(name, bool(g)))
        on = poll(up, 900, 3); took = time.time() - t0
        link = lambda: next((y["page"] for y in docks().get("apps") or [] if y.get("page") and (y["name"] == name or y.get("stack") == name)), "")
        u = re.sub(r"\[IP\]|^(https?://)[^/:]+", lambda m: "127.0.0.1" if m[0] == "[IP]" else m[1] + "127.0.0.1", re.sub(r"\[PORT:(\d+)\]", lambda m: str(next((q["outside"] for q in (x or {}).get("ports") or [] if q["inside"] == int(m[1])), m[1])), link() or (x or {}).get("web") or ""))
        ask = lambda: v(f"curl -skL -m 20 -o /run/page -w '%{{http_code}}' '{u}'") if u else "-"; code = poll(lambda: (lambda k: k if k[:1] in "234-" and k not in ("000", "404") else "")(ask()), 300, 3) or ask()
        time.sleep(15); still = up(); words = v(f"c=$(docker ps -aq {'--filter label=com.docker.compose.project=' + name if g else '--filter name=^' + name + '$'} | head -1); if [ -n \"$c\" ]; then docker logs --tail 12 $c 2>&1; else echo no container; journalctl -b -o cat -u arknas-manager | grep -i {name} | tail -4; fi")[-1200:] if not (on and still and code[:1] in "234-") else ""
        good = check(bool(on and still and code[:1] in "234-"), f"{i}: runs after {took:.0f} s, and its page answers {code} {u} {boxes(name, bool(g)) if not (on and still) else ''} {words}")
        # Made anew, as with an update. What it keeps has to be there.
        own = v(f"ls -d /mnt/user/appdata/{name}* 2>/dev/null | head -1"); files = lambda: int(v(f"find /mnt/user/appdata/{name}* -type f 2>/dev/null | wc -l") or 0); n = files()
        if good:
            v(f"[ -z '{own}' ] || echo kept > '{own}/kept-by-test'"); id_ = v(f"docker ps -q --no-trunc --filter name=^{name}$") if x else ""
            s, r2 = b("PUT", "/docker/apps", {"app": {**b("GET", "/docker/apps/" + name)[1]["app"], "memory_mb": 6000}, "was": name}, 120) if x else b("POST", f"/docker/stacks/{name}/restart"); time.sleep(8)
            k = poll(lambda: up() and (not x or v(f"docker ps -q --no-trunc --filter name=^{name}$") != id_), 900, 3); code = poll(lambda: (lambda k: k if k[:1] in "234-" and k not in ("000", "404") else "")(ask()), 300, 3)
            check(s == 200 and k and code and (not own or v(f"cat '{own}/kept-by-test'") == "kept") and files() >= n * .5, f"{i}: made anew, it has its {files()} files (before {n}), and answers {code} {s} {r2 if s != 200 else ''}")
        s, r2 = b("DELETE", ("/docker/apps/" if x else "/docker/stacks/") + name, None, 200); gone = poll(lambda: not boxes(name, bool(g)), 120, 2); check(s == 200 and gone and (not own or v(f"test -d '{own}'; echo $?") == "0"), f"{i}: it's removed, and its files stay {s}")
        v(f"docker system prune -af --volumes >/dev/null 2>&1; rm -rf /mnt/user/appdata/{name}*"); seen.append(i)
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, f"{len(seen)} programs, nothing of the system failed {r}"); p.v.off()
