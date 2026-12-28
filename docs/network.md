# Network

![Network](images/network.webp)

Most homes need nothing here: with a cable to the router, the server gets its address by itself. This guide is about a fixed address, several cables, VLANs, Wi-Fi and a proxy.

## You can't lock yourself out

When you save under Settings, Network, the new settings are tried. **If you don't confirm them within two minutes, the old ones come back.** If the page stops answering, open the server at its new address and confirm there.

If the server can't be reached any more: connect a screen and a keyboard, restart, and choose "ArkNAS: reset the network and the firewall" in the boot menu.

## A fixed address

The simplest way is in your router: tell it to always give the server the same address. Then nothing has to be set here.

To set it here:

1. Settings, Network, Connections. At "IPv4 address" choose "my own".
2. Enter the address with the size of the network, such as `192.168.1.5/24`, and the router, such as `192.168.1.1`. Take an address that the router doesn't give to others.
3. Under "DNS and Routes", choose "manual" and enter a name server, such as the router's address.
4. "Try it …", and confirm.

## Several cards as one

Tick more than one card in a connection, and choose how they work together:

| Kind | Good for | The switch |
|---|---|---|
| One works, the others wait for a fault | Safety. The usual choice | Any |
| All together (LACP) | More speed for several computers at once | Has to be set up for it |
| Share the work | The same, without a special switch | Any |

One single copy isn't faster with two cables. For that you need a faster card, or for SMB "Let one computer use several connections at once".

## Machines and containers in your network

"Let virtual machines and containers join" makes a bridge, such as `br0`. Machines that use it get an address from your router like real computers. For containers, see "The network types" in [Apps and templates](apps.md).

## VLANs

A VLAN separates networks on one cable. Router and switch have to know them.

1. In the connection, add a VLAN and enter its number, as in the router.
2. Say whether the server gets an address in it. With "none", only machines and containers use it.
3. "Virtual machines can join" makes a bridge for it, such as `br0.20`.

Under "Whitelist", below the connections, you say over which connections each service answers, such as the pages only in your own network and not in the one for guests.

## Wi-Fi

Tick a wireless card, choose the network and enter its password. Enter your country too, such as `US`, or many 5 GHz networks aren't found. A cable is preferred when it's connected, and machines and containers can't get addresses of their own over Wi-Fi. For a server, a cable is better.

## Name servers and routes

- **DNS:** "manual" replaces the router's. If a Pi-hole on this server is the only one, the server has no names while Docker is off, so add a second.
- **Domains to look in:** then `printer` also finds `printer.home.arpa`.
- **Static routes:** only if another router than yours leads to a network.

Don't raise "Largest packet" unless every device and switch in the network has the same value. Otherwise some connections hang.

## A proxy

"Internet Connection" is for networks that only reach the internet through a proxy. Updates, apps, messages, Docker and Tailscale use it, and computers at home are still asked directly. "Test the internet" says whether it works.

## If it's slow or breaks off

Open "Details" of the card. It says when the card could be faster than the connection, and counts damaged packets. Try another cable first, then another port of the switch.
