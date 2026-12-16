# Move from Unraid

![Coming from Unraid](images/takeover.webp)

ArkNAS uses Unraid's disks where they are. Nothing is formatted or copied. Unraid's stick isn't changed, so you can go back.

## Before you begin

- **Have a backup of what you can't replace.** Parity isn't a backup.
- In Unraid, see to it that no disk is missing or failed, and that the last parity check had no errors.
- In Unraid, stop the array and switch the server off properly.
- Write ArkNAS to a **second** stick. Keep Unraid's.
- Disks with ReiserFS can't be used, because Linux no longer has it. Convert them in Unraid first.

## Take over

1. Start the server from ArkNAS's stick, and set up the first administrator.
2. Open Tools, Coming from Unraid. Plug in Unraid's stick and choose "Read its settings". The stick is only read.
3. Choose **"Start the trial"** if you want to try ArkNAS first. Everything works on your real files, and only what would keep you from going back is blocked.
4. Go through the list from top to bottom: array and pools, users and shares, network, containers. Each step first shows what it will do.
5. Take out Unraid's stick and keep it in a safe place.

## What comes along

| From Unraid | In ArkNAS |
|---|---|
| Files on the array and pools, also encrypted ones | Used in place |
| Shares, users and their passwords | Taken over |
| Containers | Made again from your templates. Their folders stay as they are |
| Virtual machines | Their settings are taken over, their disks stay where they are |
| Your scripts | Taken over. Commands that only Unraid has are pointed out |
| UPS (apcupsd) | One at USB or watched by another computer, with its limits for switching off. One at a serial port isn't taken over |
| Plugins | They don't run here. What the most used ones do is built in, and the page shows each one |

## What is different

- Plugins for Unraid can't be installed.
- Containers are loaded from the internet again unless you use trial mode. The first start takes longer.
- The server's pages start with http://. Switch on HTTPS under Settings, Management access, where the ports can be changed too.
