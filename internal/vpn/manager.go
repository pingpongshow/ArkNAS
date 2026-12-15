package vpn

import (
	"cmp"
	"context"
	"errors"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
)

// Host is what the manager needs from the system.
type Host interface {
	// Up makes everything as c says, and removes what isn't in it. near are all networks that
	// the server is in, and home those of them that are the home's. why says of single cards
	// what doesn't work yet, such as a name that can't be found now.
	Up(c Config, near, home []netip.Prefix) (why map[string]string, err error)
	Dump(link string) (string, error) // what "wg show wg0 dump" says
	Near() []netip.Prefix             // the networks that the server is in, without the VPN
	Home() []netip.Prefix             // those of them that are the home's, and not of containers
	DNS() string                      // the server's own name server
	Hold(c Config) error              // puts back what others removed
	Call(t Card) error                // finds the other side anew, whose address may have changed
	Outside(ctx context.Context) (four, six string, err error)
	Find(ctx context.Context, name string) ([]string, error)
}

// Heard is when the other side was last heard, and how much went through.
type Heard struct {
	Last     time.Time `json:"last,omitzero"`
	From     string    `json:"from,omitempty"`
	Received int64     `json:"received_bytes"` // from it
	Sent     int64     `json:"sent_bytes"`
}

// Seen is a device with what is known about it.
type Seen struct {
	Device
	Heard
}

// SeenTunnel is a tunnel without its keys.
type SeenTunnel struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"` // "home" or "provider"
	Name      string   `json:"name"`
	On        bool     `json:"on"`
	Endpoint  string   `json:"endpoint"`
	Addresses []string `json:"addresses"`
	DNS       []string `json:"dns,omitempty"`
	MTU       int      `json:"mtu,omitempty"`
	Allowed   []string `json:"allowed"` // what is reached there
	Public    string   `json:"public_key"`
	May       string   `json:"may,omitempty"` // what another home may reach here
	To        []string `json:"to,omitempty"`
	Network   string   `json:"network,omitempty"` // Docker's, whose containers use a provider
	Subnet    string   `json:"subnet,omitempty"`
	Whole     bool     `json:"whole,omitempty"` // the whole server uses it
	Why       string   `json:"why,omitempty"`   // it doesn't work
	Heard
}

// View is what people see.
type View struct {
	On      bool         `json:"on"`
	Address string       `json:"address"`
	Six     string       `json:"six,omitempty"`
	Port    int          `json:"port"`
	MTU     int          `json:"mtu,omitempty"`
	Reach   string       `json:"reach,omitempty"`
	DNS     string       `json:"dns,omitempty"`
	Public  string       `json:"public_key,omitempty"`
	Why     string       `json:"why,omitempty"` // it doesn't work
	Devices []Seen       `json:"devices"`
	Tunnels []SeenTunnel `json:"tunnels"`
	Home    []string     `json:"home"`                  // the networks of this home, which another one has to know
	Until   time.Time    `json:"trying_until,omitzero"` // the server's way to the internet is undone then, if nobody confirms it
}

// Settings are those of the server's side.
type Settings struct {
	On      bool   `json:"on"`
	Address string `json:"address"`
	Six     bool   `json:"six,omitempty"` // devices also get an IPv6 address
	Port    int    `json:"port"`
	MTU     int    `json:"mtu,omitempty"`
	Reach   string `json:"reach,omitempty"`
	DNS     string `json:"dns,omitempty"`
}

// Change is what a device may do.
type Change struct {
	May string   `json:"may"`
	To  []string `json:"to,omitempty"` // for "some"
	Off bool     `json:"off,omitempty"`
	// Home says that it's the server of another home, and Behind are the networks there.
	Home   bool     `json:"home,omitempty"`
	Behind []string `json:"behind,omitempty"`
	// Public is the device's own key, if it made one itself. Then it isn't known here.
	Public string `json:"public_key,omitempty"`
	// Again makes new keys for a device that is there. The old ones are worth nothing then.
	Again bool `json:"again,omitempty"`
}

// TunnelChange is what can be changed about a tunnel that came as a file.
type TunnelChange struct {
	Name  string   `json:"name"`
	On    bool     `json:"on"`
	May   string   `json:"may,omitempty"`
	To    []string `json:"to,omitempty"`
	Whole bool     `json:"whole,omitempty"`
}

// Trial is a new way of the whole server to the internet. It has to be confirmed.
type Trial struct {
	Key   string    `json:"key,omitempty"`
	Until time.Time `json:"until,omitzero"`
}

// Manager keeps the VPN.
type Manager struct {
	File    string
	Host    Host
	Persist func() error
	Log     func(string)
	Time    time.Duration // in which a change has to be confirmed, usually two minutes
	Now     func() time.Time

	mu    sync.Mutex
	c     Config
	near  []netip.Prefix // when it was applied
	home  []netip.Prefix
	why   string
	whys  map[string]string // of single cards
	trial *struct {
		Trial
		was Config
	}
	called map[string]time.Time // when the other side was last looked for
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Load reads the settings and starts it.
func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.c = Config{Address: "10.253.0.1/24", Port: 51820}
	c := m.c
	if _, err := toml.DecodeFile(m.File, &c); os.IsNotExist(err) {
		return nil
	} else if err == nil {
		err = c.Valid(nil)
		if err == nil {
			m.c = c
			return m.apply()
		}
		m.why = err.Error()
		return errors.New("the settings of the VPN can't be used: " + err.Error())
	} else {
		m.why = err.Error()
		return errors.New("the settings of the VPN can't be read: " + err.Error())
	}
}

func (m *Manager) apply() error {
	m.near, m.home = m.Host.Near(), m.Host.Home()
	why, err := m.Host.Up(m.c, m.near, m.home)
	m.why, m.whys = "", why
	if err != nil {
		m.why = err.Error()
	}
	return err
}

// errTrial is the answer while a change waits.
var errTrial = errors.New("first say whether the server's new way to the internet stays")

// set saves and applies. What fails isn't kept.
func (m *Manager) set(c Config) error {
	if m.trial != nil {
		return errTrial
	}
	if c.Key == "" {
		c.Key, _ = pair()
	}
	if err := c.Valid(m.Host.Near()); err != nil {
		return err
	}
	was := m.c
	m.c = c
	err := m.apply()
	if err == nil {
		if err = m.save(c); err == nil {
			return nil
		}
	}
	m.c = was
	return errors.Join(err, m.apply())
}

// save writes the settings. If that fails, the old ones are there again.
func (m *Manager) save(c Config) error {
	b, err := toml.Marshal(c)
	if err != nil {
		return err
	}
	old, had := os.ReadFile(m.File)
	if had != nil && !os.IsNotExist(had) {
		return had
	}
	put := func(b []byte) error {
		if err := os.WriteFile(m.File+".new", b, 0o600); err != nil {
			return err
		}
		return os.Rename(m.File+".new", m.File)
	}
	if err = put(b); err == nil {
		if err = m.Persist(); err == nil {
			return nil
		}
	}
	if had == nil {
		return errors.Join(err, put(old))
	}
	if e := os.Remove(m.File); e != nil && !os.IsNotExist(e) {
		err = errors.Join(err, e)
	}
	return err
}

// try applies a change that could cut the server off, without saving it. A restart undoes it too.
func (m *Manager) try(c Config) (Trial, error) {
	if m.trial != nil {
		return Trial{}, errTrial
	}
	if err := c.Valid(m.Host.Near()); err != nil {
		return Trial{}, err
	}
	was := m.c
	m.c = c
	if err := m.apply(); err != nil {
		m.c = was
		return Trial{}, errors.Join(err, m.apply())
	}
	m.trial = &struct {
		Trial
		was Config
	}{Trial{secret(), m.now().Add(cmp.Or(m.Time, 2*time.Minute)).UTC()}, was}
	return m.trial.Trial, nil
}

// Keep confirms it. is says whether the key was for a change here.
func (m *Manager) Keep(key string) (is bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.trial == nil || key != m.trial.Key || !m.now().Before(m.trial.Until) {
		return false, nil
	}
	if err := m.save(m.c); err != nil {
		return true, err
	}
	m.trial = nil
	return true, nil
}

// Undo ends a trial now.
func (m *Manager) Undo() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.undo()
}

func (m *Manager) undo() error {
	if m.trial == nil {
		return nil
	}
	m.c, m.trial = m.trial.was, nil
	return m.apply()
}

// heard reads what wg says about the other sides of a card, by their keys.
func (m *Manager) heard(link string) map[string]Heard {
	out := map[string]Heard{}
	s, _ := m.Host.Dump(link)
	for _, l := range strings.Split(s, "\n") {
		f := strings.Split(l, "\t")
		if len(f) != 8 {
			continue
		}
		var x Heard
		if n, _ := strconv.ParseInt(f[4], 10, 64); n > 0 {
			x.Last = time.Unix(n, 0).UTC()
		}
		if a, err := netip.ParseAddrPort(f[2]); err == nil {
			x.From = a.Addr().Unmap().String()
		}
		x.Received, _ = strconv.ParseInt(f[5], 10, 64)
		x.Sent, _ = strconv.ParseInt(f[6], 10, 64)
		out[f[0]] = x
	}
	return out
}

func (m *Manager) View() View {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := View{On: m.c.On, Address: m.c.Address, Six: m.c.Six, Port: m.c.Port, MTU: m.c.MTU, Reach: m.c.Reach, DNS: m.c.DNS, Why: cmp.Or(m.why, m.whys[Link]), Devices: []Seen{}, Tunnels: []SeenTunnel{}, Home: []string{}}
	if m.c.Key != "" {
		v.Public, _ = publicOf(m.c.Key)
	}
	for _, p := range m.Host.Home() {
		if p.Addr().Is4() {
			v.Home = append(v.Home, p.String())
		}
	}
	if m.trial != nil {
		v.Until = m.trial.Until
	}
	var said map[string]Heard
	if m.c.On {
		said = m.heard(Link)
	}
	for _, d := range m.c.Devices {
		v.Devices = append(v.Devices, Seen{d, said[d.Public]})
	}
	for _, t := range m.c.Tunnels {
		x := SeenTunnel{ID: t.ID, Kind: t.Kind, Name: t.Name, On: t.On, Endpoint: t.Endpoint, Addresses: t.Addresses, DNS: t.DNS, MTU: t.MTU, Allowed: t.Allowed, Public: t.Public, May: t.May, To: t.To, Network: t.Network, Subnet: t.Subnet, Whole: t.Whole, Why: m.whys[t.Link()]}
		if t.On {
			x.Heard = m.heard(t.Link())[t.Public]
		}
		v.Tunnels = append(v.Tunnels, x)
	}
	return v
}

func (m *Manager) clone() Config {
	c := m.c
	c.Devices, c.Tunnels = slices.Clone(c.Devices), slices.Clone(c.Tunnels)
	return c
}

// Set changes the server's side. Its devices keep their place in the network.
func (m *Manager) Set(s Settings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.clone()
	if s.Address != c.Address && len(c.Devices) > 0 {
		return errors.New("the devices know the VPN's network. Remove them before you change it")
	}
	c.On, c.Address, c.Port, c.MTU, c.Reach, c.DNS = s.On, strings.TrimSpace(s.Address), s.Port, s.MTU, strings.TrimSpace(s.Reach), strings.TrimSpace(s.DNS)
	if !s.Six {
		c.Six = ""
	} else if c.Six == "" {
		c.Six = newSix()
	}
	return m.set(c)
}

// trimmed takes away what is empty.
func trimmed(l []string) (out []string) {
	for _, x := range l {
		if x = strings.TrimSpace(x); x != "" && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

// Put adds a device or another home, or changes what it may do. With new keys, text is what it
// has to be given. Nobody can see that again.
func (m *Manager) Put(name string, x Change) (text string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.clone()
	name = strings.TrimSpace(name)
	i := slices.IndexFunc(c.Devices, func(d Device) bool { return d.Name == name })
	var d Device
	if i >= 0 {
		if d = c.Devices[i]; !x.Again && x.Public != "" && x.Public != d.Public {
			return "", errors.New("there is already a device with this name")
		}
	}
	d.Name, d.May, d.Off, d.Home, d.To, d.Behind = name, x.May, x.Off, x.Home, nil, nil
	if x.May == "some" {
		d.To = trimmed(x.To)
	}
	if x.Home {
		d.Behind = trimmed(x.Behind)
	} else {
		d.Endpoint = ""
	}
	if i >= 0 && !x.Again {
		c.Devices[i] = d
		return "", m.set(c)
	}
	if c.Reach == "" {
		return "", errors.New("first say how your home is reached from outside")
	}
	private := "(the key that the device made itself)"
	if d.Public, d.Shared = x.Public, secret(); d.Public == "" {
		private, d.Public = pair()
	}
	if c.Key == "" {
		c.Key, _ = pair()
	}
	if d.IP == "" {
		if d.IP, err = c.free(); err != nil {
			return "", err
		}
	}
	if text, err = c.text(d, private, m.Host.Home(), m.Host.DNS()); err != nil {
		return "", err
	}
	if i >= 0 {
		c.Devices[i] = d
	} else {
		c.Devices = append(c.Devices, d)
	}
	return text, m.set(c)
}

// Bring adds a tunnel from a file that somebody else made. notes say what is different here.
func (m *Manager) Bring(kind, file string, x TunnelChange) (id string, notes []string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, notes, err := Read(kind, x.Name, file)
	if err != nil {
		return "", nil, err
	}
	c := m.clone()
	if t.ID, err = c.freeID(); err != nil {
		return "", nil, err
	}
	if kind == "provider" {
		if t.Subnet, err = freeSubnet(t.ID, m.Host.Near()); err != nil {
			return "", nil, err
		}
		t.Network = slug(t.Name)
		if t.Network == "vpn-" || slices.ContainsFunc(c.Tunnels, func(o Tunnel) bool { return o.Network == t.Network }) {
			t.Network = "vpn-provider-" + t.ID
		}
	} else {
		t.May, t.To = x.May, nil
		if x.May == "some" {
			t.To = trimmed(x.To)
		}
	}
	c.Tunnels = append(c.Tunnels, t)
	return t.ID, notes, m.set(c)
}

// Alter changes a tunnel. If the whole server goes another way to the internet then, it has to
// be confirmed with the key.
func (m *Manager) Alter(id string, x TunnelChange) (Trial, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.clone()
	i := slices.IndexFunc(c.Tunnels, func(t Tunnel) bool { return t.ID == id })
	if i < 0 {
		return Trial{}, errors.New("there is no such tunnel")
	}
	t := &c.Tunnels[i]
	before := t.On && t.Whole
	t.Name, t.On = strings.TrimSpace(x.Name), x.On
	if t.Kind == "provider" {
		t.Whole = x.Whole
	} else if t.May, t.To = x.May, nil; x.May == "some" {
		t.To = trimmed(x.To)
	}
	if t.On && t.Whole && !before {
		return m.try(c)
	}
	return Trial{}, m.set(c)
}

// Drop removes a tunnel.
func (m *Manager) Drop(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.clone()
	n := len(c.Tunnels)
	if c.Tunnels = slices.DeleteFunc(c.Tunnels, func(t Tunnel) bool { return t.ID == id }); len(c.Tunnels) == n {
		return errors.New("there is no such tunnel")
	}
	return m.set(c)
}

// Copy is a tunnel as a file, with its keys.
func (m *Manager) Copy(id string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.c.Tunnels {
		if t.ID == id {
			return t.Text(), nil
		}
	}
	return "", errors.New("there is no such tunnel")
}

// Remove ends what a device may do, for good.
func (m *Manager) Remove(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.clone()
	n := len(c.Devices)
	if c.Devices = slices.DeleteFunc(c.Devices, func(d Device) bool { return d.Name == name }); len(c.Devices) == n {
		return errors.New("there is no device with this name")
	}
	return m.set(c)
}

// Take uses a VPN that was set up on another system.
func (m *Manager) Take(c Config) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.c.Devices) > 0 {
		return errors.New("the VPN here has devices already")
	}
	c.On, c.Tunnels = true, m.c.Tunnels
	return m.set(c)
}

// By says which device or other home an address belongs to.
func (m *Manager) By(ip string) (name string, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return "", false
	}
	in := func(l []string) bool {
		ps, _ := prefixes(l)
		return slices.ContainsFunc(ps, func(p netip.Prefix) bool { return p.Contains(a) })
	}
	for _, d := range m.c.Devices {
		if d.IP == ip || m.c.six(d.IP) == ip || in(d.Behind) {
			return d.Name, true
		}
	}
	for _, t := range m.c.Tunnels {
		if t.Kind == "home" && t.On && in(t.Allowed) {
			return t.Name, true
		}
	}
	return "", false
}

// Outside is how the home looks from the internet.
type Outside struct {
	Four  string    `json:"address,omitempty"`
	Six   string    `json:"six,omitempty"`
	Why   string    `json:"why,omitempty"`   // nobody could be asked
	Name  string    `json:"name,omitempty"`  // the one that is set, if it isn't an address
	Found []string  `json:"found,omitempty"` // where it leads
	Fits  bool      `json:"fits"`            // it leads here
	Heard time.Time `json:"heard,omitzero"`  // when a device was last heard from outside of the home
}

// Look asks a computer on the internet for the home's address, and where the name leads.
func (m *Manager) Look(ctx context.Context) (o Outside) {
	v := m.View()
	var err error
	if o.Four, o.Six, err = m.Host.Outside(ctx); err != nil {
		o.Why = err.Error()
	}
	if a, err := netip.ParseAddr(v.Reach); err == nil {
		o.Found = []string{a.String()}
	} else if v.Reach != "" {
		o.Name = v.Reach
		o.Found, _ = m.Host.Find(ctx, v.Reach)
	}
	o.Fits = slices.ContainsFunc(o.Found, func(s string) bool { return s == o.Four || s == o.Six })
	for _, d := range v.Devices {
		if a, err := netip.ParseAddr(d.From); err == nil && !a.IsPrivate() && !a.IsLinkLocalUnicast() && d.Last.After(o.Heard) {
			o.Heard = d.Last
		}
	}
	return o
}

// Tick keeps it working when the network changes or Docker starts, and undoes what nobody
// confirmed. It's called every few seconds.
func (m *Manager) Tick() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.trial != nil && !m.now().Before(m.trial.Until) {
		if err := m.undo(); err != nil {
			m.Log("the server's old way to the internet can't be brought back: " + err.Error())
		} else {
			m.Log("nobody confirmed the server's new way to the internet, so it was undone")
		}
	}
	cards := m.c.Cards()
	if len(cards) == 0 && len(m.c.Tunnels) == 0 {
		return
	}
	was, gone := m.why, false
	for _, x := range cards {
		_, err := m.Host.Dump(x.Link)
		gone = gone || err != nil
	}
	if gone || m.why != "" || len(m.whys) > 0 && m.due("", time.Minute) || !slices.Equal(m.Host.Home(), m.home) || !slices.Equal(m.Host.Near(), m.near) {
		m.apply()
	}
	if m.why == "" {
		if err := m.Host.Hold(m.c); err != nil {
			m.why = err.Error()
		}
	}
	// The other side may have another address since yesterday.
	for _, x := range cards {
		for key, name := range x.Names {
			if h := m.heard(x.Link)[key]; m.now().Sub(h.Last) > 3*time.Minute && m.due(x.Link, time.Minute) {
				if err := m.Host.Call(x); err != nil {
					m.Log(name + " can't be found now: " + err.Error())
				}
				break
			}
		}
	}
	if m.why != was && m.why != "" {
		m.Log("the VPN doesn't work: " + m.why)
	}
}

// due says whether something was done long enough ago to do it again.
func (m *Manager) due(what string, after time.Duration) bool {
	if m.called == nil {
		m.called = map[string]time.Time{}
	}
	if m.now().Sub(m.called[what]) < after {
		return false
	}
	m.called[what] = m.now()
	return true
}
