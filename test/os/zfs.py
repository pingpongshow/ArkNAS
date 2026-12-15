"""Runs OpenZFS's own test suite inside the system image. The suite comes from the
Debian package that matches the image's ZFS tools."""
import sys
sys.path.insert(0, "/t")
from vm import *

sh(f"rm -f {W}/zscratch.img; truncate -s 40G {W}/zscratch.img")
v = VM(new_stick("/out/arknas/arknas-stick.img", W + "/zfs.img"), [W + "/zscratch.img"], name="zfs", mem=6144)
if not check(v.up(900), "starts"):
    print(v.console()[-3000:]); v.kill(); finish()
# Where there is no internet, the packages lie in the folder debs/zfs. test/os/zfsdebs.sh gets them.
here = os.path.dirname(os.path.abspath(__file__)) + "/debs/zfs"
if os.path.isdir(here):
    sh(f"tar -C {here} -cf {W}/zt.tar ."); v.put(W + "/zt.tar", "/run/zt.tar"); os.remove(W + "/zt.tar")
    get = "mkdir /run/debs && tar -C /run/debs -xf /run/zt.tar && rm /run/zt.tar; dpkg -i /run/debs/*.deb 2>&1 | grep -i 'error\\|depend'; rm -r /run/debs; dpkg -l zfs-test | tail -1"
else:
    get = "apt-get -o Acquire::Check-Valid-Until=false update -qq; DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends zfs-test binutils cpio xxhash jq 2>&1 | tail -3; dpkg -l zfs-test | tail -1"
print(v.ssh(get, timeout=1800))
# The suite makes many drives. ArkNAS locks every one that appears, so that is off in this PC.
v.ssh("systemctl stop arknas-manager arknas-storage; mount --bind /dev/null $(ls /lib/udev/rules.d/00-arknas-lock.rules /etc/udev/rules.d/00-arknas-lock.rules 2>/dev/null | head -1) && udevadm control --reload")
tags = "-r sanity"
done = os.path.dirname(os.path.abspath(__file__)) + "/debs/zfs-passed.txt"
if os.path.exists(done):  # groups that passed before aren't run again
    v.put(done, "/run/passed"); print(v.ssh("""cd /usr/share/zfs/runfiles; awk 'NR==FNR{p["[tests/functional/"$0"]"]=1; next} /^\\[/{skip=($1 in p)} !skip' /run/passed sanity.run > left.run; grep -c '^.tests' sanity.run left.run"""))
    tags = "-r left"
tags = " ".join(sys.argv[1:]) if len(sys.argv) > 1 else tags
# One test reads a file a second time to see it move to the list of what is used often. ZFS only
# counts a second use that comes more than 62 ms after the first, and here the test is faster.
v.ssh("sed -i 's/^log_must eval \"cat /sleep 0.3; &/' /usr/share/zfs/zfs-tests/tests/functional/arc/dbufstats_002_pos.ksh; grep -h 'sleep 0.3' -r /usr/share/zfs/zfs-tests/tests/functional/arc")
# These look at ZFS's own shares (sharenfs, sharesmb). ArkNAS makes its shares itself and has no
# daemon that ZFS could tell about them.
OWN = {"cli_root/zfs_share/zfs_share_005_pos", "cli_root/zfs_unshare/zfs_unshare_006_pos"}
v.ssh("useradd -m zt; echo 'zt ALL=(ALL) NOPASSWD: ALL' > /etc/sudoers.d/zt; mkdir -p /run/zt; D=$(arknas-system disks list | awk '$2==\"locked\"{print $1}'); arknas-system disks release $D && mkfs.ext4 -q /dev/$D && mount /dev/$D /run/zt; chown zt /run/zt; chmod 1777 /run/zt; modprobe zfs; truncate -s 0 /dev/null; ls /usr/share/zfs | head; ls /usr/share/zfs/runfiles")
v.ssh(f"systemd-run -q --unit zt sh -c \"su zt -c '/usr/share/zfs/zfs-tests.sh -x -d /run/zt {tags}' > /run/zt.log 2>&1 < /dev/null; echo exit \\$? >> /run/zt.log\"")
full = W + "/zfs-full.log"; open(full, "w").close(); ended = False
for _ in range(700):  # what it has done so far is kept here, so that nothing is lost if it's interrupted
    time.sleep(30)
    try: log, state = v.ssh("cat /run/zt.log", timeout=90), v.ssh("systemctl is-active zt", timeout=60)
    except subprocess.TimeoutExpired: continue
    if "ssh: " not in log[:5]: open(full, "w").write(log)
    ended = state in ("inactive", "failed")
    if v.p.poll() is not None or ended: break
r = v.ssh("grep -vE '\\[(PASS|SKIP)\\]' /run/zt.log | tail -60; echo passed $(grep -c '\\[PASS\\]' /run/zt.log), skipped $(grep -c '\\[SKIP\\]' /run/zt.log), failed $(grep -cE '\\[(FAIL|KILLED)\\]' /run/zt.log)")
print(r)
print(v.ssh(r"""cd /var/tmp/test_results; find -L . -name merged | head -3; for f in $(grep -oE 'functional/[^ ]+ .*\[FAIL\]' /run/zt.log | cut -d' ' -f1); do echo "--- $f"; x=$(find -L . -name merged -path "*$(basename $f)*" | head -1); [ -n "$x" ] && grep -vE "SUCCESS|spa_history|zfs_dbgmsg|===|callback" "$x" | head -20; [ -z "$x" ] && grep -h -A14 "$(basename $f)" current/log 20*/log | head -18; done | cut -c1-260""", timeout=300))
# OpenZFS lists failures it already knows about separately; only the others count.
bad = [l for l in r.split("other than PASS that are unexpected:")[-1].splitlines() if l.strip().startswith(("FAIL ", "KILLED ")) and l.split()[1] not in OWN]
check("Results Summary" in r and "PASS" in r and not bad, "ZFS's sanity tests pass inside the image, apart from failures OpenZFS expects")
v.off(); finish()
