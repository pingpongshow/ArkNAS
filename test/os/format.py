"""The service that formats a SCSI drive anew, with the real tools and systemd, on Linux's own
pretended drive. QEMU and scsi_debug have no sectors of 520 bytes, so finding one isn't tested here."""
import re, time
from vm import *

v = VM(new_stick("/out/arknas/arknas-stick.img", W + "/format.img"), [], name="format", mem=4096)
if not check(v.up(900, alone=True), "starts"):
    print(v.console()[-3000:]); v.kill(); finish()
print("the array driver:", v.ssh("lsmod | grep nonraid; journalctl -b -o short-monotonic | grep -iE 'nonraid|nmd' | head -5; grep -rn nonraid /etc/modules-load.d /usr/lib/modules-load.d /etc/modprobe.d; systemctl list-units --state=active 'arknas*' --no-legend"))
v.ssh("systemctl start arknas-storage; sleep 15"); r = v.ssh("curl -s -w ' %{http_code}' --unix-socket $(find /run/arknas -name '*.sock' | grep -i storage | head -1) http://x/api/v1/disks/unready"); check(r.startswith("[]") and r.endswith("200"), f"no drive is listed without reason: {r}")
print(v.ssh("modprobe scsi_debug dev_size_mb=64 sector_size=4096; udevadm settle; lsblk -dno NAME,MODEL,SIZE,LOG-SEC,RO"))
d = v.ssh("basename $(ls -d /sys/bus/pseudo/drivers/scsi_debug/adapter*/host*/target*/*/block/*)"); check(re.fullmatch("sd[a-z]", d), f"a pretended SCSI drive {d}")
r = v.ssh(f"sg_readcap --long /dev/{d}"); check(re.search(r"Logical block length=4096 bytes", r) and "Number of logical blocks=" in r, "its format is read"); print(r)
print(v.ssh(f"sg_requests --progress /dev/{d}; echo exit $?"))
go = open("/src/internal/array/format_linux.go").read()
after = re.search(r'after := fmt.Sprintf\("(.*)", d.Name, dev\)', go).group(1) % (d, "/dev/" + d)
v.ssh(f"blockdev --setrw /dev/{d}"); check(v.ssh(f"blockdev --getro /dev/{d}") == "0", "it's unlocked")
r = v.ssh(f'''systemd-run --unit arknas-format-{d} --collect --no-block -p "ExecStopPost={after}" sg_format --format --quick --size=512 --fmtpinfo=0 /dev/{d} 2>&1; echo $?'''); check(r.endswith("\n0") or r == "0", f"the service begins: {r}")
for _ in range(120):
    time.sleep(2)
    if v.ssh(f"systemctl is-active arknas-format-{d}") not in ("active", "activating", "deactivating"): break
log = v.ssh(f"journalctl -b -u arknas-format-{d} --no-pager -o cat"); print(log)
check("nknown option" not in log and "nrecognized" not in log and "FORMAT" in log.upper(), "sg_format takes the options")
check("sg_format failed: " in log, "a drive that refuses says why, as the storage service reads it")
check(v.ssh(f"blockdev --getro /dev/{d}") == "1", "afterwards it's locked again")
print(v.ssh(f"sg_readcap --long /dev/{d} | grep -i length; dmesg | tail -8"))
v.off(); finish()
