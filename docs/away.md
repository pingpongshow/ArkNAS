# Reach your server from away

Never open the ports of the server's own pages, SSH or the shares in your router. Programs search the whole internet for open ones, day and night. Take one of these ways instead.

## Which way?

| Way | Good for | You need |
| --- | --- | --- |
| VPN (WireGuard) | Your own phones and computers | One UDP port open in your router |
| Tailscale | The same, also if your internet provider doesn't give you an address of your own | An account at Tailscale, or a Headscale server of your own |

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

## A page for people without any app

ArkNAS itself opens nothing to the internet. For friends and family, share one container over Tailscale, as above: they reach that program and nothing else of your server.

If you once used Public addresses, which is gone: your names answer only at home and over the VPN or Tailscale now, and the server refuses visitors from the internet. Take the forwarding of ports 80 and 443 out of your router.

## If you lock yourself out

Connect a screen and a keyboard to the server and restart it. In the menu at the start, choose "ArkNAS: reset the network and the firewall". Nothing else is changed.
