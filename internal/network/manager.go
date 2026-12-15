package network

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
)

// Card is a network card in the server.
type Card struct {
	MAC   string `json:"mac"`
	Name  string `json:"name"` // the kernel's
	Model string `json:"model,omitempty"`
	Plug  bool   `json:"plugged"` // a cable is in it, and something at its other end
	WiFi  bool   `json:"wifi,omitempty"`
	In    string `json:"network,omitempty"` // the wireless network in which it is
	Heard int    `json:"percent,omitempty"` // how well it receives that
	Mbit  int    `json:"mbit,omitempty"`
}

// Host does what needs the running system.
type Host interface {
	Cards() []Card
	// Reload makes networkd read its files again. gone are connections that have to be
	// removed before, because it doesn't do that itself.
	Reload(gone []string) error
	Addresses() []string
	// Join restarts wireless cards after their files changed.
	Join(cards []string)
	Scan(card string) ([]Air, error)
	State(device string) State
	Details(Card) Details
	// Routes is the kernel's table, as "ip -json route" writes it.
	Routes() []byte
	// Servers are the name servers that are asked now.
	Servers() []string
	// Ask tries a name server.
	Ask(server, name string) Asked
	// Answer puts rules for nft into effect.
	Answer(rules string) error
}

// Manager changes the network.
type Manager struct {
	File    string // "/etc/arknas/network.toml"
	Files   string // "/run/systemd/network"
	Air     string // "/run/arknas-wifi"
	Run     string // a folder that is empty after a restart of the server
	Persist func() error
	Host    Host
	Time    time.Duration // in which a change has to be confirmed
	Now     func() time.Time
	// Soon does something a moment later. A change begins only after the answer to the
	// request has left, because that has the key in it and the connection may end.
	Soon func(func())
	// Ports are those of the services in Answers, and Also the connections that others make:
	// the VPN and Tailscale. Both may be nil.
	Ports func() Ports
	Also  func() []Place
	// Paused says that somebody at the server's own screen has switched off all limits.
	Paused func() bool

	mu    sync.Mutex
	rules string // those in effect
	trial *Trial
	fault string // why the last change couldn't be used
}

// Trial is a change that isn't confirmed yet.
type Trial struct {
	Config Config    `json:"config"`
	Key    string    `json:"key"` // whoever has it can confirm
	Until  time.Time `json:"until"`
}

// View is the network as it is and as it's set up.
type View struct {
	Config    Config    `json:"config"`
	Cards     []Card    `json:"cards"`
	Addresses []string  `json:"addresses"`
	Trying    bool      `json:"trying"` // a change waits to be confirmed
	Until     time.Time `json:"until,omitzero"`
	Problem   string    `json:"problem,omitempty"` // why the last change couldn't be used
	// Connections are all, also those that nobody set up, and Also those of the VPN and Tailscale.
	Connections []Connection `json:"connections"`
	Also        []Place      `json:"also"`
	Servers     []string     `json:"name_servers"` // that are asked now
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func read(f string) (Config, error) {
	c := Config{}
	if b, err := os.ReadFile(f); err == nil {
		if _, err := toml.Decode(string(b), &c); err != nil {
			return Config{}, fmt.Errorf("%s can't be read: %w", filepath.Base(f), err)
		}
	} else if !os.IsNotExist(err) {
		return c, err
	}
	return c.full(), nil
}

// full has empty lists instead of none.
func (c Config) full() Config {
	if c.Links == nil {
		c.Links = []Link{}
	}
	for i := range c.Links {
		if c.Links[i].VLANs == nil {
			c.Links[i].VLANs = []VLAN{}
		}
	}
	if c.DNS == nil {
		c.DNS = []string{}
	}
	if c.Search == nil {
		c.Search = []string{}
	}
	if c.Routes == nil {
		c.Routes = []Route{}
	}
	for _, l := range []*[]string{&c.Answers.Pages, &c.Answers.Shares, &c.Answers.SSH} {
		if *l == nil {
			*l = []string{}
		}
	}
	return c
}

// Write makes networkd's files from the saved settings, before networkd starts. If they're
// wrong, every card asks the router, so that the server can be reached at all.
func Write(file, files, air string) error {
	c, err := read(file)
	if err != nil {
		return errors.Join(err, put(files, nil), secret(air, nil))
	}
	return errors.Join(put(files, c.Files()), secret(air, c.Wireless()))
}

// put writes our files, and removes the others that are ours.
func put(dir string, files map[string]string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	old, _ := filepath.Glob(filepath.Join(dir, "*-arknas-*"))
	for _, f := range old {
		if _, ok := files[filepath.Base(f)]; !ok {
			if err := os.Remove(f); err != nil {
				return err
			}
		}
	}
	for n, t := range files {
		f := filepath.Join(dir, n)
		if b, err := os.ReadFile(f); err == nil && string(b) == t {
			continue // networkd looks at its time
		}
		if err := os.WriteFile(f+".new", []byte(t), 0o644); err != nil {
			return err
		}
		if err := errors.Join(os.Chmod(f+".new", 0o644), os.Rename(f+".new", f)); err != nil {
			return err
		}
	}
	return nil
}

// secret writes the files of wireless cards, which have passwords, and removes others.
func secret(dir string, files map[string]string) error {
	if dir == "" {
		return nil
	}
	if err := errors.Join(os.MkdirAll(dir, 0o700), os.Chmod(dir, 0o700)); err != nil {
		return err
	}
	old, _ := filepath.Glob(filepath.Join(dir, "*.conf"))
	for _, f := range old {
		if _, ok := files[filepath.Base(f)]; !ok {
			if err := os.Remove(f); err != nil {
				return err
			}
		}
	}
	for n, t := range files {
		f := filepath.Join(dir, n)
		if err := errors.Join(os.WriteFile(f+".new", []byte(t), 0o600), os.Rename(f+".new", f)); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) trialFile() string { return filepath.Join(m.Run, "network") }

// Load goes on with a change that wasn't confirmed yet when this service was restarted.
func (m *Manager) Load() {
	if b, err := os.ReadFile(m.trialFile()); err == nil {
		var t Trial
		if json.Unmarshal(b, &t) == nil {
			m.trial = &t
		}
	}
}

// Look shows everything.
func (m *Manager) Look() (View, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, err := read(m.File)
	v := View{Config: c, Cards: m.Host.Cards(), Addresses: m.Host.Addresses(), Problem: m.fault, Connections: []Connection{}, Also: m.also(), Servers: m.Host.Servers()}
	if m.trial != nil {
		v.Config, v.Trying, v.Until = m.trial.Config, true, m.trial.Until
	}
	for _, p := range v.Config.Places(v.Cards) {
		v.Connections = append(v.Connections, m.connection(p, v.Config, v.Cards))
	}
	v.Config = v.Config.hush()
	return v, err
}

func (m *Manager) connection(p Place, c Config, cards []Card) Connection {
	s := m.Host.State(p.Device)
	// Several cards are faster together only if they share the work.
	one := slices.ContainsFunc(c.Links, func(l Link) bool {
		return strings.HasPrefix(p.ID, l.Cards[0]) && (l.Bond == "active-backup" || l.Bond == "broadcast")
	})
	x := Connection{Place: p, Says: c.Says[p.ID], Up: s.Up, Addresses: append([]string{}, s.Addresses...), Routers: []string{}, MTU: s.MTU, Received: s.Received, Sent: s.Sent}
	for _, d := range cards {
		if s.Up && slices.Contains(p.Cards, d.Name) && d.Plug {
			if one {
				x.Mbit = max(x.Mbit, d.Mbit)
			} else {
				x.Mbit += d.Mbit
			}
			x.WiFi = d.In
		}
	}
	for _, w := range ways(m.Host.Routes(), nil) {
		if w.To == "default" && w.Device == p.Device && w.Via != "" && !slices.Contains(x.Routers, w.Via) {
			x.Routers = append(x.Routers, w.Via)
		}
	}
	return x
}

func (m *Manager) also() []Place {
	if m.Also == nil {
		return []Place{}
	}
	return append([]Place{}, m.Also()...)
}

// setup is what is in effect, also while it's only tried.
func (m *Manager) setup() (Config, error) {
	if m.trial != nil {
		return m.trial.Config, nil
	}
	return read(m.File)
}

// Ways is the table of routes.
func (m *Manager) Ways() []Way {
	m.mu.Lock()
	c, _ := m.setup()
	m.mu.Unlock()
	return ways(m.Host.Routes(), c.Routes)
}

// Card tells more about one.
func (m *Manager) Card(mac string) (Details, error) {
	for _, c := range m.Host.Cards() {
		if c.MAC == strings.ToLower(mac) {
			return m.Host.Details(c), nil
		}
	}
	return Details{}, errors.New("there is no such network card")
}

// Ask tries name servers with a name. They aren't used for anything else by that.
func (m *Manager) Ask(servers []string, name string) ([]Asked, error) {
	if len(servers) == 0 || len(servers) > 8 {
		return nil, errors.New("give from one to 8 name servers")
	}
	if !domain.MatchString(name) {
		return nil, fmt.Errorf("%q isn't a name that can be looked up", name)
	}
	if err := (Config{DNS: servers}).around(); err != nil {
		return nil, err
	}
	out := make([]Asked, len(servers))
	var all sync.WaitGroup
	for i, s := range servers {
		all.Add(1)
		go func() { defer all.Done(); out[i] = m.Host.Ask(s, name) }()
	}
	all.Wait()
	return out, nil
}

func (m *Manager) cards() (all, air []string) {
	for _, c := range m.Host.Cards() {
		all = append(all, c.MAC)
		if c.WiFi {
			air = append(air, c.MAC)
		}
	}
	return all, air
}

// Scan looks for wireless networks nearby.
func (m *Manager) Scan(mac string) ([]Air, error) {
	for _, c := range m.Host.Cards() {
		if c.WiFi && c.MAC == strings.ToLower(mac) {
			return m.Host.Scan(c.Name)
		}
	}
	return nil, errors.New("there is no such wireless card")
}

// use takes a network into effect.
func (m *Manager) use(c Config) error {
	was := map[string]string{}
	old, _ := filepath.Glob(filepath.Join(m.Files, "*-arknas-*"))
	for _, f := range old {
		b, _ := os.ReadFile(f)
		was[filepath.Base(f)] = string(b)
	}
	files := c.Files()
	now := made(files)
	var gone []string
	for n, t := range made(was) {
		if now[n] != t {
			gone = append(gone, n)
		}
	}
	slices.Sort(gone)
	var join []string
	air := c.Wireless()
	if m.Air != "" {
		had := map[string]string{}
		old, _ = filepath.Glob(filepath.Join(m.Air, "*.conf"))
		for _, f := range old {
			b, _ := os.ReadFile(f)
			had[filepath.Base(f)] = string(b)
		}
		for _, h := range m.Host.Cards() {
			if n := strings.ReplaceAll(h.MAC, ":", "-") + ".conf"; h.WiFi && had[n] != air[n] {
				join = append(join, h.Name)
			}
		}
		if err := secret(m.Air, air); err != nil {
			return err
		}
	}
	if !maps.Equal(was, files) {
		if err := put(m.Files, files); err != nil {
			return err
		}
		if err := m.Host.Reload(gone); err != nil {
			return err
		}
	}
	if len(join) > 0 {
		m.Host.Join(join)
	}
	return m.answer(c, false)
}

// answer limits the services to some connections. The rules are checked again and again,
// because ports and names of devices change.
func (m *Manager) answer(c Config, soft bool) error {
	var p Ports
	if m.Ports != nil {
		p = m.Ports()
	}
	r := clearRules
	if m.Paused == nil || !m.Paused() {
		r = c.Answers.Rules(append(c.Places(m.Host.Cards()), m.also()...), p)
	}
	if r == m.rules || m.rules == "" && r == clearRules {
		return nil
	}
	if err := m.Host.Answer(r); err != nil {
		if soft {
			m.rules = ""
		}
		return err
	}
	m.rules = r
	return nil
}

// Try takes a change into use for a while. The old network comes back if nobody confirms it.
func (m *Manager) Try(c Config) (Trial, error) {
	c = c.full()
	for i := range c.Links {
		for j, x := range c.Links[i].Cards {
			c.Links[i].Cards[j] = strings.ToLower(x)
		}
	}
	old, _ := read(m.File)
	c.recall(old)
	if err := c.Valid(m.cards()); err != nil {
		return Trial{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.trial != nil {
		return Trial{}, errors.New("another change waits to be confirmed. Confirm or undo it first")
	}
	b := make([]byte, 16)
	rand.Read(b)
	// What cuts nobody off needs no question.
	if old.settled(c) {
		return Trial{Config: c}, m.save(c)
	}
	t := Trial{Config: c, Key: hex.EncodeToString(b), Until: m.now().Add(m.Time)}
	// This is noted first. If the service ends right now, the next one undoes the change.
	x, err := json.Marshal(t)
	if err == nil {
		err = os.WriteFile(m.trialFile(), x, 0o600)
	}
	if err != nil {
		return t, err
	}
	m.trial, m.fault = &t, ""
	soon := m.Soon
	if soon == nil {
		soon = func(do func()) { time.AfterFunc(time.Second, do) }
	}
	soon(func() { m.begin(t.Key) })
	return t, nil
}

func (m *Manager) begin(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.trial == nil || m.trial.Key != key {
		return // it was undone meanwhile
	}
	if err := m.use(m.trial.Config); err != nil {
		m.fault = errors.Join(err, m.undo()).Error()
	}
}

// Keep confirms a change. Only now is it saved on the boot stick, so a restart of the
// server undoes it too until then.
func (m *Manager) Keep(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.trial == nil || key != m.trial.Key || !m.now().Before(m.trial.Until) {
		return errors.New("there is no change to confirm. It may have been undone already")
	}
	if err := m.save(m.trial.Config); err != nil {
		return err
	}
	m.trial = nil
	return os.Remove(m.trialFile())
}

// settled says whether another setup works in the same way, and only reads differently.
func (c Config) settled(x Config) bool {
	y, z := c.full().Answers, x.full().Answers
	return maps.Equal(c.Files(), x.Files()) && maps.Equal(c.Wireless(), x.Wireless()) && slices.Equal(y.Pages, z.Pages) && slices.Equal(y.Shares, z.Shares) && slices.Equal(y.SSH, z.SSH)
}

func (m *Manager) save(c Config) error {
	b, err := toml.Marshal(c)
	if err != nil {
		return err
	}
	old, had := os.ReadFile(m.File)
	if err = os.WriteFile(m.File+".new", b, 0o600); err == nil {
		err = os.Rename(m.File+".new", m.File)
	}
	if err == nil {
		err = m.Persist()
	}
	if err != nil { // then it's undone later
		if had == nil {
			os.WriteFile(m.File, old, 0o600)
		} else {
			os.Remove(m.File)
		}
	}
	return err
}

// Undo brings the old network back now.
func (m *Manager) Undo() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.trial == nil {
		return nil
	}
	return m.undo()
}

func (m *Manager) undo() error {
	c, err := read(m.File)
	if err = errors.Join(err, m.use(c)); err != nil {
		return err
	}
	m.trial = nil
	if err := os.Remove(m.trialFile()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Tick undoes a change whose time is over.
func (m *Manager) Tick() (undone bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.trial == nil || m.now().Before(m.trial.Until) {
		c, err := m.setup()
		if err != nil {
			return false, nil // the pages say so
		}
		const what = "where the server answers can't be limited: "
		if err := m.answer(c, true); err != nil {
			m.fault = what + err.Error()
		} else if strings.HasPrefix(m.fault, what) {
			m.fault = ""
		}
		return false, nil
	}
	return true, m.undo()
}
