# Storage: array, pools and shares

![Disks and pools on the page Main](images/main.webp)

All drives are on the page Main. Every change first shows what it will do and what it would erase. Nothing happens until you confirm.

Click the array or the name of a pool to open its page:

- **Overview:** its state, protection, space and encryption, when it was last checked, and its drives.
- **Options:** everything you can do with it, each with a short explanation. The menu (⋯) on Main has the same.
- **Changes:** the last 100 changes, with their steps and whether they worked. For pools, they are listed from ArkNAS 1.4.0 on. The array's parity checks are there too.

## Array or pool?

| | Array | Pool |
|---|---|---|
| Good for | Media, photos, backups on large hard disks | Containers, VMs and work files on SSDs |
| Disks | Mixed sizes; add one at any time | Best of the same size |
| Protection | One or two parity disks | Mirror (Btrfs), or ZFS mirror/RAIDZ |
| Filesystems | XFS, Btrfs or ZFS per disk | Btrfs, ZFS or XFS (single drive) |
| Speed | That of one disk; idle disks spin down | Several drives work together |

Each array disk keeps whole files of its own. If more disks fail than parity covers, the files on the remaining disks are still readable.

## Set up the array

1. Main, "Set up an array …".
2. Choose the parity disks first. Each must be at least as large as the largest data disk.
3. Choose the data disks and their filesystem. Disks that already have files are kept as they are; empty ones are prepared.
4. Start the array. With new parity, the first parity sync runs in the background, and the array can be used meanwhile.

You can start without parity and add it later.

## Change the array

Stop the array first. Then, in the menu (⋯) of the disk or of the array:

| Task | Menu entry |
|---|---|
| Add a disk | "Add a disk to the array …". It's cleared first, so parity stays valid |
| Replace a disk | "Replace it with another drive …". Its contents are rebuilt from parity |
| A new disk larger than parity | "Replace it with a larger one than parity …" (parity swap) |
| Remove a disk | "Empty it and take it out …" moves its files to other disks first |
| Encrypt a disk | "Encrypt it with everything on it …". Files stay; it works disk by disk |
| Start over with another layout | "Set up the array anew …". Files on the disks stay; parity is rebuilt |
| Undo that | "Back to the array's earlier layout …", until the array was started with the new one |

What to do when a disk fails is in the guide "When something goes wrong".

## Pools

1. Main, Pools, "Make a pool".
2. Name it, choose the drives and the kind: single drive, mirror, or ZFS with parity (RAIDZ).
3. Optional: encryption. All encrypted storage uses the same passphrase, set under Settings, Encryption keys.

Later, in the pool's menu: "Add drives …", "Replace a drive …", "Remove a drive …", "Change its protection …", and a scrub, which finds silent corruption and repairs it from the second copy.

Scrub (Btrfs and ZFS pools) and TRIM (pools on SSDs) also run by themselves: Settings, Disk settings, Pools, or Settings, Schedules. **Perform disk scrub** is every 30 days at first (never, every week, two weeks, 30 or 90 days). **Enable SSD TRIM** tells SSDs which space is free, every week at first (never, daily, weekly, every 30 days). **Also encrypted pools** is on at first: somebody who has the drive could then see how full it is, but no files. It counts from the next opening of a pool on, such as after a restart. **After** is the time from which both may begin, within three hours; 03:00 at first.

Without an array, Main and the status line say "Pools started" or "Pools stopped", and there is no Start button: open or close each pool from its menu.

A pool found on the drives but not set up here, such as a ZFS pool from another system, shows on Main with "Use this pool …" (or `arknas pool import NAME`). Its format and features stay as they are; LUKS-encrypted ones need the Unraid config folder.

## Encrypt a pool that has files

In the pool's menu: "Encrypt it with everything on it …". Have a backup first. The pool can be used meanwhile, and its last scrub must be less than 30 days old.

A ZFS mirror or RAIDZ pool is encrypted one drive after another. Each one leaves the pool, what was on it is removed, it's encrypted, and ZFS fills it again from the others. **Until it's full, the pool survives one failed drive less than usual.** With RAIDZ1 or a mirror of two, that is none.

How the old data is removed depends on the drives:

| Drives | What happens |
|---|---|
| SSDs that can wipe themselves and return only zeros afterwards: most SAS and NVMe ones | They do that in minutes, and samples are checked. Whoever has the drive can later see which parts are in use, but not what is there |
| A mirror of other drives | When all of them are encrypted and the pool is fully protected again, the free space is overwritten on all at once. Old data there stays readable until then |
| A RAIDZ of other drives | Each drive is overwritten completely before it's filled again. That takes hours: 20 TB about a day |

After a restart it goes on as soon as the pool is open again. At the end, back up the header of each drive: `arknas header backup DRIVE FILE`. SSDs can keep a few old pieces in spare space that no program reaches. A restart while the free space is being overwritten can leave up to 4 MB per drive.

A new encrypted pool on used drives doesn't overwrite what was there. For a ZFS pool, `zpool initialize NAME` does that for almost all of the free space, while the pool is in use. It leaves out 4 MB in each of the parts into which ZFS divides a drive, usually less than 0.1%.

## Move a pool to a new drive

To replace an old drive, or to have more room: Tools, **Move to a new drive**. Choose the pool and the new drive; the page says what happens, and nothing starts before you confirm it. The pool keeps its name and its folder, such as `/mnt/docker`, so containers, shares and their settings stay as they are.

| Pool | How it moves |
|---|---|
| Btrfs or ZFS | The new drive takes the old one's place while the pool is used, as "Replace a drive …" in the pool's menu. The old drive stays connected until the end, and the move goes on after a restart. A larger drive is used fully: at once for a pool with one drive, otherwise once all its drives are as large. A smaller one is refused |
| XFS (one drive) | Every file is copied to the new drive while the pool is used. Then **Switch over …**, when it suits you: containers and shares that use the pool stop for a few minutes, what changed is copied once more from the old drive, which is only read, and the pool opens from the new drive. Shut down virtual machines with disks there first. If anything fails before the end, the pool opens again from the old drive |

The new drive needs room for what is used, not the size of the old one. It's erased first, and gets the pool's encryption if the pool has one. The old drive is never changed: remove or erase it once everything works. "Stop the move …" ends a move before the switch; the pool stays where it was. After a restart the copying goes on, except for an encrypted XFS pool, whose move then has to begin again.

If the new drive can't be connected beside the old one, such as with a single M.2 slot: copy the files to another pool or to a backup, keep that copy, make the pool anew on the new drive with the same name, and copy them back.

Disks of the array are replaced on Main, with "Replace it with another drive …"; parity fills the new one.

## Shares

![Shares](images/shares.webp)

A share is a folder that spans the array and pools. Shares, "Make a share":

| Setting | Meaning |
|---|---|
| New files go to | The array, a pool, or a pool first and later to the array (by the mover) |
| Disks | Which array disks it may use |
| Which disk gets a new file | Fill the disks in large steps (usual), the one with the most free space, or one after the other |
| Folders that stay together | Which folders stay together on one disk |
| Windows and Mac (SMB) | Off or on, Show it in the network, Who may use it, For Time Machine |
| Linux and others (NFS) | Off, or which computers may read or write |

How Windows, Macs, Linux and phones open a share is in [Connect to your shares](network-shares.md).

**Mover:** moves files from a pool to the array (or back), every night by default. Settings, Disk settings sets the time and conditions.

**Docker shares:** the folders of the containers (those in Docker's app folder, such as `/mnt/docker` or the `appdata` share) are on a page of their own: Shares, Docker. They work like every other share. Server Folders (`system`, and the virtual machines' folders) are listed separately below your shares.

Under "Disks and pools" on the same page you can also share a single disk or pool directly. Never copy a file from there into the share it belongs to: it can overwrite itself.

## ZFS datasets and snapshots

![ZFS datasets and snapshots](images/zfs.webp)

Every share on a ZFS pool is a dataset. Tools, ZFS. The button "Settings" in each row has everything for that dataset:

- **Snapshots** on a schedule ("the last 24 hours, 14 days, 8 weeks"), or by hand. Snapshots you make yourself are never removed by a schedule.
- **Restore** a whole dataset, or copy single files out of a snapshot.
- **A folder becomes a dataset**: it's copied and verified first, so it needs its size free for a while.
- **Encrypted datasets** with a password of their own.
- **Hide this dataset** takes it out of the list. "Show hidden" shows it again, and Settings, Hidden lists all of them, each with "Show it as usual".

Snapshots aren't a backup: they are lost with the pool.

## Unlock encrypted storage at start

The passphrase always opens it. Settings, Encryption keys sets up other ways:

- **USB stick:** a small file is written to it. Plug it in, and the storage opens by itself. Keep it away from the server.
- **Tang server:** another device in your network that runs Tang. The storage opens by itself while the server can reach it. Enter its address, press "Test the connection", and compare the key with what `tang-show-keys` shows there. It can't be this server itself. If you have none, [TangE](tange.md) turns a small ESP32 board into one that asks for your approval after a power cut or an absence. If you like, the server locks its storage when TangE is silent for too long.
- **PIN:** only together with one of the two. Somebody has to enter it after every start.

All the parts of one way are needed together. For a spare, set up a second way: with one for Tang and one for a USB stick, either is enough.

A thief who takes the server can open the storage while Tang can still be reached, so don't make Tang reachable from outside your network.

## Spin-down, temperatures and health

- Settings, Disk settings: when idle disks spin down, warning temperatures, parity-check schedule.
- Each disk's menu: "Test the drive …" (array) or "Test its health …" (pools and other drives) runs a SMART short or long test. "All about the drive" has "All readings".
- Disks in a group spin up together, so files spread over several disks don't wait several times.
- "All about the drive" also has **Health history**: one reading a day while the drive is awake, and one after each of its tests, kept for years (about 25 KB a year per drive). It shows how replaced (reallocated) sectors, unreadable (pending) sectors, uncorrectable errors and transfer (CRC) errors went from the first reading to now, charts of temperature and, for SSDs, wear and spare blocks, and a verdict: "No worsening", "Watch it" or "Getting worse". As Backblaze found, any growth of replaced, pending or uncorrectable sectors makes a failure far more likely, so that counts as getting worse; so do a failed test, 100 % wear and few spare blocks. Watch it means sectors that were replaced long ago, rising transfer errors (usually the cable), 90 % wear, or a week that ran 5 °C warmer than the month before. Sleeping drives are never woken for it.
- The history is in the folder `drives` of the system folder (Settings, System folder), one CSV file per drive that any computer can open. New bad sectors, errors and failed tests are told as before; SSDs that are 90 % worn or low on spare blocks are told too.

## Move files between disks

Tools, Move between disks: empty an array disk, or make room on it, or have a folder on a single disk, so only that one wakes when it's used. "Show what would be moved" first lists every file and where it goes; nothing moves until you choose "Move them". "The last time" says how the last run went.

It is for the disks of the array, which are separate file systems under one share. A pool is one file system across its drives already, so there is nothing to spread; the mover takes files between a pool and the array, and Files copies or moves folders anywhere.

## Where each drive is

Tools, Drive bays: "Draw the bays of your case …", then put each drive in its bay. "Flash the drive LED" shows you a drive before you pull it. A note per bay can hold, for example, the warranty.

## Other drives

USB drives and disks outside the array and pools are under Main, Unassigned drives. You can open, share or format them there. Nothing changes on them unless you confirm. ArkNAS boot drives are never listed there.

The boot stick of another system, such as an old Unraid stick, is marked "Unraid boot stick" and stays read-only. To use it here, choose "Erase it and use it …" and type its serial number. Only then is it unlocked, and only if nothing uses it. Its partition table and the start of each partition are overwritten, so its key file and settings are gone. Afterwards it's an empty drive, for example for a spare boot stick.

Some SAS drives, often from the disk shelves of storage systems, have sectors of 520 or 528 bytes. Linux can't read them, so they have no size and no partitions. They are listed under Main, "Drives that can't be read", with the reason. **Format anew …** has the drive format itself to 512-byte sectors (4096 for drives of large sectors) without protection information; type its serial number to confirm. If the drive refuses, its reason is shown. It erases everything and takes hours, for a large drive more than a day, with the progress shown. The drive does it by itself, so it goes on through a restart of the server, but not if the drive loses power: then format it again. Afterwards the drive is an unused drive like any other, read-only until you use it.

## Boot drives

Main, Boot drives lists every drive with ArkNAS on it, one row each:

- **Starts the server**: the stick or internal drive the server runs from.
- **Spare**: the second stick that is kept the same. It shows whether it's in step and when it was compared last. "Bring up to date now" compares it at once instead of within the hour, and "Stop keeping it the same …" ends the pair. If the server runs from the spare, "Start from it from now on …" makes it the boot drive.
- **Another ArkNAS stick (not in use)**, such as a former boot stick.

Each row shows the two copies of the system (A and B) with their versions, which one starts, and whether it's confirmed or on trial. It also shows the free room on the settings partition. A warning appears only for real trouble: when the kernel's log since the start says that reading or writing the drive failed, or when `fsck.fat` finds faults on its first partition. The drive's own error counter isn't used, because USB sticks count commands they don't know while they're looked at. The flag that the first partition wasn't closed is also no warning by itself: Linux keeps it once it's set, and a copy takes it over. When the spare is compared, that flag is taken away on both drives if `fsck.fat` finds nothing else. Nothing is written to read the list, and no hard disk wakes up.

The spare is read-only like every drive that isn't used. Only while it's written are the partitions that are written unlocked, and it's locked again afterwards. After an update or new boot options are confirmed, the spare gets them at once, not only at the next hourly comparison. Another system's boot stick is listed too, with "Erase it and use as spare …". More is under Tools, Boot drive.
