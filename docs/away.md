# Reach your server from away

Never open the ports of the server's own pages, SSH or the shares in your router. Programs search the whole internet for open ones, day and night. Take one of these ways instead.

## Which way?

| Way | Good for | You need |
| --- | --- | --- |
| VPN (WireGuard) | Your own phones and computers | One UDP port open in your router |
| Tailscale | The same, also if your internet provider doesn't give you an address of your own | An account at Tailscale, or a Headscale server of your own |
| Public addresses | A page for people without any app, such as a photo album | A domain, and ports 80 and 443 passed on to the server |

## VPN

1. Open Settings, VPN, and choose "Allow VPN access to this server".
2. In your router, pass on (forward) the UDP port shown under Port to this server.
3. Choose "Add a device …", give it a name, and say what it may reach.
4. Scan the square code with the WireGuard app on your phone, or save the file for a computer.

The page can check whether your home has an address that is reached from outside. If it doesn't, take Tailscale.

The VPN and Tailscale can run at the same time, but you usually need only one of the two. The page says so while Tailscale is running.

**Dynamic DNS:** most home lines get another public address now and then. Settings, Dynamic DNS keeps a name such as `home.duckdns.org` pointing at it, with DuckDNS, Cloudflare, No-IP, Dynu, deSEC or any provider that uses the dyndns2 way. Every 5 minutes the server asks several public services (ipify, icanhazip, Amazon, ident.me) for the address, and takes it when two agree; only a change is passed on, and every name also once a week so that free names don't expire. Tokens stay on the server and are never shown again. If a name can't be updated three times in a row, a notification says so. Once a name works, the VPN page offers it as "Address of your home, seen from outside".

Every device gets a key of its own. If a phone is lost, remove only this one.

The tab Another Server makes a tunnel to another server and lists it under Other servers. Through a provider leads the whole server, or only chosen containers, out through a VPN company.

## Tailscale

1. Install the Tailscale package under Plugins, and switch it on under Settings, Tailscale.
2. Open the page to sign in, and allow the server.
3. Install the Tailscale app on your phone or computer, and sign in with the same account.

Its pages say which networks this server offers to your devices, and what can be reached on this server that way: these pages, shares, or both.

**Only one container.** A container can be a device of its own at Tailscale. Switch on "Use Tailscale" in its settings, under Network and ports. Then you can share your films with somebody, and they see nothing else of your server. Sign it in under Settings, Tailscale, Containers.

## A page for everybody

Settings, Public addresses lets chosen names under Local names, such as `photos.example.com`, be reached from the internet. Only for pages strangers must reach. Passing ports 80 and 443 on in your router is at your own risk; for your own people, use the VPN or Tailscale.

- The name has to lead to your public address: a record at your domain's provider, or Dynamic DNS.
- Each name gets a certificate from Let's Encrypt that every browser trusts. It's renewed by itself about 30 days before it ends (they last 90 days). The page shows for each name until when it's valid, when it was got, and the last error. If renewing fails and the end is two weeks away, a notification says so.
- How the name is proved: **Port 80** (Let's Encrypt fetches a file over http://, so the router has to pass port 80 on), or a record in the name's DNS at **Cloudflare**, **DuckDNS** or **deSEC**, with the token that Dynamic DNS keeps for the same provider. The DNS way needs no open port and works when the provider blocks port 80. A Cloudflare token needs Zone, DNS, Edit.
- Who may use each name: **Everybody**; **Those with an account here**, who sign in with an ArkNAS account first, on a small page of the same name; or **Only at home and over the VPN**.
- While it's on, the server's own pages and every other name answer only at home (private addresses and the server's own networks, also IPv6) and over the VPN or Tailscale. Visitors from the internet get "Not open to the internet". "Also the server's own pages from the internet" changes that; it's off and should stay off.
- It needs https:// for the server's pages (Settings, Management access). http:// requests to a public name are sent on to https://.
- "Use the test service of Let's Encrypt" is for trying a setup: its certificates aren't trusted, but it allows many more tries.
- The account key and the certificates are kept only on the server and are left out of backups of the settings; a new server simply gets new ones.

A proxy container, such as Caddy, Traefik or Nginx Proxy Manager, also works; then don't switch Public addresses on, so that the two don't both want ports 80 and 443. Either way:

- Offer only pages that have a sign-in of their own, with long passwords and a second factor.
- Never offer the server's own pages that way.
- Put these containers into a network of their own, so that they can't reach the rest of your home.
- Keep them up to date. Docker's page shows which have updates.

## If you lock yourself out

Connect a screen and a keyboard to the server and restart it. In the menu at the start, choose "ArkNAS: reset the network and the firewall". Nothing else is changed.
