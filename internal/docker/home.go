package docker

import (
	"cmp"
	"context"
	"fmt"
	"net/netip"
)

// An address of its own at home: a container in a network of the kind "macvlan" or "ipvlan" is
// a device of its own in the server's network at home. Its ports are on its own address, not on
// the server's, so they don't need to be free on the server. The server's firewall doesn't stand
// before it, and the server reaches it only if Reach is on.

// HomeNet is the first network that gives containers an address of their own at home.
func (m *Manager) HomeNet() (Network, bool) {
	for _, n := range m.Settings().Networks {
		if (n.Driver == "macvlan" || n.Driver == "ipvlan") && !n.Internal {
			return n, true
		}
	}
	return Network{}, false
}

// homeNet is the network of that kind with this name.
func (m *Manager) homeNet(name string) (Network, bool) {
	for _, n := range m.Settings().Networks {
		if n.Name == name && (n.Driver == "macvlan" || n.Driver == "ipvlan") {
			return n, true
		}
	}
	return Network{}, false
}

// Own says whether a container is in such a network, so that its ports aren't the server's.
func (m *Manager) Own(a App) bool {
	_, ok := m.homeNet(a.Network)
	return ok
}

// taken are the addresses in a network that aren't free: the server's, the router's, those of
// devices that the server has heard of, and those of other containers.
func (m *Manager) taken(n Network, but string) map[netip.Addr]string {
	out := map[netip.Addr]string{}
	put := func(s, who string) {
		if a, err := netip.ParseAddr(s); err == nil {
			if _, ok := out[a]; !ok {
				out[a] = who
			}
		}
	}
	put(n.Gateway, "the router")
	for _, l := range m.Host.Lans() {
		if p, err := netip.ParsePrefix(l.Address); err == nil {
			put(p.Addr().String(), "the server")
		}
		put(l.Gateway, "the router")
		for _, x := range l.Near {
			put(x, "another device")
		}
	}
	m.mu.Lock()
	for name, a := range m.apps {
		if name != but && a.Network == n.Name {
			put(a.Address, name)
		}
		for _, l := range a.Links {
			if name != but && l.Network == n.Name {
				put(l.Address, name)
			}
		}
	}
	m.mu.Unlock()
	return out
}

// FreeAddress proposes an address in the network that nobody seems to use: in its range if it
// has one, from the top. It isn't asked for yet.
func (m *Manager) FreeAddress(n Network) string {
	p, err := netip.ParsePrefix(cmp.Or(n.Range, n.Subnet))
	if err != nil || !p.Addr().Is4() {
		return ""
	}
	in, err := netip.ParsePrefix(n.Subnet)
	if err != nil {
		return ""
	}
	used := m.taken(n, "")
	last := broadcast(p)
	for a, i := last.Prev(), 0; p.Contains(a) && i < 4096; a, i = a.Prev(), i+1 {
		if _, ok := used[a]; !ok && in.Contains(a) && a != in.Masked().Addr() && a != broadcast(in) {
			return a.String()
		}
	}
	return ""
}

func broadcast(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().As4()
	n := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	n |= 1<<(32-p.Bits()) - 1
	return netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
}

// CheckAddress says why a container can't have its address in a network at home: it has to be
// in the network, and nobody else may have it. A device that answers to it has it.
func (m *Manager) CheckAddress(ctx context.Context, a App, was string) error {
	n, ok := m.homeNet(a.Network)
	if !ok || a.Address == "" {
		return nil
	}
	m.mu.Lock()
	old, had := m.apps[was]
	m.mu.Unlock()
	if had && old.Network == a.Network && old.Address == a.Address {
		return nil // it has it already
	}
	ip, err := netip.ParseAddr(a.Address)
	in, e2 := netip.ParsePrefix(n.Subnet)
	switch {
	case err != nil || !ip.Is4():
		return fmt.Errorf("%q isn't an address such as 192.168.1.50", a.Address)
	case e2 != nil || !in.Contains(ip):
		return fmt.Errorf("%s isn't in the network %s (%s)", ip, n.Name, n.Subnet)
	case ip == in.Masked().Addr() || ip == broadcast(in):
		return fmt.Errorf("%s is the address of the network itself, not of a device", ip)
	}
	if who, ok := m.taken(n, was)[ip]; ok {
		return fmt.Errorf("%s is used by %s", ip, who)
	}
	if m.Probe != nil {
		used, err := m.Probe(ctx, n.Parent, ip)
		if err != nil {
			return fmt.Errorf("whether %s is free can't be found out: %w", ip, err)
		}
		if used {
			return fmt.Errorf("another device at home answers at %s. Choose another address", ip)
		}
	}
	return nil
}
