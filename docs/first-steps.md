# First steps

![The dashboard](images/dashboard.webp)

You have started the server and made the first user, as in the guide "Install ArkNAS". This is what most people do next. It takes about half an hour, and the Setup assistant under Tools goes through the same things.

## 1. Storage

Open Main. The guide "Storage: array, pools and shares" has every detail. There are two kinds, and you can have both:

| | Array | Pool |
|---|---|---|
| Good for | Films, photos, backups on large hard disks | Programs, machines and work files on SSDs |
| Disks | Of different sizes. Add one whenever you want | Best of the same size |
| When a disk breaks | One or two parity disks work out its files | Depends on the kind: a mirror, or ZFS with parity |
| Speed | That of one disk. The others can sleep | Faster, as several disks work together |

Disks that you use in the array or a pool are erased. Before that, the server names them and asks. Disks of another system that you want to keep as they are: open them under Main, as other drives.

**A common beginning:** the large disks in an array with one parity disk, and one or two SSDs as a pool for programs.

## 2. Shares

A share is a folder that others in your network see. Open Shares and choose "Make a share".

1. Give it a name, such as `films`.
2. Say where new files go: the array, or first to the fast pool and later, by the mover, to the array.
3. Say who may read and write.

On Windows, type `\\` and the server's name into the address line of the Explorer. On a Mac, choose "Connect to Server" in the Finder and type `smb://` and the name. From Linux it's SMB or NFS. More, and what helps if it fails, is in [Connect to your shares](network-shares.md).

## 3. People

Open Users. Everybody gets a name and a password of their own. The minimum password length is under Settings, User settings.

At "These pages", say what each may do here:

| Choice | What they can do |
|---|---|
| Administrator | Everything |
| May look | See the server's pages, and change nothing |
| No | Use shares, and the home page. The server's own pages stay closed |

## 4. Notifications

Open Settings, Notifications, and choose where messages go: by mail, to your phone, or to a chat. **Send a test message.** A server that can't tell you about a broken disk can't help you with it. How each service is set up is in [Notifications](notifications.md).

## 5. Programs

Open Apps, and choose one. Most need nothing more than a folder for your files. The guide "Apps and templates" says more.

## 6. Two copies

- Save the settings on another computer: Tools, Config.
- Make a backup of what you can't replace: the guide "Back up your files".

## 7. The home page

It has the programs of your house on one page, for everybody at home, without the server's own pages. Switch it on under Settings, Home page. There you also choose its theme, picture and what is on it.

**Server's theme** makes the page look as the server's pages do for you: your colours, light or dark, glass, and the holidays and seasons with their backgrounds, if you use them (Settings, Theme). It follows when you change them, and everybody sees it so, also without signing in. With **Each person's own**, whoever is signed in sees their own theme, and everybody else the Global theme. The others are looks of the home page alone.

Signed in, an administrator sees all apps that have a page, also those that others don't see, in the same look. **Arrange** puts them into groups by dragging (or select one and use the arrow keys); there the eye shows whether everybody sees an app, and containers without a page, such as databases, can be given one. **As others see it** shows the page without signing in.

![The home page](images/home.webp)

### Widgets

The page can have widgets. They're off until you add some, under Settings, Home page, **Widgets and preview**, or with **Arrange** on the administrator's page. Each page has its own: the administrator's page and the page for everybody. One widget can be on both (**Edit**).

The preview shows the page as it will be, with what the widgets show now, before you save. Drag a widget to where you like it: above, below or beside the apps, or with space around it. What is in the way moves aside. Drag its lower right corner to change its size; **Fit height** makes it as high as what is in it again. The apps are one box that you can move and make narrower too. Without a mouse, select a widget and use the arrow keys, with Shift for its size. **Arrange automatically** puts everything back in rows above the apps.

On a phone everything is in one column, in the same order. There the up and down buttons move a widget.

| Widget | Shows |
|---|---|
| Server status | Whether all is well, how long the server runs, how many apps run, the array, a running parity check |
| Storage | Free space of the array and each pool |
| System load | Processor load with the last hour as a line, its temperature, memory |
| Network | Traffic now. On the administrator's page also the addresses, and the public address if you choose it (known when Dynamic DNS is on) |
| Apps that need attention | Apps that don't start, stopped although they should run, or have an update |
| Notifications | The newest ones that aren't archived |
| Backups | Whether the planned backups worked, the last good one, the next |
| Drive health | The verdict of each drive's health history: good, watch or bad |
| Clock and weather | The time and date; with weather, the temperature and today's high and low at a place you give by latitude and longitude. The server asks open-meteo.com every 30 minutes; only the latitude and longitude are sent |
| Search | Searches the apps on the page, or the web with an address such as `https://duckduckgo.com/?q=%s` |
| Bookmarks | Links you add |
| Pi-hole | Requests and how many were blocked in the last 24 hours, from the Pi-hole linked under Settings, Local names |
| Now playing | What plays on Jellyfin or Plex, with an API key |
| Downloads | Speed and active downloads of qBittorrent, Transmission or SABnzbd |

The page for everybody never shows addresses, keys, the server's version or who watches something. Apps, notifications, backups, drives, what plays and what downloads only say how many there, unless "Everybody sees the names in it" is on. Keys and passwords of the programs are kept on the server in a file only the system can read; they're never shown again. What the widgets show is asked at most every 10 seconds to 30 minutes, depending on the widget, and only while a page with them is open and in front.

## The history of values

The clock on the tiles Processor, System, Interface and on each pool's tile opens its history: processor load and temperature, power (the processor's own measure, graphics cards and the UPS, where there are), memory, network traffic, and each pool's space and reading and writing. Choose 1 hour, 1 day, 1 week, 1 month or 1 year. Values are measured each minute, kept each minute for a day, as 5-minute averages for a month and as hourly averages for a year.

They're kept in the folder `history` of the system folder (Settings, System folder), never on the boot stick. Each value is one file of 77 KB that never grows. Every 15 minutes only what changed is written, a few hundred bytes for all of them, and not while the drives there sleep (then at most once a day). Until its pool is open, the values stay in memory. Settings, System folder shows how much room it takes.

## How saving works

On most pages nothing happens until you press the button at the bottom that names what has changed. Anything that erases or stops something asks once more and says what will be lost.
