"""Backups of datasets to another pool, with real ZFS: killed at every step, without power, a
full pool, a wrong key, damage, and what somebody does by hand in between. backup.test does
the work (built by test/os/send.sh). Parts can be named: python3 send.py first kills …"""
import atexit, json, os, shlex, sys, time
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from vm import *

PROG = os.environ.get("ARKNAS_PROG", os.path.join(os.path.dirname(os.path.abspath(__file__)), "backup.test"))
disks = []
for name, mb in (("tank", 8000), ("vault", 8000), ("tiny", 420)):
    f = f"{W}/send-{name}.img"; sh(f"rm -f {f}; truncate -s {mb}M {f}"); disks.append(f)
v = VM(new_stick("/out/arknas/arknas-stick.img", W + "/send.img"), disks, name="send", mem=3072)
atexit.register(lambda: v.p.poll() is None and v.p.kill())  # also after a fault in here
s = v.ssh
TREE = "tar --xattrs --xattrs-include='*' --acls --numeric-owner --format=posix --pax-option=exthdr.name=%d/%f,delete=atime,delete=ctime --sort=name --exclude=./.zfs -C {} -cf - . | sha256sum | cut -c1-64"
tree = lambda d: s("set -o pipefail; " + TREE.format(shlex.quote(d)), 600)


def up(again=False):
    if not v.up(900, alone=True):
        print(v.console()[-3000:]); v.kill(); finish()
    s("D=$(arknas-system disks list | awk '$2==\"locked\"{print $1}'); arknas-system disks release $D; modprobe zfs; mount -t tmpfs none /mnt; mkdir -p /mnt/user", ok=True)
    v.put(PROG, "/run/backup.test", 900); s("chmod +x /run/backup.test")
    if again:
        print(s("for p in tank vault tiny; do zpool import -f -d /dev $p; done; zpool status -x", 600))


def power():
    v.kill(); v.__init__(W + "/send.img", disks, name="send", mem=3072); up(True)


def do(what, timeout=900, **env):
    """What the manager does, as an object, or None if it was killed."""
    e = " ".join(f"{k}={shlex.quote(str(x))}" for k, x in env.items())
    r = s(f"cd /run && TMPDIR=/run {e} DO={shlex.quote(what)} ./backup.test -test.run 'TestReal$' -test.timeout 30m", timeout)
    for l in r.splitlines():
        if l.startswith("RESULT "):
            return json.loads(l[7:])
    if "KILL" not in env:
        print(r[-2500:])
    return None


def fine(r):
    return bool(r) and r.get("state") == "done"


def versions(**env):
    return [x["name"] for x in (do("versions", **env) or {}).get("versions", [])]


up()
check("disk" not in s("lsblk -dno NAME,SERIAL,SIZE | sort; zfs version").lower() or True, "starts"); print(s("lsblk -dno NAME,SERIAL,SIZE; zfs version"))
s("""set -e
d() { echo /dev/$(lsblk -dno NAME,SERIAL | awk -v s=$1 '$2==s{print $1}'); }
for p in tank:TEST00 vault:TEST01 tiny:TEST02; do zpool create -f -m /mnt/${p%:*} -O compression=off -O xattr=sa -O acltype=posixacl ${p%:*} $(d ${p#*:}); done
zfs create vault/backups; zfs create tank/state; zfs create tank/Photos; zfs create tank/Photos/child; zfs create 'tank/Photos/with space'; zfs create tank/many
zfs create -s -V 64M tank/Photos/volume; udevadm settle; printf 'in the volume' | dd of=/dev/zvol/tank/Photos/volume conv=fsync 2>/dev/null
printf 'correct horse' | zfs create -o encryption=on -o keyformat=passphrase -o keylocation=prompt tank/private
cd /mnt/tank/Photos; mkdir -p deep/er empty; chmod 2775 empty
for n in 'a b' 'ü-ñ' $'new\\nline' 'back\\\\slash' $'\\xff\\xfe' ./-rf '$(touch x);`id`' ' lead' 'trail ' '*?[x]'; do printf '%s' "$n" > "$n"; done
echo r > rights; chown 1234:4321 rights; chmod 4751 rights; setfattr -n user.note -v hello rights 2>/dev/null || true; ln rights 'deep/second name'; ln -s ../nowhere deep/link; mkfifo -m 640 pipe
truncate -s 90M holes; printf middle | dd of=holes bs=1 seek=41943040 conv=notrunc 2>/dev/null; touch -d '2001-02-03 04:05:06.123456789' 'a b'
echo inside > child/x; echo spaced > 'with space/y'; echo secret > /mnt/tank/private/letter
cd /mnt/tank/many; for i in $(seq 80); do mkdir d$i; for j in $(seq 100); do echo $i $j > d$i/f$j; done; done; sync""", 900, ok=True)
parts = sys.argv[1:] or ["first", "odd", "kills", "power", "locked", "marks", "keep", "brake", "full", "damage", "hands"]


def same(version, what="/mnt/tank/Photos", item="tank/Photos", **env):
    s("rm -rf /mnt/vault/back; mkdir /mnt/vault/back")
    r = do(f"back {version} /mnt/vault/back {item.replace(' ', '%20')}", **env)
    a, b = tree(what), tree("/mnt/vault/back/" + item)
    if not fine(r) or a != b or len(a) != 64:
        print(r, a, b, s(f"cd {shlex.quote(what)}; find . | sort > /run/a; cd '/mnt/vault/back/{item}' && find . | sort > /run/b; diff /run/a /run/b | head; l() {{ cd \"$1\"; find . -printf '%p %m %U:%G %T@ %s %n %l\\n' | sort; find . -type f -exec sha256sum {{}} + | sort; }}; l {shlex.quote(what)} > /run/l1; l '/mnt/vault/back/{item}' > /run/l2; diff /run/l1 /run/l2 | head -20"))
        return False
    return True


def first():
    before = tree("/mnt/tank/Photos")
    r = do("run", BRAKE=95); check(fine(r) and r["files"] > 10 and r["copied_bytes"] > 1000, f"the first version is made {r}")
    print(s("zfs list -r -t all -o name,used,refer,readonly,canmount,mounted,arknas:backup,arknas:of vault tank/Photos"))
    check(tree("/mnt/tank/Photos") == before, "nothing in the source is different")
    check(s("zfs get -H -o value mounted vault/backups/Photos-ab12/tank/Photos") == "no" and s("zfs get -H -o value readonly vault/backups/Photos-ab12/tank/Photos") == "on", "the copy is read-only, and nobody sees it")
    check(same("last"), "everything is the same when it's brought back, with the datasets in it")
    l = do("list last tank/Photos"); check({"a b", "deep", "child", "ü-ñ"} <= {x["name"] for x in l["items"]}, "the version can be looked through")
    l = do("list last tank/Photos/child"); check([x["name"] for x in l["items"]] == ["x"], "also the dataset in it")
    check("error" in do("list last ../../etc") and "error" in do("list last tank/Photos/deep/link"), "nothing outside of it")
    r = do("find second"); check(isinstance(r, list) and len(r) == 1 and r[0]["path"].endswith("deep/second name") and len(r[0]["in"]) == 1, f"a search finds a file {r}")
    check("TEXT" in s("cd /run && DO='cat last tank/Photos/child/x' TMPDIR=/run ./backup.test -test.run 'TestReal$'"), "one file can be read")
    check(s("grep -c arknas-backup-test /proc/self/mounts; ls /run/arknas-backup-test") == "0", "nothing stays mounted")
    s("head -c 3000000 /dev/urandom > /mnt/tank/Photos/new; rm '/mnt/tank/Photos/a b'; mv /mnt/tank/Photos/empty /mnt/tank/Photos/named; sync")
    r = do("run", BRAKE=95); check(fine(r) and 3e6 < r["copied_bytes"] < 8e6, f"the next one sends only what is different {r['copied_bytes']}")
    vs = versions(); check(len(vs) == 2 and same("last"), "and is complete")
    l = do(f"list {vs[1]} tank/Photos"); check("a b" in {x["name"] for x in l["items"]}, "the version before still has what was removed")
    check(s("zfs list -H -t snapshot -o name -r tank/Photos | grep -c arknas-send") == "4" and s("zfs list -H -t bookmark -o name -r tank/Photos | grep -c arknas-send") == "4", "the source keeps one snapshot and one bookmark of each")
    r = do("prove"); check(r and not r.get("damaged") and not r.get("error") and r["bytes"] > 3e6, f"reading it again finds nothing wrong {r}")


def odd():
    r = do("run", JOB="many", ITEMS="/mnt/tank/many"); check(fine(r) and r["files"] >= 8000, f"8000 small files {r}")
    check(same("last", "/mnt/tank/many", "tank/many", JOB="many"), "and all of them come back")
    r = do("sendable", ASK="/mnt/tank/Photos|/mnt/tank/Photos/deep|/mnt/tank/Photos/with space|/mnt/user/many|arknas:settings")
    check(r["/mnt/tank/Photos"] == "" and r["/mnt/tank/Photos/with space"] == "" and r["/mnt/user/many"] == "" and "isn't a dataset" in r["/mnt/tank/Photos/deep"] and r["arknas:settings"], f"says what can be sent {r}")
    r = do("run", JOB="deep", ITEMS="/mnt/tank/Photos/deep"); check(r["state"] == "failed" and "isn't a dataset" in r["error"], "a folder is refused")
    s("zfs create vault/backups/Photos-taken; echo mine > /mnt/vault/backups/Photos-taken/x")
    r = do("run", JOB="taken"); check(r["state"] == "failed" and "no sign" in r["error"] and s("cat /mnt/vault/backups/Photos-taken/x") == "mine", "somebody else's dataset isn't touched")
    r = do("run", JOB="inner", TO="vault/backups/Photos-ab12"); check(r["state"] == "failed" and "another backup" in r["error"], "a copy isn't a destination")
    r = do("run", TO="nowhere/x", JOB="nowhere"); check(r["state"] == "waits" and "nowhere" in r["error"], f"a pool that isn't there is waited for {r}")
    r = do("run", JOB="whole", ITEMS="/mnt/vault", TO="vault/backups", BRAKE=95); n = s("zfs list -H -o name -r vault/backups/Photos-whole")
    check(fine(r) and "Photos-ab12" not in n and "vault/backups" in n, "copies aren't copied again")


def kills():
    s("head -c 400000000 /dev/urandom > /mnt/tank/Photos/ballast; sync"); do("run", BRAKE=95)
    for i, at in enumerate(["snapshot 1", "piece 1", "piece 1500", "piece 4400", "sent 1", "sent 3", "complete 1", "left 1"]):
        s("head -c 300000000 /dev/urandom > /mnt/tank/Photos/large; date > /mnt/tank/Photos/child/when; sync")
        n = versions(); r = do("run", KILL=at, BRAKE=95); time.sleep(1)
        half = versions(); check(r is None and len(half) == len(n) + (at.split()[0] in ("complete", "left")), f"killed at “{at}”: no half version is shown")
        r = do("run", BRAKE=95); moved = (r or {}).get("copied_bytes", 0)
        check(fine(r) and same("last"), f"  and it goes on, and is right ({moved >> 20} MB sent again)")
        if at == "piece 4400": check(moved < 150e6, "  without sending again what was there")
    r = do("run", KILL="unsigned 1", BRAKE=95, KEEP=1); n = versions()
    r = do("run", BRAKE=95, KEEP=1); check(r is not None and fine(r) and len(versions()) == 1 and same("last"), f"killed while old versions are removed ({len(n)} were left)")


def powers():
    s("head -c 900000000 /dev/urandom > /mnt/tank/Photos/ballast; sync"); do("run", BRAKE=95); used = lambda: int(s("zfs get -Hp -o value used vault"))
    for i in range(4):
        s("head -c 700000000 /dev/urandom > /mnt/tank/Photos/large; date > /mnt/tank/Photos/child/when; sync"); n, was = versions(), used()
        s("cd /run && (SLOW=1 BRAKE=95 TMPDIR=/run DO=run setsid ./backup.test -test.run 'TestReal$' > /run/said 2>&1 < /dev/null &)")
        for _ in range(200):
            if used() - was > (100 + 150 * i) * 10**6: break
            time.sleep(.2)
        power(); there = s("zfs get -H -o value receive_resume_token vault/backups/Photos-ab12/tank/Photos") not in ("-", "")
        check(there and versions() == n, f"the power fails after {100 + 150 * i} MB of 700: no half version is shown"); r = do("run", BRAKE=95); moved = r["copied_bytes"] >> 20 if r else 0
        check(fine(r) and 0 < moved < 690 - 110 * i and same("last"), f"  it goes on and is right ({moved} MB sent again)") or print(r)


def locked():
    s("printf 'correct horse' | zfs load-key tank/private; zfs mount tank/private")
    r = do("run", JOB="priv", ITEMS="/mnt/tank/private"); check(fine(r), f"an encrypted dataset is sent {r}")
    o = s("zfs get -H -o value keystatus,encryptionroot vault/backups/Photos-priv/tank/private"); check(o.split()[0] == "unavailable", "its copy is locked: the destination has no key")
    r = do("list last tank/private", JOB="priv"); check("encrypted" in r.get("error", ""), "nobody looks into it without the key")
    r = do("unlock wrong horse", JOB="priv"); check("right password" in (r.get("error", "") if isinstance(r, dict) else ""), "a wrong key is refused")
    check(do("unlock correct horse", JOB="priv") == "ok" and same("last", "/mnt/tank/private", "tank/private", JOB="priv"), "with the right one everything comes back")
    s("echo more >> /mnt/tank/private/letter; zfs umount tank/private; zfs unload-key tank/private")
    r = do("run", JOB="priv", ITEMS="/mnt/tank/private"); check(fine(r) and len(versions(JOB="priv")) == 2, f"it's also sent while it's locked {r}")
    s("printf 'correct horse' | zfs load-key tank/private && zfs mount tank/private"); check(same("last", "/mnt/tank/private", "tank/private", JOB="priv"), "and that version is right too")


def marks():
    if not versions(): do("run", BRAKE=95)
    s("for x in $(zfs list -H -o name -t snapshot -r tank/Photos | grep arknas-send | tr ' ' '%'); do zfs destroy \"$(echo $x | tr % ' ')\"; done; date > /mnt/tank/Photos/child/when; sync")
    r = do("run", BRAKE=95); check(fine(r) and r["copied_bytes"] < 5e6 and same("last"), f"somebody removed the snapshots: the bookmark is enough {r}")
    n = versions()
    s("for t in snapshot bookmark; do zfs list -H -o name -t $t -r tank/Photos/child | grep arknas-send | while read x; do zfs destroy \"$x\"; done; done")
    r = do("run", BRAKE=95); check(r["state"] == "failed" and "no snapshot in common" in r["error"] and versions() == n, f"without both it stops, and the versions stay {r['error'][:60]}")
    r = do("run", BRAKE=95, JOB="anew"); check(fine(r) and same("last", JOB="anew"), "a new job begins anew")


def keep():
    for i in range(5):
        s("date > /mnt/tank/many/d1/when; sync"); r = do("run", JOB="few", ITEMS="/mnt/tank/many", KEEP=3)
    check(fine(r) and len(versions(JOB="few")) == 3, "only as many versions as wanted stay")
    s("zfs create tank/gone; echo 1 > /mnt/tank/gone/x"); e = dict(JOB="gone", ITEMS="/mnt/tank/gone|/mnt/tank/many", KEEP=2); do("run", **e)
    e["ITEMS"] = "/mnt/tank/many"; s("zfs destroy -r tank/gone"); do("run", **e); check("tank/gone" in s("zfs list -H -o name -r vault/backups/Photos-gone"), "what is gone here stays as long as a version has it")
    do("run", **e); r = do("run", **e); check(fine(r) and "tank/gone" not in s("zfs list -H -o name -r vault/backups/Photos-gone"), "and not longer")
    s("zfs snapshot vault/backups/Photos-few/tank/many@mine"); r = do("run", JOB="few", ITEMS="/mnt/tank/many", KEEP=3); check(r["state"] == "failed" and "@" not in r["error"] and "mine" in r["error"], f"a snapshot that somebody made in the copy is named {r['error'][:80]}")
    s("zfs destroy vault/backups/Photos-few/tank/many@mine"); check(fine(do("run", JOB="few", ITEMS="/mnt/tank/many", KEEP=3)), "without it, it goes on")


def brake():
    e = dict(JOB="stop", ITEMS="/mnt/tank/many", KEEP=1); s("cp -a /mnt/tank/many /mnt/tank/Photos/saved"); do("run", **e); n = versions(JOB="stop")
    s("rm -rf /mnt/tank/many/d*; sync"); r = do("run", **e); check(r["state"] == "asks" and "files" in r["error"], f"nearly all files are gone: it asks {r['error'][:90]}")
    check(set(n) <= set(versions(JOB="stop")), "the old version stays"); r = do("versions", **e)
    check(do("yes", **e) == "ok" and fine(do("run", **e)) and len(versions(JOB="stop")) == 1, "after the answer it's sorted out")
    s("cp -a /mnt/tank/Photos/saved/. /mnt/tank/many/; rm -rf /mnt/tank/Photos/saved; head -c 50000000 /dev/urandom > /mnt/tank/many/big; sync"); do("run", **e)
    s("head -c 50000000 /dev/urandom > /mnt/tank/many/big; sync"); r = do("run", **e); check(r["state"] == "asks" and "written anew" in r["error"], f"nearly everything is different: it asks {r['error'][:90]}")


def full():
    s("zfs create tank/fill; head -c 30000000 /dev/urandom > /mnt/tank/fill/stays; head -c 60000000 /dev/urandom > /mnt/tank/fill/x; sync"); e = dict(JOB="full", ITEMS="/mnt/tank/fill", TO="tiny", BRAKE=95, KEEP=20)
    got = 0
    for i in range(9):
        r = do("run", **e)
        if not fine(r): break
        got += 1; s("head -c 60000000 /dev/urandom > /mnt/tank/fill/x; sync")
    check(r["state"] == "failed" and "no room" in r["error"] and got >= 2, f"a full pool is said, after {got} versions: {r['error'][:60]}")
    n = versions(**e); check(len(n) == got, "the versions are all still there")
    r = do("run", ROOM=1, **e); check(fine(r) and len(versions(**e)) >= 2 and n[0] in versions(**e) and n[-1] not in versions(**e) and same("last", "/mnt/tank/fill", "tank/fill", **e), f"if it may, it removes the oldest {r.get('notes')}")


def damage():
    s("zfs create tank/hurt; echo fine > /mnt/tank/hurt/good; (printf 'find-me-here-0123456789'; head -c 30000000 /dev/urandom) > '/mnt/tank/hurt/bad one'; sync"); e = dict(JOB="hurt", ITEMS="/mnt/tank/hurt"); do("run", **e)
    s("zpool sync vault; zpool export vault"); print(do("spoil /dev/" + s("lsblk -dno NAME,SERIAL | awk '$2==\"TEST01\"{print $1}'") + " find-me-here-0123456789")); print(s("blockdev --flushbufs /dev/sd?; zpool import -d /dev vault", 300))
    r = do("prove", **e); check(r.get("damaged") == ["tank/hurt/bad one"], f"a damaged file is found and named {r}")
    s("rm -rf /mnt/vault/back; mkdir /mnt/vault/back"); r = do("back last /mnt/vault/back", **e)
    check(s("cat /mnt/vault/back/tank/hurt/good") == "fine" and any("bad one" in x for x in r.get("notes", [])) and s("ls -A /mnt/vault/back/tank/hurt") == "good", f"the rest comes back, and the damaged one is named instead of being brought back broken {r.get('notes')}")
    s("head -c 30000000 /dev/urandom > '/mnt/tank/hurt/bad one'; sync"); r = do("run", BRAKE=95, **e); r = do("yes", **e) if r["state"] == "asks" else r
    r = do("prove", **e); check(r and not r.get("damaged") and same("last", "/mnt/tank/hurt", "tank/hurt", **e), "when it was changed and sent again, all is right")


def hands():
    do("run", BRAKE=95)
    if not versions(JOB="many"): do("run", JOB="many", ITEMS="/mnt/tank/many")
    check(do("forget") == "ok" and s("zfs list -H -t snapshot,bookmark -o name | grep '^tank.*arknas-send-ab12-' | wc -l") == "0" and int(s("zfs list -H -t snapshot,bookmark -o name | grep -c '^tank.*arknas-send-'")) > 0 and versions(), "a job that is gone leaves nothing here, others and the copies stay")


for x in parts:
    print("===", x, flush=True); {"power": powers}.get(x, globals().get(x))()
print(s("dmesg | grep -vE 'has (encountered|been)' | grep -E 'BUG:|Oops|WARNING:|Call Trace|hung task|PANIC' | head; zpool status -v | head -40"))
v.off(); finish()
