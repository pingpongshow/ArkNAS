# When something goes wrong

Two rules hold for everything on this page:

- **Never format a disk that should have files on it.** "Can't be opened" means repair, not format.
- **Keep a disk that you took out** as it is until the new one is finished and you have checked your files.

Every change first shows what it will do, and what it would erase. Nothing happens until you agree.

## A disk has failed

The server stops using the disk and works out its files from parity. You can go on using them. It tells you which disk it is, and a lamp can show where it is if you set up Tools, Drive bays.

1. Open Main and read the red note. It names the safe disks and what to do.
2. Look at the cables first. A loose cable is more common than a broken disk. Switch the server off before you touch them.
3. If the disk is broken, replace it. If it was the cable, use the same disk again.

## Replace a disk

1. Stop the array. Put the new disk in. It must be at least as large as the old one, and not larger than parity.
2. Open the menu of the failed disk and choose "Replace it with another drive …".
3. The files are written to the new disk. That takes many hours, and you can use the array meanwhile.
4. Afterwards, choose "Check its filesystem" and open a few of your files.

## Use the same disk again

1. Stop the array, fix the cable, and choose "Test the drive …" with the long test.
2. If the test is good, choose "Replace it with another drive …" and pick the same disk. Its old contents are written anew from parity.

## The new disk is larger than parity

Stop the array and choose "Replace it with a larger one than parity …" in the menu of the failed disk. The new disk becomes parity, and the old parity disk takes the failed one's place. Parity is copied first, and the array can't be used during that time. If that is interrupted, the old parity disk is still as it was.

## A second disk fails

- **With two parity disks,** the files of both can still be worked out. The red note says whether to wait for the first one to finish.
- **With one parity disk,** the files of both failed disks are in danger, and the other disks are safe. The server stops writing. Check all cables. If the disk that you took out first can still be read, the red note offers to put it back.

Don't set up the array anew in this case. That would throw away what a rescue needs.

## A disk can't be opened

Its filesystem is damaged, for example after a power cut.

1. Choose "Check its filesystem". That changes nothing.
2. Choose "Repair its filesystem …". Parity is kept right during that.
3. If that isn't possible, "Repair it, and give up its last changes …" may help. What was written in the last seconds before the trouble can be lost.

If the disk is encrypted, perhaps only its passphrase is missing. Choose "Unlock".

## A parity check found errors

- **After a power cut** a few errors are normal. Check again and let the check correct parity.
- **Without a reason,** don't correct anything yet. Test the memory, look at the cables, and check again. If the number changes each time, memory or a controller is the likely cause.

A check only looks, unless you choose that it may correct.

## The power went out

The server starts the array by itself and checks parity. Containers start as usual. Changes that were cut short are finished, or Main tells you what to decide. Under Settings, UPS, a battery connected by USB or through the network switches the server off in time: see [UPS](ups.md).

## The wrong disk is in a place

The array doesn't start if a disk isn't the one that belongs there. Some USB cases give their disks other names after a restart. Put the right disk in, or choose "Look for the disks again". Don't set up the array anew just for that.

## You changed the array's layout by mistake

Choose "Back to the array's earlier layout …" in the array's menu (⋯) on Main. That works until the array was started with the new layout.

## The boot stick is broken

The server goes on running from memory, but can't save settings. Don't switch it off before you have saved them.

1. Open Tools, Config, and choose "Download the config …".
2. Write ArkNAS to a new stick, as in the guide "Install ArkNAS".
3. Switch the server off, put in the new stick, and start it.
4. Bring the config back in, as the guide "Keep and move the settings" says.

The config has the layout of the array. Without it, your files are still on the disks, but you have to know which disk was parity.

## An update doesn't work

If a new version doesn't start, the server goes back to the one before by itself after three tries. You can also choose "ArkNAS: the other copy" in the menu when the server starts, or go back under Tools, Update OS.

## You can't sign in

- **Wrong password:** another administrator can give you a new one under Users.
- **Nobody can sign in, or the second factor is lost:** connect a screen and a keyboard to the server and restart it. In the menu at the start, choose "ArkNAS: forgotten password". The server's screen then shows a code. Open the server's page, choose "Forgotten your password?" and type the code with a new password. It works once and for one hour, and switches the second factor off.
- **The page can't be opened since you changed the network or the firewall:** choose "ArkNAS: reset the network and the firewall" in the same menu. The server restarts and asks your router for an address, which its screen shows. Under Tools, Config, you can undo this for 30 days.

## Audit

Tools, Audit checks the server and says what to do, as warnings and tips. It changes nothing. "Automatically check weekly" does it once a week and sends a notice if there is a new warning. Serious things, such as a failed disk, are told at once in any case. It looks at:

- the array: no parity, parity never or long not checked, not stopped properly;
- pools with a single drive, shares on a missing pool, shares that everybody may change, two shares that differ only in capital letters, container data on the array;
- containers whose folders are on no drive;
- hardware: devices that can't be given to machines (IOMMU off), memory slower than it could be (XMP or EXPO), a network card at a low speed (often the cable), devices without a driver, drivers that report faults;
- backups: none, failed, or too old; notifications that are not configured; SSH with a password; the system's memory filling up; no way to the internet.

**"… is slower than it could be"** is about a PCI Express card in a slot with fewer lanes than the card has. It is only told when that limits what is behind it, such as the drives on a disk controller. A warning means the slot could do more: often the card doesn't sit firmly, or the board gives some lanes of that slot to another one (see the board's manual, M.2 slots often share them). A tip means the slot itself has fewer lanes, or is slower than the card: another slot would help. If the copies are fast enough for you, it can stay as it is.

## Ask for help

Under Tools, About and credits, "Details for a bug report" saves a text file that tells others how your server is set up. Names and serial numbers are taken out. Look through it before you send it.
