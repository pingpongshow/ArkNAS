#!/usr/bin/env python3
"""Runs in the client container. Reads a set of files over SMB or NFS for a while and compares each
with its checksum, or writes, reads back and removes files (soak). Prints one line of JSON.

  reader.py read  smb|nfs SECONDS MANIFEST SOURCE      SOURCE: //127.0.0.1/Share or 127.0.0.1:/export
  reader.py cycle smb SHARE FOLDER MB                  writes MB in files, reads them back, says what differs
  reader.py big smb SHARE FOLDER MB                    MB of random data in 256 MB files: written, read back,
                                                       compared, deleted; with MB/s each way
Work files are in /work, which is tmpfs.
"""
import hashlib, json, os, random, subprocess, sys, time

W = "/work"


def smb(share, cmd):
    r = subprocess.run(["smbclient", share, "-N", "-E", "-c", cmd], capture_output=True, text=True, timeout=900)
    return r.returncode, r.stdout + r.stderr


def sha(p):
    h = hashlib.sha256()
    with open(p, "rb") as f:
        while b := f.read(1 << 22): h.update(b)
    return h.hexdigest()


def read(kind, seconds, manifest, source):
    m = json.load(open(manifest))  # {relative path: sha256}
    names, end, out = list(m), time.time() + float(seconds), {"reads": 0, "bytes": 0, "bad": [], "errors": [], "lists": 0}
    top = None
    if kind == "nfs":
        top = "/mnt/n"; os.makedirs(top, exist_ok=True)
        r = subprocess.run(["mount", "-t", "nfs", "-o", "ro,vers=4.2,hard,timeo=600", source, top], capture_output=True, text=True)
        if r.returncode: out["errors"].append("mount: " + r.stderr.strip()); print(json.dumps(out)); return 1
    try:
        while time.time() < end:
            n = random.choice(names)
            if random.random() < 0.05:
                if kind == "smb": c, o = smb(source, "recurse; ls " + os.path.dirname(n).replace("/", "\\") + "\\*")
                else: c, o = 0, str(sum(len(f) for _, _, f in os.walk(os.path.join(top, os.path.dirname(n)))))
                out["lists"] += 1
                if c: out["errors"].append("list: " + o[-200:])
                continue
            if kind == "smb":
                local = os.path.join(W, "x")
                c, o = smb(source, f'get "{n}" {local}')
                if c: out["errors"].append(f"get {n}: {o[-200:]}"); continue
                got = sha(local); size = os.path.getsize(local); os.remove(local)
            else:
                p = os.path.join(top, n); got = sha(p); size = os.path.getsize(p)
            out["reads"] += 1; out["bytes"] += size
            if got != m[n]: out["bad"].append(n)
    finally:
        if top: subprocess.run(["umount", "-l", top])
    out["errors"] = out["errors"][:20]
    print(json.dumps(out))
    return 1 if out["bad"] or out["errors"] else 0


def cycle(share, folder, mb):
    """Writes about MB in small and large files, reads them back, and says what differs."""
    sizes, left = [], int(mb) << 20
    while left > 0:
        s = min(left, random.choice([4096, 65536, 1 << 20, 8 << 20, 32 << 20])); sizes.append(s); left -= s
    stamp = time.strftime("%Y%m%d-%H%M%S")
    sums, out = {}, {"files": len(sizes), "bytes": sum(sizes), "bad": [], "errors": []}
    c, o = smb(share, f'mkdir "{folder}"; mkdir "{folder}\\{stamp}"')
    for i, s in enumerate(sizes):
        p = os.path.join(W, f"f{i}")
        with open(p, "wb") as f: f.write(os.urandom(s))
        sums[f"f{i}"] = sha(p)
        c, o = smb(share, f'cd "{folder}\\{stamp}"; put {p} f{i}')
        os.remove(p)
        if c: out["errors"].append(f"put f{i}: {o[-200:]}")
    for n, want in sums.items():
        p = os.path.join(W, "back")
        c, o = smb(share, f'cd "{folder}\\{stamp}"; get {n} {p}')
        if c: out["errors"].append(f"get {n}: {o[-200:]}"); continue
        if sha(p) != want: out["bad"].append(n)
        os.remove(p)
    c, o = smb(share, f'cd "{folder}"; ls')
    out["listed"] = c == 0
    out["errors"] = out["errors"][:20]
    print(json.dumps(out))
    return 1 if out["bad"] or out["errors"] else 0


def big(share, folder, mb, part=256):
    """Writes about MB of random data in files of `part` MB, reads them back and compares, then deletes them.
    Only the time of put and get counts for the speeds."""
    stamp = time.strftime("%Y%m%d-%H%M%S")
    sizes = [min(part, int(mb) - i) << 20 for i in range(0, int(mb), part)]
    sums, out, put_s, get_s = {}, {"files": len(sizes), "bytes": sum(sizes), "bad": [], "errors": []}, 0.0, 0.0
    smb(share, f'mkdir "{folder}"; mkdir "{folder}\\{stamp}"')
    p = os.path.join(W, "x")
    for i, n in enumerate(sizes):
        h = hashlib.sha256()
        with open(p, "wb") as f:
            left = n
            while left:
                b = os.urandom(min(left, 4 << 20)); f.write(b); h.update(b); left -= len(b)
        sums[f"b{i}"] = h.hexdigest()
        t0 = time.time(); c, o = smb(share, f'cd "{folder}\\{stamp}"; put {p} b{i}'); put_s += time.time() - t0
        os.remove(p)
        if c: out["errors"].append(f"put b{i}: {o[-200:]}")
    for n, want in sums.items():
        t0 = time.time(); c, o = smb(share, f'cd "{folder}\\{stamp}"; get {n} {p}'); get_s += time.time() - t0
        if c: out["errors"].append(f"get {n}: {o[-200:]}"); continue
        if sha(p) != want: out["bad"].append(n)
        os.remove(p)
    c, o = smb(share, f'cd "{folder}\\{stamp}"; del b*; cd ..; rmdir {stamp}')
    if c: out["errors"].append(f"delete: {o[-200:]}")
    mbs = lambda secs: round(out["bytes"] / (1 << 20) / secs, 1) if secs else None
    out.update(write_mbs=mbs(put_s), read_mbs=mbs(get_s))
    out["errors"] = out["errors"][:20]
    print(json.dumps(out))
    return 1 if out["bad"] or out["errors"] else 0


if __name__ == "__main__":
    a = sys.argv[1:]
    sys.exit(read(*a[1:5]) if a[0] == "read" else big(*a[2:5]) if a[0] == "big" else cycle(*a[2:5]))
