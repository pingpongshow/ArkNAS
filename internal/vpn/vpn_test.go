package vpn

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type toy struct {
	up     string
	fail   error
	calls  int
	dump   string
	cards  []Card
	called []string
}

func (h *toy) Up(c Config, near, home []netip.Prefix) (map[string]string, error) {
	h.calls++
	if h.fail != nil {
		return nil, h.fail
	}
	if h.up, h.cards = "", c.Cards(); len(h.cards) > 0 {
		h.up = c.Rules(near, home)
	}
	for _, x := range h.cards {
		h.up += x.Conf
	}
	return nil, nil
}
func (h *toy) Dump(link string) (string, error) { return h.dump, nil }
func (h *toy) Call(x Card) error                { h.called = append(h.called, x.Link); return nil }
func (h *toy) Outside(context.Context) (string, string, error) {
	return "198.51.100.9", "", nil
}
func (h *toy) Find(_ context.Context, name string) ([]string, error) {
	return []string{"198.51.100.9"}, nil
}
func (h *toy) Near() []netip.Prefix {
	return []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("172.17.0.0/16")}
}
func (h *toy) Home() []netip.Prefix { return h.Near()[:1] }
func (h *toy) DNS() string          { return "192.0.2.1" }
func (h *toy) Hold(Config) error    { return nil }

func TestManager(t *testing.T) {
	h := &toy{}
	saved := 0
	var stick error
	m := &Manager{File: filepath.Join(t.TempDir(), "vpn.toml"), Host: h, Log: func(string) {}, Persist: func() error { saved++; return stick }}
	if err := m.Load(); err != nil || h.calls != 0 {
		t.Fatal(err)
	}
	if _, err := m.Put("Phone", Change{May: "server"}); err == nil {
		t.Error("a device without a way to the server")
	}
	if err := m.Set(Settings{On: true, Address: "172.17.5.1/24", Port: 51820}); err == nil {
		t.Error("a network that Docker uses")
	}
	if err := m.Set(Settings{On: true, Address: "10.253.0.1/24", Port: 51820, Reach: "home.example.org"}); err != nil {
		t.Fatal(err)
	}
	for may, want := range map[string]string{"server": "AllowedIPs = 10.253.0.1/32\n", "network": "AllowedIPs = 10.253.0.0/24, 192.0.2.0/24\n", "all": "AllowedIPs = 0.0.0.0/0, ::/0\n"} {
		s, err := m.Put("My "+may, Change{May: may})
		if err != nil || !strings.Contains(s, want) || !strings.Contains(s, "Endpoint = home.example.org:51820\n") || strings.Contains(s, "DNS") != (may == "all") {
			t.Error(may, err, s)
		}
		v := m.View()
		d := v.Devices[len(v.Devices)-1]
		x := Sections(s)
		if p, err := publicOf(x[0].Value["privatekey"]); err != nil || p != d.Public || x[1].Value["publickey"] != v.Public || x[0].Value["address"] != d.IP+"/32" || !strings.Contains(h.up, "PresharedKey = "+x[1].Value["presharedkey"]+"\nAllowedIPs = "+d.IP+"/32") {
			t.Error("the two sides don't fit", s, h.up)
		}
	}
	if _, err := m.Put("my ALL", Change{May: "server"}); err == nil {
		t.Error("the same name twice")
	}
	if _, err := m.Put("x\ny", Change{May: "server"}); err == nil {
		t.Error("a bad name")
	}
	if err := m.Set(Settings{On: true, Address: "10.1.0.1/24", Port: 51820, Reach: "x"}); err == nil {
		t.Error("another network with devices")
	}
	// What can't be done isn't kept.
	was, _ := os.ReadFile(m.File)
	h.fail = errors.New("no")
	if _, err := m.Put("Other", Change{May: "server"}); err == nil || len(m.View().Devices) != 3 {
		t.Error(err, m.View())
	}
	h.fail, stick = nil, errors.New("full")
	if err := m.Remove("My all"); err == nil || len(m.View().Devices) != 3 || !strings.Contains(h.up, m.c.Devices[2].Public) {
		t.Error("it was removed, but not on the stick")
	}
	stick = nil
	if now, _ := os.ReadFile(m.File); string(now) != string(was) {
		t.Error("the file isn't the old one")
	}
	if s, _ := os.Stat(m.File); s.Mode().Perm() != 0o600 {
		t.Error(s.Mode())
	}
	// Switched off, its key is gone from the rules at once.
	key := m.c.Devices[0].Public
	if _, err := m.Put(m.c.Devices[0].Name, Change{May: "all", Off: true}); err != nil || strings.Contains(h.up, key) {
		t.Error(err, "it can still connect")
	}
	h.dump = "priv\tpub\t51820\toff\n" + m.c.Devices[1].Public + "\tpsk\t[::ffff:198.51.100.7]:4000\t10.253.0.3/32\t1800000000\t12\t34\toff\n"
	if v := m.View(); v.Devices[1].From != "198.51.100.7" || v.Devices[1].Received != 12 || v.Devices[1].Last.Unix() != 1800000000 || !v.Devices[0].Last.IsZero() {
		t.Errorf("%+v", v.Devices)
	}
	n := &Manager{File: m.File, Host: h, Log: func(string) {}}
	if err := n.Load(); err != nil || len(n.View().Devices) != 3 || n.View().Public != m.View().Public {
		t.Error(err, n.View())
	}
	if err := m.Set(Settings{Address: "10.253.0.1/24", Port: 51820}); err != nil || h.up != "" {
		t.Error(err, h.up)
	}
}

func TestRules(t *testing.T) {
	c := Config{Address: "10.253.0.1/24", Devices: []Device{{IP: "10.253.0.2", May: "server"}, {IP: "10.253.0.3", May: "network"}, {IP: "10.253.0.4", May: "all"}, {IP: "10.253.0.5", May: "all", Off: true}}}
	near := []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("2001:db8::/64")}
	r := c.Rules(near, near)
	for _, s := range []string{"ip saddr { 10.253.0.4/32 } accept", "ip saddr { 10.253.0.3/32 } ip daddr { 10.253.0.0/24, 192.0.2.0/24 } accept"} {
		if !strings.Contains(r, s) {
			t.Error(s, "isn't in", r)
		}
	}
	if strings.Contains(r, "10.253.0.2") || strings.Contains(r, "10.253.0.5") || strings.Contains(r, "db8") {
		t.Error(r)
	}
}

func TestFree(t *testing.T) {
	c := Config{Address: "10.0.0.1/29"}
	for i := 2; i < 7; i++ {
		ip, err := c.free()
		if err != nil || ip != netip.AddrFrom4([4]byte{10, 0, 0, byte(i)}).String() {
			t.Fatal(i, ip, err)
		}
		c.Devices = append(c.Devices, Device{IP: ip})
	}
	if ip, err := c.free(); err == nil {
		t.Error(ip)
	}
	for _, a := range []string{"10.0.0.0/24", "10.0.0.255/24", "8.8.8.1/24", "fd00::1/64", "10.0.0.1/8", "10.0.0.1"} {
		if _, err := (Config{Address: a}).net(); err == nil {
			t.Error(a)
		}
	}
}

func TestFromUnraid(t *testing.T) {
	k, _ := pair()
	var pub [4]string
	for i := range pub {
		_, pub[i] = pair()
	}
	s := "[Interface]\r\n#Home\r\nPrivateKey=" + k + "\r\nAddress=10.253.0.1\r\nListenPort=51999\r\nPostUp=logger x\r\n\r\n" +
		"[Peer]\r\n#My phone\r\nPublicKey=" + pub[0] + "\r\nPresharedKey=" + secret() + "\r\nAllowedIPs=10.253.0.2/32\r\n" +
		"[Peer]\r\nPublicKey=" + pub[1] + "\r\nAllowedIPs=10.253.0.3/32\r\n" +
		"[Peer]\r\n#Other home\r\nPublicKey=" + pub[2] + "\r\nEndpoint=198.51.100.1:51820\r\nAllowedIPs=10.253.0.4/32, 192.168.9.0/24\r\n" +
		"[Peer]\r\n#My phone\r\nPublicKey=" + pub[3] + "\r\nAllowedIPs=10.253.0.5/32\r\n"
	theirs := []string{"[Interface]\nPrivateKey=x\nAddress=10.253.0.2/32\n[Peer]\nAllowedIPs=10.253.0.1/32, 192.168.1.0/24\n", "[Interface]\nAddress=10.253.0.3/32\n[Peer]\nAllowedIPs=0.0.0.0/0\n"}
	if c, _, err := FromUnraid(s, "", theirs); err != nil || c.Address != "10.253.0.1/24" || c.Reach != "" {
		t.Error(c, err)
	}
	c, notes, err := FromUnraid(s, "Endpoint:0=\"home.example.org\"\r\nNetwork:0=\"10.253.0.0/25\"\r\n", theirs)
	if err != nil || c.Address != "10.253.0.1/25" || c.Reach != "home.example.org" || len(c.Devices) != 4 || len(notes) != 2 || c.Port != 51999 || c.Key != k {
		t.Fatalf("%+v %v %v", c, notes, err)
	}
	for i, w := range []Device{{Name: "My phone", May: "network", IP: "10.253.0.2"}, {Name: "Device 2", May: "all", IP: "10.253.0.3"}, {Name: "Other home", May: "server", IP: "10.253.0.4", Home: true}, {Name: "Device 4", May: "server", IP: "10.253.0.5"}} {
		if d := c.Devices[i]; d.Name != w.Name || d.May != w.May || d.IP != w.IP || d.Home != w.Home || d.Home && (d.Behind[0] != "192.168.9.0/24" || d.Endpoint != "198.51.100.1:51820") {
			t.Errorf("%+v", d)
		}
	}
	if _, _, err := FromUnraid("", "", nil); err == nil {
		t.Error("nothing was taken")
	}
}

func TestTunnels(t *testing.T) {
	h := &toy{}
	now := time.Unix(1800000000, 0)
	m := &Manager{File: filepath.Join(t.TempDir(), "vpn.toml"), Host: h, Log: func(string) {}, Persist: func() error { return nil }, Now: func() time.Time { return now }}
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	if err := m.Set(Settings{On: true, Six: true, MTU: 1380, Address: "10.253.0.1/24", Port: 51820, Reach: "home.example.org"}); err != nil {
		t.Fatal(err)
	}
	six := m.c.Six
	if err := m.Set(Settings{On: true, Six: true, MTU: 1380, Address: "10.253.0.1/24", Port: 51820, Reach: "home.example.org"}); err != nil || m.c.Six != six {
		t.Error("the IPv6 network changed", err)
	}
	// Another home, made here.
	if _, err := m.Put("Cabin", Change{May: "all", Home: true}); err == nil {
		t.Error("another home with everything")
	}
	if _, err := m.Put("Cabin", Change{May: "network", Home: true, Behind: []string{"192.0.2.128/25"}}); err == nil {
		t.Error("the same network on both sides")
	}
	file, err := m.Put("Cabin", Change{May: "network", Home: true, Behind: []string{"198.18.5.0/24", " "}})
	if err != nil || !strings.Contains(file, "MTU = 1380") || strings.Contains(file, "DNS") || !strings.Contains(file, "192.0.2.0/24") {
		t.Fatal(err, file)
	}
	for _, s := range []string{`iifname != "wg*" oifname "wg0" ip daddr { 198.18.5.0/24 } accept`, "10.253.0.2/32, 198.18.5.0/24 } ip daddr { 10.253.0.0/24, 192.0.2.0/24 } accept", "AllowedIPs = 10.253.0.2/32, " + strings.TrimSuffix(six, "1/64") + "2/128, 198.18.5.0/24"} {
		if !strings.Contains(h.up, s) {
			t.Error(s, "isn't in", h.up)
		}
	}
	if n, ok := m.By("198.18.5.7"); !ok || n != "Cabin" {
		t.Error(n, ok)
	}
	// The other server reads that file, and both fit together.
	o := &Manager{File: filepath.Join(t.TempDir(), "vpn.toml"), Host: &toy{}, Log: func(string) {}, Persist: func() error { return nil }}
	o.Load()
	if _, _, err := o.Bring("home", file, TunnelChange{Name: "Town", May: "server"}); err == nil {
		t.Error("a home with our own network was let in")
	}
	theirs := strings.Replace(file, "192.0.2.0/24", "198.18.9.0/24", 1)
	id, _, err := o.Bring("home", theirs, TunnelChange{Name: "Town", May: "some", To: []string{"192.0.2.5"}})
	if err != nil || id != "1" {
		t.Fatal(id, err)
	}
	v := o.View().Tunnels[0]
	if v.Endpoint != "home.example.org:51820" || !slices.Contains(v.Allowed, "198.18.9.0/24") || v.Public != m.View().Public || v.May != "some" {
		t.Errorf("%+v", v)
	}
	if c := o.c.Cards(); len(c) != 1 || c[0].Link != "wg1" || c[0].Addresses[0] != "10.253.0.2/32" || c[0].Names[v.Public] == "" || !slices.Contains(c[0].Routes, "198.18.9.0/24") || c[0].MTU != 1380 {
		t.Errorf("%+v", c)
	}
	if s, err := o.Copy("1"); err != nil || len(Sections(s)) != 2 {
		t.Error(s, err)
	} else if x, _, err := Read("home", "x", s); err != nil || x.Key != o.c.Tunnels[0].Key {
		t.Error(err)
	}
	// New keys for a device keep its place.
	was := m.c.Devices[0]
	if s, err := m.Put("Cabin", Change{May: "server", Home: true, Again: true}); err != nil || !strings.Contains(s, was.IP) || m.c.Devices[0].Public == was.Public || len(m.c.Devices) != 1 {
		t.Error(err, s)
	}
	// Its address may have changed if it's silent.
	o.Now = func() time.Time { return now }
	o.Tick()
	o.Tick()
	if got := o.Host.(*toy).called; len(got) != 1 {
		t.Error(got)
	}
}

func TestProvider(t *testing.T) {
	h := &toy{}
	now := time.Unix(1800000000, 0)
	m := &Manager{File: filepath.Join(t.TempDir(), "vpn.toml"), Host: h, Log: func(string) {}, Persist: func() error { return nil }, Now: func() time.Time { return now }}
	m.Load()
	k, _ := pair()
	_, p := pair()
	file := "[Interface]\nPrivateKey = " + k + "\nAddress = 10.2.0.2/32\nDNS = 10.2.0.1\nPostUp = touch /x\n[Peer]\nPublicKey = " + p + "\nAllowedIPs = 0.0.0.0/0\nEndpoint = 198.51.100.1:51820\n"
	if _, _, err := m.Bring("home", file, TunnelChange{Name: "x", May: "server"}); err == nil {
		t.Error("a provider as another home")
	}
	id, notes, err := m.Bring("provider", file, TunnelChange{Name: "My Provider"})
	if err != nil || len(notes) != 1 {
		t.Fatal(notes, err)
	}
	v := m.View().Tunnels[0]
	if v.Network != "vpn-my-provider" || v.Subnet != "10.254.1.0/24" || v.Whole {
		t.Errorf("%+v", v)
	}
	for _, s := range []string{`ip saddr 10.254.1.0/24 ip daddr != { 172.17.0.0/16, 192.0.2.0/24, 10.254.1.0/24 } oifname != "wg1" drop`, `iifname "wg1" drop`, "dnat ip to 10.2.0.1"} {
		if !strings.Contains(h.up, s) {
			t.Error(s, "isn't in", h.up)
		}
	}
	if w := m.c.Ways(); len(w) != 3 || w[0].Priority != 5110 || w[2].Match != "from 10.254.1.0/24 lookup 5101" {
		t.Error(w)
	}
	// The whole server is tried for two minutes, and only then saved.
	was, _ := os.ReadFile(m.File)
	x, err := m.Alter(id, TunnelChange{Name: "My Provider", On: true, Whole: true})
	if err != nil || x.Key == "" || m.View().Until.IsZero() || len(m.c.Ways()) != 7 {
		t.Fatal(x, err)
	}
	if err := m.Drop(id); err == nil {
		t.Error("changed while a trial waits")
	}
	if b, _ := os.ReadFile(m.File); string(b) != string(was) {
		t.Error("it was saved at once")
	}
	if is, _ := m.Keep("x"); is {
		t.Error("kept with a wrong key")
	}
	now = now.Add(3 * time.Minute)
	m.Tick()
	if m.c.Tunnels[0].Whole || !m.View().Until.IsZero() {
		t.Error("it wasn't undone")
	}
	x, _ = m.Alter(id, TunnelChange{Name: "My Provider", On: true, Whole: true})
	if is, err := m.Keep(x.Key); !is || err != nil {
		t.Error(is, err)
	}
	if b, _ := os.ReadFile(m.File); !strings.Contains(string(b), "whole = true") {
		t.Error("it wasn't saved")
	}
	// Switched off, its containers stay without internet.
	if x, err := m.Alter(id, TunnelChange{Name: "My Provider", Whole: true}); err != nil || x.Key != "" || len(m.c.Cards()) != 0 || len(m.c.Ways()) != 3 {
		t.Error(x, err, m.c.Ways())
	}
	if err := m.Drop(id); err != nil || len(m.c.Ways()) != 0 {
		t.Error(err)
	}
}

func TestStun(t *testing.T) {
	q := stunAsk()
	b := append([]byte{1, 1, 0, 20}, q[4:]...)
	b = append(b, 0x80, 0x22, 0, 3, 'a', 'b', 'c', 0) // who answers
	b = append(b, 0, 0x20, 0, 8, 0, 1, 1, 2, 198^q[4], 51^q[5], 100^q[6], 9^q[7])
	if a, ok := stunAnswer(q, b); !ok || a.String() != "198.51.100.9" {
		t.Error(a, ok)
	}
	for i := range b {
		stunAnswer(q, b[:i]) // it doesn't stumble
	}
	if _, ok := stunAnswer(stunAsk(), b); ok {
		t.Error("an answer to another question")
	}
}
