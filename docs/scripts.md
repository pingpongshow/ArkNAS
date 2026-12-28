# Scripts and schedules

## What runs by itself

Settings, Schedules lists it all: parity check, the mover, scrub and TRIM of pools, health tests, snapshots, backups and your scripts. Each has its next and its last time, and "Run now". The arrow opens its settings.

"The next 24 hours" shows when what runs. If two heavy tasks fall together, such as a parity check and a scrub, both get slower, and the page says so. Give one of them another time.

## Your own scripts

Tools, Scripts. **Scripts run as root and can delete everything.** Only use ones you understand. Saving one asks for your password.

1. Choose "Add a script", and give it a name.
2. Choose Shell, or Python for more than commands one after another.
3. Write the text. The first line, such as `#!/bin/bash`, says what runs it and has to stay.
4. "Check for mistakes" looks at it without running it.
5. Choose when it runs, and save. Then run it once by hand and read what it says.

| It runs | Good for |
|---|---|
| Only by hand | Trying it, and rare tasks |
| By a plan | Every hour, day, week or month, or your own plan |
| Each time when storage is opened | What needs shares or pools |
| Once, when storage is opened after the start | The same, but not again when storage is closed and opened |
| When storage is being closed | Ending something in order. Storage waits for it, 60 seconds at first and up to 300 |
| When the server starts | Commands for the system. Storage may not be there yet |

- **Only while storage is open** keeps a script from writing into an empty folder. Leave it on for everything that uses `/mnt`.
- **Tell me when it fails** sends a notice if the script ends with another code than 0. So use `set -e`, or `exit 1` when something went wrong.
- **Your own plan** has five parts, as with cron: minute, hour, day, month, weekday. `40 4 * * 1` is every Monday at 4:40.

An example that tells you when a folder gets too large:

```
#!/bin/bash
set -e
used=$(du -sm /mnt/user/Downloads | cut -f1)
echo "Downloads: $used MB"
if [ "$used" -gt 200000 ]; then
  echo "More than 200 GB"
  exit 1
fi
```

## What it said

"Last runs …" keeps the last 10 runs of each script with what they wrote, until the server restarts. For longer, let the script write into a file on a share. "Earlier texts …" has the last 10 texts of a script, to go back.

Scripts don't see your terminal's settings. Write whole paths, such as `/mnt/user/Photos`.

## Python

Python scripts can use libraries from pypi.org: enter them in the script's own list, or make a shared set under Settings, Python. They're kept in the system folder on your storage, never in the system itself.

## What scripts can use

- `arknas`, for storage, shares and users: see [The command line](command-line.md).
- `docker`, for containers.
- The API, also from other computers: see [Accounts and security](security.md).

**Changes to the system don't last.** ArkNAS runs from memory, so what a script installs or changes outside `/mnt` is gone after a restart. Put it into a container instead.
