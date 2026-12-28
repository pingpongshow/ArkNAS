package pool

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// Event is something that was done with a pool, or that happened to it.
type Event struct {
	Pool    string    `json:"pool"`
	Time    time.Time `json:"time"`
	Command string    `json:"command,omitempty"` // what somebody asked for; without one, ArkNAS did it by itself
	Steps   []string  `json:"steps,omitempty"`
	Ended   time.Time `json:"ended,omitzero"`
	Error   string    `json:"error,omitempty"`
	Text    string    `json:"text,omitempty"` // what happened, without a command
}

// kept is how many events are kept of each pool.
const kept = 100

// Past keeps what was done with the pools. It's only for people to read: nothing depends on it,
// so a pool is never refused because it can't be written.
type Past struct {
	File    string
	Persist func() error // copies the settings to the boot stick

	mu   sync.Mutex
	read bool
	all  []Event
}

func (p *Past) load() {
	if p.read {
		return
	}
	p.read = true
	if b, err := os.ReadFile(p.File); err == nil {
		json.Unmarshal(b, &p.all) // a damaged one begins anew
	}
}

// All are the events, oldest first.
func (p *Past) All() []Event {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	return slices.Clone(p.all)
}

// note adds an event, or ends the one that began at the same time.
func (p *Past) note(stick bool, es ...Event) error {
	if p == nil || len(es) == 0 {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.load()
	for _, e := range es {
		if i := slices.IndexFunc(p.all, func(o Event) bool {
			return o.Command != "" && o.Command == e.Command && o.Time.Equal(e.Time) && (o.Pool == e.Pool || o.Pool == "")
		}); i >= 0 {
			p.all[i] = e
			continue
		}
		p.all = append(p.all, e)
		n := 0
		for i := len(p.all) - 1; i >= 0; i-- {
			if p.all[i].Pool == e.Pool {
				if n++; n > kept {
					p.all = slices.Delete(p.all, i, i+1)
				}
			}
		}
	}
	b, err := json.Marshal(p.all)
	if err != nil {
		return err
	}
	if err := os.WriteFile(p.File+".new", b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(p.File+".new", p.File); err != nil || !stick || p.Persist == nil {
		return err
	}
	return p.Persist()
}

// names are the pools in the settings.
func (m *Manager) names() (out []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.saved {
		out = append(out, s.Name)
	}
	return out
}

// begun notes that a plan is carried out, and returns what notes its end. The stick is written
// once, at the end: what a command changes in the settings writes it anyway.
func (m *Manager) begun(p *pending) func(error) {
	e := Event{Pool: p.pool, Time: m.Now().UTC(), Command: string(p.Command), Steps: p.Steps}
	before := m.names()
	m.Past.note(false, e)
	return func(err error) {
		e.Ended = m.Now().UTC()
		if err != nil {
			e.Error = err.Error()
		}
		var all []Event
		if e.Pool == "" { // such as all pools of another system at once
			for _, n := range m.names() {
				if !slices.Contains(before, n) {
					x := e
					x.Pool = n
					all = append(all, x)
				}
			}
		}
		if len(all) == 0 {
			all = []Event{e}
		}
		m.Past.note(true, all...)
	}
}

// happened notes what the pools did by themselves, as Tick tells it.
func (m *Manager) happened(news []string) error {
	var es []Event
	for _, n := range news {
		if name, text, ok := strings.Cut(strings.TrimPrefix(n, "pool "), ": "); ok {
			es = append(es, Event{Pool: name, Time: m.Now().UTC(), Text: text})
		}
	}
	if err := m.Past.note(true, es...); err != nil {
		return errors.New("what was done with the pools can't be kept: " + err.Error())
	}
	return nil
}
