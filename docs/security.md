# Accounts and security

![Management access](images/access.webp)

## Users and roles

![Users](images/users.webp)

Users, "Add a user". Each person gets their own name and password.

| These pages | Can do |
|---|---|
| Administrator | Everything |
| May look | See the pages, change nothing. Secret values stay hidden |
| No | Shares and the home page only |

**Passwords:** the minimum length for the pages is set under Settings, User settings (4–64, default 8). Existing passwords stay valid until they're changed. Passwords for shares are kept separately.

**Signing in:** Settings, User settings, "Sign out after" says how long a sign-in lasts without use (12 hours by default, up to 30 days). A sign-in lasts at most 30 days in any case. It outlasts a restart of the server and closing the browser: the browser keeps a cookie that only these pages can read (HttpOnly, SameSite, and Secure with HTTPS), and the server keeps only a hash of it, in memory and on the stick (written when someone signs in or out, at most once an hour while it's used, and at shutdown). Backups and downloads of the settings leave the sessions out, so restoring one never brings back old sign-ins. Signing out, ending a session under Settings, Account, or changing the password ends it at once.

**Second factor:** each person can turn it on under Settings, Account, Second factor, with any authenticator app. Keep the one-time recovery codes. Sign-in is throttled after failed attempts.

## Management access

Settings, Management access, on the tabs Access and API:

| Section | What it sets |
|---|---|
| Server Addresses | The addresses the pages answer at, to copy |
| HTTPS | "Use HTTPS" and its port. "Also answer on HTTP" redirects to HTTPS |
| Certificate | Self-signed by default and renewed automatically. "Use your own …" for a certificate of your domain |
| Terminal in the browser | Allow administrators in-browser terminal access, for the server and each container. It stays connected while nothing is typed, and a terminal whose window is closed goes on for 2 hours, so you can open it again |
| SSH | On or off, port, keys, and optionally a password. You sign in as root |
| API (tab) | Keys for programs such as Home Assistant. Each key can only do what you allow |

For HTTPS from the first start: an empty file `setup/https.txt` on the stick.

## API keys for programs

Settings, Management access, API: switch on **Enable API access**. **Address for programs** is the server's address with `/api/v1`.

1. **Make a key …**: what it is for, when it ends, and **What it may do**, such as reading Docker but not changing it.
2. Copy the key at once. It isn't shown again.
3. The program sends it as `Authorization: Bearer KEY`. The dialog shows a first try with curl.

**Refused** lists the last requests that weren't allowed: which key, from where, and why not. "End it …" stops a key at once. `GET /api/v1/openapi.json` describes every route; it needs `system:read`.

## Firewall

Settings, Firewall, "Access to this server" decides who reaches the server's own pages, shares and services: only your home network and the VPN (the usual choice), every computer that gets through the router, or nobody is kept out (no firewall). "Other networks that count as home" adds networks; private networks always count. "More open ports" is only for programs that run on the server outside of containers. "What is let through" lists each service, its ports and for whom. Ports of the VPN and Tailscale are open for everybody, as they have keys of their own.

## From outside

Never forward the ports of the pages, SSH or shares in your router. Use the VPN or Tailscale; see the guide "Reach your server from away".

## Locked out

Connect a screen and keyboard and restart. The boot menu has:

- **"ArkNAS: forgotten password"**: the screen shows a one-time code; set a new password with it on the sign-in page. The second factor is turned off.
- **"ArkNAS: reset the network and the firewall"**: network settings back to DHCP, firewall rules reset. Can be undone under Tools, Config for 30 days.

## Who did what

Sign-ins, failed attempts and changes are in the log viewer (Tools, Log viewer).

## Report a weakness

Found a security hole? [Report it privately](https://github.com/pingpongshow/ArkNAS/security), not as a public issue.

## Updates and signing

Updates, plugins and packages are signed, and the server refuses unsigned ones. Kernel modules are signed and the kernel refuses others.

Some versions only bring fixes from Debian, such as 1.2.3 after 1.2.2. ArkNAS itself, its kernel and ZFS stay the same in them. GitHub builds and tests these versions in public ([the job](https://github.com/pingpongshow/ArkNAS/blob/main/.github/workflows/corrections.yml)). It has no key: a version is signed elsewhere, and only after a person has approved it. The file `build.json` of a release names every package in it.
