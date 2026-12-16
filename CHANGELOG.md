# Changes

## 0.3.1

Not for daily use yet. Tested in emulated PCs and on one real computer.

- When coming from Unraid, a UPS at USB or in the network is taken over with its limits for shutting down. Sharing it with other computers starts off.
- The connection sign at the bottom is a green or red dot.
- "Stop timeout (seconds)" for Docker, and "App files" on the Apps page as in Docker's settings.
- Shorter pages: the notes under the CPU pinning table and an NFS line that said nothing are gone.

## 0.3.0

Not for daily use yet. Tested in emulated PCs and on one real computer.

- Settings carry a format number. While the other copy on the stick is older, settings are saved in a form it reads, so going back always works, and changes made there are kept when updating again.
- A UPS at a serial port isn't supported any more; use USB or the network. A server set up with one starts without a UPS and says so in its log. When coming from Unraid, a serial UPS isn't taken over.
- Shorter pages: help texts that said the obvious are gone from the settings, Tools, Plugins, Docker backup, VPN, firewall, power, SMB, NFS, logs, display, notifications, console and Nvidia pages.
- Clearer names, for example SMB and NFS columns on Shares (enabled or disabled), Server's Network Name, Server Addresses, Static routes, Internet Connection, Access to this server, Allow VPN access to this server, Another Server, Power switch, Graceful shutdown, Global theme, Schedule and Docker Backup folder.
- The Installed list of Plugins shows names only. Menus open above the page instead of being cut off. The save bar names what isn't saved in the chosen language.
- The keyboard example on the Console page is gone; the layouts stay.
- Fixed: the word "Format" was translated as a verb; "key" on a keyboard was translated as a lock's key.
- The guides were checked against every page, and now cover all of Tools. A guide on going back between versions.
- A new test runs the server's own VPN and Tailscale together.

## 0.2.0

Not for daily use yet. It's tested in emulated PCs, and on a first real computer: an Intel PC with an Nvidia RTX 3080 and a USB SSD.

**New**

- Apps and plugins come from lists on GitHub instead of being in the system: ArkNAS's own at https://github.com/pingpongshow/arknas-apps, and any others the owner adds under Apps, Sources. Lists are fetched once a day and kept for times without the internet; a file can be brought by hand.
- A first plugin in the list: Site watch.
- 18 more programs in the list, among them Grafana, Gitea, Vaultwarden, AdGuard Home, PhotoPrism, Navidrome, Stirling PDF and Audiobookshelf. A guide says how to add one: Tools, Guides, Adding a program or a plugin.
- Programs keep their standard ports. If one is taken, by another container or by the server, the install page and the container's form say by whom and propose a free port, and nothing is made until it is changed. The server refuses such a container or Compose group too.
- The page of a container has all settings: access of each folder, values to choose from, host name, the user it runs as, shared memory, name servers, processor cores to click on, several networks, and everything about Tailscale.
- Templates: any container can be saved as one, without its secrets, and used on another server. XML templates of the community can be read too.
- The home page has a look of its own: ten ready-made ones, your own colours or picture, size and form of the icons, and a clock.
- Plugins are installed from a list: Nvidia's driver, tools for Intel and AMD graphics, and Tailscale. Only what is installed has a page.
- Programs from the list bring their own icon, and any container can get one.
- German, Spanish and French for all pages, and for nearly everything that the server says there or sends by email. The translations were made by a computer: corrections are welcome.
- A button to browse the plugins that can be installed.
- Guides for first steps, trying without risk, storage, virtual machines, accounts and security, updates, every settings page, apps and templates, and plugins. On GitHub they come with pictures.

**Changed**

- Somebody who guesses passwords can no longer keep the owner out.
- Looking for newer versions of Python libraries works with the real pip.
- The pages start with http://, unencrypted. https:// is one switch under Settings, Management access, and a change there has to be confirmed at the new address within two minutes. An empty file `setup/https.txt` on the stick gives https:// from the first start.
- Only strong encryption for the pages when https:// is on.
- The services no longer keep connections to each other open. After some days, the server could have stopped answering.
- The page "Who did what" is gone. Who signed in, or tried to, is in the log viewer.
- A new server no longer asks for a code from its screen. Whoever opens its pages first chooses the administrator, so do that soon after the first start.
- The minimum password length for the pages is a setting under Users, 8 characters by default (was 10).
- Shorter, plainer texts on the pages, for people who know their way around a computer.

**Fixed on real hardware**

- An update on trial checked the pages at https:// although they were at http://, so it restarted the server after five minutes, and the old version came back.
- With pools but no array, folders without settings of their own, such as the one for packages, said "no space left". Their files now go to the first pool.
- Nvidia cards stayed at full power when idle (about 100 W). The driver now keeps them in its power-saving mode (about 10 W).
- Fans and voltages of many MSI motherboards are shown. Their chip is only read, so the motherboard keeps control of their speed, and the page says so.
- USB cases with an NVMe drive inside report its health, and SSDs in USB cases are no longer taken for hard disks.
- Samba's log file had no folder, and forwarding windows over SSH is off.
- An emptied array can be left empty: "config new" with no disks keeps the old layout to bring back.
- At the start, containers that use the Nvidia card could start before its driver was loaded, and failed. They now wait for it.

## 0.1.0

The first version that could be started: array, pools, shares, containers, virtual machines, backups, VPN, updates that undo themselves, and moving from Unraid.
