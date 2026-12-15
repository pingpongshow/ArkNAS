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
    s, a = b("GET", "/docker/about"); s2, sp = b("GET", "/docker/space"); check(s == s2 == 200 and re.match(r"\d+\.", a["version"]) and a["data"] and set(sp) == {"images", "containers", "volumes", "builds"}, f"version and space {a} {sp}")
    r = done(b("PUT", "/docker/apps", {"app": app("web", ports=[{"outside": 8081, "inside": 80, "protocol": "tcp"}], folders=[{"outside": "/mnt/user/appdata/web", "inside": "/config"}], variables=[{"name": "PASS", "value": "very secret", "secret": True}])})); look(runs("web")); q = done(b("PUT", "/docker/apps", {"app": app("small", processes=64)})); look(runs("small")); check(not r and not q and limit("web") == "2048" and limit("small") == "64", f"containers have a limit of processes {r} {q} {limit('web')} {limit('small')}")
    was = v("systemctl show -p MainPID --value arknas-docker; docker inspect -f '{{.State.StartedAt}}' web"); s, r = b("PUT", "/docker/settings", {"processes": 500}); poll(lambda: limit("web") == "500", 20); check(s == 200 and limit("web") == "500" and limit("small") == "64" and was == v("systemctl show -p MainPID --value arknas-docker; docker inspect -f '{{.State.StartedAt}}' web"), f"another limit counts at once, and nothing restarts {limit('web')} {limit('small')}")

    # A network for each connection, and the way between the server and its containers
    s, o = b("GET", "/docker/offers"); n = (o or [{}])[0].get("network", {}); check(s == 200 and o and n.get("subnet") == "10.0.2.0/24" and n.get("gateway") == "10.0.2.2" and n.get("range") and n["parent"] == o[0]["name"], f"a network at home is offered, with everything filled in {o}")
    s, r = b("PUT", "/docker/settings", {"networks": [n], "reach": False}); s2, ns = b("GET", "/docker/networks"); check(s == 200 and any(x["name"] == n["name"] and x["kind"] == "own" and x["there"] for x in ns), f"and made {s} {r if s != 200 else ''}")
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
    v("echo kept > /mnt/user/appdata/web/mine"); b("DELETE", "/docker/apps/web"); s, r = b("GET", "/docker/gone"); x = next((i for i in r if i["name"] == "web"), {}); files = v("grep -rl 'very secret' /etc/arknas /run/arknas 2>/dev/null | grep -v web-2 | head"); check(s == 200 and x.get("app") and "very secret" not in json.dumps(x), f"a removed container's description stays, without its secrets {s} {x} {files}")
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

    # Docker's own places
    v(f"docker volume create spare; docker run -d --name bare -v /x {img} sleep 1; docker rm -f bare"); s, r = b("GET", "/docker/volumes"); check(s == 200 and any(x["name"] == "spare" and not x["used"] for x in r) and any(x["bare"] for x in r), f"volumes {s} {str(r)[:400]}")
    s, r = b("DELETE", "/docker/volumes/unused"); check(s == 200 and any(x["name"] == "spare" for x in r) and not any(x["bare"] and not x["used"] for x in r), f"those without a name go, the others stay {s} {str(r)[:300]}"); s, r = b("DELETE", "/docker/volumes/spare"); check(s == 200 and not any(x["name"] == "spare" for x in r), f"one by one {s}")

    # The list, and what needs a look
    s, l = b("GET", "/docker/store"); s2, f = b("GET", "/docker/store?find=photos"); s3, k = b("GET", "/docker/store?good=1"); check(s == 200 and l["total"] >= 32 and sum(l["counts"].values()) == l["total"] and 0 < f["total"] < 10 and 0 < k["total"] < l["total"], f"the list {s} {l.get('total')}, looked through {f.get('total')}, to begin with {k.get('total')}")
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
