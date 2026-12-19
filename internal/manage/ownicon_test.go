package manage

import (
	"net/netip"
	"testing"
)

// A picture comes from the internet, or from the container's own port on this server.
func TestOwnPort(t *testing.T) {
	own := func(a netip.Addr) bool { return a.IsLoopback() || a == netip.MustParseAddr("192.168.5.2") }
	ports := []int{5050, 8686}
	for at, ok := range map[string]bool{
		"93.184.216.34:443":         true,  // the internet
		"192.168.5.2:5050":          true,  // this server, a port of the container
		"127.0.0.1:8686":            true,  // the same
		"[::1]:8686":                true,  // the same
		"192.168.5.2:22":            false, // this server, another port
		"192.168.5.3:5050":          false, // another computer at home
		"10.0.0.1:8686":             false,
		"100.64.1.1:5050":           false,
		"[::ffff:192.168.5.2]:5050": true,
	} {
		if err := ownPort(at, own, ports); (err == nil) != ok {
			t.Errorf("%s: %v", at, err)
		}
	}
	if ownPort("127.0.0.1:8686", own, nil) == nil {
		t.Error("a container without ports")
	}
}

func TestDrawing(t *testing.T) {
	if !drawing([]byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"/>`), "text/xml") || !drawing(nil, "image/svg+xml") || drawing([]byte("\x89PNG"), "image/png") {
		t.Error("wrong")
	}
}
