# The ArkNAS system image

Builds a Debian 13 system with our own Linux 6.18, the NonRAID array driver and ZFS, on a USB stick that starts PCs in BIOS and UEFI mode. The whole system runs from memory. **It isn't ready for real servers.** It's tested in emulated PCs and runs on a first real server, but nobody outside the project has reviewed it yet.

## Build

You need Docker, Go 1.27 and about 60 GB of disk space.

```
os/kernel/build.sh     # kernel, NonRAID and ZFS (30 minutes or more)
os/mergerfs/build.sh   # what shows the shares, with our two changes
os/image/build.sh      # out/os/arknas/arknas-stick.img and the update file
```

Exact versions are in `versions.env`. Debian packages come from a dated archive, so a later build uses the same ones. Set `ZFS=0` for an image without ZFS.

The first build makes development signing keys in `private/keys`. Never publish them.

## How it works

| Part | File |
|---|---|
| Boot menu, with three tries for a new version | `image/grub.cfg` |
| First program: finds the stick, locks every other drive, checks the system's signature, loads it into memory | `image/initramfs/init` |
| Drive locking, settings, updates, health check | `cmd/arknas-system` |
| Settings areas that survive a power cut | `internal/settings`, `internal/stick` |
| Storage daemon, the only program that talks to the array driver | `cmd/arknas-storage`, `internal/array` |
| Its interface for other programs, described at `/api/v1/openapi.json` | `internal/api` |
| Command line; `arknas help` lists everything | `cmd/arknas`, `internal/cli` |
| Signed updates | `internal/bundle`, `cmd/arknas-release` |

Every drive except the stick is read-only from the moment it appears, including drives plugged in later. Only the storage daemon releases drives, and only those of an array that it starts.

There is no default password. To get in with SSH, put your public key in a file named `authorized_keys` in the stick's `setup` folder, or switch SSH on under Settings, Management access. That page also sets its port, its keys and whether a password may be used. Each such file on the stick counts once: a key that you remove on the page stays removed until the file changes.

## Test

Each test starts the image in an emulated PC. No real drives are used.

```
test/os/run.sh           # every check whose subject changed since it last passed
test/os/run.sh drives    # locked drives, hot-plugging, pulling the stick out
```

`storage` uses the finished system as an owner would, pulls the stick out, and interrupts it at random moments. The others are `power-replay`, `power-plug`, `update-bios`, `update-uefi`, `arrays` (NonRAID's own tests) and `zfs` (OpenZFS's own tests). **A check that has passed is skipped** until a file it covers changes. Passes are recorded in `test/os/passed.txt`.

The update and power tests need a good update and one that fails on purpose:

```
NAME=good VERSION=0.2.1 BUILD=1796950000 os/image/build.sh
NAME=broken VERSION=0.2.2 BUILD=1796960000 BREAK=1 EXTRA_ARGS=arknas.health_seconds=45 os/image/build.sh
```
