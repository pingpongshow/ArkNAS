"""The server's own VPN and Tailscale at the same time, with a control server of our own. vpntail() is called by storage.py."""
import glob, json, os, re, subprocess, time
from vm import *


def vpntail(PC, Browser):
    """Both at once: each device reaches the server and its shares, neither takes the other's way or network, and each goes on when the other stops."""
    S = vars(__import__("__main__")); must, pack_, FAULTS = S["must"], S["pack_"], S["FAULTS"]
    p = PC("03", "vpntail", [("POOLA", 900)]); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t); pw = "long enough"; b = Browser(p); d = os.path.dirname(os.path.abspath(__file__)) + "/debs/"
    port = 8700 + p.v.port % 50; H = W + "/headvt"; sh(f"pkill -f '{H}/[c]onf'; rm -rf {H}; mkdir -p {H}")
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
    smb = {"export": "yes", "security": "public", "read": [], "write": [], "time_machine": False, "time_machine_size": "0", "names": "auto"}
    b("PUT", "/shares/Films", {"name": "Films", "placement": {"primary": "pool:cache"}, "smb": smb}); time.sleep(12)

    def around():  # a phone with the VPN, a laptop with Tailscale, and a printer at home
        v("""mkdir -p /run/lap /run/c/usr/bin; install -m755 /run/smbclient.py /run/c/usr/bin/smbclient
for x in "phone veth-p 198.51.100" "laptop veth-l 203.0.113" "printer lan9 192.168.77"; do set -- $x; ip netns add $1; ip link add $2 type veth peer name e0 netns $1; ip addr add $3.1/24 dev $2; ip link set $2 up; ip -n $1 addr add $3.2/24 dev e0; ip -n $1 link set e0 up; ip -n $1 link set lo up; done
ip -n laptop route add default via 203.0.113.1; sysctl -qw net.ipv4.ip_forward=1; iptables -t nat -I POSTROUTING -s 203.0.113.0/24 -d 10.0.2.0/24 -j MASQUERADE; iptables -I FORWARD -i veth-l -d 10.0.2.2 -j ACCEPT; iptables -I FORWARD -o veth-l -s 10.0.2.2 -j ACCEPT
systemd-run -q --unit laptop ip netns exec laptop /run/arknas/extra/tailscale/usr/sbin/tailscaled --state=/etc/laptop --statedir=/run/lap --socket=/run/lap/s --tun=ts1 --port=0; sleep 3""")
    def phone(text):
        v("ip netns exec phone wg-quick down /run/phone/wgp.conf 2>/dev/null; mkdir -p /run/phone; cat > /run/phone/wgp.conf <<'X'\n" + re.sub("DNS = .*\n", "", text).strip() + "\nX\nchmod 600 /run/phone/wgp.conf"); r = v("ip netns exec phone wg-quick up /run/phone/wgp.conf 2>&1")
        if "rror" in r: print(r)
    lap = lambda c, t=60: v(f"ip netns exec laptop tailscale --socket=/run/lap/s {c} 2>&1", t)
    def until(test, seconds=60):
        x = None
        for _ in range(seconds):
            s, x = b("GET", "/tailscale")
            if s == 200 and test(x): return x
            time.sleep(1)
        print("not as expected:", x, v("journalctl -b -u arknas-manager -u arknas-tailscale -o cat | tail -25"), open(H + "/log").read()[-1500:]); return x or {}
    def sees():  # the pages and the share Films, from the phone and from the laptop at the same time
        r = v(f"""ph() {{ ip netns exec phone "$@"; }}; la() {{ ip netns exec laptop "$@"; }}
for i in 1 2 3; do ph ping -c1 -W2 10.253.0.1 >/dev/null && break; done & for i in 1 2 3 4 5; do la ping -c1 -W2 {ip} >/dev/null && break; done & wait
{{ ph curl -sk -m 8 -o /dev/null -w '%{{http_code}}\\n' https://10.253.0.1/; ph /run/c/usr/bin/smbclient -g -L 10.253.0.1 -N 2>&1 | grep -c 'Disk|Films|'; }} > /run/ph 2>&1 &
{{ la curl -sk -m 8 -o /dev/null -w '%{{http_code}}\\n' https://{ip}/; la /run/c/usr/bin/smbclient -g -L {ip} -N 2>&1 | grep -c 'Disk|Films|'; }} > /run/la 2>&1 &
wait; echo $(cat /run/ph) / $(cat /run/la)""", 90)
        a, _, c = r.partition("/"); return {"vpn": a.split() == ["200", "1"], "tail": c.split() == ["200", "1"]}
    wall = lambda: {x["what"]: x["ports"] for x in b("GET", "/firewall")[1].get("services", [])}
    left = lambda: v("ip link show wg0 2>&1 | head -1; ip link show tailscale0 2>&1 | head -1; pgrep -a -f '[t]ailscaled.*tailscale0'; ip rule | grep -E '^5[12][0-9][0-9]:'; ip -6 rule | grep -E '^5[12][0-9][0-9]:'; true")

    # Both are switched on: Tailscale first, so that the VPN already sees its card.
    pack_(p, b, "tailscale", sorted(glob.glob(OUT + "/packages/tailscale-*.pkg"))[-1]); around()
    tail = {"on": True, "server": f"http://10.0.2.2:{port}", "networks": [], "exit": False, "accept": False, "names": False}
    b("PUT", "/tailscale", tail); x = until(lambda x: x.get("sign_in")); join(x.get("sign_in", "")); x = until(lambda x: x["state"] == "connected"); ip = (x.get("ips") or [""])[0]
    vpn = {"on": True, "address": "10.253.0.1/24", "port": 51820, "reach": "198.51.100.1"}
    s, x = b("PUT", "/vpn", vpn); s2, y = b("PUT", "/vpn/devices/Phone", {"may": "network", "new": True, "own_password": pw}); text = y.get("text", ""); phone(text)
    v(f"systemd-run -q --unit lapup ip netns exec laptop tailscale --socket=/run/lap/s up --login-server={tail['server']} --hostname=laptop"); u = ""
    for _ in range(30):
        u = json.loads(lap("status --json") or "{}").get("AuthURL") or ""
        if u: break
        time.sleep(1)
    join(u); x = until(lambda x: any(y["name"] == "laptop" and y["online"] for y in x["devices"])); lip = next((y["ip"] for y in x["devices"] if y["name"] == "laptop"), "")
    r = v("ip -br link show wg0; ip -br link show tailscale0; wg show wg0 listen-port; ss -Hlun 'sport = :41641' | wc -l"); g = b("GET", "/vpn")[1]
    check(s == 200 and s2 == 200 and g["on"] and not g.get("why") and x.get("state") == "connected" and ip.startswith("100.64.") and r.split("\n")[0].startswith("wg0") and r.split("\n")[1].startswith("tailscale0") and r.split("\n")[2] == "51820" and int(r.split("\n")[3]) >= 1, f"both come up together {s} {s2} {g.get('why')} {x.get('state')} {r}")

    r = sees(); check(r == {"vpn": True, "tail": True}, f"the phone by the VPN and the laptop by Tailscale reach the pages and a share at the same time {r}")

    # Neither takes the other's way.
    r = v(f"ip route get {lip}; ip route get 10.253.0.2; ip rule"); ways = [int(n) for n in re.findall(r"^(\d+):", r, re.M)]; ours = [n for n in ways if 5100 <= n <= 5299 and n not in (5210, 5230, 5250, 5270)]
    check(lip and re.findall(r" dev (\S+)", r)[:2] == ["tailscale0", "wg0"] and {5210, 5230, 5250, 5270} <= set(ways) and not ours, f"the tailnet goes by tailscale0, the VPN by wg0, and Tailscale's rules are there undisturbed {r}")

    # Neither counts the other's card as the home's network.
    h = b("GET", "/tailscale")[1].get("homes", []); a = re.search(r"AllowedIPs = (.*)", text); a = a[1] if a else ""
    check("192.168.77.0/24" in h and not any(n.startswith(("10.253.", "100.")) for n in h), f"Tailscale doesn't offer the VPN's network as the home's {h}")
    check("192.168.77.0/24" in a and "100.64" not in a and not re.search(r"\b100\.\d+\.\d+\.\d+", a), f"and the VPN doesn't give its devices the tailnet as the home's {a}")

    # The firewall: an entry for each, and one stays when the other goes.
    w = wall(); check(w.get("VPN") == ["udp 51820"] and w.get("Tailscale") == ["udp 41641"], f"the firewall lets both in {w}")
    b("PUT", "/vpn", {**vpn, "on": False}); time.sleep(5); w = wall(); r = sees(); n = v("nft list ruleset | grep -c 41641; true")
    check("VPN" not in w and w.get("Tailscale") == ["udp 41641"] and n != "0", f"the VPN switched off, Tailscale's entry stays {w} {n}"); check(r == {"vpn": False, "tail": True}, f"and the laptop still reaches everything {r}")
    b("PUT", "/vpn", vpn); time.sleep(5); r = sees(); check(r == {"vpn": True, "tail": True}, f"the VPN switched on again, both work {r}")
    b("PUT", "/tailscale", {**tail, "on": False}); time.sleep(12); w = wall(); r = sees()
    check("Tailscale" not in w and w.get("VPN") == ["udp 51820"], f"Tailscale switched off, the VPN's entry stays {w}"); check(r == {"vpn": True, "tail": False} and "does not exist" in v("ip link show tailscale0 2>&1") and v("ip link show wg0 >/dev/null && echo y") == "y", f"and the phone still reaches everything {r}")
    b("PUT", "/tailscale", tail); x = until(lambda x: x["state"] == "connected", 90); time.sleep(5); r = sees(); check(x.get("state") == "connected" and r == {"vpn": True, "tail": True}, f"Tailscale switched on again, without signing in, both work {x.get('state')} {r}")

    # Restarts of one, of the service, and of the server.
    v("systemctl restart arknas-tailscale"); r = sees(); check(r["vpn"], f"while Tailscale starts anew, the VPN goes on {r}")
    x = until(lambda x: x["state"] == "connected", 90); time.sleep(5); r = sees(); check(r == {"vpn": True, "tail": True}, f"and then both work {x.get('state')} {r}")
    v("systemctl restart arknas-manager"); time.sleep(10); b = Browser(p); b("POST", "/auth/login", {"name": "anna", "password": pw}); r = sees(); check(r == {"vpn": True, "tail": True}, f"they go on when the service starts anew {r}")
    p.v.off(); p.on(); b = Browser(p); b("POST", "/auth/login", {"name": "anna", "password": pw}); around(); time.sleep(15); phone(text)
    x = until(lambda x: x["state"] == "connected" and any(y["name"] == "laptop" and y["online"] for y in x["devices"]), 120); g = b("GET", "/vpn")[1]; r = sees()
    check(g["on"] and x.get("state") == "connected" and (x.get("ips") or [""])[0] == ip and r == {"vpn": True, "tail": True}, f"after a restart of the server both come back {g['on']} {x.get('state')} {r}")

    # Both switched off: nothing is left.
    v("systemctl stop laptop"); s, _ = b("PUT", "/vpn", {**vpn, "on": False}); s2, _ = b("PUT", "/tailscale", {**tail, "on": False}); time.sleep(12); r = left()
    check(s == 200 and s2 == 200 and r.count("does not exist") == 2 and "tailscaled" not in r and not re.search(r"^5[12]\d\d:", r, re.M), f"both switched off, no wg0, no tailscale0 and no rules are left {r}")
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); p.v.off(); head.terminate()
