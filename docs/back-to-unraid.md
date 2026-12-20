# Go back to Unraid

As long as the disks of your array and pools are the same as before, you can start Unraid again.

## In trial mode

1. Choose "Back to Unraid …" in the bar at the top of any page.
2. Wait until it says that the trial has ended, and switch the server off there.
3. Take out ArkNAS's stick, put in Unraid's, and switch the server on.

The folders `vms` and `containers` stay in the share `system`, with ArkNAS's copies of the machines' firmware settings and Docker's files, so a second trial doesn't copy them again. Unraid doesn't use them; delete them if you stay with Unraid. Unraid's own `docker` and `libvirt` there are never changed.

Is Unraid's stick plugged in too? On computers that start with UEFI, choose "Restart with Unraid" instead. It starts from that stick once, and the pages say so if the computer can't do that. Take out ArkNAS's stick later if you stay with Unraid.

## Without trial mode

Open Tools, Coming from Unraid. Under "Back to Unraid", the server compares your disks with Unraid's stick and says yes or no.

| What you did in ArkNAS | Can Unraid be used again? |
|---|---|
| Added, changed or deleted files | Yes |
| Changed shares, users or containers | Yes. Unraid still has its old settings |
| Updated a container | Usually. Some programs can't read newer data. Update it in Unraid too |
| Power cut or crash | Yes, but check parity in Unraid first |
| Added, replaced or removed a disk of the array | **No.** Unraid's list of the disks is wrong now. Starting it could damage files |
| Changed the disks of a pool | **No**, unless the page says yes |

## Coming back to ArkNAS

If you changed any disk in Unraid, read its stick again before you start the array here.
