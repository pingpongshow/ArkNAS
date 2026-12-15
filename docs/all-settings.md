# The settings, page by page

![Settings](images/settings.webp)

Everything here is under Settings. Can't find something? Press the magnifying glass at the top and type a word. The search also knows other names for things.

You don't have to change any of this to begin. The usual values are good for most homes.

## System settings

| Page | What it's for |
|---|---|
| Server | Its name, what is written below it, and its name in the network |
| Date and time | Time zone, and the servers that set the clock |
| Management access | HTTPS or HTTP, ports and certificate of these pages, the terminal in the browser, SSH, API keys, and when people are signed out |
| Network | Cards, several cards as one, VLANs, addresses, name servers, wireless. A change is undone by itself if you can't reach the server afterwards |
| Disk settings | Starting the array, when disks sleep, limits for heat and space, parity checks, the mover, ZFS memory |
| Share settings | Which disks shares may use, and what a new share begins with |
| Docker | Where its files are, limits, networks, updates, Compose |
| Virtual machines | Their folders, what happens at shutdown, drivers for Windows |
| Schedules | All that runs by itself, in one list, with the next 24 hours |
| Boot options | Own options for the kernel, and the start menu |
| CPU pinning | Which container or machine may use which part of the processor |
| Power | Speed of the processor, what the button at the computer does, and sleep. The server never sleeps by itself |
| UPS | A battery that keeps the server going, and when it switches off |
| Temperatures and fans | Sensors, and a curve for each fan |
| Fine tuning | How much is kept in memory before it's written, and memory for connections |
| Encryption keys | How encrypted disks are opened: a passphrase, a file, or another server |
| Python | Sets of libraries for your own scripts |

## Network services

| Page | What it's for |
|---|---|
| SMB (Windows and Mac) | Shares for Windows, Mac and phones, Time Machine, a company's domain |
| NFS (Linux) | Shares for Linux and for other servers |
| Logs | Send the log to another computer, or receive those of others |
| Local names | Names such as `films.home` for programs, with Pi-hole or by themselves |
| Firewall | Who may reach what. Everything from outside your home is closed at first |
| VPN | WireGuard for phones and other homes |
| Tailscale | Once its plugin is installed |

## User preferences

| Page | What it's for |
|---|---|
| My account | Password, second factor, picture, and where you are signed in |
| Display | Colours, light or dark, language, how numbers and dates are written. Each person has their own |
| Notifications | What is told, when, and where to |
| Console | Keyboard and screen of the server itself, and the terminal in the browser |
| Home page | The page for everybody at home, and its theme |

Users have a tab of their own at the top, with the minimum password length. Installed plugins with settings appear in a fourth group, Installed plugins.

## Good to know

- **Less power:** let hard disks sleep after 30 minutes under Disk settings, and keep programs on an SSD pool, so they don't wake them.
- **Own ports:** if a program wants port 80 or 443, move the server's own pages under Management access first.
- **Locked out?** The guide "When something goes wrong" has the way back in. It needs only a screen and a keyboard.
- **Undo:** under Tools, Config, you can go back to earlier settings.
