# Try ArkNAS without risk

There are three ways. Each one leaves you a way back.

| Way | For whom | What can change |
|---|---|---|
| Only look | A PC with Windows or something else on it | Nothing. Its drives are only read |
| With a spare drive | The same PC, if you want to try storage and programs | Only the drives that you name |
| Trial mode | An Unraid server | Your files are real. What would keep you from going back is blocked |

## Before any of them

- **Have a backup of what you can't replace.** This is new software.
- If Windows uses BitLocker, find its recovery key first. To start the stick, Secure Boot has to be off, and Windows may then ask for the key.
- The safest way of all: unplug the drives that must not change.

## Only look

1. Write the stick as in the guide "Install ArkNAS".
2. Make an empty file named `leave-drives.txt` in the folder `setup` on the stick.
3. Start the PC from the stick. A bar at the top of every page says that the drives are left alone.

Nobody can switch that off from the pages or with a command. The PC's clock and its list of start drives stay as they are, too.

## With a spare drive

Write the serial number of a second drive into the file `leave-drives.txt`, one per line. A USB drive is fine. Only drives named there can be used, and **everything on them is erased** when you make a pool. The page Main shows the serial numbers of all drives.

Then try what you would use at home: a pool, a share, two or three programs, a virtual machine.

## Trial mode, on an Unraid server

1. Stop the array in Unraid and switch the server off properly.
2. Start it from ArkNAS's stick. Keep Unraid's stick plugged in, or have it ready. It's only read.
3. Open Tools, Coming from Unraid, and choose "Start the trial" **before** you take anything over.
4. Take over what you want to try.

Files that you change are changed for good, as they would be in Unraid. These are blocked:

- adding, replacing or removing disks, and all other changes to the array and pools
- formatting and encrypting
- changing, renaming or removing ZFS datasets. New ones can be made, as for shares, but not encrypted
- removing, holding or going back to snapshots that ArkNAS didn't make, such as those of Unraid's own schedule
- changing, copying or removing virtual machines, their disks and their snapshots
- writing ArkNAS to an internal drive

Virtual machines can be taken over, started, stopped, paused and used from their screen, also with devices passed through. Their disks change as they run, as files do. Their settings are ArkNAS's copy; Unraid keeps its own. "Back to Unraid" shuts them down first.

Snapshots can be made by hand and by plans. ArkNAS marks its own with the property `arknas:made`, which needs no new feature of the pool.

To end it, choose "Back to Unraid …" or "Keep using ArkNAS …" in the bar at the top. The guide "Go back to Unraid" has the details.

## What to try

1. Can you open the pages by name and by address, from the PC and from a phone?
2. Are all disks there, with the right names and sizes? Do they have a temperature?
3. Copy a large file to a share and back. Is it as fast as you're used to?
4. Open your programs. Are their settings and their libraries there?
5. Restart the server. Does everything come back by itself?
6. Send a test notification.
7. Let hard disks sleep, and see whether they stay asleep.

## Tell us about it

Something wrong? Under Tools, About and credits, "Details for a bug report" saves a file that says how the server is set up. Names and serial numbers are taken out, but look through it before you send it. Say what you did, what you expected, and what happened.
