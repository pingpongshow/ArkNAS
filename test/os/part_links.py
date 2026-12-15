"""The power goes right after the mover has finished. On ZFS each share is a filesystem of its own, and all names of a file have to be safe before its original goes."""


def links(S):
    sh, must, check, poll, W = S["sh"], S["must"], S["check"], S["poll"], S["W"]
    p, v, b, pw = S["start_"]("links", [("DRIVEA", 1500)])
    sh(f"tar -C {p.dir} -cf {W}/config.tar config"); p.v.put(W + "/config.tar", "/run/config.tar"); v("tar -C /run -xf /run/config.tar")
    must(p.do("settings set --check off --scrub never --trim never --sleep never --mover-every never")); must(p.do("array import --from /run/config")); must(p.do("array start")); must(p.do("pool create zf --disk DRIVEA --erase DRIVEA --fs zfs"))
    must(p.do("share set Photos --primary pool:zf --secondary array --mover to-secondary"))
    v("cd /mnt/user/Photos; mkdir -p a d; for i in $(seq 40); do head -c $((RANDOM * 3)) /dev/urandom > a/f$i; ln a/f$i d/l$i; ln -s ../a/f$i d/s$i; done; sync")
    look = lambda: v("cd /mnt/user/Photos; find . ! -type d -printf '%p %y %n %s %T@ %l\\n' | sort; find . -type f -print0 | sort -z | xargs -0 sha256sum")
    want = look(); check(want.count("\n") > 150 and v("zfs list -H -o name | grep -c Photos") == "1", f"{want.count(chr(10))} lines, and the share is a dataset")
    for i in range(16):
        way = ("to-primary", "to-secondary")[i % 2 == 0]; must(p.do(f"share set Photos --mover {way}")); v("sync"); r = v("arknas mover start", 300).split("\n")[0]; p.v.kill(); p.on(); p.ready()
        if p.look()["state"] == "stopped": must(p.do("array start"))
        poll(lambda: v("mountpoint -q /mnt/zf && mountpoint -q /mnt/user && echo yes") == "yes", 60)
        poll(lambda: not v("cd /mnt; for d in disk* zf; do (cd $d && find Photos ! -type d 2>/dev/null); done | sort | uniq -d; find /mnt/disk* /mnt/zf -name '.arknas-*'"), 100); got = look()
        check(got == want, f"cut {i} right after moving {way}: {r} " + str(sorted(set(want.split(chr(10))) - set(got.split(chr(10))))[:4] if got != want else ""))
    p.v.off()
