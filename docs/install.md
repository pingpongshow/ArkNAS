# Install ArkNAS

ArkNAS starts from a USB stick and runs from memory. Your disks stay as they are until you decide otherwise.

## What you need

- A 64-bit PC with at least 4 GB of memory. 8 GB or more is better with containers.
- A USB stick of 8 GB or more, from a known brand. Everything on it is erased.
- Another computer to write the stick, and a network cable to your router.

## Write the stick

1. Put the files for your computer in one folder: the image `arknas-stick.img`, the file `arknas-stick.img.sig` and the program `arknas-stick` for Windows, Mac or Linux.
2. Start the program. It checks that the image is complete and from us.
3. It lists the USB sticks it found. Choose yours and confirm. Other drives aren't offered.

## Start the server

1. Put the stick into the server and switch it on. If it starts something else, choose the stick in the menu for start drives. On most PCs, F8, F11 or F12 opens that menu.
2. The server's screen shows its address.
3. Open the address on another computer. It begins with http://: the pages aren't encrypted yet.
4. Choose a name and a password of at least 8 characters. The minimum can be changed under Users. Do it soon: until there is an administrator, anybody in your network who opens the address could become one.
5. If other people use your network, switch on https:// under Settings, Management access. Browsers then warn about the certificate once, because the server made it itself, unless you give it one of your own.

Do you want https:// from the very first start? Make an empty file named `https.txt` in the folder `setup` on the stick. The screen then shows the certificate's fingerprint too, and the browser warns about the certificate. Go on anyway.

Is there no screen on the server? Look for its address in your router.

## Only look, and change nothing on this computer

You can try ArkNAS on a computer that runs Windows or something else:

1. Make an empty file named `leave-drives.txt` in the folder `setup` on the stick, before you start from it.
2. Start the computer from the stick. ArkNAS then only reads that computer's drives. Nobody can change that from its pages or with a command. It also leaves the computer's clock and its list of start drives alone.
3. Do you want to try storage too? Write the serial number of a second USB drive into the file, one per line. Only drives named there can be used, and what is on them is erased when you make a pool.

Two things to know first:

- Secure Boot has to be off to start the stick. **If Windows uses BitLocker, find its recovery key before you change that.** Windows may ask for it.
- Safest is still to unplug the drive with Windows for that time.

To use the computer as a server later, delete the file and restart.

The guide "Try ArkNAS without risk" has more on this.

## Afterwards

- **Coming from Unraid?** Read the guide "Move from Unraid" first.
- **New server?** The guide "First steps" goes through storage, shares, people and programs.
- Under Settings, Notifications, choose how the server tells you about trouble. Send yourself a test message.
- Save the settings on another computer, as the guide "Keep and move the settings" says.

Leave the stick in the server. Settings are saved on it.
