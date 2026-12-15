# ArkNAS

A free, open-source operating system for home servers. It starts from a USB stick, runs from memory, and has an array of disks of different sizes with parity, pools, shares, containers and virtual machines. Do you come from Unraid? It uses your drives **in place, without reformatting them**, and you can shut down, swap sticks and be back.

**It isn't ready for use.** Everything below is built and tested in emulated PCs. It has never run on a real computer, and nobody outside the project has reviewed it. Don't trust it with files that you can't lose.

No paid version, licence key, trial or limit on drives.

![The dashboard](docs/images/dashboard.webp)

| | |
|---|---|
| ![Disks and pools](docs/images/main.webp) | ![Containers](docs/images/docker.webp) |
| ![The settings of a container](docs/images/container.webp) | ![Programs to install](docs/images/apps.webp) |
| ![The home page for everybody in the house](docs/images/home.webp) | ![The look of the home page](docs/images/home-settings.webp) |
| ![Plugins](docs/images/plugins.webp) | ![Virtual machines](docs/images/vms.webp) |

More pictures are in [docs/images](docs/images). They show an emulated PC with invented names and files.

## What it does

| Area | Contents |
|---|---|
| Array | Data disks with XFS, Btrfs or ZFS, up to two parity disks, encryption, checks, rebuilding. The array driver is [NonRAID](https://github.com/qvr/nonraid) |
| Pools | Btrfs, ZFS and XFS, with snapshots, copies to other servers, replacing and adding drives |
| Shares | Spread over array and pools, mover, Windows and Mac shares, Time Machine, NFS, domain accounts |
| Containers | A list of programs to install, templates, Compose, updates, networks of their own, graphics cards |
| Virtual machines | Templates, snapshots, hibernating, passing devices on, a screen in the browser |
| Backups | Files, containers, machines and the stick, to drives, other servers and clouds |
| Care | Health of drives, temperatures, fans, power, UPS, notices, logs, updates that undo themselves if they fail |
| Plugins | Drivers for Nvidia, tools for Intel and AMD graphics, Tailscale. Only what you install is there |
| Home page | The programs of your house on one page, with a look of your own |
| Access | Accounts with roles, second factor, WireGuard, Tailscale, firewall |
| Moving | Reads the settings of an Unraid stick and takes over array, pools, shares, accounts, containers and machines |

## Guides

| Begin | Use | When something is up |
|---|---|---|
| [Install](docs/install.md) | [Apps and templates](docs/apps.md) | [When something goes wrong](docs/trouble.md) |
| [Try it without risk](docs/trial.md) | [Every settings page](docs/all-settings.md) | [Keep and move the settings](docs/settings.md) |
| [First steps](docs/first-steps.md) | [Plugins](docs/plugins.md) | [Back up your files](docs/backups.md) |
| [Move from Unraid](docs/from-unraid.md) | [Reach it from away](docs/away.md) | [Go back to Unraid](docs/back-to-unraid.md) |

They're in the system too, under Tools, Guides. For developers: [write a plugin](docs/write-a-plugin.md), [add a program to the list](docs/add-an-app.md).

**What it can't take over:** disks with ReiserFS, because Linux no longer has it. Convert them in Unraid first.

Not affiliated with or endorsed by Lime Technology, the makers of Unraid.

## What's here

| Folder | Contents |
|---|---|
| `cmd`, `internal` | The programs of the system, in Go. [os/README.md](os/README.md) says which does what |
| `web` | The pages, in TypeScript with Preact, and what builds them |
| `os` | Builds the system image, its kernel and the optional packages |
| `docs` | Guides |
| `test` | Tests with generated arrays and with emulated PCs |
| `stick` | The inspector's own USB stick |
| `cmd/privacycheck` | Stops a push or release that contains private details |

## The array inspector

A small program of its own that checks whether an Unraid server could move. **It only reads.** It finds each drive, tests that the parity disks agree with the data disks, and lists what it doesn't know.

Each run writes two reports. `report-to-share` has names and serial numbers removed. `report-private` keeps them, so you can recognise your own drives. Share only the first.

## Build and test

You need Go 1.25 or later and Docker. No spare disks are needed.

```
go test ./...      # quick tests
go run ./web/build # the pages
test/run.sh        # builds test arrays and tests the inspector against them
test/stick.sh      # starts the inspector's stick in an emulated PC
```

How to build the whole system and test it in an emulated PC is in [os/README.md](os/README.md).

## Licence

AGPL-3.0-or-later. See [LICENSE](LICENSE) and [CONTRIBUTING.md](CONTRIBUTING.md). The kernel, ZFS, Debian's packages and other programs in the image keep their own licences. The page "About and credits" lists them.
