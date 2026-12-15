package script

import (
	"bytes"
	"cmp"
	"crypto/sha256"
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

// Script is one, and when it runs.
type Script struct {
	Name    string `toml:"name" json:"name"`
	Comment string `toml:"comment,omitempty" json:"comment,omitempty"`
	// When is "hand", "boot" (the server has started), "storage" (the array or the pools
	// have been opened), "first" (that, but only once after the server's start), "close" (they
	// are being closed), or a plan such as "30 4 * * 1".
	When string `toml:"when" json:"when"`
	// Limit is how many seconds closing waits for it.
	Limit int `toml:"limit,omitempty" json:"limit,omitempty"`
	// Off means that it only runs by hand for now, whatever its plan says.
	Off bool `toml:"off,omitempty" json:"off,omitempty"`
	// Storage means that it only runs while the array and the pools are open. It's ended when they're closed.
	Storage bool `toml:"storage" json:"storage"`
	// Tell means that a notice says when it has failed.
	Tell bool `toml:"tell,omitempty" json:"tell"`
	// Libraries are those of Python that it needs, such as "requests>=2", and Set has the name of
	// some that are shared. It can have one or the other.
	Libraries []string `toml:"libraries,omitempty" json:"libraries,omitempty"`
	Set       string   `toml:"set,omitempty" json:"set,omitempty"`
	Text      string   `toml:"text" json:"text,omitempty"`
}

// Copy is a text that was saved before.
type Copy struct {
	At   time.Time `toml:"at" json:"at"` // until then, it was used
	Text string    `toml:"text" json:"text"`
}

// Plan is when a script runs, without the rest.
type Plan struct {
	When  string `json:"when"`
	Limit int    `json:"limit,omitempty"`
	Off   bool   `json:"off"`
}

// Run is one run of a script.
type Run struct {
	Number int       `json:"number"`
	Began  time.Time `json:"began"`
	Ended  time.Time `json:"ended,omitzero"`
	By     string    `json:"by"` // a user, or "plan"
	Code   int       `json:"code"`
	// Cut means that it was ended, or that the server went down.
	Cut bool `json:"cut,omitempty"`
}

// Seen is a script as people see it.
type Seen struct {
	Script
	ID      string    `json:"id"`
	Running bool      `json:"running"`
	Kind    string    `json:"kind"` // "shell", "python" or "other"
	Last    *Run      `json:"last,omitempty"`
	Runs    []Run     `json:"runs,omitempty"` // the newest first
	Failed  bool      `json:"failed"`         // the last one that has ended
	Next    time.Time `json:"next,omitzero"`
	Why     string    `json:"why,omitempty"` // it didn't run
}

// Host starts them.
type Host interface {
	// Start runs a file as a service of its own, which goes on without this program.
	Start(id, file, result string) error
	Running(id string) bool
	Stop(id string) error
	// Log is what it has said since then, at most the last max bytes.
	Log(id, result string, since time.Time, max int) []byte
}

// Libraries are Python's. Ready gives the program that has them, or says why it can't be used.
type Libraries interface {
	Ready(id string, s Script) (program string, err error)
}

// Manager has all of them.
type Manager struct {
	Dir     string // the settings
	Run     string // a folder in memory where programs can be started
	Persist func() error
	Host    Host
	Now     func() time.Time
	// Open reports whether storage is open, and Since when the server started.
	Open   func() bool
	Booted time.Time
	Say    func(string)
	Safe   bool // none starts by itself this time
	Libs   Libraries
	// Closing is called when storage is being closed, for whatever else uses it.
	Closing func()

	mu     sync.Mutex
	all    map[string]Script
	runs   map[string][]*Run // the newest last
	why    map[string]string
	broken []string
	at     time.Time // up to here the plans are done
	was    bool      // storage was open
	first  bool      // it was open at some time since the server's start
	left   bool      // what runs at the closing has run
	going  bool      // the moment before that, when it's still there
	held   int
}

const (
	keepRuns  = 10
	keepLog   = 128 << 10 // of each run, in memory
	keepTexts = 10
	keepOld   = 128 << 10 // of all old texts of a script, on the boot stick
	mostLimit = 300
)

var library = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]{0,80}[A-Za-z0-9])?(\[[A-Za-z0-9,._ -]{1,80}\])?( ?(==|>=|<=|~=|!=|<|>) ?[0-9A-Za-z.*+!_-]{1,40}( ?, ?(==|>=|<=|~=|!=|<|>) ?[0-9A-Za-z.*+!_-]{1,40}){0,5})?$`)

// ValidLibraries makes a list tidy. Only names and versions are taken, as on pypi.org.
func ValidLibraries(l []string) ([]string, error) {
	var out []string
	for _, x := range l {
		x, _, _ = strings.Cut(x, "#")
		if x = strings.Join(strings.Fields(x), " "); x == "" {
			continue
		}
		if !library.MatchString(x) {
			return nil, fmt.Errorf("%q is no library. Write it like requests or requests>=2.32", x)
		}
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	if len(out) > 100 {
		return nil, errors.New("that's too many libraries")
	}
	return out, nil
}

var (
	goodName = regexp.MustCompile(`^[\pL\pN][\pL\pN _.()+-]{0,59}$`)
	goodID   = regexp.MustCompile(`^[0-9a-f]{16}$`)
)

// ID is a script's number, which comes from its name.
func ID(name string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(name)))[:16] }

// Unit is the service of a script.
func Unit(id string) string { return "arknas-script-" + id + ".service" }

// Valid also makes the text as Linux wants it.
func (s *Script) Valid() error {
	s.Name, s.Comment, s.When = strings.TrimSpace(s.Name), strings.TrimSpace(s.Comment), strings.TrimSpace(s.When)
	s.Text = strings.ReplaceAll(s.Text, "\r\n", "\n")
	switch {
	case !goodName.MatchString(s.Name):
		return errors.New("a script's name has up to 60 letters, digits, spaces and - _ . + ( )")
	case len(s.Comment) > 1000:
		return errors.New("the comment is too long")
	case strings.TrimSpace(s.Text) == "":
		return errors.New("the script is empty")
	case len(s.Text) > 256<<10:
		return errors.New("the script is too long. Put it into a file on a share, and start that from here")
	case strings.ContainsRune(s.Text, 0):
		return errors.New("this isn't a text")
	}
	switch s.When {
	case "":
		s.When = "hand"
	case "hand", "boot", "storage", "first", "close":
	default:
		if _, err := parse(s.When); err != nil {
			return err
		}
	}
	if s.When != "close" {
		s.Limit = 0
	} else if s.Limit = cmp.Or(s.Limit, 60); s.Limit < 1 || s.Limit > mostLimit {
		return fmt.Errorf("closing storage can wait up to %d seconds for a script", mostLimit)
	}
	var err error
	if s.Libraries, err = ValidLibraries(s.Libraries); err != nil {
		return err
	}
	if Kind(s.Text) != "python" {
		s.Libraries, s.Set = nil, ""
	}
	if len(s.Libraries) > 0 && s.Set != "" {
		return errors.New("it can have libraries of its own or a shared set, but not both")
	}
	if len(s.Libraries) > 0 || s.Set != "" {
		if s.When == "boot" {
			return errors.New("its libraries are on your storage, which isn't open yet when the server starts. Choose \"when storage has been opened\"")
		}
		s.Storage = true
	}
	return nil
}

func (m *Manager) state() string { return filepath.Join(m.Run, "state.json") }

type state struct {
	Runs  map[string][]*Run
	At    time.Time
	Was   bool
	First bool
	Left  bool
}

// Load reads them. What can't be read is left alone and said.
func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Now == nil {
		m.Now = time.Now
	}
	m.all, m.runs, m.why, m.broken = map[string]Script{}, map[string][]*Run{}, map[string]string{}, nil
	var old state
	if b, err := os.ReadFile(m.state()); err == nil && json.Unmarshal(b, &old) == nil && old.Runs != nil {
		m.runs, m.at, m.was, m.first, m.left = old.Runs, old.At, old.Was, old.First, old.Left
	}
	fs, _ := filepath.Glob(filepath.Join(m.Dir, "*.toml"))
	for _, f := range fs {
		var s Script
		d, err := toml.DecodeFile(f, &s)
		if err == nil && len(d.Undecoded()) > 0 {
			err = fmt.Errorf("%q isn't known", d.Undecoded()[0].String())
		}
		if err == nil {
			err = s.Valid()
		}
		if err == nil && filepath.Base(f) != ID(s.Name)+".toml" {
			err = errors.New("its file has the wrong name")
		}
		if err != nil {
			m.broken = append(m.broken, filepath.Base(f)+": "+err.Error())
			continue
		}
		m.all[ID(s.Name)] = s
	}
	return os.MkdirAll(m.Run, 0o700)
}

func (m *Manager) note() {
	b, _ := json.Marshal(state{m.runs, m.at, m.was, m.first, m.left})
	if err := os.WriteFile(m.state()+".new", b, 0o600); err == nil {
		os.Rename(m.state()+".new", m.state())
	}
}

// Broken lists files that can't be used.
func (m *Manager) Broken() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.broken)
}

func (m *Manager) result(id string) string { return filepath.Join(m.Run, id+".result") }

func (m *Manager) logFile(id string, n int) string {
	return filepath.Join(m.Run, fmt.Sprintf("%s.%d.log", id, n))
}

func (m *Manager) last(id string) *Run {
	if l := m.runs[id]; len(l) > 0 {
		return l[len(l)-1]
	}
	return nil
}

// settle looks whether a run has ended. m.mu is held.
func (m *Manager) settle(id string) bool {
	r := m.last(id)
	if r == nil || !r.Ended.IsZero() {
		return false
	}
	if m.Host.Running(id) {
		return true
	}
	r.Ended, r.Cut = m.Now(), true
	if b, err := os.ReadFile(m.result(id)); err == nil {
		if _, err := fmt.Sscan(string(b), &r.Code); err == nil {
			r.Cut = false
			if f, err := os.Stat(m.result(id)); err == nil {
				r.Ended = f.ModTime()
			}
		}
	}
	os.WriteFile(m.logFile(id, r.Number), m.Host.Log(id, m.result(id), r.Began, keepLog), 0o600)
	m.note()
	return false
}

func (m *Manager) seen(id string) Seen {
	s := m.all[id]
	x := Seen{Script: s, ID: id, Kind: Kind(s.Text), Running: m.settle(id), Why: m.why[id]}
	for _, r := range slices.Backward(m.runs[id]) {
		x.Runs = append(x.Runs, *r)
		if len(x.Runs) == 1 || x.Runs[0].Ended.IsZero() && len(x.Runs) == 2 {
			x.Failed = !r.Cut && r.Code != 0
		}
	}
	if len(x.Runs) > 0 {
		c := x.Runs[0]
		x.Last = &c
	}
	if c, err := parse(s.When); err == nil && !s.Off {
		x.Next = c.next(m.Now())
	}
	return x
}

// Log is what one run has said. Number 0 is the last one.
func (m *Manager) Log(id string, number int) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.all[id]; !ok {
		return nil, errNone
	}
	m.settle(id)
	for _, r := range slices.Backward(m.runs[id]) {
		if number != 0 && r.Number != number {
			continue
		}
		if r.Ended.IsZero() {
			return m.Host.Log(id, m.result(id), r.Began, keepLog), nil
		}
		b, err := os.ReadFile(m.logFile(id, r.Number))
		if os.IsNotExist(err) {
			return nil, nil
		}
		return b, err
	}
	return nil, errors.New("there is no such run")
}

// Forget deletes a run that has ended, with its log. Number 0 means all.
func (m *Manager) Forget(id string, number int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.all[id]; !ok {
		return errNone
	}
	m.settle(id)
	m.runs[id] = slices.DeleteFunc(m.runs[id], func(r *Run) bool {
		if r.Ended.IsZero() || number != 0 && r.Number != number {
			return false
		}
		os.Remove(m.logFile(id, r.Number))
		return true
	})
	m.note()
	return nil
}

// List has all, without their text.
func (m *Manager) List() []Seen {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Seen{}
	for id := range m.all {
		x := m.seen(id)
		x.Text, x.Runs = "", nil
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b Seen) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.Name, b.Name))
	})
	return out
}

var errNone = errors.New("there is no such script")

func (m *Manager) Get(id string) (Seen, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.all[id]; !ok {
		return Seen{}, errNone
	}
	return m.seen(id), nil
}

// Set makes one, or changes the one with the number was.
func (m *Manager) Set(was string, s Script) (Seen, error) {
	if err := s.Valid(); err != nil {
		return Seen{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	id := ID(s.Name)
	if _, ok := m.all[was]; was != "" && !ok {
		return Seen{}, errNone
	}
	if _, ok := m.all[id]; ok && id != was {
		return Seen{}, errors.New("there is a script with this name already")
	}
	if was != "" && was != id && m.settle(was) {
		return Seen{}, errors.New("it's running, so it can't get another name now")
	}
	if old, ok := m.all[was]; ok && old.Text != s.Text {
		if err := m.keepText(was, old.Text); err != nil {
			return Seen{}, err
		}
	}
	if err := m.write(id, s); err != nil {
		return Seen{}, err
	}
	if was != "" && was != id {
		os.Remove(filepath.Join(m.Dir, was+".toml"))
		os.Rename(m.oldFile(was), m.oldFile(id))
		for _, r := range m.runs[was] {
			os.Rename(m.logFile(was, r.Number), m.logFile(id, r.Number))
		}
		if len(m.runs[was]) > 0 {
			m.runs[id] = m.runs[was]
		}
		delete(m.all, was)
		delete(m.runs, was)
		delete(m.why, was)
		m.note()
	}
	return m.seen(id), m.Persist()
}

// SetPlan changes only when one runs.
func (m *Manager) SetPlan(id string, p Plan) (Seen, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.all[id]
	if !ok {
		return Seen{}, errNone
	}
	s.When, s.Limit, s.Off = p.When, p.Limit, p.Off
	if err := s.Valid(); err != nil {
		return Seen{}, err
	}
	if err := m.write(id, s); err != nil {
		return Seen{}, err
	}
	return m.seen(id), m.Persist()
}

func (m *Manager) oldFile(id string) string { return filepath.Join(m.Dir, "old", id+".toml") }

type copies struct {
	Copy []Copy `toml:"copy"`
}

// keepText puts a text to the earlier ones. The oldest go, so that the boot stick has room.
func (m *Manager) keepText(id, text string) error {
	c := m.copies(id)
	l := append([]Copy{{m.Now().UTC().Truncate(time.Second), text}}, c...)
	n := 0
	for i, x := range l {
		if n += len(x.Text); i > 0 && (n > keepOld || i >= keepTexts) {
			l = l[:i]
			break
		}
	}
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).Encode(copies{l}); err != nil {
		return err
	}
	return put(m.oldFile(id), b.Bytes())
}

func (m *Manager) copies(id string) []Copy {
	var c copies
	if _, err := toml.DecodeFile(m.oldFile(id), &c); err != nil {
		return nil
	}
	return c.Copy
}

// Copies are the texts that were saved before the present one, the newest first.
func (m *Manager) Copies(id string) ([]Copy, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.all[id]; !ok {
		return nil, errNone
	}
	return append([]Copy{}, m.copies(id)...), nil
}

func put(f string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(f+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(f+".new", f)
}

func (m *Manager) write(id string, s Script) error {
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).Encode(s); err != nil {
		return err
	}
	if err := put(filepath.Join(m.Dir, id+".toml"), b.Bytes()); err != nil {
		return err
	}
	m.all[id] = s
	delete(m.why, id)
	return nil
}

func (m *Manager) Remove(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.all[id]; !ok {
		return errNone
	}
	if m.settle(id) {
		return errors.New("it's running. End it first")
	}
	if err := os.Remove(filepath.Join(m.Dir, id+".toml")); err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, r := range m.runs[id] {
		os.Remove(m.logFile(id, r.Number))
	}
	os.Remove(m.oldFile(id))
	delete(m.all, id)
	delete(m.runs, id)
	delete(m.why, id)
	os.Remove(filepath.Join(m.Run, id))
	os.Remove(m.result(id))
	os.Remove(m.result(id) + ".run")
	m.note()
	return m.Persist()
}

// Start runs one now.
func (m *Manager) Start(id, by string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.start(id, by)
}

func (m *Manager) start(id, by string) error {
	s, ok := m.all[id]
	if !ok {
		return errNone
	}
	if m.settle(id) {
		return errors.New("it's still running")
	}
	if s.Storage && !m.going && (m.held > 0 || !m.Open()) {
		return errors.New("storage isn't open")
	}
	text := s.Text
	if len(s.Libraries) > 0 || s.Set != "" {
		if m.Libs == nil {
			return errors.New("its libraries aren't there")
		}
		p, err := m.Libs.Ready(id, s)
		if err != nil {
			return err
		}
		_, rest, _ := strings.Cut(text, "\n")
		text = "#!" + p + "\n" + rest // so the numbers of lines stay the same
	}
	file := filepath.Join(m.Run, id)
	if !strings.HasPrefix(text, "#!") {
		text = "#!/bin/bash\n" + text
	}
	os.Remove(m.result(id))
	os.Remove(m.result(id) + ".run")
	if err := os.WriteFile(file+".new", []byte(text), 0o700); err != nil {
		return err
	}
	if err := os.Rename(file+".new", file); err != nil {
		return err
	}
	r := &Run{Number: 1, Began: m.Now(), By: by}
	if x := m.last(id); x != nil {
		r.Number = x.Number + 1
	}
	if err := m.Host.Start(id, file, m.result(id)); err != nil {
		return err
	}
	l := append(m.runs[id], r)
	for len(l) > keepRuns {
		os.Remove(m.logFile(id, l[0].Number))
		l = l[1:]
	}
	m.runs[id] = l
	delete(m.why, id)
	m.note()
	return nil
}

// Stop ends one, and everything that it has started.
func (m *Manager) Stop(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.all[id]; !ok {
		return errNone
	}
	if !m.settle(id) {
		return errors.New("it isn't running")
	}
	err := m.Host.Stop(id)
	m.settle(id)
	return err
}

// farewell runs what is for this moment, once until storage was opened again, and waits as long
// as each script may take.
func (m *Manager) farewell() {
	m.mu.Lock()
	ends := map[string]time.Time{}
	if !m.left && !m.Safe && m.held == 0 {
		m.left, m.going = true, true
		for id, s := range m.all {
			if s.When != "close" || s.Off {
				continue
			}
			if err := m.start(id, "plan"); err != nil {
				m.fault(id, err)
				continue
			}
			ends[id] = time.Now().Add(time.Duration(s.Limit) * time.Second)
		}
		m.going = false
	}
	m.mu.Unlock()
	for len(ends) > 0 {
		time.Sleep(200 * time.Millisecond)
		m.mu.Lock()
		for id, end := range ends {
			if !m.settle(id) {
				delete(ends, id)
			} else if time.Now().After(end) {
				if err := m.Host.Stop(id); err == nil {
					m.settle(id)
				}
				m.fault(id, errors.New("it took too long, so it was ended"))
				delete(ends, id)
			}
		}
		m.mu.Unlock()
	}
}

// fault remembers why one didn't do its work.
func (m *Manager) fault(id string, err error) {
	m.why[id] = m.Now().Format("2 January 15:04") + ": " + err.Error()
	if m.Say != nil {
		m.Say("a script didn't start: " + err.Error())
	}
}

// Leave ends what needs storage, because some of it is being closed. done is called when
// that has been tried.
func (m *Manager) Leave() (done func(), err error) {
	m.farewell()
	m.mu.Lock()
	m.held++
	var ids []string
	for id, s := range m.all {
		if s.Storage && m.settle(id) {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	if m.Closing != nil {
		m.Closing()
	}
	var all sync.WaitGroup
	bad := make([]error, len(ids))
	for i, id := range ids {
		all.Add(1)
		go func() { defer all.Done(); bad[i] = m.Host.Stop(id) }()
	}
	all.Wait()
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.held--
		m.was = false // it may be open again before the next look
	}, errors.Join(bad...)
}

// Tick starts what is due. It's called several times a minute.
func (m *Manager) Tick() {
	open := m.Open()
	m.mu.Lock()
	defer m.mu.Unlock()
	open = open && m.held == 0
	now := m.Now()
	from := m.at
	first := from.IsZero()
	if first || now.Sub(from) > time.Hour || now.Before(from) { // the server has slept, or its clock was wrong
		from = now.Add(-time.Minute)
	}
	opened := open && !m.was
	once := opened && !m.first
	if opened {
		m.first, m.left = true, false
	}
	m.at, m.was = now, open
	ids := []string{}
	for id := range m.all {
		m.settle(id)
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		s := m.all[id]
		due := false
		switch s.When {
		case "hand", "close":
		case "first":
			due = once
		case "boot":
			due = first
		case "storage":
			due = opened
		default:
			if c, err := parse(s.When); err == nil && !first {
				n := c.next(from)
				due = !n.IsZero() && !n.After(now)
			}
		}
		if !due || s.Off || m.Safe {
			continue
		}
		if err := m.start(id, "plan"); err != nil {
			m.fault(id, err)
		}
	}
	m.note()
}
