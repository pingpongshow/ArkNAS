# Connect to your shares

How other computers open the shares, and what to do when they can't. Making a share is in [Storage](storage.md).

## Which way?

| Way | Good for | It knows |
|---|---|---|
| SMB | Windows, Macs, phones, TVs, and Linux too | People, with name and password |
| NFS | Linux, and other servers | Computers, not people |

Both can be on for the same share. The services start by themselves once a share is offered.

## Before you begin

1. **A user:** Users, "Add a user", and tick "May use shares with this password".
2. **The share:** open it under Shares. At "Windows and Mac (SMB)" choose whether it's shown in the network and who may use it.

| Who may use it | Meaning |
|---|---|
| Only the users below | Everybody else is refused |
| Everybody reads, the users below also write | Reading needs no password |
| Everybody reads and writes | Everyone in your network can change and delete the files |

"Yes, but don't list it" hides the name. Whoever types it can still open it, if they may.

## Windows

1. Type `\\` and the server's name into the address line of the Explorer, such as `\\attic`. The address works too, such as `\\192.168.1.5`.
2. Sign in with the name and password from ArkNAS, not those of Windows.
3. To keep it: right-click the share, "Map network drive", and tick that it connects again.

## Mac

1. In the Finder: Go, "Connect to Server", and `smb://attic`.
2. Sign in, and choose the share.

**Time Machine:** open the share in ArkNAS, tick "For Time Machine", and set "At most". Without a limit, a Mac fills the whole share. A share only for backups is best. Then add it on the Mac in the settings of Time Machine.

"Work well with Macs" under Settings, SMB should stay on for all this.

## Phones and televisions

In the app Files on an iPhone or iPad, choose "Connect to Server". Android and televisions need an app that knows SMB. If it asks for a version, take SMB 2 or 3. Version 1 is unsafe, and ArkNAS doesn't offer it.

## Linux

With SMB, enter `smb://attic` in the file manager. For NFS:

1. Open the share, tick "Offer it over NFS", and name the computers that may use it, such as `192.168.1.20` or `192.168.1.0/24`.
2. Settings, NFS (Linux) shows the finished commands under "Connect from Linux": one to connect now, and a line for `/etc/fstab`.

Whoever uses an allowed computer may use the share. So name single computers, or only read.

- **Keep the owners of files:** usually off. Then all files belong to the same user, which avoids trouble between computers.
- **Trust the administrators of those computers:** only for computers that are yours. Their root may change every file in the share.

## A company's domain

Settings, SMB, Active Directory joins a Windows domain. Its people and groups can then be chosen in each share.

1. Under Settings, Network, DNS and Routes, enter the domain's name server.
2. Check that the clock is right, under Date and time.
3. Choose "Join a domain …", and enter its full name and an account that may add computers.

People of this server still work. From a computer in the domain they write the server's name in front, such as `attic\anna`.

## When it doesn't work

| What you see | What helps |
|---|---|
| The server isn't listed in the network | Type its name or address. "Show this server in the network" has to be on, and some routers keep Wi-Fi and cable apart |
| Windows refuses the password | Use the name exactly as under Users. Without a password for shares, the user's row there says so |
| Windows uses the wrong name again and again | Remove the saved one in Windows' "Credential Manager", and sign out of Windows once |
| "Multiple connections … more than one user name" in Windows | Windows takes only one user for each server. Disconnect the others first, or use the address instead of the name |
| You see files but can't change them | Look who may write in the share's settings. If that's right: Files (the folder at the top right), "Owner and rights …", "Repair the rights" |
| The share isn't there | Its pool or the array has to be open. "Only the users below" without any user means that it isn't offered |
| NFS: "access denied" | The computer's address isn't in the share's list, or it has another one now |
| It's slow | Settings, Network, "Details" of the card shows its speed and damaged packets. Often it's the cable |
| Away from home | Shares are never open to the internet. Use a [VPN or Tailscale](away.md) |

Settings, SMB shows who is connected now and how many files are open. "Extra lines for Samba" is for experts; they're checked before they're used.
