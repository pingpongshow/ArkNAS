package pool

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/health"
)

// Grade says how well an open pool is.
type Grade string

const (
	Fine   Grade = ""
	Errors Grade = "errors"   // a drive made mistakes, and so far every file is right
	Weak   Grade = "degraded" // it works, but without one or more of its drives
	Dead   Grade = "failed"   // its files can't be used, or not be written, any more
)

// Condition is what is known about an open pool. Finding it out reads nothing from a
// drive, so drives that sleep go on sleeping.
type Condition struct {
	Grade Grade
	Text  string // without the pool's name, beginning with a small letter
	Do    string
	// Lost are the drives that the pool works without, by model and serial number.
	Lost []string
	// Errors counts what each drive did wrong, by the same name.
	Errors map[string]uint64
}

// watch looks at every open pool. m.change must be held.
func (m *Manager) watch() {
	m.mu.Lock()
	ps := slices.Clone(m.pools)
	m.mu.Unlock()
	for _, p := range ps {
		if !p.Listed {
			continue
		}
		c, r := Condition{}, Room{}
		if m.h.Where(&p) != "" {
			if c = m.h.Watch(&p); c.Grade != Dead {
				r = m.h.Room(&p)
			}
			// A drive that is gone also made mistakes before that, and Btrfs goes on listing it.
			if (c.Grade == Fine || c.Grade == Errors) && p.Degraded {
				c = Condition{Grade: Weak, Lost: p.Missing, Text: strings.Join(p.Missing, " and ") + " is missing"}
			}
			if ch := m.changing(p.Name); ch != nil && c.Grade == Weak {
				c.Do = "Wait for the end of the work on it: " + ch.String()
				m.mu.Lock()
				if why := m.said[p.Name]; strings.Contains(why, keyless) {
					c.Do = "Give its passphrase again, so that the work on it can go on: " + ch.String()
				}
				m.mu.Unlock()
			}
		}
		if c.Grade == Weak && c.Do == "" {
			c.Do = "Look at the cable first. If the drive is broken, put in another one and use \"pool replace\". Until then, another failure may cost files"
		}
		m.mu.Lock()
		m.state[p.Name], m.use[p.Name] = c, r
		m.mu.Unlock()
	}
}

// Alerts lists what people should know about the pools.
func (m *Manager) Alerts() (out []health.Alert) {
	m.mu.Lock()
	defer m.mu.Unlock()
	add := func(name string, l health.Level, text, do string) {
		out = append(out, health.Alert{What: "pool " + name, Level: l, Text: "The pool " + name + " " + text, Do: do})
	}
	if m.fault != nil {
		out = append(out, health.Alert{What: "pools", Level: health.Urgent, Text: m.fault.Error(), Do: "Don't use any of the pools' drives for something else"})
	}
	for _, p := range m.pools {
		i := slices.IndexFunc(m.saved, func(s Saved) bool { return p.Listed && s.Name == p.Name })
		if i < 0 {
			continue
		}
		if l, text, do := m.fullness(&p); l != "" {
			out = append(out, health.Alert{What: "space " + p.Name, Level: l, Text: "The pool " + p.Name + " " + text, Do: do})
		}
		if t := damage(m.saved[i].Scrub, p.FS == "btrfs"); t != "" {
			out = append(out, health.Alert{What: "files " + p.Name, Level: health.Urgent, Text: "The pool " + p.Name + " " + t, Do: "Restore these files from a backup, or delete them. Then scrub the pool again"})
		}
		c, ch := m.state[p.Name], m.saved[i].Change
		if ch.recrypts() && ch.begun() && m.h.Where(&p) != "" {
			planned := c.Grade == Weak && ch.Old != "" && len(c.Lost) < 2 && !slices.ContainsFunc(c.Lost, func(id string) bool { return id != ch.Old })
			why := m.said[p.Name]
			if why != "" && (planned || c.Grade == Fine) {
				add(p.Name, health.Warning, "needs attention: "+why, "The files can be used meanwhile")
				continue
			}
			if planned { // it's supposed to be like that
				continue
			}
		}
		switch c.Grade {
		case Errors:
			add(p.Name, health.Warning, "had errors: "+c.Text, c.Do)
		case Weak:
			add(p.Name, health.Urgent, "works without all of its drives: "+c.Text, c.Do)
		case Dead:
			add(p.Name, health.Urgent, "has failed: "+c.Text, c.Do)
		case Fine:
			if why := m.said[p.Name]; why != "" && m.saved[i].Start && m.h.Where(&p) == "" && !m.shut[p.Name] && !strings.HasSuffix(why, "waits for its key") { // for those there is one alert together
				l := health.Urgent
				if p.Locked {
					l = health.Warning
				}
				add(p.Name, l, "isn't open: "+why, "Programs that keep their files there can't start. Use \"pool open\" when the cause is gone")
			}
		}
	}
	return out
}

// Standing is how a place in the folder of disks and pools can be used now.
type Standing struct {
	Pool  string
	Open  bool
	Grade Grade
	Why   string // why it can't be used
}

// Standing tells whether programs may use a path below /mnt. It's false for a folder
// that only has the name of a pool, however it came to be there.
func (m *Manager) Standing(name string) (Standing, bool) {
	p := m.get(name)
	if p == nil {
		return Standing{}, false
	}
	m.mu.Lock()
	c, why := m.state[name], m.said[name]
	busy := m.busy == name
	m.mu.Unlock()
	s := Standing{Pool: name, Open: m.h.Where(p) != "", Grade: c.Grade}
	switch {
	case !s.Open && why != "":
		s.Why = why
	case !s.Open:
		s.Why = "the pool is closed"
	case c.Grade == Dead:
		s.Why = "the pool has failed: " + c.Text
	case busy:
		s.Why = "the pool is being opened or closed"
	}
	return s, true
}

// count writes down what a drive did wrong.
func mistakes(read, write, bad uint64) string {
	var out []string
	for _, x := range []struct {
		n uint64
		s string
	}{{read, "reading failed %d times"}, {write, "writing failed %d times"}, {bad, "%d blocks were wrong"}} {
		if x.n > 0 {
			out = append(out, fmt.Sprintf(x.s, x.n))
		}
	}
	return strings.Join(out, ", ")
}

var errSlow = errors.New("it doesn't answer")

// within gives up waiting for something that a broken drive may hold up for ever.
func within(d time.Duration, f func() error) error {
	end := make(chan error, 1)
	go func() { end <- f() }()
	select {
	case err := <-end:
		return err
	case <-time.After(d):
		return errSlow
	}
}
