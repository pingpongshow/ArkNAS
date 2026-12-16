# Adding a program or a plugin

This says how to write a description for the list, try it on your own ArkNAS server, and offer it in the project's list. The format itself is in the README of the list, https://github.com/pingpongshow/arknas-apps.

## 1. Make it run first

The easiest way to a good description is a container that already works.

1. On your server, open **Docker, Add, A single container** and fill in the image, its ports, folders and values, the way the program's own manual says. Or bring a `docker run` line or a Compose file: **Docker, Add, From a “docker run” line** takes one apart.
2. Start it, and use it for a while. Restart the server once: it has to come back by itself.
3. On the container's page, open **What will be run** and choose **A template**. That is the `[app]` part of a description, in the same form as here. Download it.

A program made of several containers is a Compose group (**Docker, Add, A Compose file**). Its description has a `[group]` part instead of `[app]`, with the Compose file in `compose`.

## 2. Write the description

Make `apps/<name>.toml`. The name is small letters, digits and `-`, and is the name of the container on a server, so keep it short: `navidrome`, `stirling-pdf`.

Put the general entries first, then the template under `[app]`:

```toml
title = "Navidrome"
kind = "Media"
about = "Plays your music in the browser and in many apps for phones, from your own collection."
note = "The first visit to its page makes the administrator."
maker = "Navidrome"
licence = "GPL-3.0"
source = "https://github.com/navidrome/navidrome"
docs = "https://www.navidrome.org/docs/"

[app]
image = "deluan/navidrome:latest"
web = "http://[IP]:[PORT:4533]/"
...
```

Then go through the template:

- **Ports.** Keep the program's standard port outside, the one its manual and its apps expect, such as 8096 for Emby or 53 for a name server. A server never gives out its own ports: 22, 80, 443, 111, 137–139, 445, 2049, 3493, 3702, 5353, 5355, 5357, 8800, 514, 5900–5999, 20048–20050, 51820 UDP and 41641 UDP. If the standard port is one of those, choose another and say so in `title`. If a port is taken on a server, the owner is warned, offered a free one, and it isn't installed before the port is changed.
- **Folders.** The program's own settings go to `{data}`, which becomes its folder in the appdata share, and are `advanced`. A folder the owner has to choose, such as their music, has an empty `outside` and is `required`. Mark folders it only reads `read_only`.
- **Values.** Passwords that the owner shouldn't have to think of are `{secret}`: each installation gets its own. Use `{zone}` for the time zone and `{host}` for the server's address. Give each value a `title`, and fold away those few need with `advanced`.
- **Rights.** Ask for no more than the program needs. Devices, `--privileged`, the host's network or Docker's own socket are shown to the owner as risks before they install; say in `note` why it needs them.
- **User.** Images of linuxserver.io take `PUID=99` and `PGID=100`. Others often take `options = "--user 99:100"`, so that their files belong to the server's usual owner.

Write `about` in one or two plain sentences: what it does for the owner, not how it is built. `note` is for what they must know before installing: a first password, a page that needs https, a licence that costs money.

## 3. A picture

Put a PNG at `apps/icons/<name>.png`: square, 256 × 256 is good, at most 1024 × 1024 points and 512 kB, with a clear background. If it can't be seen on a dark page, put it on a white rounded square. Say where it comes from in the pull request; it must be free to use.

## 4. Check it

```
python3 check.py
```

It reads everything the way a server does, and names each entry that a server would skip, with the reason.

## 5. Try it on your server

Put your changes on a branch of your own copy of this repository on GitHub (a fork). Then on your server open **Apps, Sources, Add a list**, give it a short name, and the address of the branch:

```
https://github.com/<you>/arknas-apps/tree/<branch>
```

The program now shows under **Apps** with the name of your list. Install it the way an owner would, with only what the install page asks, and see that it starts and its page opens. Remove the list again afterwards.

## 6. Offer it

Open a pull request at https://github.com/pingpongshow/arknas-apps with the description and its picture. Say what you tried, and where the image comes from. Each entry is looked at before it is taken: that the image comes from the program's makers or a well-known packer, that it is looked after, and that it asks for no more than it needs.

## A plugin

A plugin is a description in `plugins/<name>.toml` and, if it has one, a picture in `plugins/icons/<name>.png`. Its `id` is the name of the file. It runs in a container of its own, and gets only what its `[needs]` asks for, after the owner agrees. Try it the same way, through your own list: it then shows under **Plugins, Available, From your lists**. How to write one is in the README of the list.
