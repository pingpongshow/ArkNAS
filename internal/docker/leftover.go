package docker

import (
	"net/netip"
	"strconv"
	"strings"
)

// proxied is a port of the server that one of Docker's programs passes to a container.
type proxied struct {
	kind string // tcp, udp or sctp
	at   netip.AddrPort
}

// proxyOf reads the command line of a docker-proxy. Its parts end with a zero.
func proxyOf(line string) (p proxied, ok bool) {
	a := strings.Split(line, "\x00")
	var ip, port string
	for i := 0; i+1 < len(a); i++ {
		switch a[i] {
		case "-proto":
			p.kind = a[i+1]
		case "-host-ip":
			ip = a[i+1]
		case "-host-port":
			port = a[i+1]
		}
	}
	at, err := netip.ParseAddr(ip)
	n, err2 := strconv.ParseUint(port, 10, 16)
	p.at = netip.AddrPortFrom(at, uint16(n))
	return p, err == nil && err2 == nil && p.kind != ""
}

// leftover are the programs among ps, by their number, whose port belongs to no container that runs.
func leftover(ps map[int]string, boxes []Box) map[int]bool {
	used := map[proxied]bool{}
	for _, b := range boxes {
		if b.State != "running" && b.State != "paused" {
			continue
		}
		for _, x := range b.Ports {
			if ip, err := netip.ParseAddr(x.IP); err == nil && x.PublicPort > 0 {
				used[proxied{x.Type, netip.AddrPortFrom(ip, uint16(x.PublicPort))}] = true
			}
		}
	}
	out := map[int]bool{}
	for id, line := range ps {
		if p, ok := proxyOf(line); !ok || !used[p] {
			out[id] = true
		}
	}
	return out
}
