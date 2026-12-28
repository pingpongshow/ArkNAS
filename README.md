# ArkNAS

A free, open-source operating system for home servers. It boots from a USB stick, runs from memory, and gives you an array of mixed-size disks with parity, fast pools, shares, containers and virtual machines, all managed from a browser.

Coming from Unraid? ArkNAS uses your drives **in place, without reformatting**. Try it in trial mode, and if you change your mind, swap the stick back.

No paid tiers, licence keys or drive limits.

> **Not ready for production.** ArkNAS is tested in emulated PCs and runs on a first real server, but nobody outside the project has reviewed it yet. Don't trust it with files you can't lose.

![The dashboard](docs/images/dashboard.webp)

## Highlights

- **Array with parity:** data disks of any size with XFS, Btrfs or ZFS, one or two parity disks, encryption, rebuilds, and disks that sleep when idle. Each disk keeps whole files, so even past what parity covers, the other disks stay readable.
- **Pools:** Btrfs and ZFS mirrors and RAIDZ for SSDs, with snapshots, scrubs and replication to other servers.
- **Shares and mover:** one folder across the array and pools, with Windows/Mac (SMB, Time Machine), NFS and domain accounts. The mover sends files from fast pools to the array overnight.
- **Apps:** install programs from curated lists, or any Docker image, template or Compose file. Ports, folders and GPUs are set in one form.
- **Virtual machines:** KVM with a screen in the browser, snapshots, templates, TPM and Secure Boot for Windows 11, and passthrough of GPUs and USB devices.
- **Backups:** versioned, encrypted backups to USB drives, other servers and clouds, with ransomware protection.
- **Safe updates:** two system copies on the stick. A new version runs on trial and rolls back by itself if it fails, and settings move between versions in both directions.
- **A home page for the household:** your apps on one page, with themes, for everyone at home.
- **Security:** roles, second factor, HTTPS, SSH keys, API keys, firewall, WireGuard and Tailscale. Encrypted storage opens with a passphrase, a USB stick or a Tang server, such as [TangE](https://github.com/pingpongshow/TangE) on a small ESP32 board. Updates, plugins and kernel modules are signed.
- **Moving from Unraid:** reads the Unraid stick and takes over array, pools, shares, users, containers, VMs, VPN and backup jobs, without copying or formatting.

| | |
|---|---|
| ![Disks and pools](docs/images/main.webp) | ![Shares](docs/images/shares.webp) |
| ![Containers](docs/images/docker.webp) | ![The settings of a container](docs/images/container.webp) |
| ![Apps to install](docs/images/apps.webp) | ![Virtual machines](docs/images/vms.webp) |
| ![Backups](docs/images/backup.webp) | ![ZFS datasets and snapshots](docs/images/zfs.webp) |
| ![The home page](docs/images/home.webp) | ![Coming from Unraid](docs/images/takeover.webp) |

<p align="center"><img src="docs/images/phone-dashboard.webp" width="260" alt="The dashboard on a phone"> &nbsp; <img src="docs/images/phone-home.webp" width="260" alt="The home page on a phone"></p>

The pictures show a demo server with invented names and files. More are in the [documentation](docs/README.md).

## Documentation

| Get started | Use it | When something is up |
|---|---|---|
| [Install](docs/install.md) | [Storage](docs/storage.md) | [When something goes wrong](docs/trouble.md) |
| [Try it without risk](docs/trial.md) | [Apps and templates](docs/apps.md) | [Keep and move the settings](docs/settings.md) |
| [First steps](docs/first-steps.md) | [Virtual machines](docs/vms.md) | [Updates](docs/updates.md) |
| [Move from Unraid](docs/from-unraid.md) | [Back up your files](docs/backups.md) | [Accounts and security](docs/security.md) |
| [Go back to Unraid](docs/back-to-unraid.md) | [Reach it from away](docs/away.md) | [Every settings page](docs/all-settings.md) |
| [Network](docs/network.md) | [Plugins](docs/plugins.md) | [Unlock encrypted storage with TangE](docs/tange.md) |
| [Connect to your shares](docs/network-shares.md) | [Files](docs/files.md) | [UPS](docs/ups.md) |
| [Notifications](docs/notifications.md) | [Scripts and schedules](docs/scripts.md) | [The command line](docs/command-line.md) |

The guides are also built into the system, under Tools, Guides. For developers: [write a plugin](docs/write-a-plugin.md), [add a program to the list](docs/add-an-app.md).

## What you need

- A 64-bit x86 PC with 4 GB of memory (8 GB or more with containers and VMs).
- A USB stick of 8 GB or more.
- Secure Boot turned off in the firmware, as with Unraid.

**What can't be taken over from Unraid:** disks with ReiserFS, because Linux no longer supports it. Convert them in Unraid first.

## The array inspector

A small, read-only program that checks whether an Unraid server can move. It finds each drive, tests that parity agrees with the data disks, and lists anything it doesn't recognise. It writes two reports: `report-to-share`, with names and serial numbers removed, and `report-private` for you.

## What's in this repository

| Folder | Contents |
|---|---|
| `cmd`, `internal` | The system's programs, in Go. [os/README.md](os/README.md) says which does what |
| `web` | The web interface, in TypeScript with Preact, and its build |
| `os` | Builds the system image, its kernel and the optional packages |
| `docs` | Guides and pictures |
| `test` | Tests with generated arrays and emulated PCs |
| `stick` | The inspector's own USB stick |
| `cmd/privacycheck` | Looks for private details in files, when run by hand |

## Build and test

You need Go 1.27 or later and Docker. No spare disks needed.

```
go test ./...      # unit tests
go run ./web/build # the web interface
test/run.sh        # builds test arrays and tests the inspector against them
test/stick.sh      # starts the inspector's stick in an emulated PC
```

Building the whole system image and testing it in an emulated PC is described in [os/README.md](os/README.md).

## Licence

AGPL-3.0-or-later. See [LICENSE](LICENSE) and [CONTRIBUTING.md](CONTRIBUTING.md). To report a security hole, see [SECURITY.md](SECURITY.md). The kernel, ZFS, Debian packages and other programs in the image keep their own licences; the page "About and credits" lists them. The array driver is [NonRAID](https://github.com/qvr/nonraid), and shares use [mergerfs](https://github.com/trapexit/mergerfs).

Not affiliated with or endorsed by Lime Technology, the makers of Unraid.
