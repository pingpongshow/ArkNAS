# The settings, page by page

![Settings](images/settings.webp)

Most of this is under Settings; the pages under Tools are at the end. Can't find something? Press the magnifying glass at the top and type a word. The search also knows other names for things.

You don't have to change any of this to begin. The usual values are good for most homes.

## System settings

| Page | What it's for |
|---|---|
| Server | Its name, the description below it, and the Server's Network Name |
| Date and time | Time zone, and the servers that set the clock |
| Management access | HTTPS or HTTP, ports and certificate of these pages, the terminal in the browser, SSH and API keys |
| User settings | For everybody who signs in: Sign out after (time without use, 12 hours by default) and the minimum password length |
| Network | Connections: cards, several cards as one, VLANs, addresses, wireless. DNS and Routes: name servers and static routes. Internet Connection: a proxy. A change is undone by itself if you can't reach the server afterwards |
| Disk settings | Starting the array, when disks sleep, health, limits for heat and space, parity checks, pools, the mover, memory for ZFS |
| Share settings | Which disks shares may use, and what a new share begins with |
| Docker | Where its files are, limits, networks, updates, Compose |
| Virtual machines | Their folders, what happens at shutdown, drivers for Windows |
| Schedules | All that runs by itself, in one list, with the next 24 hours |
| History | How much of the dashboard's history was written, and "Delete the history …" |
| System folder | Where ArkNAS keeps what it makes and adds to itself: drivers, the history, the drives' health, and the logs. Choose the pool it's on, also in the setup assistant; what ArkNAS keeps in it moves along. Without a choice, one on an array disk moves to a pool by itself once there is one |
| Boot options | Own options for the kernel, and the start menu |
| CPU pinning | Which container or machine may use which part of the processor |
| Power | Processor speed, the power switch, graceful shutdown (seconds for services to stop), and sleep with Enable WOL (Wake-on-LAN). The server never sleeps by itself |
| UPS | A battery connected by USB, or through another computer that runs NUT or apcupsd, and when the server switches off |
| Temperatures and fans | Sensors, and a curve for each fan |
| Fine tuning | How much is kept in memory before it's written, and memory for connections |
| Encryption keys | How encrypted disks are opened besides the passphrase: a USB stick, a Tang server, or either with a PIN. A small ESP32 board can be the Tang server, and "Lock …" sets after which time without an answer from it the storage is locked (never, unless you choose one). See [Unlock with TangE](tange.md) |
| Python | Sets of libraries for your own scripts |

## Network services

| Page | What it's for |
|---|---|
| SMB (Windows and Mac) | Shares for Windows, Mac and phones, Time Machine, a company's domain |
| NFS (Linux) | Shares for Linux and for other servers |
| Logs | Keep the log and that of the last 5 runs in the system folder, send it to another computer, or receive those of others |
| Local names | Names such as `media.local` for programs, with Pi-hole or by themselves. See [Local names](local-names.md) |
| Public addresses | Names under Local names that are reached from the internet, with certificates from Let's Encrypt that renew themselves, and who may use each. See [Reach your server from away](away.md) |
| Dynamic DNS | Names on the internet, such as `home.duckdns.org`, that follow your home's public address. See [Reach your server from away](away.md) |
| Firewall | Access to this server: only your home network and the VPN (usual), every computer that gets through the router, or no firewall. More open ports, and what is let through |
| VPN | WireGuard: My devices, Another Server, and Through a provider |
| Tailscale | Once its plugin is installed: devices, containers, Tailnet Lock, and what this server offers |

## User preferences

| Page | What it's for |
|---|---|
| Account | Password, second factor, picture, and where you are signed in |
| Theme | Themes, light or dark, language, Format (numbers and dates), and what is shown. Each person has their own. Administrators can make it the Global theme |
| Notifications | What is told, where to, Schedule and quiet hours, pop-ups |
| Console | Keyboard and screen of the server itself, commands, and terminals in the browser |
| Home page | The page for everybody at home, and its theme. Widgets for each page: server status, storage, load, network, apps, notifications, backups, drive health, clock and weather, search, bookmarks, Pi-hole, now playing, downloads |

Theme has Holiday themes: when they're on, the theme follows the date, with New Year, Valentine's Day, St Patrick's Day, Easter, Halloween, Thanksgiving (US) and the winter holidays, and the seasons in between (northern or southern hemisphere). Each can be left out. With Backgrounds, faint shapes of the holiday or season are behind the pages, and behind the Home page when it has no background of its own. Light or dark stays as chosen, and `?theme=default` still shows the standard look.

Users have a tab of their own at the top; Theme can move it into Settings. The minimum password length is under System settings, User settings. Installed plugins with settings appear in a fourth group, Installed plugins.

## Tools

| Page | What it's for |
|---|---|
| Update OS | New versions, going back, and installing from a file |
| Look for problems | Checks the server and says what to do. Changes nothing |
| Hardware | Processor, memory, board, drives, network cards, USB, GPU and sensors |
| System devices | PCI and USB devices by IOMMU group; reserve them for virtual machines (VFIO) |
| System drivers | Kernel modules, their options, and "Don't load it". The TV drivers for RTL2832 sticks are off as usual, for radio apps; they can be loaded again |
| Processes | What runs, and what uses the processor and memory |
| Log viewer | The system log, by kind: kernel and drives, network, Docker, containers, machines, errors |
| Notices | All notifications, the open ones and the archive |
| Scripts | Your own scripts, when they run, and their last runs |
| GPU | Load of graphics cards and which programs use them. Opened from Hardware or Processes |
| Files | Browse shares, disks and pools, in tabs. Copy, move, cut and paste, rename, remove, owner and rights, upload. The last rename or move can be put back. Archives: ZIP, 7z, RAR, tar and others can be looked into and unpacked whole or in part; ZIP, 7z and tar (plain, gz, xz, zstd) can be made. Choose by a pattern such as `*.mkv`, find files that are there twice, and search for text inside files. A path can be typed into the path bar (Ctrl L or `/`), with completion. Thumbnails for pictures (also WebP, TIFF and camera RAW) and films; there are none for PDFs, which would make the system much larger. PDFs open in a new tab, and text files can be edited, with colours for code, line numbers, find and replace. Jobs show their speed and the time left. A folder's About says who can reach it over SMB and NFS. Folders can be pinned to the places on the left (in this browser only), "Copy its path" copies a path, and Keys (or `?`) lists the keyboard shortcuts. Going back up, the folder you came from is chosen |
| ZFS | Datasets and snapshots, schedules, and the list of datasets that are Hidden |
| Drive bays | Draw the bays of your case, put each drive in its place, and let a drive blink |
| Move between disks | Empty an array disk, or gather a folder on one disk. Shows what would be moved first |
| Move to a new drive | Move a pool to another drive, to replace an old one or to have more room. Its name and folder stay |
| Changes to storage | Every change to the array and pools, step by step |
| Setup assistant | Name, network, storage, shares, notifications and Docker for a new server, one after the other |
| Coming from Unraid | Take over an Unraid server, trial mode, and the way back |
| Boot drive | A spare stick that is kept the same, or an internal drive to start from |
| Language | The language for you and for the whole server, and how much is translated |
| Config | Download and restore the settings, copies made by the server, reset and erase |
| Guides | These guides |
| About and credits | Version, licences, and details for a bug report |
| Terms and warnings | Licence, warranty and data loss |

## Good to know

- **Less power:** let hard disks sleep after 30 minutes under Disk settings, and keep programs on an SSD pool, so they don't wake them.
- **Own ports:** if a program wants port 80 or 443, move the server's own pages under Management access first.
- **Locked out?** The guide "When something goes wrong" has the way back in. It needs only a screen and a keyboard.
- **Undo:** under Tools, Config, you can go back to earlier settings.
