// Package appsave keeps copies of what containers have stored: their folders, their
// descriptions, and the server's settings. Each container is only stopped for as long as its
// own folders are read, so that its files fit together.
package appsave

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/docker"
	"arrayinspect/internal/script"
)

// Settings say what is backed up, when, and where to.
type Settings struct {
	On    bool   `toml:"on" json:"on"`       // by the plan
	When  string `toml:"when" json:"when"`   // a plan such as "0 3 * * *"
	To    string `toml:"to" json:"to"`       // a folder below /mnt
	Keep  int    `toml:"keep" json:"keep"`   // so many, then the oldest goes
	Share string `toml:"share" json:"share"` // folders of containers below this share are taken by themselves. "" follows Docker's App files
	// From is where the containers' own folders are now, as Share or Docker's App files say:
	// a share's folder such as /mnt/user/appdata, or a pool's top folder such as /mnt/docker.
	From   string   `toml:"-" json:"from"`
	Leave  []string `toml:"leave,omitempty" json:"leave,omitempty"` // containers and groups that aren't backed up
	Also   []string `toml:"also,omitempty" json:"also,omitempty"`   // other folders of containers that are
	Skip   []string `toml:"skip,omitempty" json:"skip,omitempty"`   // folders, or patterns such as "*/cache", that aren't
	Run    []string `toml:"run,omitempty" json:"run,omitempty"`     // these aren't stopped
	Server bool     `toml:"server" json:"server"`                   // the server's settings too
}

// Usual is what a new server has.
var Usual = Settings{When: "0 3 * * *", Keep: 7, Server: true}

// usualShare was the setting of every server before it followed Docker's App files. Nobody
// chose it, so it follows them too.
const usualShare = "appdata"

// from says where the containers' own folders are. appFiles is Docker's setting, or "".
func (s Settings) from(appFiles string) string {
	if s.Share != "" && s.Share != usualShare {
		return "/mnt/user/" + s.Share // chosen on purpose
	}
	return cmp.Or(appFiles, "/mnt/user/"+usualShare)
}

var shareName = regexp.MustCompile(`^[\pL\pN_][\pL\pN _.-]{0,59}$`)

// Valid says what is wrong.
func (s Settings) Valid() error {
	if _, err := script.Next(s.When, time.Now()); err != nil {
		return err
	}
	if s.Keep < 1 || s.Keep > 365 {
		return errors.New("1 to 365 backups can be kept")
	}
	if s.Share != "" && !shareName.MatchString(s.Share) {
		return fmt.Errorf("%q can't be a share", s.Share)
	}
	if s.To == "" {
		if s.On {
			return errors.New("choose a folder for the backups")
		}
	} else if p := strings.Split(s.To, "/"); path.Clean(s.To) != s.To || len(p) < 4 || p[1] != "mnt" {
		return fmt.Errorf("%q can't be the folder for backups. It has to be in a share or on a drive, such as /mnt/user/backups/containers", s.To)
	}
	if s.To != "" && slices.ContainsFunc(append([]string{cmp.Or(s.From, s.from(""))}, s.Also...), func(f string) bool { return within(everywhere(s.To), everywhere(f)) || within(s.To, f) }) {
		return errors.New("the backups can't be in one of the folders that are backed up")
	}
	for _, f := range s.Also {
		if path.Clean(f) != f || !strings.HasPrefix(f, "/mnt/") {
			return fmt.Errorf("%q can't be a folder of a container", f)
		}
	}
	for _, f := range s.Skip {
		if _, err := path.Match(f, "x"); err != nil || f == "" || strings.ContainsAny(f, "\n\x00") || strings.HasPrefix(f, "-") {
			return fmt.Errorf("%q can't be left out. Give a folder, or a pattern such as */cache", f)
		}
	}
	return nil
}

func within(p, dir string) bool { return p == dir || strings.HasPrefix(p, dir+"/") }

// everywhere makes the same of all ways to a folder of a share: through the shares, or on one
// disk or pool.
func everywhere(p string) string {
	if q := strings.SplitN(p, "/", 4); len(q) == 4 && q[1] == "mnt" && q[2] != "disks" && q[2] != "remotes" {
		return "/mnt/*/" + q[3]
	}
	return p
}

// below is how what is in a folder begins, as everywhere writes it: /mnt/docker becomes /mnt/*/.
func below(dir string) string {
	return strings.TrimSuffix(everywhere(path.Join(path.Clean(dir), "_")), "_")
}

// Boxes is what is needed of Docker.
type Boxes interface {
	Units(context.Context) ([]docker.Unit, error)
	Hold(context.Context, []string) (func(), error)
	Files(unit string) map[string]string
	Again(ctx context.Context, unit string, files map[string]string, by string) error
	Ready(path string) error
}

// Manager makes backups and brings things back from them.
type Manager struct {
	File    string
	Persist func() error
	Boxes   Boxes
	Tar     Tar   // for the backups of ArkNAS before 1.0.4, which are packed
	Files   Files // copies folders
	Log     func(string)
	Server  func() (name string, content []byte, err error) // the server's settings as a file
	// AppFiles is Docker's folder for the files of programs, such as /mnt/docker.
	AppFiles func() string
	Now      func() time.Time
	// Told is called when a backup by the plan has ended.
	Told func(r Last)

	mu   sync.Mutex
	set  Settings
	at   time.Time // up to here the plan is done
	last *Last
	held int
	stop context.CancelCauseFunc // ends what is being done
	over chan struct{}
	busy sync.Mutex // one thing at a time

	sizes  map[string]sized // of the containers' own folders
	sizing bool
}

type sized struct {
	bytes int64
	at    time.Time
}

// Last is how the last backup went.
type Last struct {
	Began time.Time `json:"began"`
	Ended time.Time `json:"ended,omitzero"`
	ID    string    `json:"id,omitempty"`
	Error string    `json:"error,omitempty"`
	Notes []string  `json:"notes,omitempty"`
	Plan  bool      `json:"plan,omitempty"`
}

// Load reads the settings.
func (m *Manager) Load() error {
	if m.Now == nil {
		m.Now = time.Now
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.set = Usual
	b, err := os.ReadFile(m.File)
	if os.IsNotExist(err) {
		return nil
	}
	x := Usual
	if err == nil {
		_, err = toml.Decode(string(b), &x)
	}
	if err == nil {
		err = x.Valid()
	}
	if err != nil {
		return fmt.Errorf("the settings for backups of containers can't be used: %w", err)
	}
	m.set = x
	return nil
}

// Settings are the present ones.
func (m *Manager) Settings() Settings {
	m.mu.Lock()
	s := m.set
	m.mu.Unlock()
	s.From = s.from(m.appFiles())
	return s
}

func (m *Manager) appFiles() string {
	if m.AppFiles == nil {
		return ""
	}
	return m.AppFiles()
}

// Times are the last backup that was made or tried, and when the plan makes the next one.
func (m *Manager) Times() (last *Last, next time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.last != nil {
		l := *m.last
		last = &l
	}
	if m.set.On {
		next, _ = script.Next(m.set.When, m.Now())
	}
	return last, next
}

// Set takes other ones into use.
func (m *Manager) Set(s Settings) error {
	s.To = strings.TrimSpace(s.To)
	if len(s.To) > 1 {
		s.To = strings.TrimRight(s.To, "/")
	}
	s.From = s.from(m.appFiles())
	if err := s.Valid(); err != nil {
		return err
	}
	b, err := toml.Marshal(s)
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
	m.set = s
	return nil
}

// Due reports whether the plan's time has come. It's asked several times a minute.
func (m *Manager) Due() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	now, from := m.Now(), m.at
	m.at = now
	if !m.set.On || from.IsZero() || now.Before(from) || now.Sub(from) > time.Hour { // the clock was set
		return false
	}
	n, err := script.Next(m.set.When, from.Truncate(time.Minute))
	return err == nil && n.After(from) && !n.After(now)
}

// FolderSeen is one folder of a container.
type FolderSeen struct {
	Path  string `json:"path"`
	In    bool   `json:"in"`
	Own   bool   `json:"own"`             // it's in the containers' place, so it's in unless it's left out
	Bytes int64  `json:"bytes,omitempty"` // as it was counted last, for the containers' own folders
	Why   string `json:"why,omitempty"`   // it can't be, or is by itself
}

// UnitSeen is a container or group with what of it is backed up.
type UnitSeen struct {
	Name    string       `json:"name"`
	Title   string       `json:"title"`
	Group   bool         `json:"group"`
	In      bool         `json:"in"`
	Stops   bool         `json:"stops"`
	Folders []FolderSeen `json:"folders"`
	Volumes int          `json:"volumes"` // of Docker's own, which aren't part of it
}

// View is everything about backups.
type View struct {
	Settings Settings   `json:"settings"`
	Next     time.Time  `json:"next,omitzero"`
	Units    []UnitSeen `json:"units"`
	UnitsWhy string     `json:"units_why,omitempty"` // they can't be listed
	Backups  []Backup   `json:"backups"`
	Why      string     `json:"why,omitempty"` // the folder can't be looked at
	Last     *Last      `json:"last,omitempty"`
}

// inside says whether a folder is one of a container in the place with their files. The place
// itself isn't, because it holds those of all others.
func (s Settings) inside(p string) bool {
	b := cmp.Or(s.From, s.from(""))
	if q := strings.Split(b, "/"); len(q) == 4 && q[1] == "mnt" { // a share's folder: on any disk or pool too
		r := strings.SplitN(p, "/", 5)
		return len(r) == 5 && r[0] == "" && r[1] == "mnt" && r[3] == q[3] && r[4] != ""
	}
	return strings.HasPrefix(p, b+"/") // such as a pool's top folder
}

// takes says what of a unit is backed up.
func (s Settings) takes(u docker.Unit) UnitSeen {
	x := UnitSeen{Name: u.Name, Title: u.Title, Group: strings.HasPrefix(u.Name, "stack:"), In: !slices.Contains(s.Leave, u.Name), Stops: !slices.Contains(s.Run, u.Name), Folders: []FolderSeen{}, Volumes: len(u.Volumes)}
	for _, f := range u.Folders {
		y := FolderSeen{Path: f}
		switch {
		case s.To != "" && (within(everywhere(s.To), everywhere(f)) || within(everywhere(f), everywhere(s.To))):
			y.Why = "the backups are there"
		case slices.Contains(s.Skip, f):
		case s.inside(f) || slices.Contains(s.Also, f):
			y.In = true
		}
		y.Own = s.inside(f)
		x.Folders = append(x.Folders, y)
	}
	return x
}

// Look is everything for the page.
func (m *Manager) Look(ctx context.Context) View {
	v := View{Settings: m.Settings(), Units: []UnitSeen{}, Backups: []Backup{}}
	m.mu.Lock()
	v.Last = m.last
	m.mu.Unlock()
	if v.Settings.On {
		v.Next, _ = script.Next(v.Settings.When, m.Now())
	}
	us, err := m.Boxes.Units(ctx)
	if err != nil {
		v.UnitsWhy = err.Error()
	}
	var own []string
	for _, u := range us {
		x := v.Settings.takes(u)
		for _, f := range x.Folders {
			if f.Own {
				own = append(own, f.Path)
			}
		}
		v.Units = append(v.Units, x)
	}
	sizes := m.sized(own)
	for _, u := range v.Units {
		for i, f := range u.Folders {
			u.Folders[i].Bytes = sizes[f.Path]
		}
	}
	if v.Settings.To != "" {
		if err := m.Boxes.Ready(v.Settings.To); err != nil {
			v.Why = err.Error()
		} else if v.Backups, err = list(v.Settings.To); err != nil {
			v.Why = err.Error()
		}
	}
	return v
}

// Backup is one, as its own file says it.
type Backup struct {
	ID      string    `json:"id"` // the name of its folder
	Made    time.Time `json:"made"`
	Version int       `json:"version"`
	Bytes   int64     `json:"bytes"`
	Written int64     `json:"written"` // what was new or had changed: the rest is the backup before's
	Files   int64     `json:"files,omitempty"`
	Units   []Saved   `json:"units"`
	Parts   []Part    `json:"parts"`
	Server  string    `json:"server,omitempty"` // the file with the server's settings
	Notes   []string  `json:"notes,omitempty"`
}

// Saved is a container or group in a backup.
type Saved struct {
	Name  string            `json:"name"`
	Title string            `json:"title"`
	Files map[string]string `json:"files,omitempty"` // its description
	Parts []int             `json:"parts"`
}

// Part is one folder. In a backup of the first kind it's a packed file with its checksum; since
// the second, it's a folder with the copy in it, and each file carries its own checksum.
type Part struct {
	Path    string `json:"path"`
	File    string `json:"file"`
	Bytes   int64  `json:"bytes"`
	Written int64  `json:"written,omitempty"`
	Sum     string `json:"sha256,omitempty"`
}

const (
	index   = "backup.json"
	packed  = 1 // each folder in a .tar.zst
	format  = 2 // each folder copied, with unchanged files shared with the backup before
	unready = ".part"
)

var (
	ids    = regexp.MustCompile(`^\d{4}-\d\d-\d\d_\d{6}$`)
	parts  = regexp.MustCompile(`^\d{3,4}-[A-Za-z0-9_.-]{1,60}\.tar\.zst$`)
	copies = regexp.MustCompile(`^\d{3,4}-[A-Za-z0-9_.-]{1,60}$`)
)

var top = "/mnt/" // the tests have another one

// read gets one backup. Its file may have been changed by others, so nothing in it is trusted.
func read(to, id string) (b Backup, err error) {
	if !ids.MatchString(id) {
		return b, errors.New("there is no such backup")
	}
	f, err := os.ReadFile(filepath.Join(to, id, index))
	if err != nil {
		return b, errors.New("there is no such backup")
	}
	if err := json.Unmarshal(f, &b); err != nil || b.ID != id {
		return b, fmt.Errorf("the backup %s is damaged", id)
	}
	if b.Version != packed && b.Version != format {
		return b, fmt.Errorf("the backup %s was made by a newer version of ArkNAS", id)
	}
	names := parts
	if b.Version == format {
		names = copies
	}
	for _, p := range b.Parts {
		if !names.MatchString(p.File) || strings.HasSuffix(p.File, ".tar.zst") != (b.Version == packed) || path.Clean(p.Path) != p.Path || len(strings.Split(p.Path, "/")) < 4 || !strings.HasPrefix(p.Path, top) {
			return b, fmt.Errorf("the backup %s is damaged", id)
		}
	}
	for _, u := range b.Units {
		if slices.ContainsFunc(u.Parts, func(i int) bool { return i < 0 || i >= len(b.Parts) }) {
			return b, fmt.Errorf("the backup %s is damaged", id)
		}
	}
	return b, nil
}

// list has all that are complete, the newest first.
func list(to string) ([]Backup, error) {
	out := []Backup{}
	ds, err := os.ReadDir(to)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	for _, d := range ds {
		if b, err := read(to, d.Name()); err == nil {
			for i := range b.Units {
				b.Units[i].Files = nil // they may hold passwords
			}
			out = append(out, b)
		}
	}
	slices.SortFunc(out, func(a, b Backup) int { return cmp.Compare(b.ID, a.ID) })
	return out, nil
}

// sized says how large folders were when they were counted last. Those that weren't counted
// for a while are counted in the background, one after the other, so pages don't wait.
func (m *Manager) sized(dirs []string) map[string]int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sizes == nil {
		m.sizes = map[string]sized{}
	}
	out := map[string]int64{}
	var old []string
	for _, d := range dirs {
		x, ok := m.sizes[d]
		if ok {
			out[d] = x.bytes
		}
		if !ok || m.Now().Sub(x.at) > 6*time.Hour {
			old = append(old, d)
		}
	}
	if len(old) > 0 && !m.sizing {
		m.sizing = true
		go func() {
			for _, d := range old {
				n := count(d)
				m.mu.Lock()
				m.sizes[d] = sized{n, m.Now()}
				m.mu.Unlock()
			}
			m.mu.Lock()
			m.sizing = false
			m.mu.Unlock()
		}()
	}
	return out
}

// count adds up what is in a folder, without following links.
func count(dir string) (n int64) {
	filepath.WalkDir(dir, func(_ string, e fs.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() {
			if i, err := e.Info(); err == nil {
				n += i.Size()
			}
		}
		return nil
	})
	return n
}
