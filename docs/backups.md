# Back up your files

![Backup](images/backup.webp)

Parity keeps you going when a disk breaks. It doesn't help when a file is deleted, when a virus encrypts everything, or after a fire. For that you need a copy somewhere else.

A good rule: three copies of what you can't replace, on two kinds of drives, one of them in another building.

## Set up a backup

1. Open Backup and choose "New backup job".
2. Say **what** is copied: shares, folders, the settings of this server, or what containers have stored. This is a set, and several jobs can use the same one.
3. Say **where to**. The next part helps you choose.
4. Say **when**, and how many versions are kept.

The first run copies everything and takes longest. Later ones only copy what is new or changed; every other file is shared with the version before, so each version looks whole but takes no room for what didn't change, and the drives aren't written to for it.

## Containers

Docker, Backup copies the containers' own folders on a plan, such as weekly, into a folder you choose. Their own folders are those in Docker's App files, such as `/mnt/user/appdata` or a pool's top folder like `/mnt/docker`; the page says which. Others, such as media shares, only if you tick them. Each folder shows its size, counted in the background, so large ones that can be downloaded again, such as models, are easy to leave out.

| On the page | What it does |
|---|---|
| Schedule | **Docker Backup folder**, where they go; **Schedule backups** with daily, weekly, monthly or your own times; **Keep**, how many backups stay before the oldest is removed; **Backup server config**, a copy of this server's settings beside them |
| Folders to backup or skip | **Share with the folders of containers**, empty for Docker's App files. Each container or Compose group with its folders, and **Stop it meanwhile**. Files in Docker's own volumes aren't part of it. **Leave out** takes one pattern per line, such as `Cache` or `*.log`; a full path leaves out just that folder |

Containers that belong together are stopped together before any of their folders is copied: those in one group on the Docker page, and an app with the database or cache that it reaches by name or by its port. A Compose group is one already. Afterwards the databases and caches, such as PostgreSQL, MariaDB or Redis, start first, and the apps once those run and, if they have a health check, are healthy, for at most 3 minutes. Containers that were stopped before stay stopped.

Each backup is a plain copy of the folders, file by file, with owners, rights, links, holes and attributes. A file that hasn't changed since the backup before is shared with it, not written again, so a backup takes only as long, as much room and as much wear on the drives as what changed, and the containers are stopped only that long. **Written** in the list says how much that was. Deleting one backup never harms another. Backups made by ArkNAS 1.0.3 and before are packed files; they can still be brought back.

## Where to

| Destination | Good for | Good to know |
|---|---|---|
| A USB drive | Most homes | Plug it in now and then. The job can begin as soon as the drive is there |
| Several USB drives | More files than fit on one | Each drive can be read on its own. If one breaks, the others are still good |
| A folder on this server | Deleted files | Take another pool or disk than the originals. It doesn't help after a fire |
| A pool with ZFS | Many changes to large files | Only the blocks that changed are sent |
| Another server | A copy in another building | With ArkNAS or any other Linux. A VPN between the two is the safe way |
| A cloud | A copy in another building | It's encrypted on this server first. Check what the company charges |

## Keep the key

Encrypted backups have a key. **Without it nobody can read the backup, not even you.** The server shows it when you make the destination, and a job for a cloud only begins when you say that you saved it. Put it into your password manager or write it down. Don't keep it only on this server.

## Get files back

1. Open Backup, Restore, and choose the job and a version. You can also look for a file in all versions.
2. Mark folders or files.
3. Choose "Save to this computer", or "Bring back …" to put them on the server again. Files that have changed since then stay as they are, unless you say otherwise.

**Try it once.** Bring back one file now, so that you know how it goes before you need it.

## When a job asks you something

If many more files than usual are gone or have changed, the job stops deleting old versions and asks you whether that's right. If you know why, say yes. If you don't, look for the cause first: a virus that encrypts files looks like this, and so does a disk that wasn't opened.

## If this server is gone

- **USB drives, folders and other servers:** the copies are ordinary files in ordinary folders. Any computer that can read the drive can open them. Encrypted drives need their key.
- **A cloud:** each backup there has a file `README.txt` and a small program, `get-back.py`. With them and the key, any computer with Python can get your files back, without ArkNAS.
- **A new ArkNAS server:** bring back its settings first; see the guide "Keep and move the settings". Then the jobs are there again and find their old versions.

## Does the backup still work?

The server compares a part of each backup with its checksums now and then, and tells you if something is damaged. It also tells you when a job had no success for a long time. Look at the page Backup from time to time anyway.
