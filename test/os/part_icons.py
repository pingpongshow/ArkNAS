"""Icons of containers: from the list, uploaded, from an address, after a restart and with a new name."""
import http.server, json, re, struct, threading, time, zlib


def png(side, colour):
    """A picture of one colour."""
    c = lambda k, d: struct.pack(">I", len(d)) + k + d + struct.pack(">I", zlib.crc32(k + d))
    return b"\x89PNG\r\n\x1a\n" + c(b"IHDR", struct.pack(">IIBBBBB", side, side, 8, 2, 0, 0, 0)) + c(b"IDAT", zlib.compress((b"\0" + bytes(colour) * side) * side)) + c(b"IEND", b"")


def icons(g):
    for k in ("check", "must", "poll", "start_", "boxes_", "box_", "state_", "Browser"): globals()[k] = g[k]
    import urllib.request, urllib.error
    p, v, b, pw = start_("icons", [("DRIVEA", 3000)]); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs")); b("PUT", "/shares/appdata", {"name": "appdata", "placement": {"primary": "pool:cache"}}); boxes_(p, v, b, "one")
    def raw(method, path, body=None, **h):
        try: r = b.o.open(urllib.request.Request(b.at + "/api/v1" + path, method=method, headers={**b.h, "Content-Type": "application/octet-stream", **h}, data=body), timeout=60)
        except urllib.error.HTTPError as e: r = e
        except OSError as e: return 0, str(e).encode(), {}  # it stops reading what is too large
        return r.status, r.read(), {k.lower(): x for k, x in r.headers.items()}
    icon = lambda n: raw("GET", f"/docker/apps/{n}/icon"); seen = lambda n: next((a for a in b("GET", "/docker")[1]["apps"] if a["name"] == n), {}); kept = lambda: v("ls /etc/arknas/docker/icons 2>/dev/null || true")

    # What comes with the list
    s, r = b("GET", "/docker/store"); ids = [a["id"] for a in r["apps"]]; none = [i for i in ids if raw("GET", f"/docker/store/{i}/logo")[1][:4] != b"\x89PNG"]; check(len(ids) > 25 and not none, f"all {len(ids)} programs of the list bring their icon {none}")
    s, r = box_(b, "site", command="httpd -f -p 80 -h /", **{"from": "arknas/nginx"}); s2, r2 = box_(b, "plain", command="httpd -f -p 80 -h /"); poll(lambda: state_(b, "site") == state_(b, "plain") == "running", 90)
    at = icon("site"); check(seen("site").get("icon") and at[0] == 200 and at[1] == raw("GET", "/docker/store/nginx/logo")[1], f"a container made from it has the same one {s} {str(r)[:200]} {at[0]}"); check(not seen("plain").get("icon") and icon("plain")[0] == 404, "another one has none, as nothing is guessed from its name")
    check(raw("GET", "/docker/apps/site/icon", **{"If-None-Match": at[2].get("etag", "")})[0] == 304, "a browser needn't load it again")

    # One's own
    s, r, _ = raw("PUT", "/docker/apps/plain/icon", png(900, (200, 30, 30))); mine = icon("plain"); check(s == 200 and seen("plain").get("own_icon") and mine[0] == 200 and mine[1][:4] == b"\x89PNG" and struct.unpack(">I", mine[1][16:20])[0] == 192 and kept() == "plain.png", f"an upload is kept, small {s} {r[:200]} {mine[0]} {kept()}")
    bad = {k: raw("PUT", "/docker/apps/plain/icon", x)[0] for k, x in {"text": b"hello", "page": b"<html><script>alert(1)</script>", "drawing": b"<svg xmlns='http://www.w3.org/2000/svg'/>", "half": png(50, (1, 2, 3))[:60], "large": b"\x89PNG\r\n\x1a\n" + b"0" * (5 << 20)}.items()}; check(all(400 <= x < 500 or x == 0 for x in bad.values()) and icon("plain")[1] == mine[1], f"what isn't a picture isn't taken {bad}")
    check(raw("PUT", "/docker/apps/nobody/icon", png(20, (0, 0, 0)))[0] >= 400 and raw("PUT", "/docker/apps/..%2Fplain/icon", png(20, (0, 0, 0)))[0] >= 400 and kept() == "plain.png", "nor for a container that isn't there " + kept())
    s, r = b("POST", "/docker/apps/site/icon", {"program": "immich"}); check(s == 200 and seen("site").get("own_icon") and icon("site")[1] not in (at[1], mine[1]), f"that of another program in the list {s} {r}")
    s, r = b("DELETE", "/docker/apps/site/icon"); check(s == 200 and icon("site")[1] == at[1] and not seen("site").get("own_icon") and kept() == "plain.png", f"and back to the usual one {s} {r}")
    # There is no internet here, so one is put where the server keeps what it loaded
    import hashlib, base64
    to = "https://icons.example"; n = hashlib.sha256((to + "/a.png").encode()).hexdigest(); v(f"d=/run/arknas/manager/private/docker/icons; mkdir -p $d; echo {base64.b64encode(png(64, (20, 120, 20))).decode()} | base64 -d > $d/{n}")
    asked = []
    class H(http.server.BaseHTTPRequestHandler):
        def do_GET(self): asked.append(self.path); self.send_response(200); self.end_headers(); self.wfile.write(png(64, (1, 1, 1)))
        def log_message(self, *a): pass
    w = http.server.ThreadingHTTPServer(("127.0.0.1", 0), H); threading.Thread(target=w.serve_forever, daemon=True).start(); home = f"http://10.0.2.2:{w.server_port}"
    s, r = b("POST", "/docker/apps/site/icon", {"address": to + "/a.png"}); x = icon("site"); s2, r2 = b("POST", "/docker/apps/site/icon", {"address": home + "/a.png"}); s3, _ = b("POST", "/docker/apps/site/icon", {"address": "file:///etc/shadow"}); check(s == 200 and x[1][:4] == b"\x89PNG" and x[1] != at[1] and s2 >= 400 and s3 >= 400 and not asked and icon("site")[1] == x[1], f"from an address on the internet, but nothing at home is asked {s} {r} {s2} {r2} {s3} {asked}")
    a = b("GET", "/docker/apps/plain")[1]["app"]; s, r = box_(b, "third", command="httpd -f -p 80 -h /", icon=to + "/a.png"); poll(lambda: state_(b, "third") == "running", 60); check(icon("third")[1][:4] == b"\x89PNG" and seen("third").get("icon"), f"a template's own icon is used {s} {str(r)[:200]}")

    # A new name, removed and new
    s, r = b("PUT", "/docker/apps", {"app": {**a, "name": "renamed"}, "was": "plain"}, 90); poll(lambda: state_(b, "renamed") == "running", 60); check(icon("renamed")[1] == mine[1] and kept().split() == ["renamed.png", "site.png"], f"it goes along with a new name {s} {str(r)[:200]} {kept()}")
    b("DELETE", "/docker/apps/renamed"); poll(lambda: state_(b, "renamed") == "gone", 60); box_(b, "renamed", command="httpd -f -p 80 -h /"); poll(lambda: state_(b, "renamed") == "running", 60); check(icon("renamed")[1] == mine[1], "what was removed and comes back still has it")

    # Others, and after a restart
    b("PUT", "/users/ben", {"role": "share", "password": "another one", "own_password": pw}); o = Browser(p); s = o("POST", "/auth/login", {"name": "ben", "password": "another one"})[0]; check(o("DELETE", "/docker/apps/site/icon")[0] in (401, 403, 404) and o("POST", "/docker/apps/site/icon", {"program": "immich"})[0] in (401, 403, 404) and icon("site")[1] == x[1], f"somebody without the right can't change it {s}")
    b("POST", "/system/restart"); time.sleep(15); p.v.up()
    def again():
        nonlocal b
        b = Browser(p); return b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200
    poll(again, 90); poll(lambda: state_(b, "renamed") == "running", 180); check(icon("renamed")[1] == mine[1] and icon("site")[1] == x[1] and seen("renamed").get("own_icon"), "after a restart they're the same")
    r = v("systemctl --failed --no-legend"); check(not r.strip(), "nothing failed " + r); w.shutdown(); p.v.off()
