"""Chooses the tests for a version that only brings corrections: those that every release has to
pass, and those for what is different from the last release. It reads that from both lists of
packages. Usage: choose.py SOURCES.TXT BUILD.JSON
The first is /usr/share/arknas/sources.txt of the last release. The answer is JSON: what changed,
and the groups of tests. Each group is one emulated PC, and parts of storage.py are named as there.
"for" names what a group is there for, so that a correction that breaks something can be left out.
It fails if something is older than in the last release."""
import json, re, subprocess, sys

ALWAYS = [["release", "bios"], ["release", "uefi"], ["storage", "use"], ["storage", "shares"], ["storage", "pages"], ["storage", "docker"], ["storage", "vmbrief"]]
STORAGE = [["storage", "pools"], ["storage", "changes"], ["storage", "recrypt"], ["storage", "keys"]]
NET = [["storage", "nets"], ["storage", "reach"]]
# Names of source packages. What isn't here has only the tests above.
MORE = [
    (r"samba|ldb|tdb|talloc|tevent|krb5|cifs-utils|nfs-utils|rpcbind|libtirpc|wsdd2|avahi", [["storage", "network"], ["storage", "realm"], ["storage", "guests"]]),
    (r"docker\.io|docker-compose.*|containerd|runc|tini", [["storage", "dockerparts"], ["storage", "boxin"], ["storage", "trial"]]),
    (r"iptables|nftables|libnftnl|libnetfilter.*", [["storage", "wall"], ["storage", "dockerparts"]]),
    # The programs for machines are held back, and get the long tests (vms, vmmore) in a version made by hand
    (r"qemu|libvirt|edk2|seabios|swtpm|libtpms|ipxe|libslirp", [["storage", "chips"]]),
    (r"zfs-linux|cryptsetup|lvm2|btrfs-progs|xfsprogs|e2fsprogs|util-linux|clevis|jose|luksmeta|json-c|popt", STORAGE + [["storage", "care"], ["storage", "zfs"]]),
    (r"systemd|udev|dbus|kmod|initramfs.*", STORAGE[:2] + NET + [["storage", "badstart"], ["storage", "inside"]]),
    (r"wpa|iproute2|iputils|ethtool|libnl3|wireless-regdb|firmware-nonfree|iw", NET),
    (r"openssl|gnutls28|nettle|openssh|shadow|pam|sudo|libxcrypt", [["storage", "terminal"], ["storage", "names"], ["storage", "network"]]),
    (r"wireguard.*|openvpn", [["storage", "vpn"]]),
    (r"nut", [["storage", "ups"]]),
    (r"python3.*", [["storage", "python"], ["storage", "scripts"]]),
    (r"rsync|openssh|rclone", [["storage", "copies"]]),
    (r"smartmontools|hdparm|sdparm|sg3-utils|lm-sensors", [["storage", "spin"], ["storage", "warm"]]),
    (r"grub2|busybox|zstd|libzstd|squashfs-tools|dosfstools|mtools", [["storage", "inside"], ["storage", "badstart"]]),
]
# What nearly every program uses.
ALL = r"glibc|gcc-.*|linux|zlib|bash|dash|coreutils"


def before(text):
    out = {}
    for l in text.splitlines():
        if m := re.match(r"(\S+) (\S+) \(source: (\S+) ([^);]+)", l):
            out[m[1]] = [m[1], m[2], m[3], m[4]]
    out.pop("arknas-kernel", None)  # it only stands in for ours
    return out


def choose(old, new):
    changed = {}
    for n in sorted(set(old) | set(new)):
        a, b = old.get(n), new.get(n)
        if (a or [0, 0])[1] != (b or [0, 0])[1]:
            changed.setdefault((b or a)[2], [a and a[3], b and b[3]])
    groups = {" ".join(g): [] for g in ALWAYS}
    for src in changed:
        for rule, more in MORE:
            if re.fullmatch(ALL, src) or re.fullmatch(rule, src):
                for g in more:
                    of = groups.setdefault(" ".join(g), [])
                    if src not in of:
                        of.append(src)
    always = {" ".join(g) for g in ALWAYS}
    return {"changed": [{"source": s, "from": a, "to": b} for s, (a, b) in sorted(changed.items())],
            "groups": [{"name": n, "script": n.split()[0], "part": n.split()[1], "always": n in always, "for": of} for n, of in groups.items()]}


def older(old, new):
    """What went back to an older version. That would open holes again that were closed."""
    return [f"{n} {old[n][1]} -> {b[1]}" for n, b in new.items()
            if n in old and old[n][1] != b[1] and subprocess.run(["dpkg", "--compare-versions", b[1], "lt", old[n][1]]).returncode == 0]


if __name__ == "__main__":
    old, new = before(open(sys.argv[1]).read()), {p[0]: p for p in json.load(open(sys.argv[2]))["packages"]}
    if bad := older(old, new):
        sys.exit("Older than in the last release: " + ", ".join(bad))
    print(json.dumps(choose(old, new)))
