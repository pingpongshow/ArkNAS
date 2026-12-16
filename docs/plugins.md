# Plugins

![Plugins](images/plugins.webp)

A plugin adds something that ArkNAS doesn't have by itself, such as a driver. Most of what people look for is built in already, and the page Plugins lists it. Programs such as Emby aren't plugins: see the guide "Apps and templates".

Only what you install is there. A plugin gets its own page, and once it's removed, the page goes too.

## Install one

1. Open Plugins, Available. What fits your computer comes first.
2. Choose "Install". It's loaded from the address for updates, and its signature is checked.

Has the server no internet? Load the package on another computer, choose "From a file …" and give it to the server.

## Ready to install

| Plugin | What it's for | Good to know |
|---|---|---|
| Nvidia driver | Containers can use graphics cards from Nvidia | Two kinds: the open one for newer cards, and one for older cards. The page says which you need |
| Intel graphics | Shows which videos the chip can convert, its load, and sets its clock | The driver itself is built in. Containers can use the chip without this plugin |
| AMD graphics | The same for AMD, and a limit for its power | As with Intel |
| Tailscale | Reach the server from away without opening a port | Needs an account there, or a Headscale server |

### Give a container the graphics card

1. Open the container, "Edit", and the part Hardware.
2. Switch on the graphics card, or "It may use the graphics chip".
3. Switch on hardware conversion in the program itself, such as in Emby under Transcoding.
4. Play a film that has to be converted, and open the page GPU (Tools, Hardware). It should show the program and its load.

A card that a virtual machine has for itself can't be used by containers.

## From your lists

Plugins in the lists under Apps, Sources are shown at Plugins, Available, "From your lists". Choose "Install …", read what it wants, and agree, or leave it. Updates come with the list, and you're asked again if a new version wants more.

## From others

Somebody has written a plugin for ArkNAS and gave you the address of its description:

1. Open Plugins, Available, and choose "Add by address …".
2. Read what it wants: folders, devices, the network, or control of the server.
3. Agree, or leave it. It gets that and nothing else.

It runs in a container of its own, so it needs Docker. If a new version wants more, you're asked again.

## Remove one

Open its page and choose "Remove". If a plugin had a folder of its own, that stays in `appdata`.

## Write one

The guide "Write a plugin" says how.
