package firewall

import (
	"errors"
	"net/netip"
	"os"
	"slices"
	"sync"

	"github.com/BurntSushi/toml"
)

// Host is what the manager needs from the system.
type Host interface {
	Apply(rules string) error
	Paused() bool // somebody has switched it off at the server's own screen
	Resume()
	There() bool                                                // our rules are still there
	World() (near []netip.Prefix, groups []string, mark string) // mark changes when the groups are new ones
}

// View is everything about it.
type View struct {
	Settings
	Home     []string  `json:"home"` // the networks from which it can be reached
	Services []Service `json:"services"`
	Why      string    `json:"why,omitempty"`
	Paused   bool      `json:"paused,omitempty"` // it was switched off at the server's own screen
}

// Manager keeps the rules as they should be.
type Manager struct {
	File      string
	Host      Host
	VPN       func() int // its port, or 0
	Tailscale func() (bool, Tail)
	Home      func() int   // the home page's port, or 0
	SSH       func() int   // its port, or 0
	Logs      func() int   // where logs of other devices come in, or 0
	Screens   func() []int // ports of virtual machines' screens
	Persist   func() error
	Log       func(string)

	mu   sync.Mutex
	s    Settings
	last string
	why  string
}

// Load reads the settings and applies them. If they can't be read, the usual ones count.
func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var s Settings
	_, err := toml.DecodeFile(m.File, &s)
	if os.IsNotExist(err) {
		err = nil
	} else if err == nil {
		err = s.Valid()
	}
	if err != nil {
		s, m.why = Settings{}, "its settings can't be read: "+err.Error()
		err = errors.New("the firewall: " + m.why)
	}
	m.s = s
	return errors.Join(err, m.apply(s))
}

func (m *Manager) world() (World, string) {
	near, groups, mark := m.Host.World()
	w := World{Near: near, Groups: groups}
	if m.VPN != nil {
		w.VPN = m.VPN()
	}
	if m.Home != nil {
		w.Home = m.Home()
	}
	if m.SSH != nil {
		w.SSH = m.SSH()
	}
	if m.Logs != nil {
		w.Logs = m.Logs()
	}
	if m.Screens != nil {
		w.Screens = m.Screens()
	}
	if m.Tailscale != nil {
		w.Tailscale, w.Tail = m.Tailscale()
	}
	return w, mark
}

func (m *Manager) apply(s Settings) error {
	if m.Host.Paused() {
		return nil
	}
	w, mark := m.world()
	r := s.Rules(w)
	if r+mark == m.last && (s.Off || m.Host.There()) {
		return nil
	}
	if err := m.Host.Apply(r); err != nil {
		m.last = ""
		return err
	}
	m.last = r + mark
	return nil
}

// Set changes the settings. from is who asks, and can't lock themselves out.
func (m *Manager) Set(s Settings, from netip.Addr) error {
	if err := s.Valid(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if w, _ := m.world(); from.IsValid() && !s.Lets(from, w) {
		return errors.New("with that, your own computer (" + from.Unmap().String() + ") couldn't reach the server any more. Add its network first")
	}
	b, err := toml.Marshal(s)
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
	m.Host.Resume()
	if err = m.apply(s); err == nil {
		if err = put(b); err == nil {
			err = m.Persist()
		}
	}
	if err == nil {
		m.s, m.why = s, ""
		return nil
	}
	if had == nil {
		err = errors.Join(err, put(old))
	} else if e := os.Remove(m.File); e != nil && !os.IsNotExist(e) {
		err = errors.Join(err, e)
	}
	return errors.Join(err, m.apply(m.s))
}

func (m *Manager) View() View {
	m.mu.Lock()
	defer m.mu.Unlock()
	w, _ := m.world()
	v := View{Settings: m.s, Services: own(w, m.s), Why: m.why, Home: []string{}, Paused: m.Host.Paused()}
	for _, p := range m.s.nets(w) {
		if !slices.Contains(v.Home, p.String()) {
			v.Home = append(v.Home, p.String())
		}
	}
	return v
}

// Tick follows changes of the network and of Docker. It's called every few seconds.
func (m *Manager) Tick() {
	m.mu.Lock()
	defer m.mu.Unlock()
	was := m.why
	if err := m.apply(m.s); err != nil {
		m.why = err.Error()
	} else if was != "" && m.last != "" {
		if _, err := os.Stat(m.File); err != nil || m.read() {
			m.why = ""
		}
	}
	if m.why != "" && m.why != was {
		m.Log("the firewall doesn't work: " + m.why)
	}
}

func (m *Manager) read() bool {
	var s Settings
	_, err := toml.DecodeFile(m.File, &s)
	return err == nil && s.Valid() == nil
}
