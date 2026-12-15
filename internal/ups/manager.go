package ups

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
)

// Host is what the manager needs from the system.
type Host interface {
	// Serve starts NUT's driver and service for a UPS at this computer, or ends them.
	Serve(Settings) error
	Off(cut bool, why string) error // switches the server off, and tells people
	Ask(host string, port int, name string) (map[string]string, error)
	AskAPC(host string, port int) (map[string]string, error)
	Drivers() []string
	Find() []Found // what looks like a UPS at USB
	Lines() []Line // the serial ports
	CanTest() bool // whether the UPS at this computer can test its battery
	Test() error
}

// View is what people see.
type View struct {
	Settings Settings  `json:"settings"`
	State    *State    `json:"state,omitempty"`  // nil if nothing is known
	Since    time.Time `json:"since,omitzero"`   // when power from outside failed
	Why      string    `json:"why,omitempty"`    // it can't be read
	Ending   string    `json:"ending,omitempty"` // why the server is being switched off
	Drivers  []string  `json:"drivers"`
	Found    []Found   `json:"found"`           // while none is used, what could be one
	Serial   []Kind    `json:"serial"`          // drivers for a serial port
	Lines    []Line    `json:"lines"`           // the serial ports that are there
	Would    *Would    `json:"would,omitempty"` // what happens if the power fails now
	Test     Test      `json:"test"`
	Outages  []Outage  `json:"outages"` // the latest first
}

// Kind is a driver, and what it's for.
type Kind struct {
	Driver string `json:"driver"`
	Name   string `json:"name"`
}

// Line is a serial port.
type Line struct {
	Device string `json:"device"`         // such as ttyS0
	Name   string `json:"name,omitempty"` // of the adapter at USB
}

// Test is about the test of the battery.
type Test struct {
	Can     bool   `json:"can"`
	Running bool   `json:"running"`
	Result  string `json:"result,omitempty"` // in the words of the UPS
}

// Outage is a time without power.
type Outage struct {
	Start   time.Time `json:"start"`
	Seconds int       `json:"seconds"`
	Charge  *int      `json:"charge_percent,omitempty"` // the lowest
	Off     bool      `json:"off"`                      // the server was switched off, so the rest isn't known
}

// Value is one thing that the UPS says.
type Value struct {
	Key   string `json:"key"` // its own word for it
	Value string `json:"value"`
}

// Manager watches.
type Manager struct {
	File    string
	History string // a file that remembers the outages
	Host    Host
	Persist func() error
	Log     func(string)
	Now     func() time.Time

	mu     sync.Mutex
	set    Settings
	state  *State
	heard  time.Time // when it last answered
	asked  time.Time // since when it's asked
	since  time.Time
	why    string
	ending string
	gen    int // grows with the settings

	all     map[string]string // everything it says
	can     *bool             // whether it can test its battery. nil if it wasn't asked yet
	tested  time.Time         // when a test was begun
	low     *int              // the lowest charge in this outage
	outages []Outage          // the latest first
}

// How long a UPS may be silent.
const (
	quiet   = 20 * time.Second // while on battery. Then the worst is assumed
	silence = time.Minute      // otherwise, before anybody is told
	// While a UPS tests its battery, it says that there is no power. That's believed only
	// after this time.
	trying = 40 * time.Second
	// Shorter ones aren't worth a line.
	blink = 3 * time.Second
	most  = 50 // outages that are kept
)

func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Now == nil {
		m.Now = time.Now
	}
	m.set, m.asked = Usual(), m.Now()
	if b, err := os.ReadFile(m.History); err == nil {
		json.Unmarshal(b, &m.outages) // without it, only the list is empty
	}
	s := Usual()
	_, err := toml.DecodeFile(m.File, &s)
	if os.IsNotExist(err) {
		return nil
	}
	if err == nil {
		err = s.Valid()
	}
	if err != nil {
		return errors.New("the settings for the UPS can't be used: " + err.Error())
	}
	m.set = s
	return m.Host.Serve(s)
}

func (m *Manager) View() View {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := View{Settings: m.set, Since: m.since, Why: m.why, Ending: m.ending, Drivers: append([]string{}, m.Host.Drivers()...)}
	v.Found = []Found{}
	if m.set.Mode == "off" {
		v.Found = m.Host.Find()
	}
	for d, n := range Serial {
		if slices.Contains(v.Drivers, d) {
			v.Serial = append(v.Serial, Kind{d, n})
		}
	}
	slices.SortFunc(v.Serial, func(a, b Kind) int { return strings.Compare(a.Name, b.Name) })
	v.Serial, v.Lines, v.Outages = append([]Kind{}, v.Serial...), append([]Line{}, m.Host.Lines()...), append([]Outage{}, m.outages...)
	v.Test = Test{Can: m.can != nil && *m.can, Running: m.trying()}
	if m.state != nil && m.why == "" {
		s := *m.state
		v.State = &s
		v.Test.Result = m.all["ups.test.result"]
		if !s.Battery && !s.Forced {
			w := m.set.would(s)
			v.Would = &w
		}
	}
	return v
}

func (m *Manager) trying() bool { return !m.tested.IsZero() && m.Now().Sub(m.tested) < trying }

// secret are values by which one UPS can be told from all others.
var secret = regexp.MustCompile(`(?i)serial`)

// Values is everything the UPS says, in order.
func (m *Manager) Values(secrets bool) []Value {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Value{}
	if m.why != "" {
		return out
	}
	for k, v := range m.all {
		if v != "" && (secrets || !secret.MatchString(k)) {
			out = append(out, Value{k, v})
		}
	}
	slices.SortFunc(out, func(a, b Value) int { return strings.Compare(a.Key, b.Key) })
	return out
}

// Test lets the UPS try its battery for some seconds, with the server as the load.
func (m *Manager) Test() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch x := m.state; {
	case m.can == nil || !*m.can:
		return errors.New("this UPS can't be told to test its battery from here")
	case x == nil || m.why != "":
		return errors.New("the UPS doesn't answer now")
	case x.Battery || m.ending != "":
		return errors.New("there is no power from outside now")
	case m.trying():
		return errors.New("the test is already running")
	case x.Charge != nil && *x.Charge < 80:
		return fmt.Errorf("the battery is only charged to %d%%. Wait until it has 80%%", *x.Charge)
	}
	if err := m.Host.Test(); err != nil {
		return err
	}
	m.tested = m.Now()
	return nil
}

// note remembers an outage. It's called with the lock held.
func (m *Manager) note(o Outage) {
	m.outages = append([]Outage{o}, m.outages...)
	m.outages = m.outages[:min(most, len(m.outages))]
	b, err := json.Marshal(m.outages)
	if err == nil && m.History != "" {
		err = put(m.History, b)
	}
	if err != nil {
		m.Log("the list of outages can't be kept: " + err.Error())
		return
	}
	// The stick is slow, and nobody should wait for it now.
	go func() {
		if err := m.Persist(); err != nil {
			m.Log("the list of outages can't be kept: " + err.Error())
		}
	}()
}

// Set changes the settings.
func (m *Manager) Set(s Settings) error {
	if err := s.Valid(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ending != "" {
		return errors.New("the server is being switched off")
	}
	old, err := os.ReadFile(m.File)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	b, err := toml.Marshal(s)
	if err != nil {
		return err
	}
	if err := m.Host.Serve(s); err != nil {
		return errors.Join(err, m.Host.Serve(m.set))
	}
	if err = put(m.File, b); err == nil {
		err = m.Persist()
	}
	if err != nil {
		if old == nil {
			os.Remove(m.File)
		} else {
			put(m.File, old)
		}
		return errors.Join(err, m.Host.Serve(m.set))
	}
	m.set, m.state, m.why, m.since, m.heard, m.asked = s, nil, "", time.Time{}, time.Time{}, m.Now()
	m.all, m.can, m.tested, m.low = nil, nil, time.Time{}, nil
	m.gen++
	return nil
}

func put(file string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(file+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(file+".new", file)
}

// Tick asks the UPS, and acts. It's called every few seconds.
func (m *Manager) Tick() {
	m.mu.Lock()
	s, gen := m.set, m.gen
	done := s.Mode == "off" || m.ending != ""
	m.mu.Unlock()
	if done {
		return
	}
	host, port, name := s.Host, s.Port, s.Name
	if s.Own() {
		host, port, name = "127.0.0.1", Port, "ups"
	}
	var all, v map[string]string
	var err error
	if s.Mode == "apcupsd" {
		if all, err = m.Host.AskAPC(host, port); err == nil {
			v, err = fromAPC(all)
		}
	} else {
		all, err = m.Host.Ask(host, port, name)
		v = all
	}
	var x State
	if err == nil {
		x, err = read(v, s.Most)
	}
	m.mu.Lock()
	ask := err == nil && m.can == nil
	m.mu.Unlock()
	can := ask && s.Own() && m.Host.CanTest()
	m.mu.Lock()
	defer m.mu.Unlock()
	if gen != m.gen { // the settings changed meanwhile
		return
	}
	if ask {
		m.can = &can
	}
	now, end := m.Now(), ""
	if err != nil {
		m.why = err.Error()
		// It was on battery, and now it's silent: the cable was pulled, its computer has gone
		// off, or the battery is empty in a moment.
		if m.state != nil && m.state.Battery && now.Sub(m.heard) > quiet {
			end = "there is no power, and the UPS doesn't answer any more"
		}
	} else {
		test := x.Battery && m.trying() && m.since.IsZero()
		if test { // the battery is only tried, and there is power
			x.Battery, x.Low = false, false
		}
		if x.Battery && m.since.IsZero() {
			m.since, m.low = now, x.Charge
		} else if !x.Battery && !m.since.IsZero() {
			if d := now.Sub(m.since); d >= blink {
				m.note(Outage{Start: m.since, Seconds: int(d.Seconds()), Charge: m.low})
			}
			m.since, m.low = time.Time{}, nil
		}
		if x.Battery && x.Charge != nil && (m.low == nil || *x.Charge < *m.low) {
			m.low = x.Charge
		}
		var without time.Duration
		if !m.since.IsZero() {
			without = now.Sub(m.since)
		}
		m.state, m.heard, m.why, m.all = &x, now, "", all
		end = s.why(x, without)
	}
	if end == "" {
		return
	}
	if err := m.Host.Off(s.Cut && s.Own() && !x.Forced, end); err != nil {
		m.Log("the server can't be switched off, although " + end + ": " + err.Error())
		return // again in a moment
	}
	m.ending = end
	if !m.since.IsZero() {
		m.note(Outage{Start: m.since, Seconds: int(now.Sub(m.since).Seconds()), Charge: m.low, Off: true})
	}
	m.Log("the server is switched off, because " + end)
}

// Silent says since when the UPS hasn't answered, if people should know that.
func (m *Manager) Silent() (why string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	last := m.heard
	if last.Before(m.asked) {
		last = m.asked
	}
	if m.set.Mode == "off" || m.why == "" || m.Now().Sub(last) < silence {
		return ""
	}
	return m.why
}

// Work watches until ctx ends.
func (m *Manager) Work(ctx context.Context) {
	for t := time.NewTicker(5 * time.Second); ctx.Err() == nil; {
		m.Tick()
		select {
		case <-ctx.Done():
		case <-t.C:
		}
	}
}

// Port is where this computer's own service listens.
const Port = 3493
