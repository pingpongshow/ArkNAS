# Local names

Open a program as `media.local` instead of an address with a port. Settings → **Local names**.

The server answers for these names itself, on the ports of its own pages (usually 80 and 443), and passes each request on to the program. A name leads to a container or to any address in your network. Only devices in your home network can use them.

## Set it up

1. Switch on **Use names for programs**.
2. Press **From containers …**. Every container with a page gets a name, such as `jellyfin.local`. Change the names you don't like, and untick the ones you don't want.
3. Or press **Add a name** and choose a container, or **Another address …** for a program on another device (`http://192.168.1.20:8080`).

A single word gets the ending, such as `.local`. A whole name with a dot is kept as it is.

| Setting of a name | What it does |
|---|---|
| Leads to | A container, or another address |
| Port in the container | Only for a container with several pages. Empty means the port of its page |
| Only with https | Plain http is sent to https. Browsers warn once, unless your own certificate covers the name |
| Switch off | The name is kept, but not used |

The address and port of a container are read again when it changes, so a name keeps working after an update. If the program's page doesn't begin at `/`, the name leads there.

## Endings

| Ending | Who finds the names |
|---|---|
| `.local` (the usual one) | Every computer, phone and tablet at once. The server announces them in the network itself (mDNS), so nothing is set up in the router |
| `home.arpa`, or your own domain | Only devices whose name server knows them: your router, your own DNS server, or Pi-hole |

**Change the ending …** can rename the names that are there already. Their former addresses stop working then.

For another ending without Pi-hole, let your router or DNS server point the names to the addresses that the page lists. One entry such as `*.home.arpa` is enough, if it can do that.

## States

| State | What it means |
|---|---|
| works | The name leads here |
| not running | The container doesn't run, or has no page. Choose its port |
| not announced yet | A `.local` name that the network doesn't know yet. It usually takes a few seconds |
| in Pi-hole | Pi-hole has it, entered by this server |
| Pi-hole has another address for it | Somebody entered the name in Pi-hole with another address. This server leaves that entry alone |
| your router doesn't lead it here | The name server of this server doesn't know the name, or leads it elsewhere |

A name that leads back to this server itself is refused, so it doesn't go round for ever.

## Pi-hole

If Pi-hole is the name server in your home, the server can enter its names there. Settings → Local names → **Connect Pi-hole …**. It needs Pi-hole 6 or newer.

- Choose the Pi-hole container on this server, or **On another device …** and its address, such as `http://192.168.1.20`.
- **Password**: the one of Pi-hole's page. For a container, empty takes the one from its settings (`FTLCONF_webserver_api_password`). If Pi-hole asks for a second code at the sign-in, make an app password there and allow it to change settings (`webserver.api.app_sudo`).

What it changes in Pi-hole:

- It enters each name, with each address of this server, under **Local DNS records**. Names that end in `.local` aren't entered, because devices find them without it. So choose another ending, such as `home.arpa`, to use Pi-hole.
- It removes the entries again when a name is removed, switched off, or renamed here, or when the server's address changes.
- It only ever removes what it entered itself. Entries that you made in Pi-hole are never changed.
- It looks again every 10 minutes, so names come back if Pi-hole was set up anew.

**Disconnect …** removes the names that this server entered, and leaves everything else. If Pi-hole doesn't answer then, the names are removed as soon as it does; **Leave them there** forgets them instead.

## When Pi-hole doesn't connect

| Message | What to do |
|---|---|
| Pi-hole doesn't answer at … | Is it running? Open that address in a browser. For a container, check that it has a page and a port |
| … leads to another address. Enter that one | Enter the address that the browser ends up at, often with https |
| … isn't Pi-hole 6 or newer | Update Pi-hole. Older ones have no way for other programs to enter names |
| Pi-hole doesn't accept the password | Enter it again, or use an app password (see above) |
| this app password may not change Pi-hole's settings | Switch on `webserver.api.app_sudo` in Pi-hole's settings |
| Pi-hole has too many sign-ins at the moment | Wait a few minutes, or raise the limit of sessions in Pi-hole |

**Pi-hole with an address of its own.** A Pi-hole container in a macvlan or ipvlan network has its own address, and Linux keeps the server and such containers apart: they can't reach each other. Switch on Settings → Docker → **The server and containers with an address of their own may reach each other**. Since 0.3.7 that link is checked every minute, and made again after a restart or when the server's address changes.
