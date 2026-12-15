package plugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/docker"
)

// Installed is a plugin with the owner's choices.
type Installed struct {
	Manifest Manifest          `toml:"plugin" json:"plugin"`
	From     string            `toml:"from,omitempty" json:"from,omitempty"` // where its description is
	Folders  map[string]string `toml:"folders,omitempty" json:"folders"`     // which of the server's are meant
	Values   map[string]string `toml:"values,omitempty" json:"values"`       // of its settings
	Port     int               `toml:"port,omitempty" json:"port,omitempty"` // where its own page is
	Added    time.Time         `toml:"added" json:"added"`
}

// Tile is what a plugin shows on the dashboard. The server's pages draw it, so it can have no
// programs in it.
type Tile struct {
	Lines []TileLine `json:"lines"`
	Note  string     `json:"note,omitempty"`
	At    time.Time  `json:"at,omitzero"`
}

// TileLine is one value, or a bar if there is a part.
type TileLine struct {
	Name    string   `json:"name"`
	Value   string   `json:"value"`
	Percent *float64 `json:"percent,omitempty"`
	Kind    string   `json:"kind,omitempty"` // "good", "warn" or "bad"
}

func (t Tile) valid() error {
	if len(t.Lines) > 12 {
		return errors.New("a tile can have 12 lines")
	}
	if t.Note != "" && !line(t.Note, 1, 200) {
		return errors.New("a tile's note can have 200 letters in one line")
	}
	for _, l := range t.Lines {
		if !line(l.Name, 1, 40) || l.Value != "" && !line(l.Value, 1, 60) || !slices.Contains([]string{"", "good", "warn", "bad"}, l.Kind) || l.Percent != nil && !(*l.Percent >= 0 && *l.Percent <= 100) {
			return errors.New("a line of a tile has a name of 40 letters, a value of 60 letters, a kind and a part between 0 and 100")
		}
	}
	return nil
}

// Seen is a plugin for the pages.
type Seen struct {
	Installed
	Tile   *Tile    `json:"tile,omitempty"`
	Newer  string   `json:"newer,omitempty"`  // there is this version
	Asks   bool     `json:"asks,omitempty"`   // which wants more than was agreed to
	Wrong  string   `json:"wrong,omitempty"`  // its container can't be made, or its description isn't found
	Secret []string `json:"secret,omitempty"` // settings that have a value that isn't shown
}

// Boxes is the part of Docker that is used.
type Boxes interface {
	SetPlugin(a docker.App, by string) error
	DropPlugin(ctx context.Context, name, by string) error
}

// Manager keeps the plugins.
type Manager struct {
	Dir     string                 // "/etc/arknas/plugins"
	Run     string                 // "/run/arknas-plugins", with a folder and socket for each
	Data    func() (string, error) // the folder with the containers' data
	Persist func() error
	Boxes   Boxes
	// Serve answers the requests of one.
	Serve func(id string) http.Handler
	HTTP  func() *http.Client
	// Listed gives the text of a description in the lists, from "list:source/name".
	Listed func(from string) (string, bool)

	// Safe means that they don't run this time.
	Safe bool

	mu    sync.Mutex
	all   map[string]Installed
	bad   map[string]string // descriptions that can't be used
	tiles map[string]Tile
	newer map[string]Manifest
	wrong map[string]string
	ears  map[string]net.Listener
}

// Load reads all plugins and begins to listen to them. Their containers start with Docker.
func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.all, m.bad, m.tiles, m.newer, m.wrong, m.ears = map[string]Installed{}, map[string]string{}, map[string]Tile{}, map[string]Manifest{}, map[string]string{}, map[string]net.Listener{}
	fs, _ := filepath.Glob(filepath.Join(m.Dir, "*.toml"))
	var bad []error
	for _, f := range fs {
		id := strings.TrimSuffix(filepath.Base(f), ".toml")
		var x Installed
		_, err := toml.DecodeFile(f, &x)
		if err == nil {
			if err = x.Manifest.Valid(); err == nil && x.Manifest.ID != id {
				err = errors.New("it's the file of another plugin")
			}
		}
		if err == nil && !m.Safe {
			err = m.listen(id)
		}
		if err != nil {
			m.bad[id] = err.Error()
			bad = append(bad, fmt.Errorf("the plugin %s can't be used: %w", id, err))
			continue
		}
		m.all[id] = x
	}
	return errors.Join(bad...)
}

// listen makes the socket of a plugin. m.mu must be held.
func (m *Manager) listen(id string) error {
	if m.ears[id] != nil {
		return nil
	}
	if err := os.MkdirAll(m.Run, 0o700); err != nil { // nobody else on the server comes through here
		return err
	}
	dir := filepath.Join(m.Run, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	at := filepath.Join(dir, "api.sock")
	os.Remove(at)
	l, err := net.Listen("unix", at)
	if err != nil {
		return err
	}
	if err := os.Chmod(at, 0o666); err != nil { // whoever it is in the container
		l.Close()
		return err
	}
	m.ears[id] = l
	web := &http.Server{Handler: m.Serve(id), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 32 << 10}
	go func() {
		if err := web.Serve(l); !errors.Is(err, net.ErrClosed) {
			log.Printf("plugin %s: %v", id, err)
		}
	}()
	return nil
}

// Rights are what a plugin may do. It's asked for every request, so that a plugin that was
// removed may do nothing from then on.
func (m *Manager) Rights(id string) (n Needs, name string, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	x, ok := m.all[id]
	return x.Manifest.Needs, x.Manifest.Name, ok
}

// List has all of them, without secrets.
func (m *Manager) List() []Seen {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Seen{}
	for _, id := range slices.Sorted(maps.Keys(m.all)) {
		x := m.all[id]
		s := Seen{Installed: x, Wrong: m.wrong[id]}
		s.Values, s.Folders = maps.Clone(x.Values), maps.Clone(x.Folders)
		for _, a := range x.Manifest.Ask {
			if a.Kind == "secret" && s.Values[a.Key] != "" {
				s.Values[a.Key] = ""
				s.Secret = append(s.Secret, a.Key)
			}
		}
		if t, ok := m.tiles[id]; ok && x.Manifest.Tile != "" {
			s.Tile = &t
		}
		if n, ok := m.newer[id]; ok {
			s.Newer, s.Asks = n.Version, n.more(x.Manifest)
		}
		out = append(out, s)
	}
	for _, id := range slices.Sorted(maps.Keys(m.bad)) {
		out = append(out, Seen{Installed: Installed{Manifest: Manifest{ID: id, Name: id}}, Wrong: m.bad[id]})
	}
	return out
}

// Fetch reads a description from the internet or from a server at home, or from a list as
// "list:source/name".
func (m *Manager) Fetch(ctx context.Context, from string) (Manifest, error) {
	if strings.HasPrefix(from, "list:") {
		if m.Listed == nil {
			return Manifest{}, errors.New("there are no lists")
		}
		text, ok := m.Listed(from)
		if !ok {
			return Manifest{}, errors.New("its list doesn't have it any more, or is switched off")
		}
		return Parse(text)
	}
	u, err := url.Parse(from)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return Manifest{}, errors.New("the address of a description begins with https://")
	}
	ctx, end := context.WithTimeout(ctx, 20*time.Second)
	defer end()
	q, err := http.NewRequestWithContext(ctx, "GET", from, nil)
	if err != nil {
		return Manifest{}, err
	}
	c := *m.HTTP()
	c.CheckRedirect = func(q *http.Request, via []*http.Request) error {
		if q.URL.Scheme != "https" || len(via) > 5 {
			return errors.New("it leads to an address without https://")
		}
		return nil
	}
	r, err := c.Do(q)
	if err != nil {
		return Manifest{}, fmt.Errorf("the description can't be loaded: %w", err)
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return Manifest{}, fmt.Errorf("the description can't be loaded: the server answers %s", r.Status)
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, Size+1))
	if err != nil {
		return Manifest{}, err
	}
	return Parse(string(b))
}

// Install adds a plugin, or changes one, and makes its container.
func (m *Manager) Install(x Installed, by string) error {
	p := x.Manifest
	if err := p.Valid(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	old, had := m.all[p.ID]
	x.Folders, x.Values = maps.Clone(x.Folders), maps.Clone(x.Values)
	for k, f := range x.Folders {
		i := slices.IndexFunc(p.Needs.Folders, func(n Folder) bool { return n.Inside == k })
		if i < 0 {
			delete(x.Folders, k)
		} else if !strings.HasPrefix(f, "/mnt/") || filepath.Clean(f) != f {
			return fmt.Errorf("%q isn't a folder on a share or disk", f)
		}
	}
	for _, f := range p.Needs.Folders {
		if x.Folders[f.Inside] == "" {
			return fmt.Errorf("choose the folder for: %s", f.Why)
		}
	}
	for k := range x.Values {
		if !slices.ContainsFunc(p.Ask, func(a Ask) bool { return a.Key == k }) {
			delete(x.Values, k)
		}
	}
	for _, a := range p.Ask {
		v := x.Values[a.Key]
		if v == "" && a.Kind == "secret" && old.Values[a.Key] != "" { // it isn't shown, so it stays
			v = old.Values[a.Key]
			x.Values[a.Key] = v
		}
		if _, ok := x.Values[a.Key]; !ok {
			v = a.Usual
		}
		if err := a.fits(v); err != nil {
			return err
		}
	}
	if x.Added = time.Now().UTC().Truncate(time.Second); had {
		x.Added = old.Added
	}
	data, err := m.Data()
	if err != nil {
		return err
	}
	app := p.app(x, filepath.Join(m.Run, p.ID), filepath.Join(data, Prefix+p.ID))
	if err := app.Valid(); err != nil {
		return err
	}
	b, err := toml.Marshal(x)
	if err != nil {
		return err
	}
	if err := m.listen(p.ID); err != nil {
		return err
	}
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return err
	}
	f := filepath.Join(m.Dir, p.ID+".toml")
	before, _ := os.ReadFile(f)
	if err := write(f, b); err != nil {
		return err
	}
	m.all[p.ID] = x // its rights are there before it starts
	if err := m.Boxes.SetPlugin(app, by); err != nil {
		if had {
			m.all[p.ID] = old
			return errors.Join(err, write(f, before))
		}
		delete(m.all, p.ID)
		m.deaf(p.ID)
		return errors.Join(err, os.Remove(f))
	}
	delete(m.bad, p.ID)
	delete(m.newer, p.ID)
	delete(m.wrong, p.ID)
	if !had || p.Version != old.Manifest.Version {
		delete(m.tiles, p.ID)
	}
	return m.Persist()
}

func write(f string, b []byte) error {
	if err := os.WriteFile(f+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(f+".new", f)
}

func (m *Manager) deaf(id string) {
	if l := m.ears[id]; l != nil {
		l.Close()
		delete(m.ears, id)
	}
	os.RemoveAll(filepath.Join(m.Run, id))
}

// Remove ends a plugin. Its own folder stays, like that of every container.
func (m *Manager) Remove(ctx context.Context, id, by string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.all[id]
	if _, bad := m.bad[id]; !ok && !bad {
		return fmt.Errorf("there is no plugin %s", id)
	}
	if err := m.Boxes.DropPlugin(ctx, Prefix+id, by); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(m.Dir, id+".toml")); err != nil && !os.IsNotExist(err) {
		return err
	}
	delete(m.all, id)
	delete(m.bad, id)
	delete(m.tiles, id)
	delete(m.newer, id)
	delete(m.wrong, id)
	m.deaf(id)
	return m.Persist()
}

// Show puts something on a plugin's tile.
func (m *Manager) Show(id string, t Tile) error {
	if err := t.valid(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.all[id].Manifest.Tile == "" {
		return errors.New("this plugin didn't say that it has a tile")
	}
	t.At = time.Now()
	m.tiles[id] = t
	return nil
}

// Check looks whether there are newer versions. What was already agreed to can be updated at
// once; a newer version that wants more asks again.
func (m *Manager) Check(ctx context.Context) {
	m.mu.Lock()
	all := maps.Clone(m.all)
	m.mu.Unlock()
	for id, x := range all {
		if x.From == "" {
			continue
		}
		n, err := m.Fetch(ctx, x.From)
		if err == nil && n.ID != id {
			err = errors.New("there is another plugin at its address now")
		}
		m.mu.Lock()
		delete(m.wrong, id)
		delete(m.newer, id)
		if err != nil {
			m.wrong[id] = err.Error()
		} else if n.Version != x.Manifest.Version {
			m.newer[id] = n
		}
		m.mu.Unlock()
	}
}

// Newer is the description of a version that was found.
func (m *Manager) Newer(id string) (n Installed, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.newer[id]
	n = m.all[id]
	n.Manifest = p
	return n, ok
}

// Close stops listening.
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range m.ears {
		l.Close()
	}
}
