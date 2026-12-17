package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
)

func TestHomeAddress(t *testing.T) {
	m, d := start(t)
	d.lans = []Lan{{Name: "eth0", Address: "192.168.1.10/24", Gateway: "192.168.1.1", Near: []string{"192.168.1.20", "192.168.1.250"}}}
	if _, ok := m.HomeNet(); ok {
		t.Fatal("there is no home network yet")
	}
	s := m.Settings()
	s.Networks = append(s.Networks, Network{Name: "home", Driver: "macvlan", Parent: "eth0", Subnet: "192.168.1.0/24", Gateway: "192.168.1.1", Range: "192.168.1.240/28"})
	if err := m.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	n, ok := m.HomeNet()
	if !ok || n.Name != "home" {
		t.Fatal(n)
	}
	// From the top of its range, without the address for everybody and the one somebody has.
	if a := m.FreeAddress(n); a != "192.168.1.254" {
		t.Error(a)
	}
	answers := map[string]bool{"192.168.1.77": true}
	m.Probe = func(_ context.Context, parent string, ip netip.Addr) (bool, error) {
		if parent != "eth0" {
			t.Error(parent)
		}
		return answers[ip.String()], nil
	}
	ctx := context.Background()
	for addr, want := range map[string]string{
		"192.168.1.50": "", "192.168.1.10": "the server", "192.168.1.1": "the router", "192.168.1.20": "another device",
		"192.168.1.77": "answers", "192.168.2.5": "isn't in", "192.168.1.255": "of the network itself", "192.168.1.0": "of the network itself", "x": "isn't an address",
	} {
		a := New("box")
		a.Image, a.Network, a.Address = "a/b", "home", addr
		err := m.CheckAddress(ctx, a, "")
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Error(addr, err)
		}
	}
	// One that has the address already keeps it, and another can't have it.
	a := New("one")
	a.Image, a.Network, a.Address = "a/b", "home", "192.168.1.60"
	if _, err := m.SetApp("", a, "test"); err != nil {
		t.Fatal(err)
	}
	answers["192.168.1.60"] = true // itself
	if err := m.CheckAddress(ctx, a, "one"); err != nil {
		t.Error(err)
	}
	b := New("two")
	b.Image, b.Network, b.Address = "a/b", "home", "192.168.1.60"
	if err := m.CheckAddress(ctx, b, ""); err == nil || !strings.Contains(err.Error(), "one") {
		t.Error(err)
	}
	if !m.Own(a) || m.Own(New("x")) {
		t.Error("its ports aren't the server's")
	}
	// One in the usual network isn't asked about.
	c := New("three")
	c.Image, c.Address = "a/b", "192.168.1.10"
	if err := m.CheckAddress(ctx, c, ""); err != nil {
		t.Error(err)
	}
}

func TestRun(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var asked map[string]any
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		switch q.URL.Path {
		case "/v1.43/containers/box/exec":
			json.NewDecoder(q.Body).Decode(&asked)
			w.Write([]byte(`{"Id":"e1"}`))
		case "/v1.43/exec/e1/start":
			w.Write([]byte("made\n"))
		case "/v1.43/exec/e1/json":
			w.Write([]byte(`{"Running":false,"ExitCode":3}`))
		default:
			http.NotFound(w, q)
		}
	})}
	go s.Serve(l)
	t.Cleanup(func() { s.Close() })
	var out strings.Builder
	code, err := Dial(sock).Run(context.Background(), "box", []string{"app", "admin", "x y"}, "www-data", &out)
	if err != nil || code != 3 || out.String() != "made\n" || asked["User"] != "www-data" || fmt.Sprint(asked["Cmd"]) != "[app admin x y]" {
		t.Error(code, err, out.String(), asked)
	}
}
