"""What is new in Docker and Apps. storage.py gives its helpers, so that nothing is there twice:

    import part_docker
    part_docker.setup(globals())      # after the helpers are defined
    {... "dockerparts": part_docker.dockerparts}

Run: run.sh storage dockerparts. Images come from the small registry of storage.py. Nothing is
asked on the internet."""
import json, os, re, time


def setup(g):
    for k in ("PC", "Browser", "Images", "check", "must", "poll", "start_", "sh", "FAULTS"): globals()[k] = g[k]


def rich(reg, name, tag="latest", **config):
    """Gives an image of the registry what real ones say about themselves."""
    d = reg.tags[f"{name}:{tag}"]; m = json.loads(reg.blobs[d]); c = json.loads(reg.blobs[m["config"]["digest"]]); c["config"].update(config)
    raw = json.dumps(c).encode(); m["config"].update(size=len(raw), digest=reg.put(raw)); reg.tags[f"{name}:{tag}"] = reg.put(json.dumps(m).encode())


def dockerparts():
    """Docker's limits and networks, what an image says about itself, the docker run line, what was removed, Compose files with their versions, and the list of apps."""
    p, v, b, pw = start_("dockerparts", [("DRIVEA", 4000)])
    sh(f"tar -C {p.dir} -cf /tmp/parts-{os.getpid()}.tar config"); p.v.put(f"/tmp/parts-{os.getpid()}.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar"); must(p.do("array import --from /run/config")); must(p.do("array start")); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs"))
    reg = Images(p); reg.make("web", "one"); rich(reg, "web", ExposedPorts={"80/tcp": {}, "53/udp": {}}, Volumes={"/config": {}}, Env=["PATH=/bin", "COLOUR=blue"], Labels={"org.opencontainers.image.title": "Web", "org.opencontainers.image.description": "Shows a page", "org.opencontainers.image.version": "1.0"})
    v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}; sleep 1"); img = "127.0.0.1:5000/web:latest"
    b("PUT", "/shares/appdata", {"name": "appdata", "placement": {"primary": "pool:cache"}})

    def look(test=lambda d: True, seconds=120):
        return poll(lambda: (lambda s, d: d if s == 200 and test(d) else None)(*b("GET", "/docker")), seconds) or b("GET", "/docker")[1]
    of = lambda d, n: next((a for a in d.get("apps", []) if a["name"] == n), {"state": "gone"})
    runs = lambda *ns: lambda d: all(of(d, n)["state"] == "running" for n in ns)
    def done(r, seconds=240):
        s, x = r
        if s != 200: return f"{s} {x}"
        if not (x or {}).get("task"): return ""
        t = poll(lambda: (lambda s, t: t if s == 200 and t["state"] not in ("waiting", "running") else None)(*b("GET", "/tasks/" + x["task"]["id"])), seconds, .5)
        return "it takes too long" if not t else t.get("error", "") if t["state"] != "cancelled" else "cancelled"
    app = lambda name, **k: {"name": name, "image": img, "network": "bridge", "restart": "crash", "start": True, "command": "httpd -f -p 80 -h /", **k}
    limit = lambda n: v(f"docker inspect -f '{{{{.HostConfig.PidsLimit}}}}' {n}")

    # Settings: what is there without being said, limits without a restart
    s, r = b("PUT", "/docker/settings", {"enabled": True, "pool": "cache"}); d = look(lambda d: d["state"] == "running"); check(s == 200 and d["state"] == "running", f"Docker runs {s} {d['state']} {d.get('why')}")
    s, g = b("GET", "/docker/settings"); check(s == 200 and g["processes"] == 2048 and g["appdata"] == "/mnt/user/appdata" and g["versions"] == 10 and g["build"] and not g["reach"], f"the usual settings {g}")
    s, a = b("GET", "/docker/about"); s2, sp = b("GET", "/docker/space"); check(s == s2 == 200 and re.match(r"\d+\.", a["version"]) and a["data"] and set(sp) - {"at", "busy"} == {"images", "containers", "volumes", "builds"}, f"version and space {a} {sp}")
    r = done(b("PUT", "/docker/apps", {"app": app("web", ports=[{"outside": 8081, "inside": 80, "protocol": "tcp"}], folders=[{"outside": "/mnt/user/appdata/web", "inside": "/config"}], variables=[{"name": "PASS", "value": "very secret", "secret": True}])})); look(runs("web")); q = done(b("PUT", "/docker/apps", {"app": app("small", processes=64)})); look(runs("small")); check(not r and not q and limit("web") == "2048" and limit("small") == "64", f"containers have a limit of processes {r} {q} {limit('web')} {limit('small')}")
    was = v("systemctl show -p MainPID --value arknas-docker; docker inspect -f '{{.State.StartedAt}}' web"); s, r = b("PUT", "/docker/settings", {"processes": 500}); poll(lambda: limit("web") == "500", 20); check(s == 200 and limit("web") == "500" and limit("small") == "64" and was == v("systemctl show -p MainPID --value arknas-docker; docker inspect -f '{{.State.StartedAt}}' web"), f"another limit counts at once, and nothing restarts {limit('web')} {limit('small')}")

    # A network for each connection, and the way between the server and its containers
    s, o = b("GET", "/docker/offers"); n = (o or [{}])[0].get("network", {}); check(s == 200 and o and n.get("subnet") == "10.0.2.0/24" and n.get("gateway") == "10.0.2.2" and n.get("range") and n["parent"] == o[0]["name"], f"a network at home is offered, with everything filled in {o}")
    s, r = b("PUT", "/docker/settings", {"networks": [n], "reach": False}); s2, ns = b("GET", "/docker/networks"); check(s == 200 and any(x["name"] == n["name"] and x["kind"] == "own" and x["there"] for x in ns), f"and made {s} {r if s != 200 else ''}")
    me, gw = o[0]["address"].split("/")[0], n["gateway"]
    bad = {x: b("PUT", "/docker/apps", {"app": app("own", network=n["name"], address=x)}) for x in (me, gw, "10.9.9.9", "10.0.2.255")}; check(all(400 <= s < 500 for s, _ in bad.values()) and "the server" in str(bad[me][1]), f"an address of its own is in the network, and nobody else's {bad}")
    r = done(b("PUT", "/docker/apps", {"app": app("own", network=n["name"], address="10.0.2.200", ports=[{"outside": 22, "inside": 80, "protocol": "tcp"}])})); d = look(runs("own")); s, r2 = b("PUT", "/docker/apps", {"app": app("own-2", network=n["name"], address="10.0.2.200")}); check(not r and of(d, "own").get("address") == "10.0.2.200" and s == 409 and "own" in str(r2), f"one gets it, with ports that the server keeps for itself, and then nobody else {r} {s} {r2}")
    b("DELETE", "/docker/apps/own"); ok = poll(lambda: "own" not in v("docker network inspect -f '{{range .Containers}}{{.Name}} {{end}}' " + n["name"]).split(), 20); check(ok, "and gives it back when it's removed")
    r = done(b("PUT", "/docker/apps", {"app": app("lone", network=n["name"], mac="02:42:ac:11:00:42")})); d = look(runs("lone")); at = of(d, "lone").get("address", ""); check(not r and at.startswith("10.0.2.") and "02:42:ac:11:00:42" in v("docker inspect lone"), f"a container with an address and a hardware address of its own {r} {at}")
    far = lambda: v(f"curl -s -m 3 http://{at}/version"); check(far() == "", "the server can't reach it by itself"); s, r = b("PUT", "/docker/settings", {"reach": True}); ok = poll(lambda: far() == "one", 30); check(ok, f"but does if that's wanted {s} " + v("ip -br link | grep docker-way; ip route | grep docker-way"))
    b("PUT", "/docker/settings", {"reach": False}); ok = poll(lambda: "docker-way" not in v("ip -br link"), 20); check(ok and far() == "", "and no longer afterwards, with nothing left over"); b("DELETE", "/docker/apps/lone"); b("PUT", "/docker/settings", {"networks": []})

    # What an image says, and the other ways to a container
    s, f = b("POST", "/docker/look", {"image": img, "name": "page"}); check(s == 200 and {(x["inside"], x["protocol"]) for x in f["ports"]} == {(80, "tcp"), (53, "udp")} and f["folders"][0]["inside"] == "/config" and f["folders"][0]["outside"] == "/mnt/user/appdata/page" and any(x["name"] == "COLOUR" for x in f["variables"]) and not any(x["name"] == "PATH" for x in f["variables"]) and f["title"] == "Web", f"an image says what it needs {s} {f}")
    s, r = b("POST", "/docker/look", {"image": "127.0.0.1:5000/nothing"}); check(s >= 400, f"one that isn't there {s} {r}")
    s, r = b("POST", "/docker/line", {"line": f"docker run -d \\\n --name line -p 8085:80 -v ./data:/config -e COLOUR=red --pids-limit 99 --restart unless-stopped {img} httpd -f -p 80 -h /"}); q = done(b("PUT", "/docker/apps", {"app": r.get("app", {})})); d = look(runs("line")); check(s == 200 and not q and v("curl -s -m 5 localhost:8085/version") == "one" and limit("line") == "99" and v("docker exec line sh -c 'echo $COLOUR'") == "red" and of(d, "line")["folders"][0]["outside"].startswith("/mnt/user/appdata/"), f"a docker run line becomes a container {s} {r} {q}")
    s, r = b("POST", "/docker/shown", b("GET", "/docker/apps/web")[1]["app"]); check(s == 200 and "docker run" in r["line"] and "8081:80" in r["line"] and "services:" in r["file"] and "very secret" not in json.dumps(r), f"and the other way round, without secrets {s} {r}")
    s, r = b("GET", "/docker/ports"); check(s == 200 and any(x["port"] == 8081 and x["by"] == "web" for x in r) and any(x["port"] == 80 and not x["app"] for x in r), f"who has which port {s} {str(r)[:300]}")
    a = b("GET", "/docker/apps/web")[1]["app"]; a.update(name="web-2", ports=[{"outside": 8086, "inside": 80, "protocol": "tcp"}], folders=[{"outside": "/mnt/user/appdata/web-2", "inside": "/config"}]); r = done(b("PUT", "/docker/apps", {"app": a, "like": "web"})); look(runs("web-2")); check(not r and v("docker exec web-2 sh -c 'echo $PASS'") == "very secret", f"a copy knows the secrets {r}")

    # Removed, and back again
    v("echo kept > /mnt/user/appdata/web/mine"); b("DELETE", "/docker/apps/web"); s, r = b("GET", "/docker/gone"); x = next((i for i in r if i["name"] == "web"), {}); files = v("find /etc/arknas /run/arknas -xdev -type f -size -2048k -print0 | xargs -0 grep -l 'very secret' 2>/dev/null | grep -v web-2 | head"); check(s == 200 and x.get("app") and "very secret" not in json.dumps(x), f"a removed container's description stays, without its secrets {s} {x} {files}")
    r = done(b("PUT", "/docker/apps", {"app": {**x.get("app", {}), "variables": [{"name": "PASS", "value": "new one", "secret": True}]}})); look(runs("web")); check(not r and v("docker exec web cat /config/mine") == "kept" and not any(i["name"] == "web" for i in b("GET", "/docker/gone")[1]), f"it's installed again with its folder {r}")
    b("DELETE", "/docker/apps/line"); s, r = b("DELETE", "/docker/gone/line"); check(s == 200 and not any(i["name"] == "line" for i in r), f"and can be forgotten {s}")

    # Compose: looked at while it's typed
    f = f"services:\n  a:\n    image: {img}\n    command: httpd -f -p 80 -h /\n    ports: ['8081:80']\n    volumes: ['./data:/config']\n    environment: {{X: '${{WORD}}', Y: '${{PASSWORD:?it is needed}}'}}\n  b:\n    image: {img}\n"
    s, l = b("POST", "/docker/compose/look", {"name": "pair", "compose": f, "env": "PASSWORD=x"}); a = next((x for x in l.get("containers", []) if x["name"] == "a"), {}); check(s == 200 and len(l["containers"]) == 2 and a["ports"][0]["by"] == "web" and a["ports"][0]["free"] > 8081 and a["folders"][0]["instead"] == "/mnt/user/appdata/pair/data" and any(x["name"] == "WORD" and not x["given"] for x in l["values"]) and any(x["name"] == "PASSWORD" and x["must"] and x["secret"] for x in l["values"]), f"what a file makes, with a taken port, a folder beside it and what it asks for {s} {l}")
    s, l = b("POST", "/docker/compose/look", {"name": "pair", "compose": "services:\n  a:\n    image: x\n   ports: [1]\n"}); check(s == 200 and l["problems"] and l["problems"][0]["line"] in (3, 4), f"a fault, with its line {s} {l}")
    s, l = b("POST", "/docker/compose/look", {"name": "pair", "compose": f"services:\n  a:\n    image: {img}\n    networks: [there]\nnetworks:\n  there:\n    external: true\n"}); check(s == 200 and any(x["name"] == "there" and x["missing"] for x in l["networks"]), f"a network of somebody else that isn't there {s} {l}")
    r = done(b("PUT", "/docker/stacks/outer", {"compose": f"services:\n  a:\n    image: {img}\n    networks: [there]\nnetworks:\n  there:\n    external: true\n", "go": True})); check("there" in r, f"it isn't started then {r}"); b("DELETE", "/docker/stacks/outer")
    good = f.replace("8081:80", "8090:80").replace("./data", "/mnt/user/appdata/pair/data"); env = "WORD=there\nPASSWORD=x\n"
    s, r = b("PUT", "/docker/stacks/pair", {"compose": good, "env": env, "start": True, "go": False}); time.sleep(5); check(s == 200 and not v("docker ps -aq --filter label=com.docker.compose.project=pair"), f"only saved {s} {r}")
    r = done(b("POST", "/docker/stacks/pair/start")); d = look(lambda d: any(x["name"] == "pair" and x["state"] == "running" for x in d["stacks"])); s, said = b("GET", "/docker/stacks/pair/said"); check(not r and v("curl -s -m 5 localhost:8090/version") == "one" and s == 200 and said["lines"] and not said["goes"], f"started, with what Docker said {r} {said}")
    r = done(b("PUT", "/docker/stacks/pair", {"compose": good.replace("8090", "8091"), "env": env, "start": True, "override": "services:\n  a:\n    environment: {Z: more}\n"})); check(not r and v("curl -s -m 5 localhost:8091/version") == "one" and v("docker exec pair-a-1 sh -c 'echo $Z'") == "more", f"changed, with a second file {r}")
    s, r = b("GET", "/docker/stacks/pair/versions"); check(s == 200 and r and "8090" in r[0]["compose"] and r[0]["by"] == "anna", f"the one before is kept {s} {str(r)[:300]}")
    for i in range(12): b("PUT", "/docker/stacks/pair", {"compose": good.replace("8090", "8091") + f"# {i}\n", "env": env, "start": True, "go": False})
    r = b("GET", "/docker/stacks/pair/versions")[1]; check(len(r) == 10, f"ten at most: {len(r)}"); s, r = b("GET", "/docker/stacks/pair/log?lines=20"); check(s == 200, f"the log of all {s}")
    v("mkdir -p /mnt/user/appdata/files && printf 'services:\\n  a:\\n    image: x\\n' > /mnt/user/appdata/files/compose.yaml && echo A=1 > /mnt/user/appdata/files/.env"); s, r = b("GET", "/docker/compose/folder?path=/mnt/user/appdata/files"); check(s == 200 and "image: x" in r["compose"] and "A=1" in r["env"], f"a folder that has one {s} {r}"); s, r = b("GET", "/docker/compose/folder?path=/etc"); check(s >= 400, f"but not any folder {s} {r}")
    s, r = b("POST", "/docker/compose/fetch", {"address": "http://127.0.0.1/api/v1/auth"}); check(s >= 400, f"the server can't be asked to fetch from itself {s} {r}")

    # Made here from a Dockerfile. Debian's Compose has to do it without docker-buildx.
    v(f"mkdir -p /mnt/user/appdata/made && printf 'FROM {img}\\nCOPY word /word\\n' > /mnt/user/appdata/made/Dockerfile && echo first > /mnt/user/appdata/made/word"); m = "services:\n  a:\n    build: /mnt/user/appdata/made\n    command: httpd -f -p 80 -h /\n    ports: ['8092:80']\n"
    s, l = b("POST", "/docker/compose/look", {"name": "own", "compose": m}); check(s == 200 and not l["problems"] and l["risks"], f"a file that makes a program says so {s} {l}")
    r = done(b("PUT", "/docker/stacks/own", {"compose": m, "go": True}), 400); s, said = b("GET", "/docker/stacks/own/said"); check(not r and v("curl -s -m 5 localhost:8092/word") == "first" and said["made"], f"it's made and runs {r} {str(said)[-1500:]}")
    v("echo second > /mnt/user/appdata/made/word"); r = done(b("POST", "/docker/stacks/own/build"), 400); check(not r and poll(lambda: v("curl -s -m 5 localhost:8092/word") == "second", 30), f"and made again {r}")
    s, l = b("POST", "/docker/compose/look", {"name": "own", "compose": m.replace("/mnt/user/appdata/made", "/etc")}); check(s == 200 and l["problems"], f"only from a share {s} {l}"); b("PUT", "/docker/settings", {"build": False}); s, l = b("POST", "/docker/compose/look", {"name": "own", "compose": m}); check(l["problems"], f"and only if it's allowed {l}"); b("PUT", "/docker/settings", {"build": True})
    r = done(b("POST", "/docker/stacks/own/restart")); check(not r, f"a group restarts {r}"); done(b("DELETE", "/docker/stacks/own")); s, r = b("GET", "/docker/gone"); check(any(x["name"] == "own" and x.get("stack") for x in r), "a removed group can be installed again too"); s, sp = b("DELETE", "/docker/builds"); check(s == 200, f"what is left of making it can be emptied {s} {sp}")

    # What is left when an image is made anew has no name, and goes by itself. One with a name stays, and goes with its container only if somebody asks for it.
    loose = lambda: v("docker images -q -f dangling=true").split(); was = set(loose())  # the group made again above left one too
    v(f"mkdir -p /run/left; for w in one two; do printf 'FROM {img}\\nRUN echo '$w' > /left\\n' | docker build -q -t left:latest - ; done; docker tag left:latest left:before"); check(len(set(loose()) - was) == 1, f"making one anew leaves one without a name {loose()}, before {was}")
    v(f"docker tag {img} other:kept; docker run -d --name goes other:kept sleep 600; docker rmi left:before"); check(poll(lambda: not loose(), 480) and v("docker images -q left:latest"), f"it goes by itself, and the one with a name stays {loose()}")
    v("docker run -d --name left left:latest sleep 600"); s, r = b("GET", "/docker/images"); x = next((i for i in r if "left:latest" in i["names"]), {}); check(x.get("used") == ["left"] and x.get("here") and not x.get("loose"), f"it's known who uses it, and that it was made here {x}")
    s, r = b("DELETE", "/docker/apps/left?image=1", None, 60); check(s < 300 and not v("docker images -q left:latest"), f"the image goes with its container {s} {r}"); s, r = b("DELETE", "/docker/apps/goes", None, 60); check(s < 300 and v("docker images -q other:kept"), f"and stays if nobody asked {s} {r}"); v("docker rmi other:kept")
    v(f"docker tag {img} base:here; printf 'FROM base:here\\nRUN echo x > /on\\n' | DOCKER_BUILDKIT=0 docker build -q -t top:latest - ; docker run -d --name top top:latest sleep 600"); s, r = b("GET", "/docker/images"); x = next((i for i in r if "base:here" in i["names"]), {}); check(x.get("used") or x.get("base") == ["top:latest"], f"one that others are made from isn't called unused {x}"); b("DELETE", "/docker/apps/top?image=1", None, 60); v("docker rmi base:here")

    # Docker's own places
    v(f"docker volume create spare; docker run -d --name bare -v /x {img} sleep 1; docker rm -f bare"); s, r = b("GET", "/docker/volumes"); check(s == 200 and any(x["name"] == "spare" and not x["used"] for x in r) and any(x["bare"] for x in r), f"volumes {s} {str(r)[:400]}")
    s, r = b("DELETE", "/docker/volumes/unused"); check(s == 200 and any(x["name"] == "spare" for x in r) and not any(x["bare"] and not x["used"] for x in r), f"those without a name go, the others stay {s} {str(r)[:300]}"); s, r = b("DELETE", "/docker/volumes/spare"); check(s == 200 and not any(x["name"] == "spare" for x in r), f"one by one {s}")

    # The list, and what needs a look
    s, l = b("GET", "/docker/store"); s2, f = b("GET", "/docker/store?find=photos"); s3, k = b("GET", "/docker/store?good=1"); check(s == 200 and l["total"] >= 32 and sum(l["counts"].values()) == l["total"] and 0 < f["total"] < l["total"] and 0 < k["total"] < l["total"], f"the list {s} {l.get('total')}, looked through {f.get('total')}, to begin with {k.get('total')}")
    bad = [i["id"] for i in l["apps"] if b("GET", f"/docker/store/{i['id']}/about")[0] != 200]; check(not bad, f"everything says what it does {bad}")
    b("PUT", "/docker/settings", {"appdata": "/mnt/user/appdata/programs"}); s, r = b("GET", "/docker/store/sonarr"); check(s == 200 and any(x["outside"] == "/mnt/user/appdata/programs/sonarr" for x in r["app"]["folders"]), f"the usual place is used {s} {r['app'].get('folders')}"); b("PUT", "/docker/settings", {"appdata": "/mnt/user/appdata"})
    reg.make("web", "two"); r = done(b("POST", "/docker/updates")); done(b("PUT", "/docker/apps", {"app": app("fails", restart="never", command="sh -c 'exit 3'")})); done(b("PUT", "/docker/apps", {"app": app("cache", **{"from": "arknas/redis", "recipe": "old"})})); time.sleep(5)
    s, w = b("GET", "/docker/attention"); kinds = {(x["name"], x["kind"]) for x in w}; check(s == 200 and {("web", "update"), ("fails", "fault"), ("cache", "recipe")} <= kinds, f"what needs a look {s} {w}")
    s, r = b("POST", "/docker/newer", {"name": "cache", "stack": False}); check(s == 200 and r["differs"] and "redis" in r["app"]["image"], f"what a newer description changes {s} {r}"); b("PUT", "/docker/recipe", {"name": "cache", "stack": False}); check(not any(x["name"] == "cache" and x["kind"] == "recipe" for x in b("GET", "/docker/attention")[1]), "and it can stay as it is")

    # All of it after a restart
    b("PUT", "/docker/settings", {"networks": [n], "reach": True}); done(b("PUT", "/docker/apps", {"app": app("lone", network=n["name"])})); look(runs("lone")); b("POST", "/system/restart"); time.sleep(15); p.v.up()
    def again():
        nonlocal b
        b = Browser(p); return b("POST", "/auth/login", {"name": "anna", "password": pw})[0] == 200
    poll(again, 90); d = look(runs("web", "lone"), 180); at = of(d, "lone").get("address", "-"); check(runs("web", "lone")(d) and poll(lambda: far() != "", 40), f"after a restart everything is back, also the way to {at}")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r.strip(), "nothing failed " + r); p.v.off()


FORMAT = {
    "steps": """title = "Steps"
kind = "Server"
about = "Setup steps, keys and values for the person."
source = "https://example.org"
finish = "Sign in with ADMIN."
show = ["ADMIN"]
[app]
image = "127.0.0.1:5000/web:latest"
command = "httpd -f -p 80 -h /config"
[[app.ports]]
outside = 8131
inside = 80
protocol = "tcp"
local = true
[[app.folders]]
outside = "{data}"
inside = "/config"
[[app.variables]]
name = "ADMIN"
value = "{secret:len20#admin}"
secret = true
[[app.variables]]
name = "ADMIN_HASH"
value = "{hash:bcrypt:ADMIN}"
[[app.variables]]
name = "NACL"
value = "{secret:nacl#n}"
secret = true
[[app.variables]]
name = "PUB"
value = "{secret#n.public}"
[[files]]
path = "keys/key.pem"
text = "{secret:cert:{host}#tls}"
mode = "0600"
[[files]]
path = "keys/cert.pem"
text = "{secret#tls.cert}"
[[files]]
path = "keys/hash"
text = "{hash:sha512crypt:ADMIN} {hash:argon2id:ADMIN} {hash:pbkdf2:ADMIN}"
[[setup]]
title = "Token"
command = ["sh", "-c", "sleep 3; echo tok-$(cat /proc/sys/kernel/random/uuid)"]
show = "Its token"
wait_port = 80
wait_path = "/"
[[setup]]
title = "Argv"
command = ["touch", "/config/argv-done"]
[[setup]]
title = "Shell"
command = ["sh", "-c", 'echo "$ADMIN" > /config/fromenv; echo said {env:PUB}']
[[setup]]
title = "Once"
interactive = true
command = ["sh", "-c", "echo once > /config/once"]
""",
    "pair": """title = "Pair"
kind = "Server"
about = "A group with setup steps."
source = "https://example.org"
show = ["TOKEN"]
[group]
no_page = true
env = '''
TOKEN={secret:hex32#token}
DATA={data}
'''
compose = '''
services:
  app:
    image: 127.0.0.1:5000/web:latest
    command: httpd -f -p 80 -h /data
    ports: ["127.0.0.1:8132:80"]
    environment:
      TOKEN: ${TOKEN}
    volumes: ["${DATA}:/data"]
  side:
    image: 127.0.0.1:5000/web:latest
'''
[[setup]]
title = "Token"
service = "app"
command = ["sh", "-c", 'echo "$TOKEN" > /data/token']
[[setup]]
title = "Once"
service = "app"
interactive = true
command = ["sh", "-c", "sleep 10; test -s /data/token && echo once > /data/once"]
""",
    "home": """title = "Home"
kind = "Server"
about = "An address of its own at home."
source = "https://example.org"
[app]
image = "127.0.0.1:5000/web:latest"
command = "httpd -f -p 80 -h /"
home = true
[[app.ports]]
outside = 80
inside = 80
protocol = "tcp"
""",
}


def appformat():
    """The format of a list's programs against Docker itself: setup steps with and without a shell, one at a command line in a container that runs once, ports only at 127.0.0.1, values shown to the person, keys and hashes in starting files, and an address of its own at home."""
    import io, tarfile
    p, v, b, pw = start_("appformat", [("DRIVEA", 4000)])
    sh(f"tar -C {p.dir} -cf /tmp/fmt-{os.getpid()}.tar config"); p.v.put(f"/tmp/fmt-{os.getpid()}.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar"); must(p.do("array import --from /run/config")); must(p.do("array start")); must(p.do("pool create cache --disk DRIVEA --erase DRIVEA --fs btrfs"))
    reg = Images(p); reg.make("web", "one")
    v(f"systemd-run -q --unit reg systemd-socket-activate -l 127.0.0.1:5000 /usr/lib/systemd/systemd-socket-proxyd 10.0.2.2:{reg.port}; sleep 1")
    for n in ("appdata", "system"): b("PUT", "/shares/" + n, {"name": n, "placement": {"primary": "pool:cache"}})
    b("PUT", "/docker/settings", {"enabled": True, "pool": "cache"}); b("PUT", "/system/settings", {"terminal": True})
    check(poll(lambda: b("GET", "/docker")[1].get("state") == "running", 120), "Docker runs")
    of = lambda d, n: next((a for a in d.get("apps", []) if a["name"] == n), {"state": "gone"})
    def done(r, seconds=240):
        s, x = r
        if s != 200: return f"{s} {x}"
        if not (x or {}).get("task"): return ""
        t = poll(lambda: (lambda s, t: t if s == 200 and t["state"] not in ("waiting", "running") else None)(*b("GET", "/tasks/" + x["task"]["id"])), seconds, .5)
        return "it takes too long" if not t else t.get("error", "") if t["state"] != "cancelled" else "cancelled"
    def seen(name, stack=False, test=lambda x: True, seconds=180):
        q = f"/docker/apps/{name}/setup" + ("?stack=1" if stack else "")
        return poll(lambda: (lambda s, x: x if s == 200 and test(x) else None)(*b("GET", q)), seconds) or b("GET", q)[1]
    states = lambda x: [s["state"] for s in x.get("steps", [])]

    # The list, from a file
    raw = io.BytesIO()
    with tarfile.open(fileobj=raw, mode="w:gz") as t:
        for n, text in FORMAT.items():
            i = tarfile.TarInfo(f"apps/{n}.toml"); d = text.encode(); i.size = len(d); t.addfile(i, io.BytesIO(d))
    s, l = b("GET", "/docker/sources"); o = next((x for x in l if x["id"] == "arknas"), {})
    plain = lambda x, **k: {**{n: x[n] for n in ("id", "title", "address", "off")}, **k}
    b("PUT", "/docker/sources", [plain(o), {"id": "fmt", "title": "Format", "address": "https://example.org/fmt.tar.gz", "off": False}], 150)
    s, l = b("POST", "/docker/sources/fmt/file", raw.getvalue(), 60); x = next((x for x in l if x["id"] == "fmt"), {}) if s == 200 else {}
    check(s == 200 and x.get("apps") == 3 and not x.get("skipped") and not x.get("newer"), f"the list with the new format is read {s} {str(l)[:400]}")

    # A single one: steps, keys, hashes, a port at 127.0.0.1, values for the person
    s, r = b("GET", "/docker/store/fmt.steps"); a = (r or {}).get("app", {}); check(s == 200 and a.get("ports", [{}])[0].get("local"), f"its port is only at 127.0.0.1 {s} {str(r)[:300]}")
    r = done(b("PUT", "/docker/apps", {"app": a})); check(not r, f"it's installed {r}")
    x = seen("steps", test=lambda x: states(x)[:3] == ["done"] * 3 or "failed" in states(x)); check(states(x) == ["done", "done", "done", "yours"] and x.get("finish"), f"the steps run in the container after it answers, and one waits for the person {x}")
    admin = next((y["value"] for y in x.get("values", []) if y["name"] == "ADMIN"), ""); d = "/mnt/user/appdata/steps"
    token = next((y["value"] for y in x.get("values", []) if y["title"] == "Its token"), ""); check(re.fullmatch(r"tok-[0-9a-f-]{36}", token) and not x["steps"][0].get("output"), f"what a step writes is shown as a value {x.get('values')}")
    check(len(admin) == 20 and v(f"cat {d}/fromenv") == admin and v(f"test -e {d}/argv-done && echo yes") == "yes", f"a command as it is, and one with the image's shell and its values {admin!r} " + v(f"ls {d}"))
    check("said" in x["steps"][2].get("output", "") and admin not in json.dumps(x["steps"]), f"what a step writes is shown, without secrets {x['steps'][2]}")
    env = v("docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' steps"); e = dict(l.split("=", 1) for l in env.splitlines() if "=" in l)
    check(e.get("ADMIN_HASH", "").startswith("$2a$12$") and re.fullmatch(r"[0-9a-f]{64}", e.get("PUB", "")) and re.fullmatch(r"[0-9a-f]{64}", e.get("NACL", "")) and e["PUB"] != e["NACL"], f"a hash and a NaCl key pair among its values {env[:300]}")
    k = v(f"stat -c %a {d}/keys/key.pem; grep -c 'BEGIN PRIVATE KEY' {d}/keys/key.pem; grep -c 'BEGIN CERTIFICATE' {d}/keys/cert.pem; cat {d}/keys/hash").split("\n")
    check(k[:3] == ["600", "1", "1"] and re.fullmatch(r"\$6\$\S+ \$argon2id\$v=19\$m=65536,t=3,p=4\$\S+ pbkdf2:sha256:600000\$\S+", k[3] if len(k) > 3 else ""), f"a key, its certificate and hashes in starting files {k}")
    if v("command -v openssl"):
        check(v(f"openssl x509 -noout -pubkey -in {d}/keys/cert.pem") == v(f"openssl pkey -pubout -in {d}/keys/key.pem") and "IP Address:" in v(f"openssl x509 -noout -ext subjectAltName -in {d}/keys/cert.pem"), "the certificate is of its key, for the server's address")
    ports = v("ss -ltnH 'sport = :8131'"); check("127.0.0.1:8131" in ports and "0.0.0.0:8131" not in ports and "*:8131" not in ports and v("curl -s -o /dev/null -w %{http_code} http://127.0.0.1:8131/") != "000", f"its port is only at 127.0.0.1 {ports}")
    # The step at a command line: in a container that runs once, after which it runs again
    at = time.time(); s, t = b("POST", "/docker/apps/steps/setup/3", {"cols": 80, "rows": 24}); check(s == 200 and t.get("id") and time.time() - at < 5, f"the step at a command line opens at once {s} {t} {time.time() - at:.1f} s")
    x = seen("steps", test=lambda x: states(x)[3:] == ["earlier"] or "failed" in states(x), seconds=90)
    check(v(f"cat {d}/once") == "once" and states(x)[3:] == ["earlier"], f"it ran with its folders, and counts as done {x}")
    check(poll(lambda: v("docker inspect -f '{{.State.Running}}' steps") == "true" and not v("docker ps -aq --filter name=steps-setup"), 60), "it runs again, and the one for the step is gone")
    s, r = b("PUT", "/docker/apps", {"app": {**b("GET", "/docker/apps/steps")[1]["app"]}, "was": "steps"}); done((s, r)); time.sleep(5)
    check(v(f"cat {d}/fromenv") == admin and seen("steps")["steps"][1]["state"] == "earlier", "a change doesn't run the steps again")

    # A group: a step in one service, the one at a command line while the others run on
    s, r = b("GET", "/docker/store/fmt.pair"); g = {**(r or {}).get("stack", {}), "go": True}; r = done(b("PUT", "/docker/stacks/pair", g)); check(s == 200 and not r, f"the group is installed {s} {r}")
    x = seen("pair", True, test=lambda x: states(x)[:1] == ["done"] or "failed" in states(x)); token = next((y["value"] for y in x.get("values", []) if y["name"] == "TOKEN"), "")
    check(states(x) == ["done", "yours"] and len(token) == 32 and v("cat /mnt/user/appdata/pair/token") == token, f"its step ran in its service, and its token is shown {x}")
    ports = v("ss -ltnH 'sport = :8132'"); check("127.0.0.1:8132" in ports and "0.0.0.0:8132" not in ports, f"a port of a group at 127.0.0.1 {ports}")
    box = lambda n: v(f"docker ps -a --filter label=com.docker.compose.project=pair --filter label=com.docker.compose.service={n} --format '{{{{.State}}}}'")
    s, t = b("POST", "/docker/apps/pair/setup/1?stack=1", {"cols": 80, "rows": 24}); poll(lambda: v("docker ps -q --filter label=org.arknas.setup-of"), 30)
    during = (box("app"), box("side"), v("docker ps -q --filter label=org.arknas.setup-of"))
    check(s == 200 and during[0] == "exited" and during[1] == "running" and during[2], f"while it runs, its service is stopped and the others run on {s} {during}")
    time.sleep(4); check(box("app") == "exited" and v("docker ps -q --filter label=org.arknas.setup-of"), "nothing starts the service meanwhile")
    x = seen("pair", True, test=lambda x: states(x)[1:] == ["earlier"], seconds=60)
    check(states(x)[1:] == ["earlier"] and v("cat /mnt/user/appdata/pair/once") == "once" and poll(lambda: box("app") == "running", 60), f"then it's done, and the service runs again {x}")

    # An address of its own at home: ports that the server keeps for itself are free there
    s, o = b("GET", "/docker/offers"); n = (o or [{}])[0].get("network", {}); b("PUT", "/docker/settings", {"networks": [n]})
    s, r = b("GET", "/docker/store/fmt.home"); a = (r or {}).get("app", {}); h = (r or {}).get("home") or {}
    check(s == 200 and h.get("network") == n.get("name") and a.get("network") == n.get("name") and a.get("address"), f"it gets the home network and a free address {s} {h} {a.get('network')} {a.get('address')}")
    r = done(b("PUT", "/docker/apps", {"app": a})); at = v("docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' home")
    check(not r and at == a.get("address"), f"it has that address, with port 80 there {r} {at}")
    s, r = b("PUT", "/docker/apps", {"app": {**a, "name": "home-2"}}); check(s == 409, f"nobody else gets it {s} {r}")
    b("DELETE", "/docker/apps/home"); check(poll(lambda: "home" not in v(f"docker network inspect -f '{{{{range .Containers}}}}{{{{.Name}}}} {{{{end}}}}' {n['name']}").split(), 30), "and it's given back when it's removed")
    r = v("systemctl --failed --no-legend; " + FAULTS); check(not r.strip(), "nothing failed " + r); p.v.off()
