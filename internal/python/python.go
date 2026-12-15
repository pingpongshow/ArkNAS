// Package python has sets of libraries for the owner's scripts. Each is a folder of its own on
// storage (a "virtual environment"), so nothing changes the system, and one script can't break
// another. What belongs into a set is in the settings, and the folder is made from that.
package python

import (
	"bytes"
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

	"arrayinspect/internal/script"
)

// Set is a shared one, which several scripts and the terminal can use.
type Set struct {
	Name      string   `toml:"name" json:"name"`
	Libraries []string `toml:"libraries" json:"libraries"`
}

// Library is one that is installed.
type Library struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Newer   string `json:"newer,omitempty"` // the version that could be had, as far as it's known
}

// Seen is a set as people see it.
type Seen struct {
	ID        string    `json:"id"`               // the folder's name
	Name      string    `json:"name"`             // of the set, or of its script
	Script    string    `json:"script,omitempty"` // the number of the script that it belongs to
	Libraries []string  `json:"libraries"`        // that were asked for
	State     string    `json:"state"`            // "waiting" for storage, "working", "ready" or "failed"
	Why       string    `json:"why,omitempty"`
	Place     string    `json:"place,omitempty"`
	Pool      string    `json:"pool,omitempty"`
	Size      int64     `json:"size"`
	Has       []Library `json:"has"` // with those that the others need
	Looked    time.Time `json:"looked,omitzero"`
	Users     []string  `json:"users"` // the scripts that use it
}

// View is everything about Python.
type View struct {
	Version string `json:"version"`       // of Python, or nothing if it isn't there
	Pip     string `json:"pip,omitempty"` // the version of the program that gets libraries
	Tool    bool   `json:"tool"`          // sets can be made
	Place   string `json:"place"`         // the folder of all sets
	Why     string `json:"why,omitempty"` // it can't be used now
	Sets    []Seen `json:"sets"`
}

// Host is the running system.
type Host interface {
	Version() string
	Pip() string
	Tool() bool
	// Make fills a folder with these libraries, and Upgrade gets newer ones as far as the list allows it.
	Make(ctx context.Context, dir string, libraries []string, upgrade bool) error
	// Newer says which installed libraries could be newer, by name.
	Newer(ctx context.Context, dir string) (map[string]string, error)
	// Place is the folder for the sets. It can't be used as long as storage is closed.
	Place() (string, error)
	Pool(dir string) string
}

// Manager keeps the folders as the settings want them.
type Manager struct {
	File    string // the shared sets
	Persist func() error
	Host    Host
	Scripts func() []script.Seen
	Log     func(string)

	mu      sync.Mutex
	sets    []Set
	version string
	now     string // which one is being worked on
	end     context.CancelFunc
	done    chan struct{}
	settled string // for what nothing was left to do
	failed  map[string]failure
	newer   map[string]newer
	sizes   map[string]size
}

type failure struct{ wanted, why string }
type newer struct {
	at time.Time
	l  map[string]string
}
type size struct {
	of time.Time // the folder's mark was written then
	n  int64
}

// mark is in each finished folder, and says from what it was made.
const mark = "arknas.json"

type made struct {
	Python    string
	Libraries []string
}

var goodName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`)

const own = "script-"

// Valid makes a set tidy.
func (s *Set) Valid() (err error) {
	s.Name = strings.TrimSpace(s.Name)
	if !goodName.MatchString(s.Name) || strings.HasPrefix(s.Name, own) {
		return errors.New("the name of a set has up to 31 small letters, digits and -")
	}
	if s.Libraries, err = script.ValidLibraries(s.Libraries); err == nil && len(s.Libraries) == 0 {
		err = errors.New("a set needs at least one library")
	}
	return err
}

// Load reads the shared sets.
func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failed, m.newer, m.sizes = map[string]failure{}, map[string]newer{}, map[string]size{}
	m.version = m.Host.Version()
	var x struct{ Set []Set }
	if _, err := toml.DecodeFile(m.File, &x); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("the sets of libraries for Python can't be read: %w", err)
	}
	for _, s := range x.Set {
		if err := s.Valid(); err != nil {
			return fmt.Errorf("the sets of libraries for Python can't be read: %w", err)
		}
		m.sets = append(m.sets, s)
	}
	return nil
}

func (m *Manager) save(l []Set) error {
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).Encode(struct {
		Set []Set `toml:"set"`
	}{l}); err != nil {
		return err
	}
	if err := os.WriteFile(m.File+".new", b.Bytes(), 0o600); err != nil {
		return err
	}
	if err := os.Rename(m.File+".new", m.File); err != nil {
		return err
	}
	m.sets = l
	return m.Persist()
}

// Put makes a shared set, or changes the libraries of one.
func (m *Manager) Put(s Set) error {
	if err := s.Valid(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	l := slices.DeleteFunc(slices.Clone(m.sets), func(x Set) bool { return x.Name == s.Name })
	l = append(l, s)
	slices.SortFunc(l, func(a, b Set) int { return strings.Compare(a.Name, b.Name) })
	m.settled = ""
	delete(m.failed, s.Name)
	return m.save(l)
}

// Remove deletes a shared set that no script uses. Its folder goes with the next look.
func (m *Manager) Remove(name string) error {
	all := m.wanted()
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.sets, func(x Set) bool { return x.Name == name })
	if i < 0 {
		return errors.New("there is no such set")
	}
	for _, w := range all {
		if w.ID == name && len(w.Users) > 0 {
			return fmt.Errorf("the script %s uses it", w.Users[0])
		}
	}
	return m.save(slices.Delete(slices.Clone(m.sets), i, i+1))
}

// wanted lists all sets that there should be. m.mu must not be held, because scripts are asked.
func (m *Manager) wanted() (out []Seen) {
	ss := m.Scripts()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sets {
		x := Seen{ID: s.Name, Name: s.Name, Libraries: s.Libraries, Users: []string{}}
		for _, c := range ss {
			if c.Set == s.Name {
				x.Users = append(x.Users, c.Name)
			}
		}
		out = append(out, x)
	}
	for _, c := range ss {
		if len(c.Libraries) > 0 {
			out = append(out, Seen{ID: own + c.ID, Name: c.Name, Script: c.ID, Libraries: c.Libraries, Users: []string{c.Name}})
		}
	}
	return out
}

func read(dir string) (x made, at time.Time, ok bool) {
	b, err := os.ReadFile(filepath.Join(dir, mark))
	if err != nil || json.Unmarshal(b, &x) != nil {
		return x, at, false
	}
	if st, err := os.Stat(filepath.Join(dir, mark)); err == nil {
		at = st.ModTime()
	}
	return x, at, true
}

func (m *Manager) fits(dir string, libraries []string) bool {
	x, _, ok := read(dir)
	return ok && x.Python == m.version && slices.Equal(x.Libraries, libraries)
}

// Ready gives the program for a script with libraries.
func (m *Manager) Ready(id string, s script.Script) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	set, l := own+id, s.Libraries
	if s.Set != "" {
		set = s.Set
		i := slices.IndexFunc(m.sets, func(x Set) bool { return x.Name == set })
		if i < 0 {
			return "", fmt.Errorf("the set of libraries %s isn't there any more", set)
		}
		l = m.sets[i].Libraries
	}
	at, err := m.Host.Place()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(at, set)
	switch f, bad := m.failed[set]; {
	case m.now == set:
		return "", errors.New("its libraries are being installed. Try again in a moment")
	case m.fits(dir, l):
		return filepath.Join(dir, "bin/python3"), nil
	case bad && f.wanted == strings.Join(l, "\n"):
		return "", errors.New("its libraries couldn't be installed: " + f.why)
	}
	return "", errors.New("its libraries aren't installed yet. Try again in a moment")
}

// Again forgets that one has failed, so it's tried once more.
func (m *Manager) Again(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settled = ""
	delete(m.failed, id)
}

// Tick makes what is missing, one after the other, and deletes what nobody wants any more.
// It returns at once.
func (m *Manager) Tick() {
	if !m.Host.Tool() {
		return
	}
	all := m.wanted()
	m.mu.Lock()
	defer m.mu.Unlock()
	sign := m.version
	for _, w := range all {
		sign += "\n\n" + w.ID + "\n" + strings.Join(w.Libraries, "\n")
	}
	if m.now != "" || m.settled == sign { // looking would wake drives
		return
	}
	at, err := m.Host.Place()
	if err != nil {
		return
	}
	es, _ := os.ReadDir(at)
	for _, e := range es {
		n := e.Name()
		if e.IsDir() && goodName.MatchString(strings.TrimSuffix(n, ".new")) && !slices.ContainsFunc(all, func(w Seen) bool { return w.ID == n }) {
			if _, _, ok := read(filepath.Join(at, n)); ok { // others aren't ours
				os.RemoveAll(filepath.Join(at, n))
			}
		}
	}
	for _, w := range all {
		dir := filepath.Join(at, w.ID)
		if f, bad := m.failed[w.ID]; m.fits(dir, w.Libraries) || bad && f.wanted == strings.Join(w.Libraries, "\n") {
			continue
		}
		m.work(dir, w, false)
		return
	}
	m.settled = sign
}

// work installs in the background. m.mu must be held.
func (m *Manager) work(dir string, w Seen, upgrade bool) {
	ctx, end := context.WithTimeout(context.Background(), time.Hour)
	m.now, m.end, m.done = w.ID, end, make(chan struct{})
	go func() {
		defer close(m.done)
		defer end()
		err := m.Host.Make(ctx, dir, w.Libraries, upgrade)
		if err == nil {
			var b []byte
			if b, err = json.Marshal(made{m.version, w.Libraries}); err == nil {
				err = os.WriteFile(filepath.Join(dir, mark), b, 0o644)
			}
		} else if _, _, ok := read(dir); !ok { // so that it's known as ours, and goes away when nobody wants it
			os.WriteFile(filepath.Join(dir, mark), []byte("{}"), 0o644)
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.now = ""
		delete(m.newer, w.ID)
		switch {
		case err == nil:
			delete(m.failed, w.ID)
		case errors.Is(ctx.Err(), context.Canceled): // storage is being closed. It goes on later
		default:
			m.failed[w.ID] = failure{strings.Join(w.Libraries, "\n"), err.Error()}
			if m.Log != nil {
				m.Log("libraries for " + w.Name + ": " + err.Error())
			}
		}
	}()
}

// Leave ends the work, because storage is being closed.
func (m *Manager) Leave() {
	m.mu.Lock()
	end, done, some := m.end, m.done, m.now != ""
	m.settled = "" // another pool may have the folders then
	m.mu.Unlock()
	if some {
		end()
		<-done
	}
}

func (m *Manager) one(id string) (w Seen, dir string, err error) {
	for _, x := range m.wanted() {
		if x.ID == id {
			at, err := m.Host.Place()
			return x, filepath.Join(at, id), err
		}
	}
	return w, "", errors.New("there is no such set")
}

// Look asks which libraries could be newer.
func (m *Manager) Look(ctx context.Context, id string) error {
	_, dir, err := m.one(id)
	if err != nil {
		return err
	}
	l, err := m.Host.Newer(ctx, dir)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.newer[id] = newer{time.Now(), l}
	return nil
}

// Update gets newer versions, as far as the list allows it.
func (m *Manager) Update(id string) error {
	w, dir, err := m.one(id)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.now != "" {
		return errors.New("another set is being worked on. Try again in a moment")
	}
	m.work(dir, w, true)
	return nil
}

// installed reads what is in a folder, without starting anything.
func installed(dir string) []Library {
	out := []Library{}
	fs, _ := filepath.Glob(filepath.Join(dir, "lib/python3*/site-packages/*.dist-info"))
	for _, f := range fs {
		n, v, ok := strings.Cut(strings.TrimSuffix(filepath.Base(f), ".dist-info"), "-")
		if !ok || strings.EqualFold(n, "pip") {
			continue
		}
		out = append(out, Library{Name: strings.ReplaceAll(n, "_", "-"), Version: v})
	}
	slices.SortFunc(out, func(a, b Library) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out
}

// plain is how names of libraries are compared.
func plain(n string) string {
	return strings.ToLower(strings.NewReplacer("_", "-", ".", "-").Replace(n))
}

func weigh(dir string) (n int64) {
	filepath.WalkDir(dir, func(_ string, e os.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() {
			if i, err := e.Info(); err == nil {
				n += i.Size()
			}
		}
		return nil
	})
	return n
}

// View says how it is.
func (m *Manager) View() View {
	all := m.wanted()
	m.mu.Lock()
	defer m.mu.Unlock()
	v := View{Version: m.version, Pip: m.Host.Pip(), Tool: m.Host.Tool(), Sets: []Seen{}}
	at, err := m.Host.Place()
	if v.Place = at; err != nil {
		v.Why = err.Error()
	}
	for _, w := range all {
		dir := filepath.Join(at, w.ID)
		w.Has, w.State = []Library{}, "working"
		f, bad := m.failed[w.ID]
		switch {
		case err != nil:
			w.State, w.Why = "waiting", err.Error()
		case m.now == w.ID:
		case m.fits(dir, w.Libraries):
			w.State = "ready"
			w.Why = f.why // of the last update
		case bad && f.wanted == strings.Join(w.Libraries, "\n"):
			w.State, w.Why = "failed", f.why
		}
		if x, made, ok := read(dir); err == nil && ok && x.Python != "" {
			w.Place, w.Pool, w.Has = dir, m.Host.Pool(dir), installed(dir)
			if s := m.sizes[w.ID]; !s.of.Equal(made) {
				m.sizes[w.ID] = size{made, weigh(dir)}
			}
			w.Size = m.sizes[w.ID].n
			n := m.newer[w.ID]
			w.Looked = n.at
			for i := range w.Has {
				w.Has[i].Newer = n.l[plain(w.Has[i].Name)]
			}
		}
		v.Sets = append(v.Sets, w)
	}
	return v
}

// Broken are the sets that couldn't be made, for notices.
func (m *Manager) Broken() (out []Seen) {
	for _, s := range m.View().Sets {
		if s.State == "failed" {
			out = append(out, s)
		}
	}
	return out
}
