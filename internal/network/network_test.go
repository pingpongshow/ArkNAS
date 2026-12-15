package network

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const c1, c2 = "52:54:00:00:00:01", "52:54:00:00:00:02"

var dhcp = Address{Mode4: "dhcp", Mode6: "auto"}

func fixed(ip, gw string) Address {
	return Address{Mode4: "static", IP4: ip, Gateway4: gw, Mode6: "none"}
}

func TestValid(t *testing.T) {
	cards := []string{c1, c2}
	good := []Config{
		{}, {Links: []Link{{Cards: []string{c1}, At: dhcp}}},
		{Links: []Link{{Cards: []string{c1, c2}, Bond: "802.3ad", Bridge: true, MTU: 9000, At: fixed("192.168.1.5/24", "192.168.1.1"), VLANs: []VLAN{{5, true, Address{Mode4: "none", Mode6: "none"}}, {6, false, fixed("10.0.0.2/24", "")}}}}, DNS: []string{"1.1.1.1", "2606:4700::1111"}, Search: []string{"home.arpa"}, Routes: []Route{{To: "10.8.0.0/24", Via: "192.168.1.9"}}},
		{Links: []Link{{Cards: []string{c1}, At: Address{Mode4: "none", Mode6: "static", IP6: "fd00::5/64", Gateway6: "fe80::1"}}}},
	}
	for i, c := range good {
		if err := c.Valid(cards, nil); err != nil {
			t.Error(i, err)
		}
	}
	none := Address{Mode4: "none", Mode6: "none"}
	for i, c := range []Config{
		{Links: []Link{{Cards: []string{c1}, At: Address{Mode4: "none", Mode6: "static", IP6: "fd00::5/64", Gateway6: "fe80::1%x\n[Network]"}}}},
		{Links: []Link{{At: dhcp}}}, {Links: []Link{{Cards: []string{"52:54:00:00:00:09"}, At: dhcp}}}, {Links: []Link{{Cards: []string{c1, c2}, At: dhcp}}},
		{Links: []Link{{Cards: []string{c1}, At: dhcp}, {Cards: []string{c1}, At: dhcp}}}, {Links: []Link{{Cards: []string{c1}, At: none}}}, {Links: []Link{{Cards: []string{c1}}}},
		{Links: []Link{{Cards: []string{c1}, At: fixed("192.168.1.5", "")}}}, {Links: []Link{{Cards: []string{c1}, At: fixed("192.168.1.0/24", "")}}}, {Links: []Link{{Cards: []string{c1}, At: fixed("192.168.1.255/24", "")}}},
		{Links: []Link{{Cards: []string{c1}, At: fixed("192.168.1.5/24", "192.168.2.1")}}}, {Links: []Link{{Cards: []string{c1}, At: fixed("192.168.1.5/24", "192.168.1.5")}}},
		{Links: []Link{{Cards: []string{c1}, At: fixed("192.168.1.5/24", "")}, {Cards: []string{c2}, At: fixed("192.168.1.6/24", "")}}},
		{Links: []Link{{Cards: []string{c1}, At: fixed("192.168.1.5/24", "192.168.1.1")}, {Cards: []string{c2}, At: fixed("192.168.2.6/24", "192.168.2.1")}}},
		{Links: []Link{{Cards: []string{c1}, At: dhcp, VLANs: []VLAN{{5, false, dhcp}, {5, false, dhcp}}}}}, {Links: []Link{{Cards: []string{c1}, At: dhcp, MTU: 100}}},
		{Links: []Link{{Cards: []string{c1}, At: dhcp}}, DNS: []string{"one"}}, {Links: []Link{{Cards: []string{c1}, At: dhcp}}, Search: []string{"a b"}},
		{Links: []Link{{Cards: []string{c1}, At: fixed("192.168.1.5/24", "")}}, Routes: []Route{{To: "10.0.0.0/8", Via: "172.16.0.1"}}},
		{Links: []Link{{Cards: []string{c1}, At: Address{Mode4: "dhcp", IP4: "1.2.3.4/24", Mode6: "none"}}}},
	} {
		if c.Valid(cards, nil) == nil {
			t.Error(i, "is accepted")
		}
	}
}

func TestFiles(t *testing.T) {
	c := Config{Links: []Link{{Cards: []string{c1, c2}, Bond: "active-backup", Bridge: true, MTU: 9000, At: fixed("192.168.1.5/24", "192.168.1.1"), VLANs: []VLAN{{5, true, dhcp}}}}, DNS: []string{"1.1.1.1"}, Routes: []Route{{To: "10.8.0.0/24", Via: "192.168.1.9"}}}
	fs := c.Files()
	var names []string
	for n := range fs {
		names = append(names, n)
	}
	slices.Sort(names)
	if want := []string{"10-arknas-bond0.netdev", "10-arknas-br0.5.netdev", "10-arknas-br0.netdev", "10-arknas-lan0.5.netdev", "20-arknas-bond0.network", "20-arknas-br0.5.network", "20-arknas-br0.network", "20-arknas-lan0.5.network", "30-arknas-card0-0.network", "30-arknas-card0-1.network", "70-arknas-auto.network"}; !slices.Equal(names, want) {
		t.Error(names)
	}
	for f, want := range map[string][]string{"20-arknas-br0.network": {"Address=192.168.1.5/24", "Gateway=192.168.1.1", "DNS=1.1.1.1", "Destination=10.8.0.0/24\nGateway=192.168.1.9"}, "20-arknas-bond0.network": {"Bridge=br0", "VLAN=lan0.5", "MTUBytes=9000"}, "30-arknas-card0-1.network": {"Address=" + c2, "Bond=bond0"}, "10-arknas-br0.netdev": {"MACAddress=" + c1}} {
		for _, w := range want {
			if !strings.Contains(fs[f], w) {
				t.Errorf("%s has no %q:\n%s", f, w, fs[f])
			}
		}
	}
	if strings.Contains(fs["20-arknas-br0.5.network"], "\nDNS=") || strings.Contains(fs["20-arknas-br0.5.network"], "10.8.0.0") {
		t.Error(fs["20-arknas-br0.5.network"])
	}
}

type toy struct {
	gone   [][]string
	broken bool
	rules  []string
}

func (*toy) Cards() []Card              { return []Card{{MAC: c1, Name: "eth0"}, {MAC: c2, Name: "eth1"}} }
func (*toy) Join([]string)              {}
func (*toy) Scan(string) ([]Air, error) { return nil, nil }
func (*toy) Addresses() []string        { return []string{} }
func (*toy) State(string) State         { return State{Up: true, Addresses: []string{"192.0.2.5/24"}} }
func (*toy) Details(Card) Details       { return Details{} }
func (*toy) Routes() []byte {
	return []byte(`[{"dst":"default","gateway":"192.0.2.1","dev":"eth0","protocol":"dhcp","metric":1024},{"dst":"10.8.0.0/24","gateway":"192.0.2.9","dev":"eth0"},{"dst":"172.17.0.0/16","dev":"docker0"},{"dst":"100.64.0.3","dev":"tailscale0","table":52},{"type":"local","dst":"192.0.2.5","dev":"eth0","table":"local"}]`)
}
func (*toy) Servers() []string { return []string{"192.0.2.1"} }
func (d *toy) Answer(rules string) error {
	d.rules = append(d.rules, rules)
	return nil
}
func (*toy) Ask(s, _ string) Asked { return Asked{Server: s, Works: true} }
func (d *toy) Reload(gone []string) error {
	d.gone = append(d.gone, gone)
	if d.broken {
		d.broken = false
		return errors.New("networkd doesn't answer")
	}
	return nil
}

func TestTrial(t *testing.T) {
	now, d, saved := time.Unix(1e9, 0), &toy{}, 0
	m := &Manager{File: filepath.Join(t.TempDir(), "network.toml"), Files: t.TempDir(), Run: t.TempDir(), Persist: func() error { saved++; return nil }, Host: d, Time: time.Minute, Now: func() time.Time { return now }}
	var later []func()
	m.Soon = func(f func()) { later = append(later, f) }
	do := func() {
		for _, f := range later {
			f()
		}
		later = nil
	}
	files := func() int { fs, _ := filepath.Glob(m.Files + "/*"); return len(fs) }
	bridge := Config{Links: []Link{{Cards: []string{strings.ToUpper(c1)}, Bridge: true, At: fixed("192.168.1.5/24", "")}}}
	k, err := m.Try(bridge)
	if files() != 0 {
		t.Error("it begins before the answer")
	}
	do()
	if err != nil || files() != 3 || saved != 0 {
		t.Fatal(err, files(), saved)
	}
	if _, err := m.Try(bridge); err == nil {
		t.Error("two at once")
	}
	if m.Keep("wrong") == nil || m.Keep("") == nil {
		t.Error("anybody can confirm")
	}
	now = now.Add(59 * time.Second)
	if u, _ := m.Tick(); u {
		t.Error("it's undone too early")
	}
	// This service is started again meanwhile.
	m = &Manager{File: m.File, Files: m.Files, Run: m.Run, Persist: m.Persist, Host: d, Time: time.Minute, Now: m.Now, Soon: m.Soon}
	m.Load()
	now = now.Add(2 * time.Second)
	if m.Keep(k.Key) == nil {
		t.Error("it's confirmed too late")
	}
	if u, err := m.Tick(); !u || err != nil || files() != 0 || !slices.Equal(d.gone[1], []string{"br0"}) {
		t.Error(u, err, files(), d.gone)
	}
	if k, err = m.Try(bridge); err != nil {
		t.Fatal(err)
	}
	do()
	if err := m.Keep(k.Key); err != nil || saved != 1 {
		t.Error(err, saved)
	}
	now = now.Add(time.Hour)
	if u, _ := m.Tick(); u || files() != 3 {
		t.Error("a confirmed one is undone")
	}
	// A wrong one brings back the last confirmed one.
	d.broken = true
	m.Try(Config{Links: []Link{{Cards: []string{c2}, At: dhcp}}})
	do()
	if v, _ := m.Look(); v.Problem == "" || files() != 3 {
		t.Error(v, files())
	}
	if v, err := m.Look(); err != nil || v.Trying || v.Config.Links[0].Cards[0] != c1 || len(v.Cards) != 2 {
		t.Error(v, err)
	}
	// At the next start, before networkd.
	dir := t.TempDir()
	if err := Write(m.File, dir, ""); err != nil {
		t.Error(err)
	}
	if fs, _ := filepath.Glob(dir + "/*"); len(fs) != 3 {
		t.Error(fs)
	}
	os.WriteFile(m.File, []byte("[[["), 0o600)
	if err := Write(m.File, dir, ""); err == nil {
		t.Error("it says nothing")
	}
	if fs, _ := filepath.Glob(dir + "/*"); len(fs) != 0 {
		t.Error("a broken file leaves old settings", fs)
	}
}

func TestWiFi(t *testing.T) {
	cards, air := []string{c1, c2}, []string{c2}
	with := func(w WiFi, at Address) Config { return Config{Links: []Link{{Cards: []string{c2}, WiFi: &w, At: at}}} }
	home := WiFi{Name: `Café "5"`, Password: `pass "word"\`, Country: "DE"}
	if err := with(home, dhcp).Valid(cards, air); err != nil {
		t.Fatal(err)
	}
	if with(home, dhcp).Valid(cards, nil) == nil {
		t.Error("a card with a cable joins a wireless network")
	}
	for i, w := range []WiFi{{}, {Name: "x", Password: "short"}, {Name: "x", Password: "with\nnewline"}, {Name: "x", Open: true, Password: "long enough"}, {Name: strings.Repeat("x", 33), Open: true}, {Name: "x", Open: true, Country: "de"}} {
		if with(w, dhcp).Valid(cards, air) == nil {
			t.Error(i, "is accepted")
		}
	}
	b := with(home, dhcp)
	b.Links[0].Bridge = true
	if err := b.Valid(cards, air); err == nil || !strings.Contains(err.Error(), "Virtual machines") {
		t.Error(err)
	}
	if (Config{Links: []Link{{Cards: []string{c2}, At: dhcp}}}).Valid(cards, air) == nil {
		t.Error("no network is chosen")
	}
	f := with(home, dhcp).Wireless()["52-54-00-00-00-02.conf"]
	if !strings.Contains(f, "ssid=436166c3a920223522\n") || !strings.Contains(f, `psk="pass "word"\"`+"\n") || !strings.Contains(f, "country=DE") {
		t.Error(f)
	}
	for _, at := range []Address{dhcp, fixed("192.168.1.5/24", "192.168.1.1")} {
		n := with(home, at).Files()["30-arknas-card0.network"]
		if !strings.Contains(n, "Metric=2048") || strings.Contains(n, "pass") || !strings.Contains(n, "IgnoreCarrierLoss") {
			t.Error(n)
		}
	}
	c := with(home, dhcp).hush()
	if c.Links[0].WiFi.Password != "" || !c.Links[0].WiFi.Known || home.Password == "" {
		t.Error("the password is shown")
	}
	if c.recall(with(home, dhcp)); c.Links[0].WiFi.Password != home.Password || c.Links[0].WiFi.Known {
		t.Error("the password is forgotten")
	}
	l := heard("BSS 52:54:00:aa:00:01(on wlan0)\n\tfreq: 2412.0\n\tcapability: ESS Privacy ShortSlotTime (0x0411)\n\tsignal: -30.00 dBm\n\tSSID: Caf\\xc3\\xa9\n\tRSN:\t * Version: 1\n\t\t * Authentication suites: PSK SAE\nBSS 52:54:00:00:00:09(on wlan0)\n\tfreq: 5180\n\tcapability: ESS (0x0401)\n\tsignal: -80.00 dBm\n\tSSID: guests\nBSS 52:54:00:AA:bb:cc(on wlan0)\n\tfreq: 5180\n\tcapability: ESS Privacy\n\tsignal: -60.00 dBm\n\tSSID: work\n\tRSN:\t * Version: 1\n\t\t * Authentication suites: IEEE 802.1X\nBSS 52:54:00:aa:bb:cc(on wlan0)\n\tSSID: \\x00\\x00\n")
	if len(l) != 3 || l[0] != (Air{"Café", 100, false, true, "2.4"}) || l[1].Works || l[2] != (Air{"guests", 40, true, true, "5"}) {
		t.Errorf("%+v", l)
	}
}

func TestAutomatic(t *testing.T) {
	d, saved := &toy{}, 0
	m := &Manager{File: filepath.Join(t.TempDir(), "network.toml"), Files: t.TempDir(), Run: t.TempDir(), Persist: func() error { saved++; return nil }, Host: d, Time: time.Minute,
		Ports: func() Ports { return Ports{Pages: []int{443, 80}, SSH: 22} }, Also: func() []Place { return []Place{{ID: "vpn", Device: "wg0"}} }}
	var later func()
	m.Soon = func(f func()) { later = f }
	// A description cuts nothing, so it's saved at once.
	k, err := m.Try(Config{Says: map[string]string{c1: "To the cellar"}})
	if err != nil || k.Key != "" || saved != 1 || len(d.gone) != 0 {
		t.Fatal(k, err, saved, d.gone)
	}
	v, err := m.Look()
	if err != nil || len(v.Connections) != 2 || v.Connections[0].Says != "To the cellar" || !v.Connections[0].Auto || v.Connections[0].Routers[0] != "192.0.2.1" || len(v.Connections[1].Routers) != 0 || len(v.Also) != 1 {
		t.Errorf("%+v %v", v, err)
	}
	// Name servers of one's own don't need a connection that is set up.
	c := Config{DNS: []string{"192.0.2.53"}}
	if k, err = m.Try(c); err != nil || k.Key == "" {
		t.Fatal(err)
	}
	later()
	b, _ := os.ReadFile(filepath.Join(m.Files, "70-arknas-auto.network"))
	if !strings.Contains(string(b), "\nDNS=192.0.2.53\n") || strings.Count(string(b), "UseDNS=no") != 3 || !strings.Contains(string(b), "ClientIdentifier=mac") {
		t.Error(string(b))
	}
	if err := m.Undo(); err != nil {
		t.Error(err)
	}
	if fs, _ := filepath.Glob(m.Files + "/*"); len(fs) != 0 {
		t.Error(fs)
	}
	if _, err := m.Try(Config{Routes: []Route{{To: "10.8.0.0/24", Via: "192.0.2.9"}}}); err == nil {
		t.Error("a way without a connection is accepted")
	}
	// Where the server answers.
	if k, err = m.Try(Config{Answers: Answers{Pages: []string{c2, "vpn"}, SSH: []string{"52:54:00:00:00:09"}}}); err != nil {
		t.Fatal(err)
	}
	later()
	if k.Key == "" || len(d.rules) == 0 {
		t.Fatal("where the server answers is changed without a question")
	}
	r := d.rules[len(d.rules)-1]
	if !strings.Contains(r, "iifname \"eth1\" tcp dport { 443, 80 } accept\n\t\tiifname \"wg0\" tcp dport { 443, 80 } accept\n\t\ttcp dport { 443, 80 } reject with tcp reset") || strings.Contains(r, "dport { 22 }") || strings.Contains(r, "445") {
		t.Error(r)
	}
	m.Undo()
	if r := d.rules[len(d.rules)-1]; r != clearRules {
		t.Error(r)
	}
	if _, err := m.Try(Config{Answers: Answers{Pages: []string{"eth0; drop"}}}); err == nil {
		t.Error("anything is a connection")
	}
}

func TestWays(t *testing.T) {
	l := ways((*toy)(nil).Routes(), []Route{{To: "10.8.0.0/24", Via: "192.0.2.9"}})
	var of []string
	for _, w := range l {
		of = append(of, w.Of)
	}
	if !slices.Equal(of, []string{"own", "network", "tailscale", "docker"}) {
		t.Errorf("%+v", l)
	}
	if !same("0.0.0.0/0", "default") || !same("10.8.0.3/32", "10.8.0.3") || same("10.8.0.0/24", "10.8.0.0/16") {
		t.Error("networks aren't compared")
	}
	d := Details{Mbit: 100}
	if d.abilities("Settings for eth0:\n\tSupported ports: [ TP ]\n\tSupported link modes:   10baseT/Half 10baseT/Full\n\t                        100baseT/Full\n\t                        2500baseT/Full\n\tSupported pause frame use: Symmetric\n\tAdvertised link modes:  10000baseT/Full\n"); d.Best != 2500 || !d.Slow {
		t.Errorf("%+v", d)
	}
}

func TestPlaces(t *testing.T) {
	c := Config{Links: []Link{{Cards: []string{c1}, Bridge: true, At: dhcp, VLANs: []VLAN{{5, false, dhcp}}}}}
	l := c.Places([]Card{{MAC: c1, Name: "eth0"}, {MAC: c2, Name: "eth1"}})
	if len(l) != 3 || l[0].Device != "br0" || l[1].ID != c1+".5" || l[1].Device != "lan0.5" || !l[2].Auto || l[2].Device != "eth1" {
		t.Errorf("%+v", l)
	}
}
