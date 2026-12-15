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

**Passwords:** the minimum length for the pages is set under Users, Passwords (4–64, default 8). Existing passwords stay valid until they're changed. Passwords for shares are kept separately.

**Second factor:** each person can turn it on under My account, Second factor, with any authenticator app. Keep the one-time recovery codes. Sign-in is throttled after failed attempts.

## Management access

Settings, Management access:

| Section | What it sets |
|---|---|
| HTTPS | Use HTTPS, ports for HTTP and HTTPS, "Sign out after". With HTTPS on, HTTP can redirect to it |
| Certificate | Self-signed by default and renewed automatically. "Use your own …" for a certificate of your domain |
| Terminal in the browser | Allow administrators in-browser terminal access, for the server and each container |
| SSH | On or off, port, keys, and optionally a password. You sign in as root |
| API | Keys for programs such as Home Assistant. Each key can only do what you allow |

For HTTPS from the first start: an empty file `setup/https.txt` on the stick.

## Firewall

Settings, Firewall decides which computers may reach which service. Everything from outside your home network is closed at first. A service that is switched off can't be reached either way.

## From outside

Never forward the ports of the pages, SSH or shares in your router. Use the VPN or Tailscale; see the guide "Reach your server from away".

## Locked out

Connect a screen and keyboard and restart. The boot menu has:

- **"ArkNAS: forgotten password"**: the screen shows a one-time code; set a new password with it on the sign-in page. The second factor is turned off.
- **"ArkNAS: reset the network and the firewall"**: network settings back to DHCP, firewall rules reset. Can be undone under Tools, Config for 30 days.

## Who did what

Sign-ins, failed attempts and changes are in the log viewer (Tools, Log viewer).

## Updates and signing

Updates, plugins and packages are signed, and the server refuses unsigned ones. Kernel modules are signed and the kernel refuses others.
