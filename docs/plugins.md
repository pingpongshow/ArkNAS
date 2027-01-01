# Plugins

![Plugins](images/plugins.webp)

A plugin adds something that ArkNAS doesn't have by itself, such as a driver. Most of what people look for is built in already, and the page Plugins lists it. Programs such as Emby aren't plugins: see the guide "Apps and templates".

Only what you install is there. A plugin gets its own page, and once it's removed, the page goes too.

## Install one

1. Open Plugins, Available. What fits your computer comes first.
2. Choose "Install". It's loaded from [ArkNAS's packages on GitHub](https://github.com/pingpongshow/arknas-plugins), and its signature is checked.

Has the server no internet? Load the package on another computer, choose "From a file …" and give it to the server.

## Available plugins

| Plugin | What it's for | Good to know |
|---|---|---|
| Nvidia driver | Containers can use graphics cards from Nvidia | Two kinds: the open one for newer cards, and one for older cards. The page says which you need |
| Intel graphics | Shows which videos the chip can convert, its load, and sets its clock | The driver itself is built in. Containers can use the chip without this plugin |
| AMD graphics | The same for AMD, and a limit for its power | As with Intel |
| Tailscale | Reach the server from away without opening a port | Needs an account there, or a Headscale server |

### Give a container the graphics card

1. Open the container, "Edit", and the part Hardware.
2. Choose the graphics card. If there is no choice, switch on "It may use the Nvidia card" or "It may use the graphics chip".
3. Switch on hardware conversion in the program itself, such as in Emby under Transcoding.
4. Play a film that has to be converted, and open the page GPU (Tools, Hardware). It should show the program and its load.

A card that a virtual machine has for itself can't be used by containers.

### Where the driver is kept

In the system folder, such as `/mnt/data/system/packages`; the driver's page shows it. ArkNAS loads it from there at every start. An administrator can choose the folder under Settings, System folder, and what is in it moves along. Until then a `system` folder at the top of a pool or array disk that is there already is used. A new one goes on the pool with Docker's files, else on the first pool by name, else on the first array disk. One on an array disk moves to a pool by itself once there is one, so that the disk and parity can sleep; what isn't ArkNAS's stays. The setup assistant asks for the pool. Nothing is chosen while a pool or disk is still closed. Its `README.txt` says what it is. The share `system` is never shared on the network, and only root may change it. Don't delete or rename it.

## Updates

ArkNAS looks once a day whether there are newer versions of the plugins you installed. "Look for updates" on the page Plugins does it at once, and "Update" installs one. A plugin's own page can load newer versions by itself.

Nvidia's driver fits exactly one kernel. When you install a new version of ArkNAS with another kernel, the matching driver is fetched before the restart. If that didn't work, it's fetched after the restart, and containers with the card start then.

Nothing about your server is sent. If you run your own address for updates (Tools, Update OS), plugins come from there too.

## From your lists

Plugins in the lists under Apps, Sources are shown at Plugins, Available, "From your lists". Without one, that part isn't there. Choose "Install …", read what it wants, and agree, or leave it. Updates come with the list, and you're asked again if a new version wants more.

## Plugin repos

Somebody has written a plugin for ArkNAS and gave you the address of its description:

1. Open Plugins, Available, and choose "Add by address …" under "Plugin repos".
2. Read what it wants: folders, devices, the network, or control of the server.
3. Agree, or leave it. It gets that and nothing else.

It runs in a container of its own, so it needs Docker. If a new version wants more, you're asked again.

## Remove one

Open its page and choose "Remove". If a plugin had a folder of its own, that stays in `appdata`.

## Write one

The guide "Write a plugin" says how.
