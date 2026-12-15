package web

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"slices"
	"strings"
	"testing"

	"arrayinspect/internal/docker"
	"arrayinspect/internal/manage"
	"arrayinspect/internal/vpn"
)

// Tunnels to others: they need one's own password, containers move in and out, and nothing
// with containers in it can be removed.
func TestTunnels(t *testing.T) {
	w := begin(t)
	admin, viewer := w.sign("anna", "admin"), w.sign("vera", "viewer")
	k, _ := ecdh.X25519().GenerateKey(rand.Reader)
	b := base64.StdEncoding.EncodeToString
	file := "[Interface]\nPrivateKey = " + b(k.Bytes()) + "\nAddress = 10.2.0.2/32\nDNS = 10.2.0.1\n[Peer]\nPublicKey = " + b(k.PublicKey().Bytes()) + "\nAllowedIPs = 0.0.0.0/0\nEndpoint = 198.51.100.1:51820\n"
	x := manage.TunnelFile{Kind: "provider", File: file, TunnelChange: vpn.TunnelChange{Name: "Far away"}}
	admin.wants(403, "forbidden", "POST", "/vpn/tunnels", x)
	x.Own = "password of anna"
	viewer.wants(403, "forbidden", "POST", "/vpn/tunnels", x)
	var got manage.TunnelAnswer
	if s, c := admin.do("POST", "/vpn/tunnels", x, &got); s != 200 || got.ID != "1" {
		t.Fatal(s, c)
	}
	if n := w.m.Docker.Settings().Networks; len(n) != 1 || n[0].Name != "vpn-far-away" || n[0].Subnet != "10.254.1.0/24" {
		t.Error(n)
	}
	for _, a := range []docker.App{{Name: "one", Network: "bridge"}, {Name: "two", Network: "host"}, {Name: "three", Network: "bridge", Links: []docker.Link{{Network: "other"}}}} {
		a.Image, a.Restart = "example/x:1", "crash"
		if _, err := w.m.Docker.SetApp("", a, "anna"); err != nil {
			t.Fatal(err)
		}
	}
	put := func(c map[string]any) (int, string) { return admin.do("PUT", "/vpn/tunnels/1", c, nil) }
	for _, n := range []string{"two", "three", "four"} {
		if s, _ := put(map[string]any{"containers": []string{n}}); s != 409 {
			t.Error(n, "was let in", s)
		}
	}
	if s, c := put(map[string]any{"containers": []string{"one"}}); s != 200 {
		t.Fatal(s, c)
	}
	var v manage.VPNSeen
	if s, _ := admin.do("GET", "/vpn", nil, &v); s != 200 || !slices.Equal(v.Containers["1"], []string{"one"}) || !v.Tunnels[0].On || strings.Contains(v.Tunnels[0].Public, b(k.Bytes())) {
		t.Errorf("%+v", v)
	}
	admin.wants(409, "refused", "DELETE", "/vpn/tunnels/1", nil)
	// The whole server: the answer has a key, and that keeps it.
	var y vpn.Trial
	if s, c := admin.do("PUT", "/vpn/tunnels/1", map[string]any{"whole": true}, &y); s != 200 || y.Key == "" {
		t.Fatal(s, c)
	}
	admin.wants(409, "refused", "PUT", "/vpn/tunnels/1", map[string]any{"name": "Other"})
	admin.wants(200, "", "POST", "/network/keep", manage.Confirm{Key: y.Key})
	if s, _ := admin.do("GET", "/vpn", nil, &v); s != 200 || !v.Until.IsZero() || !v.Tunnels[0].Whole {
		t.Errorf("%+v", v)
	}
	admin.wants(403, "forbidden", "POST", "/vpn/tunnels/1/file", manage.OwnPassword{})
	var d manage.DeviceAnswer
	if s, _ := admin.do("POST", "/vpn/tunnels/1/file", manage.OwnPassword{Own: "password of anna"}, &d); s != 200 || !strings.Contains(d.Text, b(k.Bytes())) {
		t.Error(s, "the file isn't complete")
	}
	if s, c := put(map[string]any{"containers": []string{}}); s != 200 {
		t.Fatal(s, c)
	}
	admin.wants(200, "", "DELETE", "/vpn/tunnels/1", nil)
	if a, _ := w.m.Docker.App("one"); a.Network != "bridge" || len(w.m.Docker.Settings().Networks) != 0 {
		t.Error(a, w.m.Docker.Settings().Networks)
	}
}
