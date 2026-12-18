# Hardware tests

Stress and soak tests for an ArkNAS PC. They run on the PC as root, except `restarts.sh`, which
runs on another computer. Python 3 and bash only; client tools run in one local Docker image
(`client/Dockerfile`).

Copy the folder to the PC, for example to `/root/hw`, and run everything from there.

## Drive guard

Every part runs under `guard.py`. Drives are found by role, never by `/dev/sdX`:

- **stick**: the disk with the partition labelled `ARKNAS`
- **pool**: the disks in `zpool status -LP fast`
- **protected**: every other disk. A command that names one is refused. A single write to one
  stops everything.

| Limit | Suite | Soak |
| --- | --- | --- |
| Writes to the pool SSD | 20 GB | 2 GB a day |
| Writes to the stick | 50 MB | 10 MB a day |

Past a limit, the current step stops, everything is cleaned up, and the exit code is 2. Work pauses
at CPU ≥ 90 °C or SSD/NVMe ≥ 70 °C until it is 10 °C cooler, and gives up after 15 minutes. It
also stops below 6 GB of available memory.

`python3 guard.py` shows the roles, counters and temperatures.

## Stress suite

```
python3 stress.py --dry-run              # plan and drives, nothing changed
python3 stress.py                        # all steps, a few hours
python3 stress.py api docker             # some steps
python3 stress.py --risky oom           # a risky step; see below
python3 stress.py cleanup                # removes what an interrupted run left
```

| Step | What it does |
| --- | --- |
| `ram-storage` | 20 GB of RAM disks (loop → dm → LIO `tcm_loop`, so they show as SCSI disks with serials `ARKHW…`). Array with parity, btrfs, ZFS and encrypted pools, shares. Parity checks, mover, scrub, lock and unlock, read errors, a slow disk, a disk that vanishes during a check, two rebuilds. Only on a server without an array. Touched files in `/etc/arknas` are backed up first and put back. |
| `pool-full` | A 1 GB btrfs pool on a RAM disk with an SMB share, filled to 100%. ArkNAS must say it's full, SMB writes must fail cleanly, and the API and page must still answer. Deleting must free space and recover it. Only on a server without an array. |
| `ssd-read` | Writes 8 GB to the share once. 30 minutes of SMB and NFS readers in containers check sha256. Then `zpool scrub`, then the files are deleted. |
| `api` | A throwaway admin with a random password that is never printed. Load, malformed and oversized bodies, slow clients. Checks for 5xx, restarts, panics and response time. |
| `docker` | Pulls alpine, busybox and nginx once. Container and Compose loops through ArkNAS, then a check for leftover networks, veths, mounts and firewall rules. |
| `vms` | Start and shutdown loops through ArkNAS. Then the Nvidia card goes to a VM and back, followed by a check of the host driver. `--iso FILE\|URL --iso-sha256 HASH` boots a real system; `--no-gpu-vm` skips the card. |
| `gpu` | 10 minutes of NVENC in a container, with temperature and Xid checks. |
| `igpu` | Finds the Intel unit (vendor 8086, class 03xx) and lists the render node of each GPU. 10 minutes of VA-API in a container that ArkNAS gives only the Intel node, then Intel and Nvidia together. The Intel unit never goes to a VM. |

Off unless `--risky` is given. **These may need someone at the machine.**

| Step | What it does |
| --- | --- |
| `oom` | A container without limits uses up all memory (the guard's 6 GB floor is off meanwhile). The kernel must end it, and no ArkNAS service; the API and page must answer. |
| `ssd-detach` | During an SMB read, the pool's disk is deleted from the SCSI layer. ArkNAS must show it missing without hanging; then rescan, `zpool clear`, ONLINE, files unchanged. Refused unless the pool is `fast` with a single USB disk. |

Options: `stress.py --help`. Report: `/run/arknas-stress/report-TIME.txt`, printed at the end.
After each step, the report lists RSS, threads, open files and restarts of each `arknas-*`
service, plus journal errors, failed units and kernel warnings.

## Restarts

```
test/hw/restarts.sh --dry-run root@HOST
test/hw/restarts.sh root@HOST 20
test/hw/restarts.sh --update arknas-X.update root@HOST 3
test/hw/restarts.sh --risky root@HOST 3
```

Runs over one SSH connection, which needs key login. Each boot is checked for: pool online, same
shares, the same containers running, no failed units. It stops if one boot writes more than 5 MB
to the stick. It uses its own container `arknas-hw-keep` and removes it at the end.

| Test | What it does |
| --- | --- |
| restarts | `systemctl reboot` COUNT times. |
| saved at shutdown | The first restart comes 1 s after a change ArkNAS saves later (the container's start wait). The change must be kept. |
| update | With `--update FILE`: installs the file through ArkNAS's updater (`POST /system/update/file`) and restarts. Then checks the new build, the other slot confirmed, the change kept, and the pool and shares. |
| resets | With `--risky`, **may need someone at the machine**: 5 resets without shutdown (sysrq b), each 130 s after a change. Then the checks above, and the change kept. |
| go-back round trip | With `--risky`, **may need someone at the machine**: switches to the other version on the stick, makes a change there, switches back, and checks that the change is kept. Skipped if there is no working other version. |

## Soak

```
python3 soak.py --dry-run start
python3 soak.py start --days 7          # transient unit arknas-hw-soak; gone after a restart
python3 soak.py status
python3 soak.py stop                    # removes everything it made
journalctl -fu arknas-hw-soak
```

- **Hourly**: 20–70 MB over SMB to `Test/arknas-hw-soak`, read back and checked. Folders older
  than a day are deleted. Also: listings, restarts of its two own containers, an update check
  (look only), and API reads. The write is skipped once the day's SSD budget is nearly used.
- **Daily**: parity check, mover run and backup on a 3.75 GB array in memory; `zpool scrub fast`;
  2 minutes of Intel VA-API if present; growth summary.
- **Every 10 minutes**: health to `/run/arknas-stress/soak/health.csv`. The last day is copied
  to the share once an hour.

The backup's source is a stable set of files; each day 5% are rewritten, 2% added and 1% deleted,
as at a home, so the guard against mass deletion doesn't stop it.

### Profile "home"

```
python3 soak.py start --days 365 --profile home --apps jellyfin,immich --copy-gb 4 --gpu-vm NAME
```

A busy home on top of the hourly work (details in `soakhome.py`):

- **Hourly**: each app of `--apps` (a container or a Compose group) runs and its page answers
  (status < 500), with one or two GETs. Its containers' memory and processor go to `health.csv`
  as `app:NAME`. Apps are never restarted; a stop or a restart by Docker is a failure.
- **Daily 03:00**: `--copy-gb` of random data over SMB to the share and back, compared by sha256,
  with MB/s each way. Skipped if the share would be less than 20% free, or past the SSD budget.
- **Sunday 04:00**: a parity check without corrections of the array of RAM disks, then a scrub of
  the test pool and of the RAM pool, one after another; a restore of 5 files from the backup; and
  on a throwaway job, everything deleted to see the backup stop and ask.
- **Every 3 days 14:00** with `--gpu-vm`: that machine (made beforehand, with the graphics card)
  starts, runs until its agent or ping answers or for 5 minutes, and is shut down (forced after
  3 minutes). Then the host's Nvidia driver, `nvidia-smi` and the kernel log are checked.
- The daily parity check and scrub become weekly; the daily work runs at 01:00. The SSD budget is
  2 GB plus 1.5 × `--copy-gb` a day unless `--ssd-gb-day` is given.
- `soak.py status` adds the apps, the last weekly checks, copy, restore and guard check, the
  machine's runs, and `issues`: what failed, newest first.

The growth summary flags any service whose memory grows by more than 5 MB a day, whose open files
grow steadily, or that restarted.

## Local checks

```
python3 test/hw/test_hw.py
```
