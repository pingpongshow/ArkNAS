# Keep and move the settings

![Config](images/config.webp)

The boot stick has all settings: users, shares, network, containers, machines, and which disk is in which place. Sticks break. With a copy of the settings you go on with a new one within minutes.

Your files aren't part of it. They are on the disks, and the guide "Back up your files" is about them.

## Make a copy

1. Open Tools, Config, and choose "Download the config …".
2. Choose a password. The file has the keys and passwords of this server, so keep it apart from the server.

With "Save config to ArkNAS Drive" the server also copies its settings to a share or pool by itself, after changes and at most once a day. That helps if you change something by mistake. It doesn't help if the server can't start, so keep a file on another computer too.

## The stick is broken

1. Write ArkNAS to a new stick, as in the guide "Install ArkNAS".
2. Start the server from it, and make a first user, as after installing.
3. The assistant asks where you come from. Choose "I have a saved config", then the file, and type its password. First you see what is in it.
4. The server restarts. The disks, shares, containers and users are as before.

A **spare stick** saves even that: under Tools, Boot drive, the server keeps a second stick up to date. If the first one breaks, start from the second. Main, Boot drives shows both sticks, whether the spare is in step, and the versions on each. An old Unraid stick can be used as the spare: it's offered there and under Tools, Boot drive, and is erased once you type its serial number.

## Go back to earlier settings

1. Open Tools, Config, and look under "Restore". There are the copies that the server made.
2. Choose one. You see what is different before anything changes.
3. The present settings are kept for 30 days, so you can go back again.

## Move to another computer

1. Make a copy of the settings as above, to be safe.
2. Switch the old computer off. Put the disks and the stick into the new one, and start it.
3. The server finds the disks by their own numbers, so the order of the cables doesn't matter.
4. The names of network cards are new. If the server can't be reached, its screen shows the address. The boot menu can also reset the network.
5. Devices that belonged to virtual machines, such as a graphics card, have to be chosen again.

## Start over

Under "Reset and erase", "Options" on the same page:

| Option | What it resets | Undo |
|---|---|---|
| Partial reset | One part, such as network or notifications | 30 days |
| Reset all settings | Users, shares' settings, network, containers, machines, schedules and keys. Array and pools stay | 30 days |
| Erase everything | All of that, and which disk is in which place | No |

Files on the drives stay in each case. Before it starts, the page asks for the server's name and your password, and once more in a window. Then you have a minute to stop it. To set up only the array anew, use the array's menu on Main.
