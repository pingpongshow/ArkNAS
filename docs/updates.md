# Updates

ArkNAS keeps two copies of the system on the stick. An update goes into the copy that isn't running, so the running one stays as a way back.

## Update the system

1. Tools, Update OS. The server looks for a new version once a day; "Look again" asks now.
2. Read "What to know before".
3. Choose when to restart: "Restart now …", "Tonight at …", or "Don't restart by itself".

No internet on the server? Download the `.update` file elsewhere and choose "Install from a file …". Only files signed by the makers of ArkNAS are accepted.

## The first start after an update

The new version runs **on trial** for a few minutes. If the pages, storage or services don't come up, the server goes back to the previous version by itself. After three failed starts it does the same.

Your settings are kept as they were before the update, so going back returns to them.

## Go back to the previous version

Settings carry a format number, so going back keeps working. While the other copy on the stick is older, settings are saved in a form it reads, and the newer version keeps its own copy. Changes you make in the older version are kept when you update again. If a version finds settings from a newer version that it can't read, it starts without them and changes nothing on the stick: start the newer version again.

- Tools, Update OS, under "Versions on this server".
- Or at the start, choose "ArkNAS: the other copy" in the boot menu.

## Plugins, packages and containers

- **Plugins** (Nvidia driver, graphics tools, Tailscale): Plugins, "Look for updates". They come from [their own project](https://github.com/pingpongshow/arknas-plugins), so they can be newer than your ArkNAS. A driver package is built for exactly one kernel; the matching one is fetched before a system update starts.
- **Containers:** Docker shows which have updates. Each container can update by itself (its "Start and updates" settings), with a minimum age for new versions. If a new version fails to start, the old one keeps running.
- **App lists:** checked once a day; Apps, Sources.

## Where updates come from

Tools, Update OS, "Address for updates". Change it only if you run your own update server.
