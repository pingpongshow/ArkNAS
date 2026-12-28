package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"

	"arrayinspect/internal/manage"
)

// A server that once had public names refuses everybody from the internet, because its router may
// still lead here. The pages and the names answer at home and over the VPN.

// cgnat is where Tailscale gives its addresses, and some providers too.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// homeAddr says whether a visitor is at home or comes over the VPN: a private address, or one in
// a network of one of the server's own interfaces, which also covers IPv6 at home.
func homeAddr(a netip.Addr, nets []netip.Prefix) bool {
	a = a.Unmap()
	if a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || cgnat.Contains(a) {
		return true
	}
	for _, n := range nets {
		if n.Contains(a) {
			return true
		}
	}
	return false
}

// ownNets are the networks of the server's interfaces. IPv6 ones are taken as /64.
func ownNets() []netip.Prefix {
	as, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []netip.Prefix
	for _, a := range as {
		p, err := netip.ParsePrefix(a.String())
		if err != nil || !p.Addr().IsGlobalUnicast() {
			continue
		}
		if p.Addr().Is6() && p.Bits() > 64 {
			p = netip.PrefixFrom(p.Addr(), 64)
		}
		out = append(out, p.Masked())
	}
	return out
}

func client(q *http.Request) netip.Addr {
	h, _, err := net.SplitHostPort(q.RemoteAddr)
	if err != nil {
		h = q.RemoteAddr
	}
	a, _ := netip.ParseAddr(h)
	return a
}

func (s *Server) atHome(q *http.Request) bool {
	var nets []netip.Prefix
	if n := s.nets.Load(); n != nil {
		nets = *n
	}
	return homeAddr(client(q), nets)
}

// closed says whether a visitor is refused, because they come from the internet.
func (s *Server) closed(q *http.Request) bool {
	g := s.guard.Load()
	return g != nil && g.Shut && !s.atHome(q)
}

func (s *Server) askGuard(ctx context.Context) error {
	q, err := http.NewRequestWithContext(ctx, "GET", "http://arknas/guard", nil)
	if err != nil {
		return err
	}
	r, err := (&http.Client{Transport: s.manager()}).Do(q)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return fmt.Errorf("%s", r.Status)
	}
	var g manage.Guard
	if err := json.NewDecoder(r.Body).Decode(&g); err != nil {
		return err
	}
	s.guard.Store(&g)
	return nil
}
