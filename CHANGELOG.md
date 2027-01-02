# Changes

## 1.4.5

- **Docker no longer starts twice when the server starts.** That happened if containers have a restart rule of Docker's own, such as `restart: unless-stopped` in a Compose group made elsewhere: they ran for a moment, were stopped and started again, which took about 20 seconds. Docker still starts again after a power cut if that left ports taken that no container has.
- **Plugins: no error in the log at each start of the server.** The look for a newer package, such as Tailscale's, came before the network was ready. It's repeated after a minute now, then less and less often, and the log says so only if it goes on.

## 1.4.4

- **Graphics card: the choice between Nvidia, AMD, Intel and none is there for more containers.** Until now only programs installed from Apps had it. Containers that you set up yourself or brought from another system have it too, if the list knows their image: under "Hardware" on the container's page. It sets the image that fits and gives the container the card. Ports, folders and values stay.
- **A container that is set up for a card that the server doesn't have says so** on the page Docker, with a link to change it.
- **A version of an image that you chose yourself stays** when you choose another card, unless that card needs an image of its own.
- **Plugins can be downloaded again.** ArkNAS looked for Nvidia's driver, Tailscale and the packages for Intel's and AMD's graphics in the wrong place, and said "there is no package for this version of ArkNAS yet". What was installed already went on working, but got no updates. To have them in an earlier version, load the file on another computer and choose "From a file …".

## 1.4.3

- **Update OS: a failed check is repeated soon,** after 5 minutes and then less and less often, no longer only the next day. This matters after a restart if the server's DNS, such as Pi-hole, is a container on the server itself. The page says plainly that the name can't be looked up, and when the next try is.
- **ZFS: each dataset has a button "Settings"** before its limit, in place of the dots at the end of the row. The schedule of its snapshots is in it.
- **ZFS: the switch "Show Docker's own" is gone.** Docker looks after its datasets itself.
- **ZFS: "Names of snapshots begin with" is now "Snapshot file prefix".**
- **Drive information: clearer names:** "Drive runtime", "Transfer errors" and "Drive wear".
- **TRIM works on encrypted pools.** Until now encryption kept it from the SSDs, although it was switched on. It works from the next opening of a pool on, such as after the restart into this version. Somebody who has a drive could then see how full it is, but no files; "Also encrypted pools" below "Enable SSD TRIM" switches it off.
- **A pool's page no longer has the tab "Changes".**
- **Menu of a pool: clearer names:** "Run Trim (SSD)", "Remove drive encryption …" and "Change encryption passphrase …".
- **The button "System information" at the top right is gone.** Tools, Hardware shows what the computer is made of.
- **Pages opened in a background tab load as soon as you switch to them.** Some stayed at "Looking …" before.
- **Docker images without a name go by themselves:** what is left after an update or a new build is removed once no container has used it for 5 minutes. Images with a name stay.
- **An image that others are made from isn't called unused any more.** The page says which ones need it, and "Remove … that aren't used" leaves it alone instead of failing.
- **Removing a container or group offers to delete its image too,** if nothing else uses it. The page says when an image was made on the server and can't be downloaded again.

## 1.4.2

- **Update OS: a slow USB stick no longer breaks an update off.** The server waited so long for the stick that GitHub closed the connection, and the page said "Unexpected EOF". Now the stick is written in small steps, and a download that breaks off goes on where it was.
- **Update OS: the percentage shows what is on the stick,** not what has arrived. Before, it stood at 98 % for a while. After that, the page says that it checks what was written.

## 1.4.1

- **Home page: widgets go where you like.** Drag them anywhere on the page, also below or beside the apps, and drag a corner to change their size. The arrow keys do it too, and on a phone up and down buttons. Pages arranged before look as they did.
- **Home page settings show the page as it will be,** with its widgets and what they show now, for the administrator's page and the page for everybody. Widgets are added, moved and removed right in the preview; nothing changes before you apply it.
- **The home page can follow the server's theme:** its colours, light or dark, and the holidays and seasons with their backgrounds, for everybody who opens it.
- **"Calculate" everywhere:** Files and ZFS also say "Calculate" instead of "Count" where the size of files or folders is worked out, as Shares already did.
- **Processes:** what belongs to ArkNAS is now called "ArkNAS System". The list has only names, without a second line below each.

## 1.4.0

- **The array and each pool have a page of their own.** Click the name on Main. "Overview" shows its state, protection, space, encryption and drives, "Options" everything you can do with it, and "Changes" what was done and whether it worked. That is new for pools, and listed from this version on. "Changes to storage" under Tools and the parity checks on Main have moved there. For programs, `GET /pools/journal` and `arknas pool journal` are new.
- **Terms and warnings** has three additions: files behind a lost passphrase are gone for good, reaching the server from the internet is at your own risk, and GitHub sees the server's internet address when it looks for new versions. Administrators are asked to confirm the text once more.
- **Credits** lists more of the programs that ArkNAS is built on.
- **Containers made without ArkNAS**, such as those of your own Compose file, also start once Nvidia's driver has arrived. After an update with a new kernel, they could stay off until somebody started them. Those that you ended, or that don't start by themselves, stay off.
- **Docker page:** a container that was made again without ArkNAS, under the name of one from here, was listed twice, once as "not made yet". Removing that second one would have removed the container that runs. Now it's there once, and says that its settings here aren't used.
- **Pages that were open during an update** went on with the former version until somebody reloaded them. They now do that by themselves. If something was typed on the page, they only offer it.
- **Plugins, Available** is shorter: only plugins, no longer the way to Apps. **Docker, Backup** has a shorter introduction.
- **Resets ask once more:** before all settings are reset or everything is erased, a window asks for confirmation, after the server's name and your password.
- **Shorter pages:** Config, Boot drive, Drive bays, Move to a new drive, Hardware, Logs, Dynamic DNS, and Plugins. Files and Notices have no sign under Tools any more, as they're at the top right of every page. The search still finds them.
- **Processes and Docker** show how much of the whole processor a program or container uses, no longer of one core. The bars on Processes are as long as the numbers say; until now the busiest row filled its bar, also with a few percent. For programs, `GET /docker/use` has the new `server_percent`, and `cpu_percent` stays as it was.
- **System drivers** is shorter. Parts of the kernel that run no device are only shown when you look for them, and the TV drivers for radio sticks can no longer be switched on there.
- **Look for problems** is now called **Audit**, and is shorter: "Check now", "Automatically check weekly", and what it found.
- **Update OS** finds new versions in ArkNAS's releases on GitHub without an address being set, and shows the current version, the new one and the change log. The list "Versions on this server" is gone; the version before is still there to go back to. For programs, `GET /system/update/log` is new.
- **VPN:** "My devices" says so when Tailscale is running too, because you usually need only one of the two. Both still work side by side.
- **The page History** under Settings is gone. The history itself stays: the clock on the dashboard's tiles opens it. `DELETE /history` still empties it.
- **Public addresses** is gone, for security: ArkNAS no longer makes programs reachable from the internet. From outside, use the VPN or Tailscale. If it was on, your names answer only at home and over the VPN from now on, visitors from the internet are refused, and a notification asks you to take the forwarding of ports 80 and 443 out of your router.
- **Shares:** the button "Count" for the size of a share is now called "Calculate".
- **The plugin Site watch** is no longer offered.
- **Seven new guides** under Tools, Guides: Files, Connect to your shares, Notifications, Network, UPS, Scripts and schedules, and The command line. The others are brought up to date, with new pictures on GitHub.

## 1.3.0

- **Kernel 6.18.71** instead of 6.18.67, with its security and driver fixes. The array driver and ZFS 2.4.5 are built for it. If this server uses Nvidia's driver, it needs the package for this kernel.
- **All of Debian's packages** are as of 27 December 2026, with security fixes for the programs behind VMs, shares and Wi-Fi among others.
- **Updates for plugins:** Nvidia's driver, Tailscale, and the tools for Intel and AMD graphics are installed and updated from the internet on the page Plugins, without a file. After an update of ArkNAS with a new kernel, the matching Nvidia driver is fetched by itself. The packages are on GitHub, in [arknas-plugins](https://github.com/pingpongshow/arknas-plugins).
- **Docker page:** containers and groups are in alphabetical order. The order in which they start with the server stays as it was set.
- **Virtual machines:** starting one that is still shutting down is refused with a clear message. Until now, that could keep it from starting again after its storage was closed and opened.
- Newer versions of what ArkNAS is built with: Go 1.27.5 and its libraries, and Preact 11 for the pages.

## 1.2.2

- **Encrypting a ZFS mirror or RAID-Z pool** leaves it without its full protection for much less time. SSDs that can wipe themselves, and guarantee zeros afterwards, do that in minutes instead of being overwritten for hours. In a mirror of other drives, the free space with the old data is overwritten at the end, on all drives at once. A RAID-Z of other drives is still overwritten one drive after another, because small gaps with old data would stay otherwise. What an older version began goes on in the new way.

## 1.2.1

- Encryption keys: the field for the name says which characters it takes, checks them while you type, and turns capital letters into small ones.
- A new pool can have the name of an old one that is still on the drives you erase for it. Until now it was refused with "there is a pool named … already".
- ZFS pools: a complete scrub that another system or a person began counts too, for encrypting a pool and for when the next one is due. Until now, ArkNAS only knew its own, and asked for another one.
- ZFS pools taken over from Unraid: ArkNAS reads from the drives whether a pool is a mirror or RAID-Z if the settings don't say it. Until now such a pool was shown without its protection, and encrypting it was refused.
- Messages about check-ins with TangE are translated into all languages.

## 1.2.0

- **TangE:** ArkNAS now works fully with [TangE](https://github.com/pingpongshow/TangE), a Tang server on a small ESP32 board. It checks in once a minute, so TangE notices when the server was away and refuses to unlock it until you approve. Add the server on TangE's page, then enter its address and heartbeat secret under Settings, Encryption keys. You get an alert when TangE waits for your approval or doesn't answer. There is a new guide, [Unlock with TangE](docs/tange.md).
- **Lock when TangE is silent:** off unless you choose a time from 10 minutes to 7 days. The server then restarts if TangE hasn't answered for that long, and its storage stays locked. It waits for changes of disks and pools, and for a parity check or rebuild unless you choose otherwise. On the command line: `arknas key lock`.
- Encryption keys: a Tang server can be set up on the page. The window asked for "an address that gives a file" and had no place for the fingerprint of a server with http://, so it only worked on the command line. It now asks the Tang server for its fingerprint, and you confirm it. A PIN alone, which was refused anyway, can't be sent any more.

## 1.1.1

- Management service: `arknas-manager` on the command line with a word it doesn't know, such as `help`, started the service a second time. That took the connection away from the first one, and when it ended, the pages didn't work until the service was started again. It now says what it is and ends. A second one is refused in any case, before it changes anything.

## 1.1.0

- Graphics cards for programs: a program of the list that can use one asks for it when it's installed: NVIDIA, AMD, Intel or none. The card that works in this server is chosen already. ArkNAS then takes the right image, and gives the container the card's devices, group and driver by itself.
- The same choice is on the program's page afterwards: for a container under "Hardware", for a group under "Values". Another card can be chosen there, and nothing of the former one is left behind. Updates of the list keep it.
- A container only gets the cards of the chosen maker. If an AMD or Intel card isn't there any more, the program goes on with the processor.
- What each program needs for a card is in the list of programs (`gpu.toml`), so new ones can be added without an update of ArkNAS. Programs that were installed before stay as they are until a card is chosen.

## 1.0.9

- Drives: SAS drives with sectors of 520 or 528 bytes, as from the disk shelves of storage systems, were not shown, because Linux can't read them. They are now listed under Main, "Drives that can't be read", and can be formatted anew to 512-byte sectors. That erases them and takes hours; the progress is shown, and the reason if a drive refuses. This has been tested with a simulated drive, not yet with a real one of this kind.
- Firmware comes from Debian's backports, as ZFS and the tools for virtual machines do. It adds the files that Realtek's 10 Gbit/s network chip RTL8127 and Intel's E810 network cards ask for, and newer ones for AMD and Intel graphics.

## 1.0.8

- Updates: the server read the two copies of the system on the boot stick every 15 seconds, to see whether an update had failed, and each read put a line in the log. It now reads them again only after it changed them, while a new version is still on trial, and otherwise once an hour.
- Log: while the internet is down, Tailscale writes many lines a minute about each attempt to reach its servers. These aren't kept in the log files any longer; its lines that a relay can't be reached, or works again, and its errors still are.
- System folder: when the array was started before any pool was made, the system folder was made on the array's first disk and stayed there, so its logs and histories kept that disk and parity awake. Unless an administrator chose it, it now moves to a pool by itself once there is one; what isn't ArkNAS's stays on the disk.
- Setup assistant: the step Storage asks on which pool ArkNAS keeps its own files.

## 1.0.7

- Files: tabs. Each tab keeps its own folder, also after the page is opened again.
- Files: a path can be typed into the path bar (Ctrl L or `/`, or double-click the path), with completion. A file's path opens its folder and chooses the file.
- Files: cut, copy and paste (Ctrl X, C, V), also between tabs. "Copy to …" and "Move to …" stay.
- Files: the last rename or move can be put back (Ctrl Z, or Undo in the work list), as long as nothing was done to the files since.
- Files: choose by a pattern, such as `*.mkv *.mp4`, or add to or take from what is chosen.
- Files: archives of other kinds. ZIP, 7z, RAR, tar and others can be looked into without unpacking, and unpacked whole or only what is chosen. ZIP, 7z and tar (plain, gz, xz, zstd) can be made. The unpacking program runs without rights; files stay inside the folder they are unpacked into. Archives with a password can't be unpacked.
- Files: find files that are there twice, also under other names, and remove the copies you choose.
- Files: search for text inside files, up to 64 MB each. A hit opens the file at its line.
- Files: thumbnails for WebP, BMP, TIFF and camera RAW photos, and frames of films. RAW and TIFF photos are shown large too. There are no thumbnails of PDFs: they would make the system 34 MB or more larger.
- Files: the text editor colours code (JSON, YAML, shell, Python, C-like languages, CSS, HTML, Markdown and more), shows line numbers, and replaces (Ctrl H).
- Files: jobs show their speed and time left, and the last 60 are kept, older ones under "Earlier".
- Files: a folder's About says who can reach it over SMB and NFS, with a link to the share's settings.

## 1.0.6

- System folder: a move takes only what ArkNAS keeps there. Anything else in the folder stays where it is.
- Mover: it leaves the share `system` alone; the server moves its own files itself.
- Docker: after a power cut, an app could stay stopped with "port is already allocated", because Docker kept the port of a container that had been running. Docker now starts once more by itself when that happens, before any container starts.
- Logs: the log of the last 5 runs is kept in the system folder, in `logs/runs.bin`, no longer on the boot stick. The runs the stick kept are taken along once. It's written at a shutdown while the pools are still open.
- Updates: once a new version is known to work, the update files of it and of older versions are deleted from the system folder.
- Languages: Chinese, Portuguese (Brazil), Japanese, Italian, Dutch and Polish.
- Hardware and Boot drive pages: two sentences that said little are gone.

## 1.0.5

- System folder: a new settings page shows where ArkNAS keeps what it makes and adds to itself, and what is in it. An administrator chooses the pool it's on; what is in it moves along. It's always the share `system`, which is never shared on the network. Libraries for Python are installed there anew.
- The dashboard's history and the drives' health history are kept in the system folder, no longer in a hidden folder `.arknas` on a pool. What earlier versions kept there is taken in at the first start.
- Logs: this server's log is kept in the system folder, now from the start on, instead of in a share. It's written every 15 minutes rather than every few seconds, to spare the drives, and "Write them now" writes what waits.
- Public addresses: the page opened with a fault on a server that had no public names yet.

## 1.0.4

- Backup of containers: each backup is now a plain copy, and files that haven't changed are shared with the backup before instead of written again. A backup takes only as long, as much room and as much wear as what changed, and containers are stopped for less time. The list shows how much each one wrote. Older backups can still be brought back.
- Backup of containers: a folder left out by its full path, such as `/mnt/docker/ollama/models`, was still copied when the container's folder sat on a pool's top folder. It's left out now.
- Backup jobs: the server's settings are written again only when they changed.
- Backups: a drive that was just made part of a pool is no longer offered as a backup drive for up to 20 seconds.
- User menu: "My account" is now "Account".

## 1.0.3

- Shares: "The server's own" is now "Server Folders", and a share's "enabled" stands out in green.
- Apps: "Removed before" is now "Uninstalled".
- Cooling: fan headers with nothing connected (0 RPM) are left out, unless a rule of yours is for one. The fan table shows RPM and who sets each fan; the power column is gone.

## 1.0.2

- Boot drives: the spare is kept up to date again after a restart. The drive guard makes it read-only at each start, and a save of the settings that came in the middle of a sync locked it again, so the sync couldn't write which copy starts ("write /dev/sda1: operation not permitted"). Now everything that writes another ArkNAS drive waits for the others, unlocks only the partitions it writes, and locks the drive again when the last one is done. A new boot drive or spare made under Tools, Boot drive is locked again after it was written, too.
- Boot drives: after an update or new boot options are confirmed, the spare gets them at once instead of at the next hourly comparison.
- Boot drives: no more false "Replace the stick soon". Read and write errors are now the kernel's "I/O error" lines for the drive since the start, not the drive's error counter, which USB sticks raise for commands they don't know.
- Boot drives: no more false "It wasn't closed in order". That flag is only a warning if `fsck.fat` also finds faults, and the faults are shown. When the spare is compared, the flag is taken away on both drives if nothing else is wrong. Linux keeps the flag once it's set, and a copy of a drive took it over.

## 1.0.1

Public addresses (Let's Encrypt), the home page's widgets for other programs, and turning the TV drivers back on haven't run against the real services or hardware yet.

- Signed in for longer: a sign-in now outlasts a restart of the server and closing the browser. Until now the sessions were only kept in memory, so every restart of the computer signed everybody out, and the cookie ended with the browser, which phones close often. The server keeps a hash of each session on the stick (when someone signs in or out, at most once an hour while it's used, and at shutdown), and the cookie lasts 30 days, the longest a sign-in can last. "Sign out after" (12 hours by default) still ends one that isn't used. Backups of the settings leave the sessions out.
- Settings, User settings: a new place for what holds for everybody who signs in: "Sign out after" (moved from Management access) and the minimum password length (moved from Users). People and adding them stay on Users.
- Shares: the folders of the containers are on a page of their own, Shares, Docker, reached by a link with their count. The server's own folders (`system` and those of the virtual machines) are listed apart under "The server's own"; your shares come first, sorted by name. Every share still opens and works as before.
- Files: folders can be pinned to the places on the left (kept in this browser), "Copy its path" copies a path, Keys (or `?`) lists the keyboard shortcuts, and going back up chooses the folder you came from.
- Readable sensor names: temperatures and fans have names such as "Motherboard", "Processor core 4", "Memory module 2", "Chipset" or "Wi-Fi card" instead of the kernel's, such as "acpitz 1" or "spd5118 1". Fan rules aren't affected.
- Cooling: the sensors of the motherboard are looked for by themselves, two minutes after the server starts on a motherboard where that wasn't done yet (a new server, or disks moved to another computer). "Find sensors" is still there to try again. The names of the sensors are also in German, Spanish and French.
- Phones: the buttons at the top (Search, Terminal, Files, System information, Log, Guides and Notifications) are back, in a row below the menu of pages.
- Main: the "Coming from Unraid?" link next to "Set up an array" is gone; Tools, Coming from Unraid, is the place for it.
- Docker, Log: the live log of a container or a group can now be paused, show only warnings and errors (which are also coloured), show times in your time zone, and wrap long lines. Lines that went to stderr are marked. `?marks=1` on the log routes marks them for programs too.
- Settings, Dynamic DNS: keeps names such as `home.duckdns.org` pointing at the home's public address, with DuckDNS, Cloudflare, No-IP, Dynu, deSEC or any dyndns2 provider. The address is looked at every 5 minutes from several services that have to agree, and only a change is passed on. Repeated failures make a notification, and the VPN page offers a working name as the home's address.
- Dashboard, History: the clock on the tiles Processor, System, Interface and each pool opens charts of the last hour, day, week, month or year: processor load, temperature and power (also graphics cards and the UPS), memory and ZFS cache, network in and out, and each pool's space, reading and writing. Measured each minute; kept for a day, as 5-minute averages for a month, and hourly for a year, on a pool (Settings, History), never on the stick.
- Main, a drive's "All about the drive": Health history. A reading a day while the drive is awake and one after each test, kept for years in a small CSV file per drive on the history's pool. It shows how replaced, pending, uncorrectable and transfer errors went, temperature, wear and spare blocks, and a verdict that flags worsening. Worn SSDs and those low on spare blocks are told as notifications.
- Main, Boot drives: every drive with ArkNAS, one row each (starts the server, spare, or another ArkNAS stick), with the versions in copies A and B, which one starts and whether it's confirmed, whether the spare is in step, the free room and read errors. "Bring up to date now" for the spare.
- Another system's boot stick, such as an old Unraid stick, can be erased and used: "Erase it and use it" under Unassigned drives, and on Tools, Boot drive it's offered as a spare. Typing its serial number confirms it; it stays read-only otherwise.
- Unassigned drives no longer show a drive as it was before it was erased or made a boot drive, and never list ArkNAS boot drives.
- Settings, Public addresses: names under Local names can be reached from the internet, with certificates from Let's Encrypt that renew themselves 30 days before they end. Proven over port 80, or with a DNS record at Cloudflare, DuckDNS or deSEC using the Dynamic DNS token. Per name: everybody, only those with an account here (sign-in in front), or only at home and over the VPN. While it's on, the server's own pages and other names answer only at home and over the VPN.
- Home page, widgets: optional boxes above the apps, chosen and put in order for each page (the administrator's and the one for everybody) under Settings, Home page or with Arrange: server status, storage, system load with the last hour, network, apps that need attention, notifications, backups, drive health, clock with weather from Open-Meteo, search, bookmarks, Pi-hole, now playing on Jellyfin or Plex, and downloads of qBittorrent, Transmission or SABnzbd. Small or wide, one column on phones. The page for everybody shows no addresses, keys or names of people, and only counts of troubles unless allowed. Keys of the programs are kept apart, readable only by the system, and never shown again.
- RTL-SDR sticks work in containers: the kernel's TV drivers for RTL2832 sticks (`dvb_usb_rtl28xxu`, `rtl2832_sdr`, `rtl2832`, `rtl2830`) are no longer loaded, so apps such as ultrafeeder, piaware, dump978, ACARS Hub, ShipFeeder, rtl_433, OpenWebRX+ and RTLSDR-Airband can claim the stick instead of failing with "usb_claim_interface error -6". For watching DVB-T with such a stick, Settings, System drivers, "Off as usual" loads them again.
- Files: copying or moving with "Copy …" or "Move …" closes its window again once it has begun. A leftover call from the removed "used last" folders stopped it with an error in the browser, although the copy had begun.

## 1.0.0

Moving an XFS pool to a new drive is new and hasn't run on real drives yet.

- Tools, Move to a new drive: move a pool to another drive, to replace an old one or to have more room. Its name and folder, such as `/mnt/docker`, stay, so containers, shares and settings are as before. Btrfs and ZFS pools replace the drive while they're used, as "Replace a drive …" does, and grow on a larger one. A pool on one XFS drive is copied while it's used (`pool move NAME --disk SERIAL`); then "Switch over …" stops what uses it for a few minutes, copies what changed from the old drive read-only, and opens the pool from the new one. If that fails, the pool opens again from the old drive, which is never changed. See Storage in the guides.
- Main, Array operation reads shorter: Spin up, Spin down, Restart and Switch off stand alone without a sentence that repeated their names, Move says "Starts the mover now.", and More has no note beside it.
- Main, Unassigned drives: without any, it only says that there are none.
- A guide for Local names: what they are, endings, the states in the list, and what connecting Pi-hole enters and removes there, with what to do when it doesn't connect. The Local names page links to it.
- Icons that are nearly black or white on a see-through ground, such as Ollama's or Open WebUI's, keep their size on a phone and show the picture. The plate behind them had a margin of 8 % of the whole row instead of the icon, so on a narrow screen it grew larger than the other icons and covered the picture, or left an empty space.
- The guides now also cover: the schedule of scrub and TRIM for pools, the Docker Backup page as it reads now, update checks that are kept and tried again, the space numbers of Images and volumes, older Windows drivers for VMs, the terminal staying connected, the home page as the admin sees it and Arrange, API keys for programs, Look for problems with "… is slower than it could be", and why Move between disks is for the array only.

## 0.3.7

Not for daily use yet. Tested in emulated PCs and on a real server (Intel with an Nvidia RTX 3080) that was moved from Unraid to ArkNAS.

- Backups of containers stop the containers that belong together before any of their folders is copied, and start them again together: databases and caches first, the apps once those run and are healthy. Together are those in one group on the Docker page, and an app with the database that its settings point at, by name or port. Until now an app could lose its database while its own folder was copied, and end.
- The file browser no longer says below a disk or pool that a share's files can be on several.
- The containers of a Compose group can get their page without changing the file: under Values, Web pages. That wins over a label in the file. Without either, a container that publishes exactly one TCP port that answers as a web page gets that one, which other containers that weren't made here get too.
- The home page as the admin sees it leaves out containers without a page of their own, such as databases, as it does for everybody else. Arrange still lists them, so one can be given a page there. Apps hidden from others look like the rest there too; only Arrange marks them.
- Docker, Backup reads simpler: "Schedule" with "Schedule backups", "Backup server config", and "Folders to backup or skip". Pools' care settings, under Schedules and Disk settings, read "Perform disk scrub", "Enable SSD TRIM" and "After".
- The space numbers on Docker's images and volumes page are shown at once: the server keeps what Docker added up last, adds it up again in the background after 2 minutes or after something was removed, and only once at a time. The list of volumes no longer makes Docker add up their sizes each time either.
- "Update available" on containers stays after a restart, and when a check gets no answer: the newest version found is kept on the boot stick with the time of the check. A check that gets no answer is tried again after 15 minutes, then later each time; the Docker page says that it failed. A check waits up to 3 minutes for the network, as names can't be found right after the server started.
- Windows drivers for VMs: "Get the newest …" works again; it failed with ""0.1.302" isn't a version", since the makers' version "0.1.302-1" was cut short. The disc is loaded with HTTPS only, also where the makers send it on to plain HTTP. "Older versions …" is a usual button now, and the list marks those that are here.
- With "may reach each other" on, the server reaches containers with an address of their own also after a restart: when its own address came by DHCP only after Docker had started, the way to them was never made. The ways are looked at each minute, and made again if the address changed or something removed them.
- The terminal in the browser stays connected while nothing is typed or shown: the server waited only 80 seconds for the browser to send something, and pongs didn't count. A terminal without a window now goes on for 2 hours instead of 10 minutes, and VM screens get pings, so that nothing in between ends a quiet connection.
- Adding a VM: the page begins with the systems, without the heading and note above them, and old Windows versions no longer say "It gets no more repairs." there; the warning about them stays in the form.
- Virtual machines show the logos of Ubuntu, Debian, Fedora, Arch Linux, openSUSE, Red Hat, Home Assistant and FreeBSD, from Simple Icons (CC0), in the colours of the signs before; Windows gets a plain window of four panes. Others keep the drawn signs. The pages' NOTICE.txt says where the logos come from.
- Apps: descriptions on the cards of the list and of what is installed show up to 3 lines, with the whole text as a tooltip and on the app's own page, so that longer ones keep the cards even.
- A list of apps can say which of its programs come first, among "Good to begin with" and in each kind, with a file `featured.toml` beside `apps`; see Apps in the docs. Within a kind, those to begin with come next, then the rest by title. Older versions ignore the file.
- An update could fail with only "mkfs.fat 4.2": the page asks for the state of the two copies on the stick every few seconds, and a check that was stopped half-way left its copy mounted, so the other copy couldn't be prepared. A check now finishes and unmounts first, and copies left mounted are unmounted before a copy is read or prepared.

## 0.3.6

Not for daily use yet. Tested in emulated PCs and on a real server (Intel with an Nvidia RTX 3080) that was moved from Unraid to ArkNAS.

- The stick writer for Macs no longer stops at the end with "inappropriate ioctl for device": macOS refuses a full flush on a whole raw drive, so a plain one is used, and the stick is read back as before.
- A pool that is only found on the drives, such as a ZFS pool without Unraid's config folder, can be used: "Use this pool …" on Main, or `pool import NAME`. It is never upgraded; LUKS-encrypted ones are refused.
- "App files" under Docker, Settings can be a pool's top folder, such as `/mnt/docker`, so each new app gets `/mnt/docker/NAME`. The pool must be known and open when it is chosen.
- The folder `system` for drivers and Python's libraries is found by a fixed rule: one that is there already, else the pool with Docker's files, else the first pool, else the first array disk. It's addressed on its pool, not through `/mnt/user`, belongs to root (0755), has a `README.txt`, and the share `system` is never shared on the network or renamed. The Nvidia page shows where the driver is kept.
- The Docker page has "Check for updates" with the time of the last check, and "Update all (N)" with a count above the list. Updating all goes on past a failure, shows its progress, and names those that failed.
- A container's failed change is no longer shown once it was started again after it, from the menu, by Docker itself, or with Docker.
- Containers' icons on the server itself, at a port that the container publishes, are loaded now, as many self-made and Unraid containers have them. "Change the icon" says why the icon of the description isn't used, such as an SVG at an address, which has to be uploaded.
- The storage state reads like the buttons: "Array started" or "Array stopped", and without an array "Pools started", "Pools stopped", "Starting …" or "Stopping …". Without an array, Start is no longer offered when there's nothing to start; it only led to "there is no array yet".
- "Slower than it could be" for PCI Express cards only judges the link into the slot, compares it with what the drives and network ports behind it could use, and only tells when that limits them. Links inside a card, such as behind the switch of a 16-port controller, controllers without drives and empty ports aren't told about any more. A slot with fewer lanes says so instead of suggesting to reseat the card; the device page shows how it runs.
- Backups of containers take their folders from Docker's App files, also when that is a pool's top folder such as `/mnt/docker`; until now only the share appdata counted. A share chosen on purpose stays. The page says where they're taken from, and shows each folder's size, counted in the background.
- The file browser no longer lists the folders used last, beside the places and in "Copy or move"; what the browser had kept of them is deleted.

## 0.3.5

Not for daily use yet. Tested in emulated PCs and on two real computers.

- Reading a large list of apps no longer leaves the manager about 100 MB larger: the file is read as it comes instead of whole, and the memory is given back afterwards.
- Apps from a list no longer get their empty optional values as `NAME=`: such a value isn't passed at all, as some programs, such as Vaultwarden with an empty DOMAIN, refuse to start with it. The same goes for groups from a list: their containers don't get values that are empty because the group's env leaves them empty. A list marks the few where empty means something, such as no password, with `empty = true`, or `NAME="" # empty` in a group's env. Containers and groups made by hand pass everything as before.
- While Nvidia's driver is installed, the free driver nouveau is no longer loaded at the start, where it took the card before Nvidia's driver could. Removing the driver lets nouveau load again after a restart. The driver's page says if nouveau still has a card.
- A container whose port 53 ArkNAS tied to the server's address, such as Pi-hole, is made again with the new address when the server's address changes: after a move to another computer, a new address from the router, or another network card. Before, it couldn't start. An address set in the container's own options stays as it is.
- A container that needs an Nvidia card no longer starts again and again on a server without one. Its page says so, one warning lists all such containers, and it starts as soon as there is a card again or the card is removed from its settings.
- On a computer without a serial port, the login prompt for the serial console no longer fails and starts again every 10 seconds. It's only started where the port has a chip behind it; kernel messages still go to the serial console.
- Fewer notices: only trouble with the server or its drives, storage that is nearly full, and a new ArkNAS. An ordinary start, a parity check without errors, finished container updates and backups, an undone network or port change, and port 53 moving are only in the log. Updates for containers and plugins and unconfirmed terms are only on the page Problems. A report with nothing to see goes only to the ways that take reports. Such notices from before are dropped after the update.
- Compose projects that ran with Docker Compose itself on Unraid, not with Compose Manager, are taken over as groups with the same name, from the file that Docker names. A file on a pool stays where it is and ArkNAS keeps a copy, so paths such as ./data, networks and named volumes stay the same. Images that were made there are used as they are, without loading or making them anew, and groups and containers whose image exists only on the server don't update by themselves; updating one by hand says that its image can't be downloaded. A container of such a project whose file isn't known is made from its Unraid template, if it has one.
- Trial mode: virtual machines can be taken over, started, stopped, paused and used, also with devices passed through. Changing, copying or removing them, their disks and their snapshots stays blocked, and "Back to Unraid" shuts them down first. Their firmware settings are ArkNAS's own copy.
- Trial mode: ZFS snapshots can be made by hand and by plans. ArkNAS marks its own with the property arknas:made; only those can be removed, held or gone back to, so snapshots of Unraid's own schedule stay. New datasets can be made, as for shares, but encrypting, changing, renaming or removing datasets is blocked in trial mode.

## 0.3.4

Not for daily use yet. Tested in emulated PCs and on one real computer.

- Starting files of apps from lists can be made executable or readable only by their owner.
- Apps from lists can run setup steps once in their container after it first starts, shown while they're installed, and say what is left to do in their console.
- Apps from lists can have keys made for them when they're installed: RSA and EC keys (PEM and JWKS), self-signed certificates, VAPID and WireGuard keys, and bcrypt, Argon2id and SHA-512 crypt hashes of their passwords.
- An app from a list can have an address of its own at home, checked to be free before it's installed.
- Apps from lists that need a sign-in or setup at a command line before they run get a button that runs it once in a console.
- Setup steps of apps from lists can wait until the app answers, and show what they print, such as a token, to the person.
- Apps has a Refresh button on Discover, each kind and Installed, also on phones, which fetches the lists again and says how many apps came. It was "Look for news" on Sources only.
- Lists of apps may be up to 128 MB as downloaded or brought as a file, with up to 40,000 files; ArkNAS's own had grown past the old 32 MB. Bringing a list as a file took only 1 MB before.
- Display has 14 more themes (Ocean, Forest, Slate, Sand, Violet and Rose, light and dark, plus Night and Paper), and Holiday themes: switched on, the theme follows holidays and seasons by the date, each in a light and a dark version.
- Holiday themes draw faint shapes of the holiday or season behind the pages and the default Home page (Backgrounds, on with them). None with reduced motion, more contrast, printing or `?theme=default`.
- Apps in a list that use fields a version doesn't know show as "needs a newer ArkNAS", counted apart from entries that can't be read, on Sources and after Refresh. An app may name the lowest version it needs with `arknas = "0.3.5"`.
- Apps from lists can have ports only at 127.0.0.1, PKCS #12 certificates, NaCl keys and PBKDF2 hashes made for them, and show the passwords made up for them after they're installed and on their page.
- Keys made for apps also come as one public JWK, and with base64 padding for programs that need it.

## 0.3.3

Not for daily use yet. Tested in emulated PCs and on one real computer.

- Fewer writes to the stick: the lists of apps are no longer part of the settings. They are kept in memory, start from the copy on the stick, and are fetched again as before. A list uploaded by hand is gone after a restart. Going back to an older version still works.
- A save that would write the same settings again is left out.
- Apps from lists can bring starting files and folder owners, run as a set user, and have rows of ports. Made-up passwords come in set forms (hex, digits, base64 and others), and one can be used in several places.
- When installing a group, asked passwords are hidden as they're typed, and some values may stay empty. Groups without a web page are allowed.
- Fixed: the storage service could stop when a drive of a ZFS pool went away while it was being read.

## 0.3.2

Not for daily use yet. Tested in emulated PCs and on one real computer.

- Fewer writes to the stick: settings changed by Docker and notices are saved after 15 seconds of quiet, at most 2 minutes later, and at once on shutdown. Before, each container change saved all settings.
- Docker keeps the newest 200 records of removed apps.
- `nvidia-smi` works at the command line when the Nvidia driver plugin is installed.
- Fixed: after NFS was turned off, a helper program kept running at full speed and flooded the log.

## 0.3.1

Not for daily use yet. Tested in emulated PCs and on one real computer.

- When coming from Unraid, a UPS at USB or in the network is taken over with its limits for shutting down. Sharing it with other computers starts off.
- The connection sign at the bottom is a green or red dot.
- "Stop timeout (seconds)" for Docker, and "App files" on the Apps page as in Docker's settings.
- Shorter pages: the notes under the CPU pinning table and an NFS line that said nothing are gone.

## 0.3.0

Not for daily use yet. Tested in emulated PCs and on one real computer.

- Settings carry a format number. While the other copy on the stick is older, settings are saved in a form it reads, so going back always works, and changes made there are kept when updating again.
- A UPS at a serial port isn't supported any more; use USB or the network. A server set up with one starts without a UPS and says so in its log. When coming from Unraid, a serial UPS isn't taken over.
- Shorter pages: help texts that said the obvious are gone from the settings, Tools, Plugins, Docker backup, VPN, firewall, power, SMB, NFS, logs, display, notifications, console and Nvidia pages.
- Clearer names, for example SMB and NFS columns on Shares (enabled or disabled), Server's Network Name, Server Addresses, Static routes, Internet Connection, Access to this server, Allow VPN access to this server, Another Server, Power switch, Graceful shutdown, Global theme, Schedule and Docker Backup folder.
- The Installed list of Plugins shows names only. Menus open above the page instead of being cut off. The save bar names what isn't saved in the chosen language.
- The keyboard example on the Console page is gone; the layouts stay.
- Fixed: the word "Format" was translated as a verb; "key" on a keyboard was translated as a lock's key.
- The guides were checked against every page, and now cover all of Tools. A guide on going back between versions.
- A new test runs the server's own VPN and Tailscale together.

## 0.2.0

Not for daily use yet. It's tested in emulated PCs, and on a first real computer: an Intel PC with an Nvidia RTX 3080 and a USB SSD.

**New**

- Apps and plugins come from lists on GitHub instead of being in the system: ArkNAS's own at https://github.com/pingpongshow/arknas-apps, and any others the owner adds under Apps, Sources. Lists are fetched once a day and kept for times without the internet; a file can be brought by hand.
- A first plugin in the list: Site watch.
- 18 more programs in the list, among them Grafana, Gitea, Vaultwarden, AdGuard Home, PhotoPrism, Navidrome, Stirling PDF and Audiobookshelf. A guide says how to add one: Tools, Guides, Adding a program or a plugin.
- Programs keep their standard ports. If one is taken, by another container or by the server, the install page and the container's form say by whom and propose a free port, and nothing is made until it is changed. The server refuses such a container or Compose group too.
- The page of a container has all settings: access of each folder, values to choose from, host name, the user it runs as, shared memory, name servers, processor cores to click on, several networks, and everything about Tailscale.
- Templates: any container can be saved as one, without its secrets, and used on another server. XML templates of the community can be read too.
- The home page has a look of its own: ten ready-made ones, your own colours or picture, size and form of the icons, and a clock.
- Plugins are installed from a list: Nvidia's driver, tools for Intel and AMD graphics, and Tailscale. Only what is installed has a page.
- Programs from the list bring their own icon, and any container can get one.
- German, Spanish and French for all pages, and for nearly everything that the server says there or sends by email. The translations were made by a computer: corrections are welcome.
- A button to browse the plugins that can be installed.
- Guides for first steps, trying without risk, storage, virtual machines, accounts and security, updates, every settings page, apps and templates, and plugins. On GitHub they come with pictures.

**Changed**

- Somebody who guesses passwords can no longer keep the owner out.
- Looking for newer versions of Python libraries works with the real pip.
- The pages start with http://, unencrypted. https:// is one switch under Settings, Management access, and a change there has to be confirmed at the new address within two minutes. An empty file `setup/https.txt` on the stick gives https:// from the first start.
- Only strong encryption for the pages when https:// is on.
- The services no longer keep connections to each other open. After some days, the server could have stopped answering.
- The page "Who did what" is gone. Who signed in, or tried to, is in the log viewer.
- A new server no longer asks for a code from its screen. Whoever opens its pages first chooses the administrator, so do that soon after the first start.
- The minimum password length for the pages is a setting under Users, 8 characters by default (was 10).
- Shorter, plainer texts on the pages, for people who know their way around a computer.

**Fixed on real hardware**

- An update on trial checked the pages at https:// although they were at http://, so it restarted the server after five minutes, and the old version came back.
- With pools but no array, folders without settings of their own, such as the one for packages, said "no space left". Their files now go to the first pool.
- Nvidia cards stayed at full power when idle (about 100 W). The driver now keeps them in its power-saving mode (about 10 W).
- Fans and voltages of many MSI motherboards are shown. Their chip is only read, so the motherboard keeps control of their speed, and the page says so.
- USB cases with an NVMe drive inside report its health, and SSDs in USB cases are no longer taken for hard disks.
- Samba's log file had no folder, and forwarding windows over SSH is off.
- An emptied array can be left empty: "config new" with no disks keeps the old layout to bring back.
- At the start, containers that use the Nvidia card could start before its driver was loaded, and failed. They now wait for it.

## 0.1.0

The first version that could be started: array, pools, shares, containers, virtual machines, backups, VPN, updates that undo themselves, and moving from Unraid.
