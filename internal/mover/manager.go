package mover

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Refused says why something can't be done now.
type Refused struct{ Why string }

func (e *Refused) Error() string { return e.Why }

// Manager runs the mover. Only one run goes on at a time.
type Manager struct {
	// Routes says where the files of the shares have to go. A share that can't be moved
	// now is named with the reason. Without names it's every share with a direction.
	Routes func(only []string) ([]Route, []Stayed)
	Places func() []Place // every pool and disk that is open now
	Busy   func() string  // why the mover has to wait now, or ""
	File   string         // remembers the last run until the next start of the computer

	mu    sync.Mutex
	care  Care
	since time.Time // the last run by schedule, or the start
	work  *work
	last  *Run
	old   []Run           // all that have ended, the newest first
	away  map[string]int  // places that are being unmounted
	seen  map[string]bool // places that were put in order after the last crash
	again time.Time       // when to try the others again
	pause time.Duration   // between these tries. It grows, because a disk may be gone for long
}

type work struct {
	run  Run
	quit atomic.Bool
	why  string // it was stopped, because
	over chan struct{}
}

// Load reads the last run. Call it once.
func (m *Manager) Load(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.since, m.away, m.seen = now, map[string]int{}, map[string]bool{}
	var rs []Run
	if b, err := os.ReadFile(m.File); err == nil && json.Unmarshal(b, &rs) == nil && len(rs) > 0 {
		m.old, m.last = rs, &rs[0]
	}
}

func (m *Manager) SetCare(c Care) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.care != c {
		m.care, m.since = c, time.Now()
	}
}

// State returns the run that is going on, and the last one that has ended.
func (m *Manager) State() (now, last *Run) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.work != nil && m.work.run.By != "" {
		r := m.work.run
		r.Reasons, r.Moved = slices.Clone(r.Reasons), nil // that's for Runs
		now = &r
	}
	if m.last != nil {
		r := *m.last
		r.Moved = nil
		last = &r
	}
	return now, last
}

// Runs are those that have ended since the computer was started, the newest first, with the
// first names of what was moved.
func (m *Manager) Runs() []Run {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Run{}, m.old...)
}

// Next is when the plan begins the next run, or nothing.
func (m *Manager) Next(now time.Time) time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.care.Next(now)
}

// Moving reports whether files of any share are being moved.
func (m *Manager) Moving() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.work != nil
}

// Start begins a run. Without names every share is moved that has a direction.
func (m *Manager) Start(by string, only []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.free(); err != nil {
		return err
	}
	m.begin(Run{By: by}, func(w *work, care Care) error {
		return m.carry(w, care, func() ([]Route, []Stayed) { return m.Routes(only) })
	})
	return nil
}

// free says whether something else can begin. m.mu must be held.
func (m *Manager) free() error {
	switch {
	case m.work != nil && m.work.run.What != "":
		return &Refused{"files are being moved between disks of the array"}
	case m.work != nil && m.work.run.By != "":
		return &Refused{"the mover is running already"}
	case m.work != nil:
		return &Refused{"the mover puts files in order after a crash. Try it again in a moment"}
	case len(m.away) > 0:
		return &Refused{"a pool or disk is being closed"}
	}
	return nil
}

// Look does something that only reads, but that has to end before a disk is closed.
func (m *Manager) Look(what string, f func(stop func() bool)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.free(); err != nil {
		return err
	}
	m.begin(Run{By: "person", What: what}, func(w *work, _ Care) error { f(w.quit.Load); return nil })
	return nil
}

// Shift moves files for another reason than a share's direction.
func (m *Manager) Shift(what string, bytes int64, routes func() ([]Route, []Stayed)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.free(); err != nil {
		return err
	}
	m.begin(Run{By: "person", What: what, Total: bytes}, func(w *work, care Care) error {
		care.OlderThan, care.OnlyAbove = 0, 0
		return m.carry(w, care, routes)
	})
	return nil
}

// begin starts work in the background. m.mu must be held.
func (m *Manager) begin(r Run, do func(*work, Care) error) {
	r.Began, r.State, r.Reasons = time.Now().Truncate(time.Second), "moving", []Stayed{}
	by := r.By
	w := &work{run: r, over: make(chan struct{})}
	m.work = w
	care := m.care
	go func() {
		err := do(w, care)
		m.mu.Lock()
		r := &w.run
		switch r.File, r.Ended = "", time.Now().Truncate(time.Second); {
		case w.quit.Load():
			r.State, r.Why = "stopped", w.why
		case err != nil:
			r.State, r.Why = "failed", err.Error()
		default:
			r.State, r.Why = "finished", ""
		}
		if by != "" && r.What != "plan" || r.Left > 0 {
			m.last = r
			m.old = append([]Run{*r}, m.old[:min(len(m.old), runs-1)]...)
			m.keep()
		}
		m.work = nil
		close(w.over)
		m.mu.Unlock()
	}()
}

func (m *Manager) keep() {
	if b, err := json.Marshal(m.old); err == nil && m.File != "" {
		os.WriteFile(m.File, b, 0o600)
	}
}

// Stop ends the run soon. The file that is being copied stays where it is.
func (m *Manager) Stop(why string) error {
	m.mu.Lock()
	w := m.work
	if w == nil || w.run.By == "" {
		m.mu.Unlock()
		return &Refused{"the mover isn't running"}
	}
	w.why = why
	w.quit.Store(true)
	m.mu.Unlock()
	<-w.over
	return nil
}

// Leave lets go of a pool or disk that is being unmounted. Call what it returns when that
// has been tried.
func (m *Manager) Leave(dir string) (done func()) {
	m.mu.Lock()
	if m.away == nil {
		m.away, m.seen = map[string]int{}, map[string]bool{}
	}
	m.away[dir]++
	delete(m.seen, dir)
	w := m.work
	if w != nil {
		w.why = dir + " was being unmounted"
		w.quit.Store(true)
	}
	m.mu.Unlock()
	if w != nil {
		<-w.over
	}
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.away[dir]--; m.away[dir] <= 0 {
			delete(m.away, dir)
		}
	}
}

// Tick puts files in order after a crash, and starts a run when it's time.
func (m *Manager) Tick(now time.Time) {
	places := m.Places()
	every := func(w *work, care Care) error {
		return m.carry(w, care, func() ([]Route, []Stayed) { return m.Routes(nil) })
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.work != nil || len(m.away) > 0 {
		return
	}
	for d := range m.seen {
		if !slices.ContainsFunc(places, func(p Place) bool { return p.Dir == d }) {
			delete(m.seen, d)
		}
	}
	if due := m.care.last(now); due.After(m.since) {
		m.since = now
		if now.Sub(due) < 10*time.Minute { // not in the middle of the day because the clock was wrong
			m.begin(Run{By: "schedule"}, every)
			return
		}
	}
	if now.After(m.again) && slices.ContainsFunc(places, func(p Place) bool { return !m.seen[p.Dir] }) {
		m.begin(Run{}, every)
	}
}

// carry does the work of one run.
func (m *Manager) carry(w *work, care Care, find func() ([]Route, []Stayed)) error {
	stay := func(path, why string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if w.run.Left++; len(w.run.Reasons) < most {
			w.run.Reasons = append(w.run.Reasons, Stayed{path, why})
		}
	}
	places := m.Places()
	there := func(p Place) bool { return slices.ContainsFunc(places, func(q Place) bool { return q.Dir == p.Dir }) }
	unclear := map[string]string{}
	for _, p := range places {
		m.mu.Lock()
		seen := m.seen[p.Dir]
		m.mu.Unlock()
		if seen || w.quit.Load() {
			continue
		}
		notes, waits, err := Mend(p, there)
		for _, n := range notes {
			stay(n.Path, n.Why)
		}
		if err != nil {
			unclear[p.Dir] = p.Name + ": " + err.Error()
		} else if waits {
			unclear[p.Dir] = p.Name + " has files that were being moved when the server failed. Their other copy is in use, or on a disk that isn't there"
		}
		m.mu.Lock()
		if m.seen[p.Dir] = unclear[p.Dir] == ""; !m.seen[p.Dir] {
			m.again = time.Now().Add(max(m.pause, 5*time.Second))
		}
		m.mu.Unlock()
	}
	m.mu.Lock()
	if m.pause = min(max(2*m.pause, 5*time.Second), 15*time.Minute); len(unclear) == 0 {
		m.pause = 0
	}
	m.mu.Unlock()
	if w.run.By == "" {
		return nil
	}
	routes, notes := find()
	for _, n := range notes {
		stay(n.Path, n.Why)
	}
	var asked time.Time
	c := carried{
		care: care, stop: w.quit.Load, stay: stay,
		said: func(f string) { m.mu.Lock(); w.run.File = f; m.mu.Unlock() },
		done: func(names []string, b int64) {
			m.mu.Lock()
			defer m.mu.Unlock()
			w.run.Files += len(names)
			w.run.Bytes += b
			w.run.Moved = append(w.run.Moved, names[:min(len(names), named-min(named, len(w.run.Moved)))]...)
		},
		wait: func() bool {
			if time.Since(asked) < time.Second {
				return true
			}
			defer func() { asked = time.Now() }()
			for first := true; ; first = false {
				why := m.Busy()
				m.mu.Lock()
				if w.run.State, w.run.Why = "moving", why; why != "" {
					w.run.State = "waiting"
				}
				m.mu.Unlock()
				if why == "" {
					return true
				}
				if first {
					time.Sleep(100 * time.Millisecond)
				} else {
					time.Sleep(time.Second)
				}
				if w.quit.Load() {
					return false
				}
			}
		},
	}
	var bad []string
	for _, r := range routes {
		for _, from := range r.From {
			if w.quit.Load() {
				return nil
			}
			if why := unclear[from.Dir]; why != "" {
				stay(r.Share, why)
				continue
			}
			if care.OnlyAbove > 0 && !strings.HasPrefix(from.Name, "disk") && full(from.Dir) < care.OnlyAbove {
				continue
			}
			if err := carry(c, r, from); err != nil && !errors.Is(err, errLeave) {
				bad = append(bad, fmt.Sprintf("%s on %s: %v", r.Share, from.Name, err))
			}
		}
	}
	if len(bad) > 0 {
		return errors.New(strings.Join(bad, "; "))
	}
	return nil
}

var errLeave = errors.New("stopped")

// carried is what the work on one place needs to know, and whom it tells about it.
type carried struct {
	care Care
	stop func() bool // soon
	wait func() bool // until work is allowed; false means stop
	said func(file string)
	done func(files []string, bytes int64)
	stay func(path, why string)
}
