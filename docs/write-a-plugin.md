# Write a plugin

A plugin is a container with a description. The owner of the server sees what it wants, agrees, and then it gets that and nothing else.

## Do you need one?

- A program with a page of its own is best as an ordinary container in the app store.
- A plugin is right if it has to ask the server something, show a tile on the dashboard, or send messages to the owner.

## The description

A text file that ends in `.toml`, at an https address:

```
schema = 1
id = "room-climate"
name = "Room climate"
version = "1.2.0"
author = "Sam Example"
about = "Shows the temperature of the room where the server is."
home = "https://example.org/room-climate"
image = "ghcr.io/example/room-climate:1.2.0"
tile = "Room"

[needs]
api = ["storage:read"]
notices = true
keep = true

[[needs.devices]]
path = "/dev/ttyUSB0"
why = "The sensor is connected there"

[[settings]]
key = "TOO_HOT"
title = "Warn above this temperature"
kind = "number"
usual = "35"
```

| Entry | Meaning |
|---|---|
| `page` | The port in the container where the plugin has a page of its own |
| `tile` | The title of its tile on the dashboard |
| `memory_mb` | The most memory it may use. 512 if you leave it out |
| `needs.api` | What it may ask the server, such as `storage:read` or `apps:read` |
| `needs.network` | The internet and the home network. Without it, the container has no network at all |
| `needs.notices` | It may send messages to the owner |
| `needs.keep` | A folder of its own at `/data` |
| `needs.folders` | Folders of the server, each with `inside`, `why`, and `write = true` if it changes files. The owner chooses which folder it is |
| `needs.devices` | Hardware, each with `path` and `why` |
| `needs.host` | Full control of the server, with the reason. Owners are warned clearly |
| `settings` | What the owner can set. The container gets each as an environment variable. Kinds are `text`, `number`, `yes`, `secret` and `choice` |

Ask for as little as you can. If a new version wants more, the owner has to agree again.

## Talk to the server

The container finds a socket at the path in the variable `ARKNAS_API`. It speaks HTTP, and needs no password:

```
curl --unix-socket "$ARKNAS_API" http://server/api/v1/plugin
```

| Request | What it does |
|---|---|
| `GET /api/v1/plugin` | Its name here, and the version of ArkNAS |
| `PUT /api/v1/plugin/tile` | Sets the tile: `{"lines": [{"name": "Now", "value": "24 °C", "kind": "good"}]}` |
| `POST /api/v1/plugin/notice` | Sends a message: `{"key": "hot", "level": "warning", "title": "It's hot in the room"}` |
| `GET /api/v1/openapi.json` | Describes everything else. It needs `system:read`. The plugin can use what its `needs.api` covers |

`kind` is `good`, `warn` or `bad`, or can be left out. A line can also have `percent`.

## Offer it to everybody

Put the description into a list, such as ArkNAS's own: https://github.com/pingpongshow/arknas-apps. Its README says how. Every server with that list then shows the plugin at Plugins, Available.

## Try it

Open Plugins, Available, "Add by address …", and paste the description. No address is needed for that.

## Bring a plugin over from Unraid

1. List what it does to the system. Most plugins only read something, show it, and run a command now and then.
2. Put the program in a container. PHP pages can stay PHP with a small web server on `page`.
3. Replace reading `/var/local/emhttp` and calling `mdcmd` with requests to the server.
4. Replace `notify` with `POST /api/v1/plugin/notice`, and `.cfg` files with `settings`.
5. Use icons and names of your own. Don't copy Unraid's files.
