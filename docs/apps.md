# Apps and templates

![Programs to install](images/apps.webp)

Programs run in containers. Each has its own surroundings, sees only the folders that you give it, and can be removed without leaving anything in the system.

## Install one from the list

1. Open Apps and choose a program.
2. Fill in what it asks, usually a folder for your files. The rest has good values.
3. Read what it may do, and install it. The page shows how far it is.

If one of its ports is already used, by another container or by the server, the page says by whom and proposes a free one. It isn't installed until each port is free: click "Use port …", or change it under All settings. This also holds for containers and Compose groups made by hand. Programs come with their standard ports, such as 8096 for Emby. Only the server's own ports are never used: its pages (80 and 443, and the ports set for them), SSH (22), the shares (111, 137–139, 445, 2049, 20048–20050), being found in the network (3702, 5353, 5355, 5357), the home page (8800), the battery backup (3493), logs of other devices (514), the VPN (51820 UDP), Tailscale (41641 UDP) and the screens of virtual machines (5900–5999). They are kept for the server also while the service is off. Name servers such as Pi-hole and AdGuard Home need port 53 to be reached by your devices, so only one of them can have it.

The programs' own files go to the share `appdata`, each into a folder of its own. Keep that share on an SSD. Under Docker, Settings, "App files" can also be a pool's top folder, such as `/mnt/docker`: each app then gets `/mnt/docker/NAME`.

To open a program as `media.local` instead of an address with a port, see [Local names](local-names.md).

## Where the list comes from

The programs and plugins come from lists on the internet. A new server has ArkNAS's own list, which is a repository on GitHub: https://github.com/pingpongshow/arknas-apps. The server fetches it a few minutes after it starts, asks it for news once a day, and keeps the last version, so the list stays there while the internet is away.

To add a program of your own to a list, or offer it to everybody, see [Adding a program or a plugin](add-an-app.md).

Open Apps, Sources to see the lists and how fresh they are. **Refresh**, on Discover, each kind and Installed, fetches them all again now and says how many apps came. On Sources you can also:

- **Add a list** of other people: a repository on GitHub, or an `https://` address of a `.tar.gz` file, with the folders `apps` and `plugins` in the same form. Each program shows which list it comes from. Only add lists of people you trust.
- **Switch a list off**, also ArkNAS's own one. What was installed from it stays and keeps running.
- **Bring a file** for a server without the internet: download the list on another computer (for ArkNAS's own: https://codeload.github.com/pingpongshow/arknas-apps/tar.gz/HEAD) and choose it there.

Under each list, Sources counts what it leaves out: entries that need a newer ArkNAS (they have fields this version doesn't know, or ask for a higher version with `arknas`), and entries that can't be read. Click either to see them. Updating ArkNAS brings the first kind; only whoever looks after the list can correct the second.

How a list is written is described in the README of ArkNAS's own list.

### What comes first

A list can put some of its programs first with a file `featured.toml` in its top folder, beside `apps` and `plugins`. It names programs by their file names, without `.toml`:

```toml
# First among "Good to begin with", in this order. The others marked good follow by title.
good = ["marquee", "immich", "jellyfin", "plex"]

# First in a kind on the Apps page, in this order. Then those marked good, then the rest by title.
[kinds]
Media = ["marquee", "jellyfin", "immich", "plex"]
```

A program comes into "Good to begin with" only with `good = true` in its own file; this file only orders. Names that aren't in the list, or are in another kind, are left out, and keys that ArkNAS doesn't know are ignored. Searches still put what fits the words best first; between equals, programs named under `good` come first. A list only orders its own programs. Versions before 0.3.7 don't read the file, and it doesn't harm them.

## Any other program

Open Docker and choose "Add". There are several ways, and all lead to the same form, where you look at everything before it starts:

| Way | When |
|---|---|
| From Apps | The program is in the list |
| A single container | You know the name of the image, or somebody gave you a template. The server asks the image for its ports, folders and values |
| A Compose file | The program needs several containers |
| From a “docker run” line | The instructions of the program have one |

## The settings of a container

![The settings of a container](images/container.webp)

Choose a container on the page Docker, then "Edit" in its menu.

| Part | What is in it |
|---|---|
| Program | Name, image, icon, description, the address of its page |
| Network and ports | How it's connected, which port of the server leads to which one in the container, a fixed address, Tailscale |
| Paths | Which folders it sees. "Read only" if it needn't change them |
| Variables | Values that the program reads. Secret ones are hidden from people who may only look. In a container or group from a list, an empty one isn't passed at all, unless the list says that empty means something |
| Hardware | Graphics cards and other devices, processor cores, the most memory |
| Start and updates | Whether it starts with the server, in which order, and whether it's updated by itself |
| More settings | Host name, who it runs as, extra parameters, labels |
| What will be run | The same as a "docker run" line, as a file for Compose, or as a template |

### Graphics cards

Many programs of the list can use a graphics card. They ask for it when they're installed, with the card that works in this server chosen already, and it can be changed later: for a container under "Hardware", for a group under "Values". ArkNAS takes the image that belongs to the card and gives the container its devices, group and driver. NVIDIA cards need the NVIDIA plugin first.

- A program only gets the cards of the chosen maker, and all of them.
- "None" works with the processor alone.
- A program that was installed before ArkNAS 1.1.0 says "As it's set up now" until a card is chosen.
- A container that you set up yourself, or brought from another system, has the choice too if the list knows its image. Its ports, folders and other values stay. What it said about Nvidia before, such as `--runtime=nvidia`, goes when you choose.
- A version that you chose stays, unless the card needs an image of its own.
- Some programs also have a setting of their own, such as Immich for videos. The choice says so.
- For other images, the switches under "Hardware" give a container a card. A Compose file of your own says it itself.
- **The server has no such card any more?** The page Docker says it below the container, with a link to change it.

**"Privileged: full access to the server's hardware"** lets a program do everything that the server can. Few need that. The page warns you, as it does if a program gets Docker's socket or a folder of the system.

### Containers made without ArkNAS

Containers made with `docker run`, `docker compose` or another program are on the page Docker too. You can start, stop and remove them there, and read their log. Their settings are changed where they were made.

- **They start with Docker** if they have a restart policy. If they need Nvidia's driver and it arrives later, such as after an update, ArkNAS starts them then.
- **"Made again without ArkNAS. Its settings here aren't used."** A container has the name of one from here, but somebody made it anew outside of ArkNAS, for example with a script. The settings that ArkNAS still has don't count for it.
- **"Remove …" removes both:** the container that runs, and the settings here. Its folders stay.
- **To manage it here again:** remove it, then bring the settings back under Apps, Uninstalled. Compare its folders and ports first: the new one may have others.

### Pages of a Compose group's containers

A Compose group has no settings per container, so its containers' pages are set in the group, under Values, Web pages, such as `http://[IP]:[PORT:8080]/`. What is set there wins over a label in the file (`org.arknas.webui`, or Unraid's `net.unraid.docker.webui`), so the file needn't be changed. If neither says one, and the container publishes exactly one TCP port that answers as a web page, that port is used; the field shows it with "(found)". Databases aren't asked.

## The network types

| Type | Meaning |
|---|---|
| Bridge | The usual one. Only the ports that you name can be reached |
| Host | It uses the server's network directly. For programs that look for devices at home |
| Custom: a network of your own | Containers in it find each other by name, and others don't |
| Custom: macvlan or ipvlan | It gets an address of its own in your home network |
| Container | That of another container, such as a VPN. Both have one address |
| None | It can't reach anything, and can't be reached |

You make networks under Docker, Networks. Images and volumes, beside it, shows what Docker keeps and what can be removed. The sizes at the top are shown at once from the last calculation; the server calculates them again in the background after 2 minutes, or after something was removed.

**Images that are left over:**

- **Without a name:** they are what is left after an update or a new build. ArkNAS removes them by itself once no container, not even a stopped one, has used them for 5 minutes.
- **With a name:** they stay until you remove them, because somebody may have kept one to go back to it. When you remove a container or group, "Also delete its image" takes its image along, if nothing else uses it.
- **"base of …":** a container's image was made from it, so Docker needs it.
- **Made on this server:** such an image can't be downloaded again. The page says so before it's removed.

## Templates

A template describes a container, so that others can use it too. You get one from any container: open it, then "What will be run", then "A template". Passwords, addresses and what belongs only to your server are left out.

It's a text file:

```
name = "photos"
image = "ghcr.io/example/photos:latest"
comment = "Shows the pictures of the family"
category = "Media"
web = "http://[IP]:[PORT:8080]/"
network = "bridge"
restart = "crash"
start = true

[pages]
project = "https://example.org/photos"

[[ports]]
outside = 8080
inside = 8080
protocol = "tcp"
title = "Its page"

[[folders]]
outside = "/mnt/user/appdata/photos"
inside = "/config"
title = "Its settings"

[[folders]]
outside = ""
inside = "/photos"
title = "Your pictures"
read_only = true
required = true

[[variables]]
name = "MODE"
value = "fast"
choices = ["fast", "careful"]
title = "How it makes previews"

[[variables]]
name = "PASSWORD"
value = ""
secret = true
required = true
```

| Entry | Meaning |
|---|---|
| `name`, `image` | What it's called here, and what is loaded |
| `comment`, `category`, `needs` | What it does, where it belongs, and what its author says that it needs |
| `icon`, `web` | Addresses of its picture and its page. `[IP]` and `[PORT:8080]` are filled in |
| `pages` | `project`, `support`, `more`, `registry` and `donate` |
| `network`, `more_networks` | `bridge`, `host`, `none`, or the name of a network. Others it's in as well |
| `ports` | `outside` is the server's port, `inside` the container's. `protocol` is `tcp` or `udp` |
| `folders` | `outside` is on the server, `inside` in the container. `read_only`, `follow` and `share` are the kinds of access |
| `variables` | `name` and `value`, `choices` if only some make sense, `secret` if it's hidden |
| `devices`, `labels` | As with Docker |
| `privileged`, `cpus`, `memory_mb`, `processes` | Privileged, which cores, and the most it may use |
| `options`, `command`, `shell` | More for "docker run", another command, and what its console begins with |
| `restart` | `crash`, `always` or `never` |
| `start`, `order`, `wait_seconds`, `stop_seconds` | Whether and when it starts, and how long it may take to end |
| `updates` | `yes`, `no`, or left out for what Docker's settings say |

A port, folder or variable can also have `title`, `help`, `required`, and `usual` for the value that you propose.

To use one, open Docker, Add, "A single container", and choose the file or its address at "Template". XML templates of the community can be read as well.

## Icons

Programs from the list bring their own. For others, choose "Change the icon …" in the container's menu, and upload one or give its address. An address works if it's on the internet, or on this server at a port that the container itself publishes, such as `http://server:8080/icon.png`; other addresses at home don't. An SVG at an address isn't converted: save it and upload it, it becomes a PNG then. The dialog says why an icon isn't used.

## Updates

The page Docker shows which containers have a newer image, and when it last looked. "Check for updates" looks now; "Update all (N)" updates groups, then containers, one after the other, and names those that failed. Stopped containers are updated too and stay stopped. With "Look for updates every day" (Docker, Settings) the server looks by itself. What it found is kept on the stick, so "Update available" stays after a restart until the container is updated. A check that gets no answer keeps what was found before, says "The last check failed", and is tried again after 15 minutes, then less often. Or update one, or let the server do it by itself under Docker, Settings. Programs can change their data with a new version, so have a backup of the App files: Docker, Backup takes every container's folders in them, also on a pool's top folder such as `/mnt/docker`.

## Its log

"Log" in a container's menu shows what it writes, live, from its last 1,000 lines on. A group shows all its containers together under "What all of them write", with a choice of one. Above the lines:

| Control | What it does |
|---|---|
| Only lines with … | Shows only lines with these words |
| Warnings and errors | Only lines with words such as error, failed, fatal or warning. They're also coloured in the full view |
| Times | The time of each line, in your time zone |
| Wrap | Long lines go on in the next line instead of scrolling sideways |
| Pause / Go on | Holds the view still while you read; it says how many lines came meanwhile |
| Download | Saves all lines that are there, as a text file |

A line on the left marks what went to stderr. That's often normal output, not an error. The view stops reading when it's closed. Anyone who may see Docker may see the logs.

## If it doesn't start

1. Choose "Log" in its menu. The last lines usually say why.
2. **A port is in use:** the form says so before it is saved; choose another one at the left. The list "Ports in use" in the form shows what is free.
3. **It may not write:** compare the user that it runs as with the owner of the folder.
4. **It began to fail after an update:** write the earlier version behind the image's name, such as `:1.4` instead of `:latest`. Bring back its folder from the backup too if its data has changed.
5. **A radio app can't open its RTL-SDR stick** ("usb_claim_interface error -6"): the kernel's TV driver has the stick. ArkNAS keeps those drivers (`dvb_usb_rtl28xxu`, `rtl2832_sdr`, `rtl2832`, `rtl2830`) off. If they were loaded again in an earlier version, they're under Tools, System drivers, "Changed by you": choose "Back to usual" there, and plug the stick in again.
