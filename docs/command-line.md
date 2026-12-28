# The command line

You never need it: the pages can do everything. It's there for scripts, for help over SSH, and for when the pages don't work.

## Open it

- **In the browser:** the terminal button at the top, if it's allowed under Settings, Management access.
- **With SSH:** switch it on on the same page, best with a key. Then `ssh root@attic`, with your server's name or address.
- **At the server:** with a screen and a keyboard.

You are root there. Commands such as `rm` ask nothing and can't be undone.

## The command arknas

`arknas help` lists everything. These only look, so you can try them:

| Command | Shows |
|---|---|
| `arknas array status` | The array, its disks and what it's doing |
| `arknas array journal` | Every change to the array and its steps |
| `arknas pool list` | The pools |
| `arknas pool journal` | What was done with the pools, and when |
| `arknas disk list` | Drives that aren't in the array. It wakes sleeping ones |
| `arknas disk health` | The health of every drive |
| `arknas share list` | Every share and where its files are |
| `arknas user list` | The users |
| `arknas mover status` | What the mover does |
| `arknas parity history` | Earlier parity checks |
| `arknas diagnostics` | A report for somebody who helps, without private details |

## Change something

**What changes the array, disks or pools first shows what it would do, and asks.** Others, such as `mover start` or `share set`, begin at once. Drives are named by their serial numbers, so that none is mixed up. What could erase a drive needs `--erase` with its serial number.

| Added to a command | What it does |
|---|---|
| `--plan` | Only shows what would be done, for the array, disks and pools |
| `--yes` | Doesn't ask. For scripts, after you looked at it with `--plan` |
| `--json` | An answer for programs |

Examples:

```
arknas parity check
arknas mover start
arknas pool scrub tank --plan
arknas share set films --comment "Films and series"
arknas server backup /mnt/user/Backups/settings --encrypt
```

A command that fails says why, and ends with the code 1.

## In a script

`arknas ready FOLDER` ends with an error while a folder below `/mnt` can't be used yet. That keeps a script from writing into an empty folder:

```
#!/bin/bash
arknas ready /mnt/user/Backups || exit 1
cp -a /mnt/user/Documents /mnt/user/Backups/
```

## Good to know

- ArkNAS runs from memory. What you install with `apt` or change under `/etc` is gone after a restart. Settings that you make with `arknas` or on the pages stay.
- Don't use `mkfs`, `mdadm`, `zpool create` or `docker` storage commands on drives of the array or a pool. ArkNAS keeps unused drives read-only, and doesn't know of changes made without it.
- A container that you make with `docker run` works, and shows on the page Docker. It has no settings there: see "Containers made without ArkNAS" in [Apps and templates](apps.md).
- Out of ideas? [When something goes wrong](trouble.md).
