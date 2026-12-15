#!/usr/bin/python3
"""Stands in for smbclient in the tests, with what is in the system anyway: Linux's own client for files, and Samba's
"net" for the list of shares. It knows ls, put, get, del, mkdir and open, and names errors as the real one does."""
import atexit, errno, os, re, shlex, shutil, socket, subprocess, sys, tempfile

NAMES = {errno.EACCES: "ACCESS_DENIED", errno.EPERM: "ACCESS_DENIED", errno.EKEYREJECTED: "LOGON_FAILURE", errno.EROFS: "MEDIA_WRITE_PROTECTED", errno.ENOENT: "OBJECT_NAME_NOT_FOUND",
         errno.EEXIST: "OBJECT_NAME_COLLISION", errno.ENOSPC: "DISK_FULL", errno.EDQUOT: "DISK_FULL", errno.EBUSY: "SHARING_VIOLATION"}


def old(host):
    """Offers only version 1 of SMB, and says whether the server takes it."""
    body = b"\xffSMB\x72" + bytes(4) + b"\x18\x01\x28" + bytes(12) + b"\xff\xff\x01\x00\x00\x00\x01\x00" + b"\x00" + b"\x0c\x00" + b"\x02NT LM 0.12\x00"
    with socket.create_connection((host, 445), 10) as s:
        s.sendall(len(body).to_bytes(4, "big") + body)
        try: r = s.recv(4096)
        except OSError: r = b""
    return len(r) > 38 and r[4:8] == b"\xffSMB" and r[37:39] != b"\xff\xff"


a = sys.argv[1:]; who = cmds = where = None; find = first = False
while a:
    x = a.pop(0)
    if x == "-U": who = a.pop(0)
    elif x == "-c": cmds = a.pop(0)
    elif x == "-L": find, where = True, a.pop(0)
    elif x == "-m": first = a.pop(0) == "NT1"
    elif not x.startswith("-"): where = x
if first:
    print("Disk|version 1 is taken|" if old(where) else "failed: protocol negotiation failed: NT_STATUS_CONNECTION_DISCONNECTED"); sys.exit()
if find:
    net = lambda *more: subprocess.run(["net", "-s", "/dev/null", "rpc", "share", "list", *more, "-S", where, "-U", who or "%"], capture_output=True, text=True)
    r = net()
    if r.returncode: print("session setup failed: " + r.stdout + r.stderr); sys.exit(1)
    rows = net("--long").stdout.split("\n")
    for n in filter(None, r.stdout.split("\n")):
        for l in rows:
            m = re.fullmatch(re.escape(n.ljust(12)) + r" (Disk|Print|Dev|IPC|Unknown) *(.*?) *", l)
            if m: print(f"{m[1]}|{n}|{m[2]}"); break
        else: print("not understood:", repr(n), rows)
    if not r.stdout.strip(): print("an empty list", r, rows)
    sys.exit()

host, share = where.strip("/").split("/", 1); dir = tempfile.mkdtemp(prefix="smb-", dir="/run"); how = "noperm,cache=none,nosharesock,soft,uid=0,gid=0"
key = dir + ".key"
if who is None: how += ",guest"
else:
    u, _, pw = who.partition("%"); d, _, n = u.rpartition("\\"); how += ",credentials=" + key
    with open(os.open(key, os.O_CREAT | os.O_WRONLY, 0o600), "w") as f: f.write(f"username={n}\npassword={pw}\n" + (f"domain={d}\n" if d else ""))


def end():
    os.chdir("/"); subprocess.run(["umount", "-l", dir], capture_output=True)
    if os.path.exists(key): os.remove(key)
    try: os.rmdir(dir)
    except OSError: pass


atexit.register(end); here = os.getcwd()
r = subprocess.run(["mount.cifs", f"//{host}/{share}", dir, "-o", how], capture_output=True, text=True)
if r.returncode:
    m = re.search(r"error\((\d+)\)", r.stderr); n = int(m[1]) if m else 0
    if n == errno.ENOENT: print("tree connect failed: NT_STATUS_BAD_NETWORK_NAME")
    elif n in NAMES: print("tree connect failed: NT_STATUS_" + NAMES[n])
    else: print("failed: " + r.stderr)
    sys.exit(1)
bad = 0; held = []
for l in (cmds.split(";") if cmds is not None else sys.stdin):
    w = shlex.split(l.strip())
    if not w: continue
    at = lambda i: os.path.join(dir, w[i].replace("\\", "/").lstrip("/")); mine = lambda i: os.path.join(here, w[i])
    try:
        if w[0] == "ls":
            for e in sorted(os.scandir(dir), key=lambda e: e.name): print(f"  {e.name:30} {e.stat().st_size:>9}")
        elif w[0] == "put":
            w += [os.path.basename(w[1])] if len(w) == 2 else []
            with open(mine(1), "rb") as i, open(at(2), "wb") as o: shutil.copyfileobj(i, o, 1 << 20); o.flush(); os.fsync(o.fileno())
            print(f"putting file {w[1]} as {w[2]}")
        elif w[0] == "get":
            w += [w[1]] if len(w) == 2 else []
            with open(at(1), "rb") as i, open(mine(2), "wb") as o: shutil.copyfileobj(i, o, 1 << 20)
            print(f"getting file {w[1]}")
        elif w[0] == "del": os.remove(at(1))
        elif w[0] == "mkdir": os.mkdir(at(1))
        elif w[0] == "open": held.append(open(at(1), "rb")); print("open", flush=True)
        else: print("unknown command " + w[0]); bad = 1
    except OSError as e: print(f"{w[0]} {' '.join(w[1:])}: NT_STATUS_{NAMES.get(e.errno, errno.errorcode.get(e.errno, 'UNSUCCESSFUL'))}"); bad = 1
for f in held: f.close()
sys.exit(bad)
