// Package tune changes a few of the kernel's settings for the network and for writing to
// disks, and puts them back.
package tune

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/BurntSushi/toml"
)

// Settings are the owner's choices. Zero and empty mean what the system does by itself.
type Settings struct {
	// Dirty is how much of the memory may hold data that isn't on its disk yet, in percent.
	// Programs that write more have to wait. Begin is from how much on it's written without
	// a break, and Seconds how old it may become before that.
	Dirty   int `toml:"write_cache_percent,omitempty" json:"write_cache_percent"`
	Begin   int `toml:"write_begin_percent,omitempty" json:"write_begin_percent"`
	Seconds int `toml:"write_after_seconds,omitempty" json:"write_after_seconds"`
	// Network is "", "fast" for 10 Gbit/s, or "fastest" for 25 Gbit/s and more.
	Network string `toml:"network,omitempty" json:"network"`
	// Plain are network cards that don't do a part of the work themselves. Some do it wrong,
	// and then the connection stops now and then.
	Plain []string `toml:"plain_cards,omitempty" json:"plain_cards"`
}

// Valid checks them.
func (s Settings) Valid() error {
	switch {
	case s.Dirty != 0 && (s.Dirty < 2 || s.Dirty > 60):
		return errors.New("between 2 and 60 percent of the memory can wait to be written")
	case s.Begin != 0 && (s.Begin < 1 || s.Begin > 50):
		return errors.New("writing can begin at 1 to 50 percent of the memory")
	case s.Begin != 0 && s.Begin >= cmpOr(s.Dirty, 20):
		return errors.New("writing has to begin before programs have to wait")
	case s.Dirty != 0 && s.Begin == 0 && s.Dirty <= 10:
		return errors.New("writing has to begin before programs have to wait. Choose also when it begins")
	case s.Seconds != 0 && (s.Seconds < 1 || s.Seconds > 300):
		return errors.New("data can wait 1 to 300 seconds before it's written")
	case s.Network != "" && buffers[s.Network] == 0:
		return fmt.Errorf("%q isn't known", s.Network)
	}
	for _, c := range s.Plain {
		if c == "" || len(c) > 15 || strings.ContainsAny(c, "/ \t\n") || c[0] == '-' || c[0] == '.' {
			return fmt.Errorf("%q isn't a network card", c)
		}
	}
	return nil
}

func cmpOr(a, b int) int {
	if a != 0 {
		return a
	}
	return b
}

// buffers are the most that one connection may have in memory.
var buffers = map[string]int{"fast": 64 << 20, "fastest": 256 << 20}

// values are the kernel's settings for this. Those that aren't named stay as they were.
func (s Settings) values() map[string]string {
	v := map[string]string{}
	set := func(k string, n int) {
		if n != 0 {
			v[k] = strconv.Itoa(n)
		}
	}
	set("vm/dirty_ratio", s.Dirty)
	set("vm/dirty_background_ratio", s.Begin)
	set("vm/dirty_expire_centisecs", s.Seconds*100)
	if s.Seconds != 0 && s.Seconds < 5 {
		set("vm/dirty_writeback_centisecs", s.Seconds*100)
	}
	if n := buffers[s.Network]; n != 0 {
		set("net/core/rmem_max", n)
		set("net/core/wmem_max", n)
		v["net/ipv4/tcp_rmem"] = fmt.Sprint("4096 131072 ", n)
		v["net/ipv4/tcp_wmem"] = fmt.Sprint("4096 65536 ", n)
		set("net/core/netdev_max_backlog", 30000)
		set("net/ipv4/tcp_mtu_probing", 1)
	}
	return v
}

// Manager keeps the settings and uses them.
type Manager struct {
	File    string
	Persist func() error
	Proc    string // /proc/sys
	Before  string // what the system had, until the computer is off
	// Card switches a network card's own work on or off.
	Card  func(card string, own bool) error
	Cards func() []string

	mu  sync.Mutex
	set Settings
}

// Load reads the settings and uses them.
func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var x Settings
	b, err := os.ReadFile(m.File)
	if os.IsNotExist(err) {
		return nil
	}
	if err == nil {
		if _, err = toml.Decode(string(b), &x); err == nil {
			err = x.Valid()
		}
	}
	if err != nil {
		return fmt.Errorf("the settings for the network and for writing can't be used: %w", err)
	}
	was := m.set
	m.set = x
	return m.apply(was)
}

// Get returns them.
func (m *Manager) Get() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	x := m.set
	x.Plain = append([]string{}, x.Plain...)
	return x
}

// Set uses other ones.
func (m *Manager) Set(x Settings) error {
	if err := x.Valid(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range x.Plain {
		if !slices.Contains(m.set.Plain, c) && !slices.Contains(m.Cards(), c) {
			return fmt.Errorf("there is no network card %s", c)
		}
	}
	b, err := toml.Marshal(x)
	if err != nil {
		return err
	}
	was := m.set
	m.set = x
	if err := m.apply(was); err != nil {
		m.set = was
		return errors.Join(err, m.apply(x))
	}
	if err := os.WriteFile(m.File+".new", b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(m.File+".new", m.File); err != nil {
		return err
	}
	return m.Persist()
}

// apply goes from one state to the present one.
func (m *Manager) apply(was Settings) error {
	before := map[string]string{}
	if b, err := os.ReadFile(m.Before); err == nil {
		json.Unmarshal(b, &before)
	}
	now := m.set.values()
	var bad []error
	for _, k := range slices.Sorted(maps.Keys(now)) {
		if _, ok := before[k]; !ok {
			b, err := os.ReadFile(filepath.Join(m.Proc, k))
			if err != nil { // this kernel doesn't have it
				delete(now, k)
				continue
			}
			before[k] = strings.TrimSpace(string(b))
		}
	}
	if b, err := json.Marshal(before); err != nil {
		return err
	} else if err := os.WriteFile(m.Before, b, 0o600); err != nil {
		return err // then nothing could be put back
	}
	for _, k := range slices.Sorted(maps.Keys(before)) {
		v, ok := now[k]
		if !ok {
			v = before[k]
		}
		if err := os.WriteFile(filepath.Join(m.Proc, k), []byte(v), 0o644); err != nil {
			bad = append(bad, err)
		}
	}
	there := m.Cards()
	for _, c := range m.set.Plain {
		if slices.Contains(there, c) {
			bad = append(bad, m.Card(c, false))
		}
	}
	for _, c := range was.Plain {
		if !slices.Contains(m.set.Plain, c) && slices.Contains(there, c) {
			bad = append(bad, m.Card(c, true))
		}
	}
	return errors.Join(bad...)
}
