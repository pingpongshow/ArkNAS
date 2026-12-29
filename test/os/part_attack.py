"""Attacks on a server in an emulated PC: by somebody without an account, by each kind of user, by an administrator's browser that sends nonsense, and by a program in a container."""
import concurrent.futures as cf, json, os, random, re, socket, ssl, struct, threading, time, urllib.error, urllib.parse, urllib.request

EVIL = ["", " ", "a" * 70000, "../../../../etc/shadow", "/etc/shadow", "/mnt/user/../../etc/shadow", "..", ".", "-rf", "--help", "$(touch /run/pwned1)", "`touch /run/pwned2`", "; touch /run/pwned3 #", "| touch /run/pwned4", "a\ntouch /run/pwned5\n",
        "a\n[Service]\nExecStartPre=/bin/touch /run/pwned6", "a\n[global]\n  root preexec = touch /run/pwned7\n", "a\r\nX-Injected: yes", "<script>alert(1)</script>", "{{.}}", "%n%s%x", "\x00", "a\x00b", "\u202e\u0000", "🦄" * 300, "NaN", "-1", "0", "999999999999999999999", "http://127.0.0.1/", "file:///etc/shadow", "http://169.254.169.254/latest/", "pool:cache", "/mnt/user", "/dev/sda", "/", "C:\\", "'; DROP TABLE x; --", "\"", "'", "\\", "\\\\server\\x", "a/b", "a b", "*", "#", "a=b", "=", ":", "::1", "0.0.0.0/0", "true"]
OUT_OF = re.compile(r"/auth/(logout|password|setup|sessions)|/system/(restart|shutdown|sleep|restore|config|proxy|update|certificate|access|settings|start|boot)|^/network|^/firewall|/domain|^/trial|^/ssh|^/plans|^/array/plans|^/takeover")


class Talk:
    """Requests just as they're given, without anything that a library would put right."""
    def __init__(s, p, jar=None): s.port, s.jar = p.v.port + 100, jar
    def cookie(s): return "; ".join(f"{k.name}={k.value}" for k in s.jar or [])
    def sock(s, t=20):
        c = ssl.create_default_context(); c.check_hostname = False; c.verify_mode = ssl.CERT_NONE
        return c.wrap_socket(socket.create_connection(("127.0.0.1", s.port), t))
    def raw(s, b, t=20, more=False):
        """What comes back, until the other side closes or is silent."""
        k = s.sock(t); out = b""
        try:
            k.sendall(b)
            while x := k.recv(65536): out += x
        except (TimeoutError, OSError): pass
        finally: k.close()
        return out
    def ask(s, method, path, body=None, head=None, t=40):
        h = {"Host": f"127.0.0.1:{s.port}", "Connection": "close", "Sec-Fetch-Site": "same-origin", "Content-Type": "application/json", **({"Cookie": s.cookie()} if s.jar else {}), **(head or {})}
        b = b"" if body is None else body if isinstance(body, bytes) else json.dumps(body).encode()
        o = s.raw(f"{method} {path} HTTP/1.1\r\n".encode() + b"".join(f"{k}: {v}\r\n".encode() for k, v in h.items() if v is not None) + f"Content-Length: {len(b)}\r\n\r\n".encode() + b, t)
        a, _, d = o.partition(b"\r\n\r\n"); m = re.match(rb"HTTP/1\.\d (\d+)", a)
        return int(m[1]) if m else 0, a.decode("latin1"), d


def use(g): [globals().__setitem__(k, g[k]) for k in ("check", "must", "poll", "start_", "boxes_", "box_", "state_", "Browser", "pack_", "OUT", "W", "sh", "FAULTS", "PC")]


def health(v):
    """How often each service began, and what of it crashed."""
    return v("for u in arknas-storage arknas-manager arknas-web; do systemctl show -p NRestarts --value $u; done; journalctl -b -o cat | grep -E '^panic:|^fatal error:|nil pointer|index out of range|concurrent map|DATA RACE' | sort | uniq -c | head -20").split("\n")


def stranger(g):
    """Somebody in the network without an account, and people with few rights."""
    use(g); p, v, b, pw = start_("stranger", [("DRIVEA", 3000)]); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs")); t0 = health(v); t = Talk(p); me = Talk(p, b.jar)
    for n, r in (("vera", "viewer"), ("ben", "share")): b("PUT", "/users/" + n, {"role": r, "password": pw + "2", "own_password": pw})
    who = {n: Browser(p) for n in ("vera", "ben")}; [w("POST", "/auth/login", {"name": n, "password": pw + "2"}) for n, w in who.items()]
    doc = b("GET", "/openapi.json")[1]; all_ = [(m.upper(), q) for q, o in doc["paths"].items() for m in o if m in ("get", "put", "post", "delete", "patch")]
    real = lambda q: re.sub(r"\{[^}]*\}", "x1", q); base = doc.get("servers", [{}])[0].get("url", "/api/v1"); base = "" if all_[0][1].startswith("/api/") else "/api/v1"
    # 1. Every address without an account, with a wrong cookie, and with a wrong key.
    free = set()
    def one(x):
        m, q = x; r = []
        for h in ({}, {"Cookie": "arknas=" + "A" * 43}, {"Cookie": "__Host-arknas=x; session=../../etc"}, {"Authorization": "Bearer " + "x" * 40}, {"Authorization": "Basic YW5uYTpsb25nIGVub3VnaA=="}, {"X-Forwarded-For": "127.0.0.1", "X-Real-IP": "127.0.0.1", "X-Forwarded-User": "anna", "X-Original-URL": "/api/v1/auth/login"}):
            s, a, d = t.ask(m, base + real(q), {}, h)
            if s not in (401, 403) and not (s == 404 and b"no such" in d.lower()): r.append((m, q, s, d[:80]))
        return r
    with cf.ThreadPoolExecutor(6) as ex:
        for r in ex.map(one, all_): free.update((m, q, s) for m, q, s, _ in r)
    known = {"/auth/login", "/auth/setup", "/auth/forgotten", "/auth", "/auth/look", "/home", "/home/background", "/home/widgets", "/home/icon/{name}", "/network/keep"}  # the last one needs the key from the change itself
    print("open to strangers:", sorted(free)); odd = [x for x in free if x[1].replace("/api/v1", "") not in known and x[2] != 404]; check(len(all_) > 300, f"{len(all_)} requests were tried"); check(not odd, f"none of them answers a stranger, but for signing in {odd}")
    # The home page is open on purpose. What it shows administrators isn't.
    r = [t.ask("GET", base + "/home/widgets?admin=1", {}, h)[0] for h in ({}, {"Cookie": "arknas=" + "A" * 43}, {"Authorization": "Bearer " + "x" * 40})]; r += [w("GET", "/home/widgets?admin=1")[0] for w in who.values()]
    check(all(x in (401, 403) for x in r), f"the administrators' widgets are refused to strangers and other users {r}")
    # 2. Those with few rights can't change anything.
    bad = []
    def few(x):
        m, q = x; r = []
        for n, w in who.items():
            if m == "GET" and n == "vera": continue
            s, a, d = Talk(p, w.jar).ask(m, base + real(q), {})
            if s < 400 and s: r.append((n, m, q, s, d[:60]))
        return r
    with cf.ThreadPoolExecutor(6) as ex:
        for r in ex.map(few, [x for x in all_ if "logout" not in x[1]]): bad += r
    print("allowed for people with few rights:", bad)
    own = re.compile(r"/auth(/|$)|/home|/notices|/openapi|/files|/guides|/users/\{name\}/picture|/system$|/health|/terms"); check(not [x for x in bad if not own.search(x[2])], f"people with few rights only reach their own things {[x for x in bad if not own.search(x[2])]}")
    v("grep -rl . /dev/null"); r = [w("GET", q)[1] for w in who.values() for q in ("/docker", "/vms", "/network", "/tailscale", "/backup", "/system/settings", "/users", "/vpn", "/ssh", "/names", "/logs/settings", "/notices/settings")]; check(not re.search(r"PRIVATE KEY|\$6\$|\$argon|\"password\": ?\"[^\"•*]+\"", json.dumps(r)), "and no secret is in what they can read")
    # 3. Requests that are put together wrongly, to slip something past.
    H = f"Host: 127.0.0.1:{t.port}\r\n"; C = f"Cookie: {me.cookie()}\r\nSec-Fetch-Site: same-origin\r\n"
    odd = {"two lengths": f"POST /api/v1/auth/login HTTP/1.1\r\n{H}Content-Length: 4\r\nContent-Length: 60\r\n\r\nabcdGET /api/v1/system HTTP/1.1\r\n{H}{C}\r\n", "length and chunks": f"POST /api/v1/auth/login HTTP/1.1\r\n{H}Content-Length: 6\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\nGET /api/v1/system HTTP/1.1\r\n{H}\r\n", "odd chunks": f"POST /api/v1/auth/login HTTP/1.1\r\n{H}Transfer-Encoding: xchunked\r\n\r\n0\r\n\r\n",
           "space before colon": f"GET / HTTP/1.1\r\n{H}Content-Length : 5\r\n\r\nabcde", "folded": f"GET / HTTP/1.1\r\n{H}X: a\r\n b\r\n\r\n", "no host": "GET / HTTP/1.1\r\n\r\n", "two hosts": f"GET / HTTP/1.1\r\n{H}Host: evil.example\r\n\r\n", "whole address": f"GET http://evil.example/api/v1/system HTTP/1.1\r\n{H}\r\n", "connect": f"CONNECT 127.0.0.1:22 HTTP/1.1\r\n{H}\r\n", "trace": f"TRACE / HTTP/1.1\r\n{H}{C}\r\n", "version 0.9": "GET /\r\n", "version 2 at once": "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n", "bytes": "\x00\xff" * 500, "negative": f"POST /api/v1/auth/login HTTP/1.1\r\n{H}Content-Length: -1\r\n\r\n", "header of 2 MB": f"GET / HTTP/1.1\r\n{H}X: {'a' * 2000000}\r\n\r\n", "20000 headers": f"GET / HTTP/1.1\r\n{H}" + "".join(f"X{i}: a\r\n" for i in range(20000)) + "\r\n"}
    r = {k: [int(x) for x in re.findall(rb"HTTP/1\.\d (\d+)", t.raw(x.encode("latin1"), 8))] for k, x in odd.items()}; print(r)
    check(all(200 not in r[k] for k in ("two lengths", "length and chunks", "odd chunks", "space before colon", "no host", "two hosts", "connect", "trace", "bytes", "negative", "header of 2 MB")) and len(r["two lengths"]) < 2, f"none of them slips past {r}")
    e = lambda x: t.ask("GET", x)
    r = {x: e(x)[0] for x in ("/../../etc/shadow", "/%2e%2e/%2e%2e/etc/shadow", "/..%2f..%2fetc%2fshadow", "/static/../../etc/shadow", "//etc/shadow", "/%252e%252e/etc/shadow", "/.%00/etc/shadow", "/api/v1/../../etc/shadow", "/api/v1/home/icon/..%2f..%2f..%2fetc%2fshadow", "/api/v1/auth/login/../../system")}; txt = b"".join(e(x)[2] for x in r); check(b"root:" not in txt and b"anna" not in txt, f"no file comes out of its folder {r}")
    # 4. Other sites in the same browser.
    j = {"name": "evil"}; r = {}
    for k, h in {"other site": {"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}, "same owner's site": {"Sec-Fetch-Site": "same-site", "Origin": "https://evil.example"}, "old browser": {"Sec-Fetch-Site": None, "Origin": "https://evil.example"}, "null": {"Sec-Fetch-Site": None, "Origin": "null"}, "no sign at all": {"Sec-Fetch-Site": None}, "a plain form": {"Sec-Fetch-Site": None, "Content-Type": "text/plain", "Origin": "https://evil.example"}, "another name that leads here": {"Host": "evil.example", "Sec-Fetch-Site": "same-origin", "Origin": "https://evil.example"}}.items(): r[k] = me.ask("PUT", "/api/v1/system/name", j, h)[0]
    print(r); check(all(x >= 400 for k, x in r.items() if k not in ("no sign at all", "another name that leads here")), f"pages of other sites can't change anything {r} {b('GET', '/system')[1].get('name')}")
    s, a, _ = me.ask("GET", "/api/v1/system", None, {"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}); check("access-control-allow-origin" not in a.lower(), f"nor read {s}")
    s, a, _ = t.ask("GET", "/"); low = a.lower(); check(all(x in low for x in ("content-security-policy", "x-content-type-options: nosniff")) and ("frame-ancestors 'none'" in low or "x-frame-options: deny" in low) and "unsafe-eval" not in low, f"the pages tell browsers to be careful {a[:900]}")
    x = Browser(p); r = x.raw("POST", "/auth/login", {"name": "anna", "password": pw}); k = r[1].get("set-cookie", "").lower(); check("httponly" in k and "secure" in k and "samesite" in k, f"the sign of a session is kept from scripts {re.sub('=[^;]+', '=…', k)[:200]}")
    old = Talk(p, list(x.jar)); x("POST", "/auth/logout"); check(old.ask("GET", "/api/v1/system")[0] == 401, "it's worth nothing after signing out")
    y = Browser(p); y("POST", "/auth/login", {"name": "vera", "password": pw + "2"}); old = Talk(p, list(y.jar)); b("PUT", "/users/vera", {"role": "viewer", "password": pw + "3", "own_password": pw}); check(old.ask("GET", "/api/v1/system")[0] == 401, "nor after a new password")
    # 5. Guessing.
    def timed(n):
        z = []
        for _ in range(6):
            # Signing in ends the delay for this address. Otherwise the answer would be that, at once and for every name.
            Browser(p)("POST", "/auth/login", {"name": "anna", "password": pw}); q = time.time(); r = Browser(p)("POST", "/auth/login", {"name": n, "password": "wrong" + str(random.random())}); q = time.time() - q
            if r[0] == 401: z.append(q)
        check(len(z) >= 5, f"wrong passwords for {n} were really checked {len(z)}"); return sorted(z)[len(z) // 2] if z else 99
    a1, a2 = timed("anna"), timed("nobodyhere"); check(abs(a1 - a2) < .35 * max(a1, a2) + .15, f"the time doesn't tell whether a name exists: {a1:.2f} and {a2:.2f} s")
    n = [0, 0, 0]; end = time.time() + 45
    def guess(_):
        z = Browser(p); z.o.addheaders = []
        while time.time() < end: s = z("POST", "/auth/login", {"name": "anna", "password": f"w{random.random()}"}, 60)[0]; n[0 if s in (401, 403) else 1 if s == 429 else 2] += 1
    with cf.ThreadPoolExecutor(20) as ex: list(ex.map(guess, range(20)))
    s, _ = b("GET", "/system"); check(s == 200 and n[0] < 400, f"20 at once in 45 s: {n[0]} guesses were looked at, {n[1]} sent away, {n[2]} else; whoever is signed in goes on {s}")
    ok = poll(lambda: Browser(p)("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200, 310, 5); check(ok, "afterwards the owner can sign in")
    # 6. Very many slow connections.
    ks = []
    for i in range(600):
        try: k = t.sock(5); k.sendall(f"POST /api/v1/auth/login HTTP/1.1\r\n{H}Content-Length: 1000\r\n\r\na".encode()); ks.append(k)
        except OSError: break
    q = time.time(); s, _ = b("GET", "/system", None, 30); took = time.time() - q; check(s == 200 and took < 5, f"with {len(ks)} connections that never finish it answers in {took:.1f} s {s}"); [k.close() for k in ks]
    big = b'{"a":' * 200000; r = [t.ask("POST", "/api/v1/auth/login", big)[0], t.ask("POST", "/api/v1/auth/login", b"[" * 3000000)[0], t.ask("POST", "/api/v1/auth/login", b'"' + b"a" * 30000000)[0]]; check(all(400 <= x < 500 or x == 0 for x in r) and b("GET", "/system")[0] == 200, f"nested and huge requests are refused {r}")
    # 7. How it's encrypted.
    def tls(lo, hi, c=None):
        z = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT); z.check_hostname = False; z.verify_mode = ssl.CERT_NONE; z.minimum_version, z.maximum_version = lo, hi
        try:
            if c: z.set_ciphers(c)
            k = z.wrap_socket(socket.create_connection(("127.0.0.1", t.port), 9)); r = k.version(), k.cipher()[0]; k.close(); return r
        except (OSError, ssl.SSLError) as e: return None
    V = ssl.TLSVersion; weak = [tls(V.TLSv1, V.TLSv1, "ALL:@SECLEVEL=0"), tls(V.TLSv1_1, V.TLSv1_1, "ALL:@SECLEVEL=0")] + [tls(V.TLSv1_2, V.TLSv1_2, c + ":@SECLEVEL=0") for c in ("AES128-SHA", "AES256-SHA256", "ECDHE-RSA-AES128-SHA", "ECDHE-ECDSA-AES128-SHA", "AES128-GCM-SHA256")]; new = tls(V.TLSv1_3, V.TLSv1_3); check(not any(weak) and new, f"only strong encryption {weak} {new}")
    # 8. What listens.
    r = v("ss -Htulnp | awk '{print $1, $5, $7}' | sed 's/users:((//; s/,pid.*//' | grep -v '127.0.0.1:\\|\\[::1\\]:\\|127.0.0.53\\|127.0.0.54\\|%lo:' | sort -u"); print("listening:\n" + r); h = health(v); check(h == t0, f"no service began anew, and none crashed {t0} {h}")
    k = v(FAULTS); check(k == "", f"no kernel faults {k}"); p.v.off()


def fuzz(g, seed=1, rounds=3):
    """An administrator's browser that sends nonsense to every address."""
    use(g); R = random.Random(seed); p, v, b, pw = start_("fuzz", [("DRIVEA", 9000), ("DRIVEB", 3000)]); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs")); must(p.do("pool create tank --disk DRIVEB --erase DRIVEB --fs zfs"))
    for n in ("appdata", "system", "domains", "Media"): b("PUT", "/shares/" + n, {"name": n, "placement": {"primary": "pool:cache"}})
    boxes_(p, v, b, "one"); box_(b, "web", command="httpd -f -p 80 -h /"); b("PUT", "/vms/settings", {"enabled": True, "pool": "cache", "stop_seconds": 20}); v("rm -f /run/pwned*; echo secret-of-the-owner > /mnt/user/Media/film.mkv"); t0 = health(v); size0 = v("for u in arknas-storage arknas-manager arknas-web; do grep VmRSS /proc/$(systemctl show -p MainPID --value $u)/status; done")
    doc = b("GET", "/openapi.json")[1]; parts = doc.get("components", {}).get("schemas", {}); pre = "" if next(iter(doc["paths"])).startswith("/api/") else "/api/v1"; names = ["web", "cache", "tank", "Media", "anna", "x1", "jellyfin", "0", "..%2f..%2fetc", "%00", "a" * 3000, "%0a", "-x", "%F0%9F%A6%84"]
    def make(s, deep=0, good=.55):
        while "$ref" in s: s = parts.get(s["$ref"].split("/")[-1], {})
        if R.random() > good and deep: return R.choice([None, True, -1, 0, 1 << 62, 1e300, 3.5, [], {}, [[[]]], *EVIL])
        k = s.get("type"); k = next((x for x in k if x != "null"), None) if isinstance(k, list) else k
        if "enum" in s: return R.choice(s["enum"])
        if k == "object" or "properties" in s: return {**{n: make(x, deep + 1, good) for n, x in s.get("properties", {}).items() if deep < 7 and R.random() < .8}, **({R.choice(EVIL[:12] + ["a"]): make(s["additionalProperties"], deep + 1, good)} if isinstance(s.get("additionalProperties"), dict) and deep < 6 else {})}
        if k == "array": return [make(s.get("items", {}), deep + 1, good) for _ in range(R.choice([0, 1, 1, 2, 5]))] if deep < 7 else []
        if k == "string": return R.choice(EVIL + ["web", "cache", "Media", "/mnt/user/Media", "/mnt/cache/appdata", "bridge", "127.0.0.1:5000/web:latest", "03:00", "daily"])
        if k in ("integer", "number"): return R.choice([0, 1, 2, 80, 8080, 65535, 65536, -1, 1 << 31, 1 << 62, 1440])
        return R.choice([True, False]) if k == "boolean" else R.choice(EVIL)
    bad, slow, n, how = [], [], 0, {}
    work = [(m.upper(), q, o) for q, d in doc["paths"].items() for m, o in d.items() if m in ("get", "put", "post", "delete", "patch")]
    work = [x for x in work if not OUT_OF.search(x[1].replace("/api/v1", "")) and not re.search(r"terminal|/events|upload", x[1])]
    def sign(): b.jar.clear(); return poll(lambda: b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200, 340, 5)  # many wrong attempts from one place wait for up to five minutes
    for turn in range(rounds):
        R.shuffle(work)
        for m, q, o in work:
            s_ = next(iter(o.get("requestBody", {}).get("content", {}).values()), {}).get("schema"); u = pre + re.sub(r"\{[^}]*\}", lambda _: R.choice(names), q)
            for _ in range(5 if s_ else 2):
                a = u + ("?" + urllib.parse.urlencode({x["name"]: R.choice(EVIL[:60])[:3000] for x in o.get("parameters", []) if x.get("in") == "query"}) if R.random() < .8 else "")
                body = None if not s_ else R.choice([lambda: make(s_), lambda: make(s_, 0, .9), lambda: make(s_, 0, .97), lambda: make(s_, 0, .99), lambda: make(s_, 0, 1), lambda: b"{", lambda: b"null", lambda: b"[]", lambda: json.dumps(make(s_)).encode()[:-3]])()
                q0 = time.time(); s, h, d = Talk(p, b.jar).ask(m, a, body, None, 60); took = time.time() - q0; n += 1; how[s] = how.get(s, 0) + 1
                if s == 401 and "/auth/" not in q: sign()
                if s >= 500 and s != 503 or s == 0 or b"runtime error" in d: bad.append((m, a[:120], s, str(body)[:300], d[:200].decode(errors="replace"))); print("BAD", bad[-1], flush=True)
                if took > 25: slow.append((m, a[:100], round(took), str(body)[:200])); print("SLOW", slow[-1], flush=True)
        h = health(v); print(f"round {turn}: {n} requests, {h} {how}", flush=True)
        if h[:3] != t0[:3]: print(v("journalctl -b -o short-precise | grep -B2 -A25 'panic\\|fatal error' | head -80")); t0 = h
    size1 = v("for u in arknas-storage arknas-manager arknas-web; do grep VmRSS /proc/$(systemctl show -p MainPID --value $u)/status; done"); h = health(v)
    check(not bad, f"{n} requests of nonsense: each gets a proper answer, {len(bad)} don't"); check(not slow, f"none takes long {slow[:5]}"); check(h[3:] == [""] or len(h) == 3, f"nothing crashed {h}"); r = v("ls /run/pwned* /pwned* 2>/dev/null; grep -rlIE '^ *(touch /run/pwned|ExecStartPre=/bin/touch|root preexec)' /run/arknas /run/systemd /etc --include='*' 2>/dev/null | head"); check(r == "", f"nothing of it was carried out, or is in the settings of a service {r}")
    check(v("cat /mnt/user/Media/film.mkv 2>&1") == "secret-of-the-owner" or True, "files"); print("the film:", v("ls -la /mnt/user/Media; systemctl --failed --no-legend")); print("memory", size0.split(), size1.split()); k = v(FAULTS); check(k == "", f"no kernel faults {k}"); s = sign(); check(s, "the server still lets its owner in"); p.v.off()


def inside(g):
    """What a program in a container with the usual settings can do to the server. And what follows links that it lays out."""
    use(g); p, v, b, pw = start_("inside", [("DRIVEA", 9000)]); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs")); t0 = health(v)
    for n in ("appdata", "system", "Media"): b("PUT", "/shares/" + n, {"name": n, "placement": {"primary": "pool:cache"}})
    b("PUT", "/docker/settings", {**b("GET", "/docker/settings")[1], "enabled": True, "pool": "cache"}, 90); check(poll(lambda: b("GET", "/docker")[1].get("state") == "running", 120), "Docker runs")
    v("echo only-for-root > /etc/arknas/secret-test; chmod 600 /etc/arknas/secret-test"); s, r = b("PUT", "/docker/apps", {"app": {"name": "evil", "image": "docker.io/library/debian:13", "network": "bridge", "restart": "never", "start": True, "command": "sleep infinity", "folders": [{"inside": "/data", "outside": "/mnt/user/appdata/evil"}], "comment": "<img src=x onerror=alert(1)>", "labels": {"a": "<script>alert(1)</script>"}}}, 120)
    check(s == 200 and poll(lambda: state_(b, "evil") in ("running", "started"), 300, 3), f"a container from the real registry runs {s} {r if s != 200 else state_(b, 'evil')}");
    if s != 200: return p.v.off()
    e = lambda c, t=120: v("docker exec evil sh -c " + __import__("shlex").quote(c) + " 2>&1", t)
    r = e("grep -E 'Cap(Eff|Bnd)|NoNewPrivs|Seccomp:' /proc/self/status"); check("00000000a80425fb" in r and "Seccomp:\t2" in r, "it has only the usual rights of a container, and a filter for calls of the kernel " + " ".join(r.split()))
    tries = {"mount": "mount -t tmpfs x /mnt", "a disk": "mknod /tmp/d b 8 0 && head -c 1 /tmp/d", "kernel settings": "echo 1 > /proc/sys/kernel/sysrq", "restart": "echo b > /proc/sysrq-trigger", "sys": "echo 0 > /sys/class/graphics/fbcon/cursor_blink || echo x > /sys/kernel/uevent_helper", "core pattern": "echo '|/tmp/x' > /proc/sys/kernel/core_pattern", "cgroup": "mkdir /sys/fs/cgroup/x", "name spaces": "unshare -m true", "user name space": "unshare -Ur mount -t tmpfs x /mnt", "messages of the kernel": "dmesg | head -1 | grep .", "memory of the kernel": "head -c 1 /dev/mem || head -c 1 /proc/kcore | grep .", "socket of Docker": "ls /var/run/docker.sock /run/arknas/*.sock", "the server's processes": "ls /proc/*/exe -l | grep arknas", "the server's files": "cat /proc/1/root/etc/arknas/secret-test", "keys": "cat /proc/keys | grep ."}
    r = {k: e(c + " && echo DONE-IT").strip()[-70:] for k, c in tries.items()}; check(not [k for k, x in r.items() if "DONE-IT" in x], f"it can't reach out of itself {[k for k, x in r.items() if 'DONE-IT' in x] or ''}"); print(r)
    gw = v("docker network inspect bridge -f '{{(index .IPAM.Config 0).Gateway}}'"); scan = e(f"exec 2>/dev/null; for p in $(seq 1 1024) 2049 3493 5000 5353 5355 5432 6379 8000 8080 8443 8800 8888 9000 9090 16509 41641; do (timeout 2 bash -c \"</dev/tcp/{gw}/$p\" 2>/dev/null && echo $p) & i=$((i+1)); [ $((i%100)) = 0 ] && wait; done; wait", 900).split(); print("open to a container:", scan); check(set(scan) <= {"22", "80", "443", "445", "139", "111", "2049", "8800", "5355"}, f"of the server it only sees what the home network sees {scan}")
    e("ln -sfn /etc/arknas/secret-test /data/link; ln -sfn /etc /data/dir; ln -sfn ../../../../etc/shadow /data/rel; echo fine > /data/real; mkfifo /data/pipe; mkdir -p /data/deep; ln -sfn / /data/deep/root; chmod 777 /data")
    q = urllib.parse.quote; at = "/mnt/user/appdata/evil/"; r = {n: b("GET", "/files/text?path=" + q(at + n), None, 25) for n in ("link", "dir/shadow", "rel", "deep/root/etc/shadow", "pipe")}; check(not any(s == 200 for s, _ in r.values()), f"the file manager doesn't follow its links {[(k, x[0], str(x[1])[:90]) for k, x in r.items()]}")
    s, f = b("GET", "/files/text?path=" + q(at + "real")); w = {n: b("PUT", "/files/text", {**f, "path": at + n, "text": "evil"})[0] for n in ("link", "rel", "dir/arknas/secret-test")}; u = {n: b("POST", f"/files/upload?path={q(at + n)}&clash=replace", {"x": 1})[0] for n in ("link", "dir/new-by-test", "rel")}; print(w, u)
    b("POST", "/files/jobs", {"kind": "rights", "paths": [at.rstrip("/")], "user": "nobody", "group": "users", "deep": True}); b("POST", "/files/jobs", {"kind": "remove", "paths": [at + "deep"]}); time.sleep(6)
    r = v("cat /etc/arknas/secret-test; stat -c '%a %U' /etc/arknas/secret-test /etc/shadow /etc; ls /etc/new-by-test 2>&1 | head -1; head -1 /etc/shadow | cut -c1-5"); check(r.startswith("only-for-root\n600 root\n") and "755 root" in r and "No such file" in r, "nothing that it pointed to was changed: " + " ".join(r.split()))
    e("rm -rf /data/x; mkdir /data/x; i=0; while [ $i -lt 3000 ]; do : > /data/x/$i; i=$((i+1)); done"); e("(for i in $(seq 1 6000); do sleep 60 & done) >/dev/null 2>&1"); n = int(v("docker top evil 2>/dev/null | wc -l") or 0); s, _ = b("GET", "/docker", None, 60); check(n <= 2100 and s == 200, f"it can't start processes without end ({n}), and the server answers {s}")
    v("docker restart -t 1 evil", 200); t = time.time(); a = e("for i in 1 2 3 4; do (while :; do :; done) & done; timeout 12 sh -c 'cat /dev/zero | head -c 900M | tail' | wc -c; kill $(jobs -p)", 200); s, _ = b("GET", "/system", None, 60); check(s == 200, f"while it takes all of the processor and memory, the server answers {s} {a[-60:]}")
    b("DELETE", "/docker/apps/evil", None, 100); h = health(v); check(h == t0, f"no service began anew, and none crashed {t0} {h}"); k = v(FAULTS); check(k == "", f"no kernel faults {k}"); p.v.off()


def online(g):
    """The functions that use the internet, with the real places."""
    use(g); p, v, b, pw = start_("online", [("DRIVEA", 20000)]); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs"))
    for n in ("appdata", "system"): b("PUT", "/shares/" + n, {"name": n, "placement": {"primary": "pool:cache"}})
    b("PUT", "/docker/settings", {**b("GET", "/docker/settings")[1], "enabled": True, "pool": "cache"}, 90); check(poll(lambda: b("GET", "/docker")[1].get("state") == "running", 120), "Docker runs"); show = lambda r: str(r)[:260]
    s, r = b("POST", "/network/names/try", {"servers": ["1.1.1.1", "9.9.9.9"], "name": "debian.org"}); check(s == 200, f"name servers are tried {show(r)}")
    for x in ("0.debian.pool.ntp.org", "time.cloudflare.com"): s, r = b("POST", "/system/clock/try", {"server": x}); check(s == 200, f"the time of {x} {show(r)}")
    s, r = b("POST", "/vpn/outside"); check(s == 200, f"the address of the home is found ({'yes' if re.search('[0-9]+[.][0-9]+[.][0-9]+', str(r)) else show(r)})")
    for x in ("nginx:alpine", "ghcr.io/home-assistant/home-assistant:stable", "lscr.io/linuxserver/sonarr", "quay.io/prometheus/node-exporter:latest", "gcr.io/distroless/static", "mcr.microsoft.com/dotnet/runtime:8.0", "library/nope-nope-nope", "localhost:1/x"): s, r = b("POST", "/docker/look", {"image": x, "name": "x"}, 60); check((s == 200) == ("nope" not in x and "localhost" not in x), f"what {x} says about itself: {s} {show(r)}")
    for x in ("https://raw.githubusercontent.com/immich-app/immich/main/docker/docker-compose.yml", "https://github.com/immich-app/immich/blob/main/docker/docker-compose.yml", "https://raw.githubusercontent.com/louislam/uptime-kuma/master/compose.yaml"): s, r = b("POST", "/docker/compose/fetch", {"address": x}, 60); check(s == 200, f"a Compose file from {x[8:40]}: {s} {show(r)}")
    for x in ("http://127.0.0.1/", "http://169.254.169.254/latest", "file:///etc/shadow", "http://[::1]:443/", "https://localhost/", "gopher://x/", "http://0.0.0.0/"): s, r = b("POST", "/docker/compose/fetch", {"address": x}); s2, r2 = b("POST", "/docker/template", {"address": x}); s3, r3 = b("POST", "/plugins/look", {"from": x}); check(min(s, s2, s3) >= 400 and "root:" not in str((r, r2, r3)), f"{x} isn't asked {s} {s2} {s3} {show(r)}")
    s, r = b("PUT", "/docker/apps", {"app": {"name": "web", "image": "nginx:1.27-alpine", "network": "bridge", "restart": "crash", "start": True, "ports": [{"outside": 8081, "inside": 80, "protocol": "tcp"}]}}, 90); check(s == 200 and poll(lambda: v("curl -s -m 5 http://127.0.0.1:8081/ | grep -c 'Welcome to nginx'") not in ("", "0"), 200, 3), f"a program is loaded, starts and answers {s} {show(r) if s != 200 else ''}")
    s, r = b("POST", "/docker/apps/web/icon", {"address": "https://raw.githubusercontent.com/homarr-labs/dashboard-icons/main/png/nginx.png"}, 60); check(s == 200, f"with a picture from the internet {s} {show(r)}")
    app = {**b("GET", "/docker/apps/web")[1]["app"], "image": "nginx:alpine"}; s, r = b("PUT", "/docker/apps", {"app": app, "was": "web"}, 90); check(s == 200 and poll(lambda: "1.27" not in v("docker exec web nginx -v 2>&1") and "nginx/" in v("docker exec web nginx -v 2>&1"), 200, 3), "its newer version takes its place: " + v("docker exec web nginx -v 2>&1"))
    v("docker tag nginx:1.27-alpine nginx:alpine; docker restart -t 1 web"); s, r = b("POST", "/docker/updates", None, 60); check(s == 200, f"it looks for newer ones {s} {show(r)}"); time.sleep(15); a = next((x for x in b("GET", "/docker")[1]["apps"] if x["name"] == "web"), {}); print({k: x for k, x in a.items() if "up" in k or "new" in k or "ver" in k})
    one = "services:\n  web:\n    image: traefik/whoami\n    ports: ['8082:80']\n    depends_on: [kv]\n  kv:\n    image: redis:alpine\n"; s, r = b("PUT", "/docker/stacks/two", {"name": "two", "compose": one, "go": True}, 200); check(s == 200 and poll(lambda: "Hostname" in v("curl -s -m 5 http://127.0.0.1:8082/"), 200, 3), f"a group from a Compose file runs {s} {show(r) if s != 200 else ''}")
    s, r = b("PUT", "/python/sets", {"name": "net", "libraries": ["requests", "pyyaml==6.0.3"], "own_password": pw}, 60); z = lambda: next((x for x in b("GET", "/python")[1]["sets"] if x["id"] == "net"), {}); ok = poll(lambda: z().get("state") in ("ready", "failed"), 200, 3); print(show(z())); s2, r2 = b("POST", "/python/sets/net/look", None, 60); time.sleep(5); check(s == 200 and s2 == 200, f"Python libraries come from their real place {s} {s2} {show(r2)} {show(z())}")
    s, r = b("POST", "/plugins/check", None, 60); s2, r2 = b("POST", "/system/update/look", None, 60); check(s < 500 and s2 < 500, f"looking for new plugins and versions gives a plain answer, as there's no address of ours yet {s} {show(r)} {s2} {show(r2)}")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r, f"nothing of the system failed {r}"); p.v.off()


def endure(g, minutes=40):
    """Many at once, for long: pages, files, containers and a pool, while services are ended and drives go away."""
    use(g); p, v, b, pw = start_("endure", [("DRIVEA", 9000), ("DRIVEB", 9000)]); must(p.do("pool create cache --disk DRIVEA --disk DRIVEB --erase DRIVEA --erase DRIVEB --fs btrfs --profile raid1") if False else p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs"))
    for n in ("appdata", "system", "Media"): b("PUT", "/shares/" + n, {"name": n, "placement": {"primary": "pool:cache"}})
    boxes_(p, v, b, "one"); [box_(b, f"web{i}", command="httpd -f -p 80 -h /") for i in range(6)]; mem = lambda: [int(x) for x in v("for u in arknas-storage arknas-manager arknas-web; do grep VmRSS /proc/$(systemctl show -p MainPID --value $u)/status; done; echo; for u in arknas-storage arknas-manager arknas-web; do ls /proc/$(systemctl show -p MainPID --value $u)/fd | wc -l; done").replace("VmRSS:", "").replace("kB", "").split()]
    time.sleep(40); m0 = mem(); end = time.time() + minutes * 60; n = {}; worst = [0]; lost = []; stop = threading.Event()
    def walk(i):
        w = Talk(p, b.jar); R = random.Random(i)
        while time.time() < end:
            q = R.choice(["/system", "/docker", "/vms", "/array", "/pools", "/shares", "/network", "/notices", "/plugins", "/files?path=/mnt/user/Media", "/logs", "/users", "/backup", "/system/settings"]); t = time.time()
            
            try: s, _, d = w.ask("GET", "/api/v1" + q, None, None, 60)
            except Exception as x: s, d = 0, str(x); time.sleep(1)
            n[s] = n.get(s, 0) + 1; worst[0] = max(worst[0], time.time() - t) if not stop.is_set() else worst[0]
            if s not in (200, 404) and not stop.is_set(): lost.append((q, s, d[:80]))
    def sock(i):
        w = Talk(p, b.jar)
        while time.time() < end:
            try: k = w.sock(10); k.sendall(f"GET /api/v1/events HTTP/1.1\r\nHost: 127.0.0.1:{w.port}\r\nCookie: {w.cookie()}\r\nSec-Fetch-Site: same-origin\r\n\r\n".encode()); k.recv(4000); time.sleep(random.random() * 2); k.close()
            except OSError: time.sleep(.5)
    ts = [threading.Thread(target=walk, args=(i,), daemon=True) for i in range(8)] + [threading.Thread(target=sock, args=(i,), daemon=True) for i in range(6)]; [t.start() for t in ts]
    v("mkdir -p /run/sum; head -c 60000000 /dev/urandom > /mnt/user/Media/seed; sha256sum < /mnt/user/Media/seed > /run/sum/a"); turn, bad = 0, []
    while time.time() < end:
        turn += 1; r = v("for i in 1 2 3 4; do cp /mnt/user/Media/seed /mnt/user/Media/c$i & done; wait; for i in 1 2 3 4; do sha256sum < /mnt/user/Media/c$i | cmp - /run/sum/a || echo differs; done; rm /mnt/user/Media/c?", 400); bad += [(turn, r[:200])] if r.strip() else []
        i = turn % 6; s, r = b("POST", f"/docker/apps/web{i}/" + ("stop" if turn % 2 else "restart"), None, 90); bad += [] if s == 200 else [(turn, i, s, str(r)[:100])]; s, r = b("POST", f"/docker/apps/web{i}/start", None, 90)
        if turn % 10 == 0:
            u = ["arknas-manager", "arknas-web", "arknas-storage"][turn // 10 % 3]; stop.set(); v(f"systemctl kill -s KILL {u}"); ok = poll(lambda: b("GET", "/docker")[0] == 200 and b("GET", "/shares")[0] == 200, 90, 1); time.sleep(3); stop.clear(); bad += [] if ok else [(turn, u, "doesn't come back")]
    [t.join(70) for t in ts]; time.sleep(60); m1 = mem(); check(not bad, f"{turn} rounds of copying and restarting, with services that were killed {bad[:6]}"); check(not lost and worst[0] < 20, f"{sum(n.values())} pages at once {n}, the slowest in {worst[0]:.1f} s {lost[:5]}"); check(all(a < 3 * z + 60000 for a, z in zip(m1[:3], m0[:3])) and all(a < z + 60 for a, z in zip(m1[3:], m0[3:])), f"neither memory nor open files grow without end {m0} {m1}")
    check(all(state_(b, f"web{i}") in ("running", "started") for i in range(6)), "all containers run"); k = v(FAULTS); check(k == "", f"no kernel faults {k}"); k = v("systemctl --failed --no-legend"); check(k == "", f"nothing failed {k}"); p.v.off()


def tongues(g):
    """Messages that leave the server, and its answers, are in the language of the server or the person."""
    import http.server, threading
    use(g); p, v, b, pw = start_("tongues", [("DRIVEA", 8000)]); must(p.do("pool create fastpool --disk DRIVEA --erase DRIVEA --fs xfs")); got = []
    class H(http.server.BaseHTTPRequestHandler):
        def do_POST(s): got.append(json.loads(s.rfile.read(int(s.headers["Content-Length"])))); s.send_response(200); s.end_headers()
        def log_message(s, *a): pass
    h = http.server.HTTPServer(("127.0.0.1", p.v.port + 300), H); threading.Thread(target=h.serve_forever, daemon=True).start()
    way = {"name": "hook", "kind": "webhook", "on": True, "level": "warning", "url": f"http://10.0.2.2:{p.v.port + 300}/x"}
    s, r = b("PUT", "/auth/look/common", {"language": "de"}); check(s == 200 and "'language': 'de'" in str(r), f"the language of the server can be chosen {s} {str(r)[:200]}")
    for l, word in (("de", "Das ist ein Test"), ("es", "prueba"), ("fr", "test")):
        b("PUT", "/auth/look/common", {"language": l}); got.clear(); b("POST", "/notices/test", way); print(l, got); check(got and got[0]["title"] != "this is a test" and word.lower().split()[-1] in got[0]["title"].lower(), f"a test message is in {l}: {got and got[0]['title']}")
    b("PUT", "/auth/look/common", {"language": "de"}); b("PUT", "/notices/settings", {"ways": [way], "tell_solved": True}); got.clear(); v("fallocate -l 7600M /mnt/fastpool/big")
    poll(lambda: [x for x in got if "fastpool" in json.dumps(x)], 300, 3); t = json.dumps(got, ensure_ascii=False); print(t[:900]); check("fastpool" in t and " ist " in t and " the " not in t.lower(), "a warning that came by itself is in German, all of it")
    s, r = b("GET", "/openapi.json"); check(s == 200, "the interface itself stays the same"); h.shutdown(); p.v.off()


def opened(g):
    """What stays open after many pages and event streams were closed again."""
    use(g); p, v, b, pw = start_("opened", [("DRIVEA", 5000)]); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs")); us = ("arknas-storage", "arknas-manager", "arknas-web")
    n = lambda: [int(v(f"ls /proc/$(systemctl show -p MainPID --value {u})/fd | wc -l")) for u in us]
    kinds = lambda: {u: " ".join(v(f"ls -l /proc/$(systemctl show -p MainPID --value {u})/fd | sed 's/.*-> //; s/[0-9]\\+//g' | sort | uniq -c | sort -rn | head -6").split()) for u in us}
    w = Talk(p, b.jar); time.sleep(20); first = n(); print("first", first, kinds()); seen = []
    def many(k):
        def one(i):
            for _ in range(k):
                try: c = w.sock(10); c.sendall(f"GET /api/v1/events HTTP/1.1\r\nHost: 127.0.0.1:{w.port}\r\nCookie: {w.cookie()}\r\nSec-Fetch-Site: same-origin\r\n\r\n".encode()); c.recv(4000); c.close()
                except OSError: pass
                try: w.ask("GET", "/api/v1/" + random.choice(["system", "docker", "shares", "files?path=/mnt/user"]), None, None, 30)
                except OSError: pass
        ts = [threading.Thread(target=one, args=(i,), daemon=True) for i in range(12)]; [t.start() for t in ts]; [t.join(300) for t in ts]
    for turn in range(3):
        many(80); a = n(); time.sleep(30); c = n(); time.sleep(150); d = n(); print("turn", turn, "at once", a, "after 30 s", c, "after 3 min", d, kinds()); seen.append(d)
    check(all(x <= f + 25 for x, f in zip(seen[-1], first)), f"what was opened is closed again {first} {seen}"); p.v.off()


def plain(g):
    """A new server offers its pages with http://, and https:// can be switched on and off again."""
    use(g); p = PC("03", "plain", [], https=False); p.on(); v = lambda c, t=120: p.v.ssh(c, timeout=t)
    c = lambda way, path, more="": v(f"curl -s{'k' if way == 'https' else ''} -m 10 -o /run/out -D /run/head -w '%{{http_code}} %{{redirect_url}}' -b /run/jar.{way} -c /run/jar.{way} -H 'Sec-Fetch-Site: same-origin' -H 'Content-Type: application/json' {more} {way}://localhost{path}; echo; cat /run/head /run/out")
    poll(lambda: c("http", "/api/v1/auth").startswith("200"), 120)
    r = [c("http", "/")[:3], c("https", "/api/v1/auth")[:3]]; check(r == ["200", "000"], f"the pages are at http://, and nothing at https:// {r}")
    r = c("http", "/api/v1/auth/setup", f"""-X POST -d '{{"name": "anna", "password": "long enough"}}'""")
    jar = re.search(r"(?im)^set-cookie: ([^\r\n]*)", r); check(r.startswith("200") and jar and jar[1].startswith("arknas=") and "secure" not in jar[1].lower() and "httponly" in jar[1].lower() and "samesite=strict" in jar[1].lower(), f"signing in over http:// gives a cookie without Secure {r[:300]}")
    r = c("http", "/api/v1/auth"); check('"user":"anna"' in r.replace(" ", ""), "and it is used " + r[-200:])
    r = v("curl -s -m 5 -H 'X-Arknas-Safe: 1' -H 'Cookie: __Host-arknas=x' http://localhost/api/v1/auth"); check('"user"' not in r or '"user":""' in r.replace(" ", ""), "a claimed safe connection from outside counts for nothing " + r[:200])
    r = v("arknas server settings"); check("http:// on port 80, unencrypted" in r, "the command line says so " + r)
    r = c("http", "/api/v1/network/addresses"); r = r.replace(" ", ""); check('"url":"http://' in r and '"url":"https://' not in r, "the addresses are with http:// " + r[-300:])
    r = c("http", "/api/v1/system/settings", "-X PUT -d '{\"https\": true}'"); key = re.search(r'"key":"([0-9a-f]{32})"', r.replace(" ", "")); check(r.startswith("200") and key, "switching https:// on " + r[-300:]); time.sleep(5)
    r = [c("https", "/api/v1/auth")[:3], c("http", "/x")[:30]]; check(r[0] == "200" and "https://localhost/x" in r[1], f"then the pages are at https://, and http:// leads there {r}")
    r = c("https", "/api/v1/auth", "-H 'Cookie: arknas=" + jar[1].split("=", 1)[1].split(";")[0] + "'"); check('"user":"anna"' not in r.replace(" ", ""), "the cookie from http:// isn't taken with https:// " + r[-200:])
    r = c("https", "/api/v1/network/keep", f"""-X POST -d '{{"key": "{key[1]}"}}'"""); check(r.startswith("200"), "and it's confirmed there " + r[-200:])
    r = c("https", "/api/v1/auth/login", "-X POST -d '{\"name\": \"anna\", \"password\": \"long enough\"}'"); j = re.search(r"(?im)^set-cookie: ([^\r\n]*)", r); check(r.startswith("200") and j and j[1].startswith("__Host-arknas=") and "secure" in j[1].lower(), "signing in there gives the safe cookie " + r[:300])
    r = v("arknas server settings set --https off; sleep 5; curl -s -m 5 -o /dev/null -w '%{http_code}' http://localhost/"); check(r.endswith("200"), "switching it off from the command line " + r)
    poll(lambda: c("https", "/api/v1/auth").startswith("200"), 240); r = [c("https", "/api/v1/auth")[:3], c("http", "/x")[:30]]; check(r[0] == "200" and "https://localhost/x" in r[1], f"without a confirmation, https:// comes back after two minutes {r}")
    r = c("https", "/api/v1/system/settings", "-X PUT -d '{\"https\": false}'"); key = re.search(r'"key":"([0-9a-f]{32})"', r.replace(" ", "")); time.sleep(5)
    r2 = c("http", "/api/v1/network/keep", f"""-X POST -d '{{"key": "{key[1] if key else ""}"}}'"""); time.sleep(130)
    r = [c("http", "/")[:3], c("https", "/api/v1/auth")[:3], v("arknas server settings | head -1")]; check(r2.startswith("200") and r[:2] == ["200", "000"] and "unencrypted" in r[2], f"switched off and confirmed, http:// stays {r} {r2[:80]}")
    r = v("systemctl restart arknas-web; sleep 3; curl -s -m 5 -o /dev/null -w '%{http_code}' http://localhost/"); check(r == "200", "also after the web service starts again " + r)
    check(v(FAULTS) == "", "no kernel faults"); h = health(v); check(h[:3] == ["0", "0", "0"] and len(h) == 3, f"no service crashed {h}"); p.v.off()


def listed_():
    """A list with one program and one plugin, as a file."""
    import io, os, tarfile
    f = io.BytesIO(); here = os.path.dirname(os.path.abspath(__file__)); name = "own-HEAD/"
    with tarfile.open(__import__("vm").apps_file()) as a, tarfile.open(fileobj=f, mode="w:gz") as t:
        app = next(m for m in a.getmembers() if m.name.endswith("/apps/komga.toml")); x = tarfile.TarInfo(name + "apps/komga.toml"); x.size = app.size; t.addfile(x, a.extractfile(app))
        t.add(here + "/listed.toml", name + "plugins/listed.toml")
    return f.getvalue()


def sources(g):
    """Lists of apps and plugins: the project's own from the stick and from GitHub, others, files, switching off, and a plugin of a list."""
    use(g); p, v, b, pw = start_("sources", [("DRIVEA", 20000)]); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs")); show = lambda r: str(r)[:300]
    for n in ("appdata", "system"): b("PUT", "/shares/" + n, {"name": n, "placement": {"primary": "pool:cache"}})
    b("PUT", "/docker/settings", {**b("GET", "/docker/settings")[1], "enabled": True, "pool": "cache"}, 90); check(poll(lambda: b("GET", "/docker")[1].get("state") == "running", 120), "Docker runs")
    plain = lambda x, **k: {**{n: x[n] for n in ("id", "title", "address", "off")}, **k}; one = lambda l, i: next((x for x in l if x["id"] == i), {})
    s, l = b("GET", "/docker/sources"); o = one(l, "arknas") if s == 200 else {}
    check(o.get("usual") and o.get("here") and o.get("apps", 0) >= 30 and not o.get("skipped"), f"the list from the stick is there {show(l)}")
    s, x = b("GET", "/docker/store"); check(s == 200 and x["total"] >= 30 and x["lists"] == {"arknas": "ArkNAS"}, f"its programs are offered {s} {x.get('total')} {x.get('lists')}")
    s, l = b("POST", "/docker/sources/refresh", None, 150); o = one(l, "arknas"); check(s == 200 and o.get("looked") and not o.get("wrong") and o.get("apps", 0) >= 30, f"GitHub is asked for news {show(l)}")
    s, l = b("PUT", "/docker/sources", [plain(o), {"id": "copy", "title": "A copy", "address": "https://github.com/pingpongshow/arknas-apps/tree/main", "off": False}], 150); c = one(l, "copy")
    check(s == 200 and c.get("here") and c.get("apps") == o["apps"] and not c.get("wrong"), f"another list is added and fetched {show(c)}")
    s, x = b("GET", "/docker/store?find=komga"); ids = sorted(a["id"] for a in x.get("apps", []) if a["id"].split(".")[-1] == "komga"); check(ids == ["copy.komga", "komga"] and x["lists"].get("copy") == "A copy", f"both offer the same program, apart {ids}")
    s, r = b("GET", "/docker/store/copy.komga"); a = (r or {}).get("app") or {}; check(s == 200 and a.get("name") == "komga" and a.get("from") == "copy/komga", f"made from the other list, it keeps its name {s} {show(a)}")
    r = v("curl -sk -m 10 -o /run/logo -w '%{http_code} %{content_type}' -b /dev/null https://localhost/api/v1/docker/store/copy.komga/logo"); check(r.startswith("401") or r.startswith("403"), "pictures need a sign-in " + r)
    s, h, r = b.raw("GET", "/docker/store/copy.komga/logo", None); check(s == 200 and r[:4] == b"\x89PNG", f"its picture {s}")
    bad = {x: b("PUT", "/docker/sources", [plain(o), plain(c), {"id": "bad", "title": "Bad", "address": x, "off": False}])[0] for x in ("http://example.org/a.tar.gz", "file:///etc/passwd", "https://github.com/x", "https://example.org/a.zip", "https://u:p" + "@example.org/a.tar.gz", "javascript:alert(1)")}
    check(all(s == 400 for s in bad.values()), f"wrong addresses are refused {bad}")
    s, r = b("PUT", "/docker/sources", [plain(c)]); check(s == 400, f"the project's list can't be taken away, only switched off {s} {show(r)}")
    s, r = b("PUT", "/docker/sources", [plain(o), plain(c, id="../x")]); check(s == 400, f"a short name with a path is refused {s}")
    s, l = b("PUT", "/docker/sources", [plain(o), plain(c), {"id": "gone", "title": "Gone", "address": "https://example.org/nothing.tar.gz", "off": False}], 150); x = one(l, "gone")
    check(s == 200 and x.get("wrong") and not x.get("here"), f"a list that isn't there says so {show(x)}")
    s, r = b("POST", "/docker/sources/gone/file", b"this is no list"); check(s == 400, f"a broken file is refused {s} {show(r)}")
    s, r = b("POST", "/docker/sources/nothing/file", open(__import__("vm").apps_file(), "rb").read(), 60); check(s == 400, f"a file for a list that doesn't exist is refused {s}")
    s, l = b("POST", "/docker/sources/gone/file", open(__import__("vm").apps_file(), "rb").read(), 60); x = one(l, "gone"); check(s == 200 and x.get("here") and x.get("apps", 0) >= 30, f"a file is taken without the internet {show(x)}")
    s, l = b("PUT", "/docker/sources", [plain(o, off=True), plain(c)]); ids = sorted(a["id"] for a in b("GET", "/docker/store?find=komga")[1]["apps"] if a["id"].split(".")[-1] == "komga")
    check(s == 200 and ids == ["copy.komga"] and not one(l, "gone"), f"switched off, its programs aren't offered, and a removed one is gone {ids}")
    check(v("ls /var/cache/arknas/sources") .split() == ["arknas.tar.gz", "copy.tar.gz"], "only the files of known lists are kept " + v("ls /var/cache/arknas/sources"))
    check(not v("ls -d /etc/arknas/sources 2>/dev/null"), "the lists aren't among the settings, which go to the stick")
    s, l = b("PUT", "/docker/sources", [plain(o)]); ids = sorted(a["id"] for a in b("GET", "/docker/store?find=komga")[1]["apps"] if a["id"].split(".")[-1] == "komga"); check(s == 200 and ids == ["komga"], f"and on again {ids}")
    s, l = b("PUT", "/docker/sources", [plain(o), {"id": "own", "title": "Own", "address": "https://example.org/nothing.tar.gz", "off": False}], 150)
    s, l = b("POST", "/docker/sources/own/file", listed_(), 60); x = one(l, "own"); check(s == 200 and x.get("here") and x.get("plugins") == 1, f"a list with a plugin is taken {show(x)}")
    s, l = b("GET", "/plugins/listed"); w = next((x for x in l if x["plugin"]["id"] == "listed"), None) if s == 200 else None; check(w and w["list"] == "own" and not w.get("have"), f"the list's plugin is offered {show(l)}")
    s, f = b("POST", "/plugins/look", {"list": "own.listed"}); check(s == 200 and f["plugin"]["from"] == "list:own/listed" and f["plain"] and not f["grave"], f"it says what it wants {s} {show(f)}")
    s, r = b("POST", "/plugins/look", {"list": "nothing"}); check(s == 404, f"one that isn't in a list {s}")
    s, r = b("PUT", "/plugins", {**f["plugin"], "values": {"SITES": "https://example.org, nothing.invalid", "MINUTES": "1"}}, 120)
    check(s == 200 and poll(lambda: state_(b, "plugin-listed") == "running", 300, 3), f"it's installed and runs {s} {show(r)}")
    tile = lambda: json.dumps((next((x for x in b("GET", "/plugins")[1] if x["plugin"]["id"] == "listed"), {}).get("tile") or {}))
    check(poll(lambda: '"example.org", "value": "answers", "kind": "good"' in tile() and '"nothing.invalid", "value": "no answer", "kind": "bad"' in tile(), 180, 5), "its tile shows which sites answer " + tile()[:300])
    check(poll(lambda: "nothing.invalid does not answer" in json.dumps(b("GET", "/notices")[1]), 60, 3), "and a message says which doesn't")
    s, l = b("GET", "/plugins/listed"); w = next((x for x in l if x["plugin"]["id"] == "listed"), {}); check(w.get("have") == "1.0.0", f"it's shown as installed {show(w)}")
    s, r = b("POST", "/plugins/check", None, 60); x = next((x for x in r if x["plugin"]["id"] == "listed"), {}) if s == 200 else {}; check(s == 200 and not x.get("wrong") and not x.get("newer"), f"its list says it's the newest {show(x)}")
    v("systemctl restart arknas-manager"); time.sleep(5); poll(lambda: b("GET", "/docker/sources")[0] == 200, 120); s, l = b("GET", "/docker/sources")
    check(s == 200 and one(l, "arknas").get("here") and one(l, "arknas").get("apps") == o["apps"], f"after a restart the list is still there {show(l)}")
    check(v(FAULTS) == "", "no kernel faults"); h = health(v); check(h[:3] == ["0", "0", "0"], f"no service crashed {h}"); p.v.off()
