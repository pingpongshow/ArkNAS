#!/usr/bin/env python3
"""Gets files back from a backup that ArkNAS made in a cloud. It needs Python 3.7 and rclone.

    python3 get-back.py "mycloud:bucket/folder"              shows the versions
    python3 get-back.py "mycloud:bucket/folder" FOLDER       brings the newest one back

Nothing is changed in the cloud, and no file that is already in FOLDER is replaced.
"""
import argparse, base64, getpass, gzip, hashlib, json, os, shutil, stat, subprocess, sys, tempfile

PIECES, BYTES = 1000, 512 << 20  # at a time

a = argparse.ArgumentParser(description="Gets files back from a backup that ArkNAS made in a cloud.")
a.add_argument("remote", help='the folder of the backup, as "name in rclone:path"')
a.add_argument("folder", nargs="?", help="where the files go. Without it, the versions are shown")
a.add_argument("--version", help="such as 2030-01-31_020000. Without it, the newest one")
a.add_argument("--only", action="append", help="only this file or folder. Can be given several times")
a.add_argument("--rclone", default="rclone", help="where the program rclone is")
o = a.parse_args()
env = dict(os.environ)


def rclone(*args, into=None, needed=True):
    try:
        r = subprocess.run([o.rclone, *args], env=env, input=into, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    except FileNotFoundError:
        sys.exit("The program rclone isn't there. Install it first: rclone.org")
    if r.returncode and needed:
        sys.exit(r.stderr.decode("utf-8", "replace").strip() or "rclone didn't work")
    return r.stdout


def name(x, key="path"):
    """Names can have any bytes. Python can keep them on Linux and macOS."""
    return os.fsdecode(base64.b64decode(x[key + "_raw"])) if key + "_raw" in x else x.get(key, "")


def far(*parts):
    return "/".join([o.remote.rstrip("/")] + list(parts)) if not o.remote.endswith(":") else o.remote + "/".join(parts)


about = json.loads(rclone("cat", far("arknas-backup.json")) or sys.exit("There is no backup of ArkNAS in this folder."))
if about["format"] != 1:
    sys.exit("This backup was made by a newer ArkNAS. Use the get-back.py that is next to it.")
env["RCLONE_CONFIG_ARKNASDATA_TYPE"], env["RCLONE_CONFIG_ARKNASDATA_REMOTE"] = "alias", far("data")
if about["encrypted"]:
    key = (os.environ.get("ARKNAS_KEY") or getpass.getpass("Key of the backup: ")).strip()
    if hashlib.sha256(f"arknas-backup\n{about['job']}\n{key}".encode()).hexdigest()[:16] != about["key_check"]:
        sys.exit("This isn't the key with which this backup was made.")
    env["RCLONE_CONFIG_ARKNASDATA_TYPE"] = "crypt"
    env["RCLONE_CONFIG_ARKNASDATA_PASSWORD"] = rclone("obscure", "-", into=key.encode()).decode().strip()
data = "arknasdata:"

versions = sorted(x[:-5] for x in rclone("lsf", data + "about/versions").decode().split("\n") if x.endswith(".json"))
if not versions:
    sys.exit("There is no version in this backup.")
if not o.folder:
    print(rclone("cat", data + "index.txt", needed=False).decode() or "\n".join(versions))
    sys.exit()
version = o.version or versions[-1]
if version not in versions:
    sys.exit("There is no such version. These are there:\n" + "\n".join(versions))

os.makedirs(o.folder, exist_ok=True)
temp = tempfile.mkdtemp(prefix=".get-back-", dir=o.folder)
root = hasattr(os, "geteuid") and os.geteuid() == 0
done, there, bad, folders, first = 0, 0, [], [], {}


def wanted(p):
    return not o.only or any(p == x or p.startswith(x + "/") for x in (y.strip("/") for y in o.only))


def dress(x, at, link=False):
    """Owner, rights, attributes and time."""
    try:
        if root:
            os.chown(at, x["uid"], x["gid"], follow_symlinks=False)
        if not link:
            mode = int(x["mode"], 8)
            os.chmod(at, mode if root else mode & 0o777 | stat.S_IRUSR)
        if hasattr(os, "setxattr"):
            for k, v in x.get("attributes", {}).items():
                try:
                    os.setxattr(at, k, base64.b64decode(v), follow_symlinks=False)
                except OSError:
                    if root:
                        print(f"{at}: the attribute {k} can't be kept", file=sys.stderr)
        if os.utime in os.supports_follow_symlinks or not link:
            os.utime(at, ns=(x["mtime_ns"], x["mtime_ns"]), **({"follow_symlinks": False} if link else {}))
    except OSError as e:
        print(f"{at}: {e}", file=sys.stderr)


def load(sums, to="files"):
    with open(os.path.join(temp, "names"), "w") as f:
        f.write("".join(f"{s[:2]}/{s}\n" for s in sorted(set(sums))))
    r = subprocess.run([o.rclone, "copy", data + "files", os.path.join(temp, to), "--files-from-raw", os.path.join(temp, "names"), "--no-traverse", "--transfers", "8"], env=env)
    return r.returncode == 0


def put(x, at):
    """Puts a file together. Its name comes last."""
    part = os.path.join(temp, "part")
    with open(part, "wb") as f:
        sums, n = x.get("parts", []), 0
        folder = "large" if len(sums) > 8 else "files"
        for i in range(0, len(sums), 8):
            if len(sums) > 8:
                load(sums[i:i + 8], folder)
            for s in sums[i:i + 8]:
                try:
                    with open(os.path.join(temp, folder, s[:2], s), "rb") as g:
                        b = g.read()
                except OSError:
                    b = b""
                if hashlib.sha256(b).hexdigest() != s:
                    bad.append(at)
                    return
                if b.count(0) == len(b):
                    f.seek(len(b), 1)
                else:
                    f.write(b)
                n += len(b)
            if len(sums) > 8:
                shutil.rmtree(os.path.join(temp, folder), ignore_errors=True)
        f.truncate(n)
    dress(x, part)
    os.rename(part, at)


def flush(batch):
    global done
    load([s for x, _ in batch if len(x.get("parts", [])) <= 8 for s in x.get("parts", [])])
    for x, at in batch:
        same = first.get(x.get("same_as"))
        if same:
            try:
                os.link(same, at)
                done += 1
                continue
            except OSError:
                pass
        put(x, at)
        if os.path.lexists(at):
            done += 1
            if "same_as" in x or x.get("more_names"):
                first.setdefault(x.get("same_as") or base64.b64encode(os.fsencode(name(x))).decode(), at)
    shutil.rmtree(os.path.join(temp, "files"), ignore_errors=True)


try:
    rclone("copyto", data + f"about/lists/{version}.gz", os.path.join(temp, "list.gz"))
    batch, size = [], 0
    with gzip.open(os.path.join(temp, "list.gz"), "rt", encoding="utf-8") as lines:
        for line in lines:
            x = json.loads(line)
            p = name(x)
            if not wanted(p) or ".." in p.split("/"):
                continue
            at, kind = os.path.join(o.folder, *p.split("/")), x.get("kind", "")
            os.makedirs(os.path.dirname(at), exist_ok=True)
            if kind == "folder":
                if not os.path.isdir(at):
                    os.mkdir(at, 0o700)
                    folders.append((x, at))
                continue
            if os.path.lexists(at):
                there += 1
                continue
            if kind == "link":
                try:
                    os.symlink(os.fsdecode(base64.b64decode(x["to"])), at)
                    dress(x, at, True)
                    done += 1
                except OSError as e:
                    print(f"{at}: {e}", file=sys.stderr)
            elif kind:
                try:
                    os.mknod(at, int(x["mode"], 8) | {"pipe": stat.S_IFIFO, "char": stat.S_IFCHR, "block": stat.S_IFBLK}[kind], x.get("device", 0))
                    dress(x, at)
                    done += 1
                except (OSError, AttributeError) as e:
                    print(f"{at}: {e}", file=sys.stderr)
            else:
                batch.append((x, at))
                size += x.get("size", 0)
                if len(batch) >= PIECES or size >= BYTES:
                    flush(batch)
                    batch, size = [], 0
                    print(f"{done} files", end="\r", flush=True)
    if batch:
        flush(batch)
    for x, at in reversed(folders):
        dress(x, at)
finally:
    shutil.rmtree(temp, ignore_errors=True)
print(f"{done} files of the version {version} were brought back." + (f" {there} were there already, and stayed as they are." if there else ""))
if bad:
    sys.exit("These are damaged in the cloud, and were left out:\n" + "\n".join(bad))
if not done and not there:
    sys.exit("Nothing in this version has such a name.")
