// Package idle lets the server sleep when an administrator tells it to, and wakes it through
// the network. It never sleeps by itself: others rely on a server.
package idle

import (
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/BurntSushi/toml"
)

// Settings say what wakes the server.
type Settings struct {
	Wake bool `toml:"wake_by_network" json:"wake_by_network"`
}

// Card is a connection to the network by cable.
type Card struct {
	Name string `json:"name"`
	MAC  string `json:"mac"`
	Can  bool   `json:"can"` // wake the server
	On   bool   `json:"on"`
}

// Host is the computer.
type Host interface {
	Can() bool // it has this kind of sleep
	Cards() []Card
	Wake(card string, on bool) error
	// Sleep returns when the server is awake again.
	Sleep() error
}

// Manager carries it out.
type Manager struct {
	File    string
	Persist func() error
	Host    Host
	Busy    func() []string // what sleep would interrupt, for people
	Log     func(string)

	mu     sync.Mutex
	set    Settings
	failed string
}

// View is for the page.
type View struct {
	Settings
	Can   bool     `json:"can"`
	Cards []Card   `json:"cards"`
	Busy  []string `json:"busy"`            // what sleep would interrupt now
	Error string   `json:"error,omitempty"` // the last try didn't work
}

// Load reads the settings and sets the cards.
func (m *Manager) Load() error {
	x := Settings{}
	b, err := os.ReadFile(m.File)
	if err == nil {
		_, err = toml.Decode(string(b), &x)
	} else if os.IsNotExist(err) {
		err = nil
	}
	if err != nil {
		x = Settings{}
		err = fmt.Errorf("the settings for sleep can't be used: %w", err)
	}
	m.mu.Lock()
	m.set = x
	m.mu.Unlock()
	if x.Wake {
		err = errors.Join(err, m.cards(true))
	}
	return err
}

func (m *Manager) cards(on bool) error {
	var bad []error
	for _, c := range m.Host.Cards() {
		if c.Can && c.On != on {
			bad = append(bad, m.Host.Wake(c.Name, on))
		}
	}
	return errors.Join(bad...)
}

// Settings are the present ones.
func (m *Manager) Settings() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.set
}

// Set takes other ones into use.
func (m *Manager) Set(x Settings) error {
	b, err := toml.Marshal(x)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	old, e := os.ReadFile(m.File)
	if err := os.WriteFile(m.File+".new", b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(m.File+".new", m.File); err != nil {
		return err
	}
	if err := m.Persist(); err != nil {
		if e == nil {
			return errors.Join(err, os.WriteFile(m.File, old, 0o600))
		}
		return errors.Join(err, os.Remove(m.File))
	}
	was := m.set
	m.set = x
	if was.Wake != x.Wake {
		return m.cards(x.Wake)
	}
	return nil
}

// Look is everything for the page.
func (m *Manager) Look() View {
	cs, busy := m.Host.Cards(), append([]string{}, m.Busy()...)
	m.mu.Lock()
	defer m.mu.Unlock()
	return View{Settings: m.set, Can: m.Host.Can(), Cards: cs, Busy: busy, Error: m.failed}
}

// Sleep lets the server sleep now, and returns when it's awake again.
func (m *Manager) Sleep() error {
	s := m.Settings()
	if !m.Host.Can() {
		return errors.New("this computer can't sleep in a way that Linux knows")
	}
	if s.Wake { // some drivers forget it
		if err := m.cards(true); err != nil && m.Log != nil {
			m.Log("sleep: " + err.Error())
		}
	}
	if m.Log != nil {
		m.Log("the server goes to sleep")
	}
	err := m.Host.Sleep()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failed = ""
	if err != nil {
		m.failed = err.Error()
		if m.Log != nil {
			m.Log("the server couldn't sleep: " + m.failed)
		}
	}
	return err
}
