// Package bays knows in which place of the computer's case each drive is, and shows one by
// its light.
package bays

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
)

// Rack is a group of bays, as they look from the front.
type Rack struct {
	Name    string `toml:"name" json:"name"`
	Rows    int    `toml:"rows" json:"rows"`
	Columns int    `toml:"columns" json:"columns"`
	// Drives are the drives' model and serial numbers, row by row from the top left. Empty
	// for an empty bay.
	Drives []string `toml:"drives" json:"drives"`
}

// Settings are all racks, and what the owner noted about drives.
type Settings struct {
	Racks []Rack            `toml:"racks" json:"racks"`
	Notes map[string]string `toml:"notes,omitempty" json:"notes"`
}

func line(s string, most int) bool {
	return utf8.RuneCountInString(s) <= most && !strings.ContainsFunc(s, unicode.IsControl)
}

// Valid checks them.
func (s Settings) Valid() error {
	if len(s.Racks) > 20 {
		return errors.New("at most 20 groups of bays are possible")
	}
	seen := map[string]bool{}
	for _, r := range s.Racks {
		if !line(r.Name, 40) {
			return errors.New("a name can have 40 letters in one line")
		}
		if r.Rows < 1 || r.Columns < 1 || r.Rows > 30 || r.Columns > 30 {
			return errors.New("a group has 1 to 30 rows and columns")
		}
		if len(r.Drives) != r.Rows*r.Columns {
			return errors.New("the bays don't fit to the rows and columns")
		}
		for _, d := range r.Drives {
			if d == "" {
				continue
			}
			if seen[d] || !line(d, 200) {
				return fmt.Errorf("%s is in two bays", d)
			}
			seen[d] = true
		}
	}
	if len(s.Notes) > 500 {
		return errors.New("there are too many notes")
	}
	for d, n := range s.Notes {
		if !line(d, 200) || !line(n, 200) {
			return errors.New("a note can have 200 letters in one line")
		}
	}
	return nil
}

// Place is where a drive is plugged in.
type Place struct {
	Port string `json:"port"`           // such as "SATA 3"
	Bay  int    `json:"bay,omitempty"`  // if the case says so, from 1
	Lamp bool   `json:"lamp,omitempty"` // there is a light only for this
}

// light is one that blinks.
type light struct {
	end  func()
	over chan struct{}
}

// Manager keeps the map and lights the lamps.
type Manager struct {
	File    string
	Persist func() error
	Sys     string // /sys
	Dev     string // /dev
	// Read reads a bit of a drive past all caches, at a place that differs each time.
	Read func(ctx context.Context, device string) error

	mu  sync.Mutex
	lit map[string]*light
}

// Load reads the map.
func (m *Manager) Load() (Settings, error) {
	s := Settings{Racks: []Rack{}, Notes: map[string]string{}}
	b, err := os.ReadFile(m.File)
	if os.IsNotExist(err) {
		return s, nil
	} else if err == nil {
		if _, err = toml.Decode(string(b), &s); err == nil {
			err = s.Valid()
		}
	}
	if err != nil {
		return Settings{Racks: []Rack{}, Notes: map[string]string{}}, fmt.Errorf("the map of the bays can't be read: %w", err)
	}
	return s, nil
}

// Save keeps another one.
func (m *Manager) Save(s Settings) error {
	for d, n := range s.Notes {
		if strings.TrimSpace(n) == "" {
			delete(s.Notes, d)
		}
	}
	if err := s.Valid(); err != nil {
		return err
	}
	b, err := toml.Marshal(s)
	if err != nil {
		return err
	}
	if err := os.WriteFile(m.File+".new", b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(m.File+".new", m.File); err != nil {
		return err
	}
	return m.Persist()
}

var (
	name = regexp.MustCompile(`^(sd[a-z]+|nvme[0-9]+n[0-9]+|[hv]d[a-z]+)$`)
	ata  = regexp.MustCompile(`-ata-([0-9]+)(?:\.[0-9]+)?$`)
	nvme = regexp.MustCompile(`^pci-[0-9a-f]+:([0-9a-f:.]+)-nvme-([0-9]+)$`)
	usb  = regexp.MustCompile(`-usb-[0-9]+:([0-9.]+):`)
	sas  = regexp.MustCompile(`-(?:sas|scsi)-(?:.*phy([0-9]+)|[0-9]+:[0-9]+:([0-9]+):)`)
)

// Places says where every drive is plugged in, by the kernel's names.
func (m *Manager) Places() map[string]Place {
	out := map[string]Place{}
	ls, _ := filepath.Glob(filepath.Join(m.Dev, "disk/by-path/*"))
	slices.Sort(ls)
	for _, l := range ls {
		if strings.Contains(filepath.Base(l), "-part") {
			continue
		}
		t, err := os.Readlink(l)
		if err != nil || !name.MatchString(filepath.Base(t)) {
			continue
		}
		d, n, port := filepath.Base(t), filepath.Base(l), ""
		if x := ata.FindStringSubmatch(n); x != nil {
			port = "SATA " + x[1]
		} else if x := nvme.FindStringSubmatch(n); x != nil {
			port = "NVMe at " + x[1]
		} else if x := usb.FindStringSubmatch(n); x != nil {
			port = "USB " + x[1]
		} else if x := sas.FindStringSubmatch(n); x != nil {
			port = "SAS " + x[1] + x[2]
		}
		if port != "" && out[d].Port == "" {
			out[d] = Place{Port: port}
		}
	}
	for d, e := range m.cases() {
		p := out[d]
		if b, err := os.ReadFile(filepath.Join(e, "slot")); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
				p.Bay = n + 1
			}
		}
		_, err := os.Stat(filepath.Join(e, "locate"))
		p.Lamp = err == nil
		out[d] = p
	}
	return out
}

// cases finds bays that say themselves which drive they have.
func (m *Manager) cases() map[string]string {
	out := map[string]string{}
	bs, _ := filepath.Glob(filepath.Join(m.Sys, "class/enclosure/*/*/device/block/*"))
	for _, b := range bs {
		out[filepath.Base(b)] = filepath.Dir(filepath.Dir(filepath.Dir(b)))
	}
	return out
}

// lasts is how long a light blinks if nobody switches it off.
var lasts = 2 * time.Minute

// Light shows a drive, or stops that. Where the case has no lamp for it, the drive reads for
// half a second every second, so that its usual light blinks evenly.
func (m *Manager) Light(device string, on bool) error {
	if !name.MatchString(device) {
		return errors.New("there is no such drive")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if l := m.lit[device]; l != nil {
		l.end()
		<-l.over
		delete(m.lit, device)
	}
	if !on {
		return nil
	}
	lamp := ""
	if e := m.cases()[device]; e != "" {
		lamp = filepath.Join(e, "locate")
		if os.WriteFile(lamp, []byte("1"), 0o644) != nil {
			lamp = ""
		}
	}
	ctx, end := context.WithTimeout(context.Background(), lasts)
	if lamp == "" {
		if err := m.Read(ctx, device); err != nil {
			end()
			return fmt.Errorf("the drive can't be read: %w", err)
		}
	}
	if m.lit == nil {
		m.lit = map[string]*light{}
	}
	over := make(chan struct{})
	me := &light{end, over}
	m.lit[device] = me
	go func() {
		defer close(over)
		defer end()
		if lamp != "" {
			<-ctx.Done()
			os.WriteFile(lamp, []byte("0"), 0o644)
			return
		}
		for ctx.Err() == nil {
			for t := time.Now(); time.Since(t) < 500*time.Millisecond && ctx.Err() == nil; {
				if m.Read(ctx, device) != nil {
					return
				}
			}
			select {
			case <-ctx.Done():
			case <-time.After(500 * time.Millisecond):
			}
		}
	}()
	go func() { // it ended by itself
		<-over
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.lit[device] == me {
			delete(m.lit, device)
		}
	}()
	return nil
}

// Lit are the drives that blink now.
func (m *Manager) Lit() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []string{}
	for d := range m.lit {
		out = append(out, d)
	}
	slices.Sort(out)
	return out
}
