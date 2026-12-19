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

On Windows, type `\\` and the server's name into the address line of the Explorer. On a Mac, choose "Connect to Server" in the Finder and type `smb://` and the name. From Linux it's SMB or NFS.

## 3. People

Open Users. Everybody gets a name and a password of their own. The minimum password length is set there too, under Passwords.

At "These pages", say what each may do here:

| Choice | What they can do |
|---|---|
| Administrator | Everything |
| May look | See the server's pages, and change nothing |
| No | Use shares, and the home page. The server's own pages stay closed |

## 4. Notifications

Open Settings, Notifications, and choose where messages go: by mail, to your phone, or to a chat. **Send a test message.** A server that can't tell you about a broken disk can't help you with it.

## 5. Programs

Open Apps, and choose one. Most need nothing more than a folder for your files. The guide "Apps and templates" says more.

## 6. Two copies

- Save the settings on another computer: Tools, Config.
- Make a backup of what you can't replace: the guide "Back up your files".

## 7. The home page

It has the programs of your house on one page, for everybody at home, without the server's own pages. Switch it on under Settings, Home page. There you also choose its theme, picture and what is on it.

Signed in, an administrator sees all apps that have a page, also those that others don't see, in the same look. **Arrange** puts them into groups by dragging (or select one and use the arrow keys); there the eye shows whether everybody sees an app, and containers without a page, such as databases, can be given one. **As others see it** shows the page without signing in.

![The home page](images/home.webp)

## How saving works

On most pages nothing happens until you press the button at the bottom that names what has changed. Anything that erases or stops something asks once more and says what will be lost.
