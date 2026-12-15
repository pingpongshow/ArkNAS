package firewall

import (
	"strings"
	"testing"
)

func TestTail(t *testing.T) {
	w := World{Tailscale: true, SSH: 2222, Home: 8000, Tail: Tail{Port: 5000, Relay: 5001, Closed: []string{"pages", "shares", "ssh"}}}
	on, off := (Settings{}).Rules(w), (Settings{Off: true}).Rules(w)
	for _, x := range []string{`iifname "tailscale0" tcp dport { 80, 443, 8000 } reject`, `iifname "tailscale0" tcp dport { 2222 } reject`, `iifname "tailscale0" udp dport { 111, 139, 445, 2049, 20048-20050 } reject`} {
		if !strings.Contains(on, x) || !strings.Contains(off, x) {
			t.Error("missing:", x)
		}
	}
	if !strings.Contains(on, "udp dport 5000 accept") || !strings.Contains(on, "udp dport 5001 accept") || strings.Contains(on, "41641") || !strings.Contains(off, "policy accept") || strings.Index(on, "tailscale0") > strings.Index(on, "@home4") {
		t.Error(on, off)
	}
	w.Tailscale = false
	if r := (Settings{}).Rules(w); strings.Contains(r, "tailscale0") || strings.Contains(r, "5000") {
		t.Error(r)
	}
}
