# Reach your server from away

Never open the ports of the server's own pages, SSH or the shares in your router. Programs search the whole internet for open ones, day and night. Take one of these ways instead.

## Which way?

| Way | Good for | You need |
| --- | --- | --- |
| VPN (WireGuard) | Your own phones and computers | One UDP port open in your router |
| Tailscale | The same, also if your internet provider doesn't give you an address of your own | An account at Tailscale, or a Headscale server of your own |
| A proxy container | A page for people without any app, such as a photo album | A domain, and ports 80 and 443 open for the proxy alone |

## VPN

1. Open Settings, VPN, and switch it on.
2. Open the UDP port that is shown there in your router, and lead it to this server.
3. Choose "Add a device …", give it a name, and say what it may reach.
4. Scan the square code with the WireGuard app on your phone, or save the file for a computer.

The page can check whether your home has an address that is reached from outside. If it doesn't, take Tailscale.

Every device gets a key of its own. If a phone is lost, remove only this one.

## Tailscale

1. Install the Tailscale package under Plugins, and switch it on under Settings, Tailscale.
2. Open the page to sign in, and allow the server.
3. Install the Tailscale app on your phone or computer, and sign in with the same account.

Under its settings you choose whether the server also leads to your home's network, and which of its parts can't be reached that way.

**Only one container.** A container can be a device of its own at Tailscale. Switch on "A device of its own" in its settings, under Network and ports. Then you can share your films with somebody, and they see nothing else of your server. Sign it in under Settings, Tailscale, Containers.

## A page for everybody

Set up a container with a proxy, such as Caddy, Traefik or Nginx Proxy Manager. Only its two ports are opened in your router. Then:

- Offer only pages that have a sign-in of their own, with long passwords and a second factor.
- Never offer the server's own pages that way.
- Put these containers into a network of their own, so that they can't reach the rest of your home.
- Keep them up to date. Docker's page shows which have updates.

## If you lock yourself out

Connect a screen and a keyboard to the server and restart it. In the menu at the start, choose "ArkNAS: reset the network and the firewall". Nothing else is changed.
