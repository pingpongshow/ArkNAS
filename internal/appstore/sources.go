package appstore

import (
	"archive/tar"
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/docker"
	"arrayinspect/internal/plugin"
)

// A source is a list of programs and plugins somewhere on the internet: a repository on
// GitHub, or any https:// address of a .tar.gz file. In it, apps/ has a description of each
// program, apps/icons/ their pictures, plugins/ descriptions of plugins and plugins/icons/
// theirs. The server keeps the last version of each, so that nothing is lost while the
// internet is away, and looks for a newer one once a day.
type Source struct {
	ID      string `toml:"id" json:"id"` // short, such as "arknas"
	Title   string `toml:"title" json:"title"`
	Address string `toml:"address" json:"address"`
	Off     bool   `toml:"off,omitempty" json:"off"`
}

// SourceSeen is a source with what is known about it.
type SourceSeen struct {
	Source
	Usual   bool      `json:"usual"` // the one that comes with the system
	Here    bool      `json:"here"`  // a version of it is kept
	Apps    int       `json:"apps"`
	Plugins int       `json:"plugins"`
	When    time.Time `json:"when,omitzero"`   // the version here came then
	Looked  time.Time `json:"looked,omitzero"` // the last time it was asked
	Wrong   string    `json:"wrong,omitempty"` // why the last time failed
	Skipped []string  `json:"skipped"`         // what of it can't be read
	Newer   []string  `json:"newer"`           // what needs a newer ArkNAS than this one
}

// UsualAddress is where the list of the project is.
const UsualAddress = "https://github.com/pingpongshow/arknas-apps"

// Usual is the source that a new server has.
var Usual = Source{ID: Ours, Title: "ArkNAS", Address: UsualAddress}

// Listed is a plugin in a source.
type Listed struct {
	ID       string          `json:"id"`   // unique among all sources
	List     string          `json:"list"` // the source
	Plugin   plugin.Manifest `json:"plugin"`
	Icon     bool            `json:"icon"`
	text     string
	iconData []byte
}

// Limits of a source's file. ArkNAS's own had 2,261 programs with their pictures at the end of
// 2026, about 4,600 files and 50 MB opened; these leave room for many times that.
const (
	sourceSize = 128 << 20 // as it's downloaded
	openedSize = 512 << 20 // all of it opened
	fileSize   = 1 << 20   // one description
	iconSize   = 512 << 10
	maxSources = 20
	maxFiles   = 40000
)

// SourceSize is how large a list's file may be, as it's downloaded or brought.
const SourceSize = sourceSize

var (
	sourceID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`)
	itemID   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	ghName   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

// catalog is what all sources that are on have together.
type catalog struct {
	apps    []entry
	plugins []Listed
	images  []otherImages
	icons   map[string][]byte // "source/name"
	titles  map[string]string
}

var current atomic.Pointer[catalog]

// all are the programs of all sources that are on.
func all() ([]entry, error) {
	if c := current.Load(); c != nil {
		return c.apps, nil
	}
	return nil, nil
}

// Plugins are the plugins of all sources that are on.
func Plugins() []Listed {
	if c := current.Load(); c != nil {
		return c.plugins
	}
	return nil
}

// Plugin gives the description of one of them, as text, by its ID or by "list:source/name".
func Plugin(id string) (Listed, string, bool) {
	if s, ok := strings.CutPrefix(id, "list:"); ok {
		src, name, _ := strings.Cut(s, "/")
		id = unique(src, name)
	}
	for _, p := range Plugins() {
		if p.ID == id {
			return p, p.text, true
		}
	}
	return Listed{}, "", false
}

// PluginIcon is the picture of one of them.
func PluginIcon(id string) []byte {
	p, _, _ := Plugin(id)
	return p.iconData
}

// unique is how a program or plugin is called in all lists together. Those of the project's
// list keep their names.
func unique(source, name string) string {
	if source == Ours {
		return name
	}
	return source + "." + name
}

// Download is where the file of a source is.
func Download(address string) (string, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
		return "", errors.New("the address of a list begins with https://")
	}
	if h := strings.ToLower(u.Host); h == "github.com" || h == "www.github.com" {
		p := strings.Split(strings.Trim(u.Path, "/"), "/")
		ref := "HEAD"
		if len(p) == 4 && p[2] == "tree" && ghName.MatchString(p[3]) {
			ref, p = p[3], p[:2]
		}
		if len(p) != 2 || u.RawQuery != "" || !ghName.MatchString(p[0]) || !ghName.MatchString(p[1]) || strings.HasPrefix(p[1], ".") {
			return "", errors.New("give the address of a repository on GitHub, such as https://github.com/someone/apps")
		}
		return "https://codeload.github.com/" + p[0] + "/" + strings.TrimSuffix(p[1], ".git") + "/tar.gz/" + ref, nil
	}
	if !strings.HasSuffix(u.Path, ".tar.gz") && !strings.HasSuffix(u.Path, ".tgz") {
		return "", errors.New("the address leads to a repository on GitHub, or to a file that ends in .tar.gz")
	}
	return address, nil
}

// content is what was read from a source's file.
type content struct {
	featured featured
	apps     []entry
	plugins  []Listed
	icons    map[string][]byte // name
	images   []otherImages
	skipped  []string
	newer    []string // what needs a newer ArkNAS
}

// errNewer is what needs a newer ArkNAS than the one that reads it.
type errNewer string

func (e errNewer) Error() string { return string(e) }

// older says whether the version have is lower than need, comparing numbers such as 0.3.10 >
// 0.3.9. A version without numbers, as on a build that wasn't made into a system, isn't below.
func older(have, need string) bool {
	if !strings.ContainsAny(have, "0123456789") {
		return false
	}
	x, y := strings.Split(have, "."), strings.Split(need, ".")
	for i := range max(len(x), len(y)) {
		n := func(v []string) int {
			if i >= len(v) {
				return 0
			}
			d, _ := strconv.Atoi(strings.TrimFunc(v[i], func(r rune) bool { return r < '0' || r > '9' }))
			return d
		}
		if n(x) != n(y) {
			return n(x) < n(y)
		}
	}
	return false
}

// versionForm is that of the field arknas.
var versionForm = regexp.MustCompile(`^[0-9]{1,4}(\.[0-9]{1,4}){0,3}$`)

// read opens a source's file for ArkNAS version have. Single descriptions that are wrong are
// skipped and named, as are those that need a newer ArkNAS, apart; only a file that can't be
// opened at all is an error. The file is read as it comes, so that it's never in memory whole.
// The programs are in the order of their titles.
func read(source, have string, in io.Reader) (content, error) {
	c := content{icons: map[string][]byte{}, skipped: []string{}, newer: []string{}}
	z, err := gzip.NewReader(bufio.NewReaderSize(in, 64<<10))
	if err != nil {
		return c, errors.New("it isn't a .tar.gz file")
	}
	r := tar.NewReader(io.LimitReader(z, openedSize))
	pluginIcons := map[string][]byte{}
	var gpus gpuFile
	var others []byte
	for n := 0; ; n++ {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return c, errors.New("the .tar.gz file is broken")
		}
		if n > maxFiles {
			return c, fmt.Errorf("it has more than %d files", maxFiles)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		parts := strings.Split(path.Clean(strings.TrimPrefix(h.Name, "./")), "/")
		if len(parts) > 1 && parts[0] != "apps" && parts[0] != "plugins" {
			parts = parts[1:] // the folder of the repository
		}
		name := strings.Join(parts, "/")
		var kind, id string
		switch {
		case name == "featured.toml":
			kind, id = "featured", "featured"
		case name == "gpu.toml":
			kind, id = "gpu", "gpu"
		case name == "gpu-images.toml":
			kind, id = "gpu images", "gpu-images"
		case len(parts) == 2 && parts[0] == "apps" && strings.HasSuffix(parts[1], ".toml"):
			kind, id = "app", strings.TrimSuffix(parts[1], ".toml")
		case len(parts) == 2 && parts[0] == "plugins" && strings.HasSuffix(parts[1], ".toml"):
			kind, id = "plugin", strings.TrimSuffix(parts[1], ".toml")
		case len(parts) == 3 && parts[1] == "icons" && (parts[0] == "apps" || parts[0] == "plugins") && strings.HasSuffix(parts[2], ".png"):
			kind, id = parts[0]+" icon", strings.TrimSuffix(parts[2], ".png")
		default:
			continue
		}
		if !itemID.MatchString(id) {
			c.skipped = append(c.skipped, name+": names are small letters, digits and -")
			continue
		}
		limit := int64(fileSize)
		if strings.HasSuffix(kind, "icon") {
			limit = iconSize
		}
		if h.Size > limit {
			c.skipped = append(c.skipped, fmt.Sprintf("%s: it's larger than %d kB", name, limit>>10))
			continue
		}
		data := make([]byte, h.Size) // just as large: what is kept, such as a picture, has no room to spare
		if _, err := io.ReadFull(r, data); err != nil {
			return c, errors.New("the .tar.gz file is broken")
		}
		switch kind {
		case "featured":
			if _, err := toml.Decode(string(data), &c.featured); err != nil {
				c.featured = featured{}
				c.skipped = append(c.skipped, name+": "+err.Error())
			}
		case "gpu":
			var wrong []string
			gpus, wrong = readGPUs(data)
			for _, w := range wrong {
				c.skipped = append(c.skipped, name+": "+w)
			}
		case "gpu images":
			others = data
		case "app":
			e, err := readApp(id, have, data)
			if n := errNewer(""); errors.As(err, &n) {
				c.newer = append(c.newer, name+": "+err.Error())
				continue
			}
			if err != nil {
				c.skipped = append(c.skipped, name+": "+err.Error())
				continue
			}
			e.List, e.ID = source, unique(source, e.Name)
			c.apps = append(c.apps, e)
		case "plugin":
			m, err := plugin.Parse(string(data))
			if err == nil && m.ID != id {
				err = fmt.Errorf("its id is %q, not that of the file", m.ID)
			}
			if errors.Is(err, plugin.ErrNewer) {
				c.newer = append(c.newer, name+": "+err.Error())
				continue
			}
			if err != nil {
				c.skipped = append(c.skipped, name+": "+err.Error())
				continue
			}
			if !link(m.Home) {
				m.Home = ""
			}
			c.plugins = append(c.plugins, Listed{ID: unique(source, id), List: source, Plugin: m, text: string(data)})
		default:
			if w, h, ok := pngSize(data); !ok || w > 1024 || h > 1024 {
				c.skipped = append(c.skipped, name+": it isn't a PNG picture of at most 1024 × 1024 points")
				continue
			}
			if kind == "apps icon" {
				c.icons[id] = data
			} else {
				pluginIcons[id] = data
			}
		}
	}
	for i, p := range c.plugins {
		if b := pluginIcons[p.Plugin.ID]; b != nil {
			c.plugins[i].iconData, c.plugins[i].Icon = b, true
		}
	}
	for i, e := range c.apps {
		c.apps[i].goodAt = slices.Index(c.featured.Good, e.Name) + 1
		c.apps[i].kindAt = slices.Index(c.featured.Kinds[e.Kind], e.Name) + 1
		if err := c.apps[i].take(gpus); err != nil {
			c.skipped = append(c.skipped, "gpu.toml: "+e.Name+": "+err.Error())
		}
	}
	if others != nil {
		var wrong []string
		c.images, wrong = readImages(others, gpus)
		for _, w := range wrong {
			c.skipped = append(c.skipped, "gpu-images.toml: "+w)
		}
	}
	slices.SortStableFunc(c.apps, byTitle)
	return c, nil
}

// featured is a list's featured.toml, beside apps and plugins: which of its own programs come
// first, in this order, among those to begin with and in each kind. Names that aren't in the
// list are left out, and so are keys that this version doesn't know. Older versions of ArkNAS
// don't read the file at all.
type featured struct {
	Good  []string            `toml:"good"`
	Kinds map[string][]string `toml:"kinds"`
}

func byTitle(a, b entry) int {
	return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
}

// pngSize reads the width and height of a PNG picture from its header, without the rest of it.
func pngSize(b []byte) (w, h uint32, ok bool) {
	if len(b) < 24 || string(b[:8]) != "\x89PNG\r\n\x1a\n" || string(b[12:16]) != "IHDR" || binary.BigEndian.Uint32(b[8:12]) != 13 {
		return 0, 0, false
	}
	w, h = binary.BigEndian.Uint32(b[16:20]), binary.BigEndian.Uint32(b[20:24])
	return w, h, w > 0 && h > 0
}

// link says whether an address can be shown as one.
func link(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil
}

// readApp reads the description of a program for ArkNAS version have. What has fields this
// version doesn't know, or asks for a higher one with arknas, is an errNewer.
func readApp(id, have string, b []byte) (entry, error) {
	e := entry{App: appEntry{App: docker.New("")}}
	m, err := toml.Decode(string(b), &e)
	if err != nil {
		return e, err
	}
	switch {
	case e.ArkNAS != "" && !versionForm.MatchString(e.ArkNAS):
		return e, errors.New("arknas is a version such as 0.3.5")
	case e.ArkNAS != "" && older(have, e.ArkNAS):
		return e, errNewer("needs ArkNAS " + e.ArkNAS)
	case len(m.Undecoded()) > 0:
		return e, errNewer(fmt.Sprintf("needs a newer ArkNAS (%v isn't known)", m.Undecoded()))
	}
	e.ID, e.Name = id, id
	e.Image, e.Page, e.Many = e.App.Image, e.App.Pages.Project, e.Group.Compose != ""
	if e.Many {
		e.Page = e.Group.Project
	}
	switch {
	case e.Title == "" || e.About == "":
		return e, errors.New("it needs a title and what it is about")
	case !slices.Contains(Kinds, e.Kind):
		return e, fmt.Errorf("its kind is one of %s", strings.Join(Kinds, ", "))
	case !e.Many && e.Image == "":
		return e, errors.New("it needs an image, or a Compose file")
	}
	if err := e.check(); err != nil {
		return e, err
	}
	// Only addresses on the web become links.
	for _, s := range []*string{&e.Page, &e.Source, &e.Docs, &e.Help, &e.App.Pages.Project, &e.App.Pages.Support, &e.App.Pages.More, &e.App.Pages.Donate} {
		if *s != "" && !link(*s) {
			*s = ""
		}
	}
	e.Recipe = e.version()
	if e.Packer == "" && strings.HasPrefix(e.Image, "lscr.io/linuxserver/") {
		e.Packer = "LinuxServer.io"
	} else if e.Packer == "" && !e.Many && !strings.Contains(e.Image, "/") {
		e.Packer = "Docker"
	}
	return e, nil
}

// Store keeps the sources and their files.
type Store struct {
	File string // "/etc/arknas/sources.toml", in the settings
	// Dir has a file <id>.tar.gz of each: "/var/cache/arknas/sources", in memory. The lists are
	// large, so they aren't part of the settings on the stick; they're fetched again after a start.
	Dir string
	// Old is where versions up to 0.3.2 kept them, in the settings: "/etc/arknas/sources". What
	// is there is moved to Dir. Older versions find the folder missing and make it again.
	Old string
	// Seed is a file of the project's list that a new server begins with, if it's there:
	// "/run/arknas/setup/apps.tar.gz", from the stick's setup folder.
	Seed    string
	Persist func() error
	HTTP    func() *http.Client
	Version string // of ArkNAS, such as "0.3.4": what needs a higher one isn't offered
	Log     func(string)

	mu       sync.Mutex
	sources  []Source
	state    map[string]*state
	fetching sync.Mutex
}

type state struct {
	when, looked time.Time
	wrong, etag  string
	got          content
	here         bool
}

type sourcesFile struct {
	Sources []Source `toml:"source"`
}

// Load reads the sources and what is kept of them.
func (s *Store) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sources, s.state = []Source{Usual}, map[string]*state{}
	var f sourcesFile
	if _, err := toml.DecodeFile(s.File, &f); err == nil && valid(f.Sources) == nil {
		s.sources = f.Sources
	} else if !errors.Is(err, os.ErrNotExist) {
		s.say(fmt.Sprintf("the list of sources can't be read, so only the usual one is used: %v", cmp.Or(err, valid(f.Sources))))
	}
	moved := s.moveOld()
	for _, x := range s.sources {
		st := &state{}
		s.state[x.ID] = st
		f := filepath.Join(s.Dir, x.ID+".tar.gz")
		_, err := os.Stat(f)
		if err != nil && x.ID == Ours && s.Seed != "" {
			if i, e := os.Stat(s.Seed); e == nil && i.Size() <= sourceSize && os.MkdirAll(s.Dir, 0o755) == nil {
				err = copyFile(f, s.Seed)
			}
		}
		if err != nil {
			continue
		}
		if st.got, err = readFile(x.ID, s.Version, f); err != nil {
			st.wrong = err.Error()
			continue
		}
		st.here = true
		if i, err := os.Stat(f); err == nil {
			st.when = i.ModTime()
		}
	}
	s.build()
	defer debug.FreeOSMemory() // what reading took isn't needed any more
	if moved {
		s.mu.Unlock()
		if err := s.persist(); err != nil { // the stick loses them
			s.say(err.Error())
		}
		s.mu.Lock()
	}
	return nil
}

// moveOld takes the files out of the settings. It says whether there were any.
func (s *Store) moveOld() bool {
	if s.Old == "" || s.Old == s.Dir {
		return false
	}
	fs, err := os.ReadDir(s.Old)
	if err != nil {
		return false
	}
	if os.MkdirAll(s.Dir, 0o755) == nil {
		for _, f := range fs {
			to := filepath.Join(s.Dir, f.Name())
			if _, err := os.Stat(to); err == nil || !strings.HasSuffix(f.Name(), ".tar.gz") {
				continue
			}
			if b, err := os.ReadFile(filepath.Join(s.Old, f.Name())); err == nil {
				put(to, b)
			}
		}
	}
	if err := os.RemoveAll(s.Old); err != nil {
		s.say(fmt.Sprintf("the lists of apps can't be taken out of the settings: %v", err))
	}
	return true
}

func (s *Store) say(t string) {
	if s.Log != nil {
		s.Log(t)
	}
}

// valid checks a list of sources.
func valid(l []Source) error {
	if len(l) > maxSources {
		return fmt.Errorf("there can be up to %d lists", maxSources)
	}
	seen := map[string]bool{}
	usual := false
	for _, x := range l {
		switch {
		case !sourceID.MatchString(x.ID):
			return fmt.Errorf("the short name %q has small letters, digits and -, up to 31", x.ID)
		case seen[x.ID]:
			return fmt.Errorf("the short name %s is there twice", x.ID)
		case strings.TrimSpace(x.Title) == "" || len(x.Title) > 60:
			return fmt.Errorf("the list %s needs a title of up to 60 letters", x.ID)
		}
		if _, err := Download(x.Address); err != nil {
			return fmt.Errorf("%s: %w", x.Title, err)
		}
		seen[x.ID], usual = true, usual || x.ID == Ours
	}
	if !usual {
		return errors.New("the list of the project stays. It can be switched off")
	}
	return nil
}

// build puts together what all sources that are on have. The caller holds mu.
func (s *Store) build() {
	c := &catalog{icons: map[string][]byte{}, titles: map[string]string{}}
	with := 0 // sources with programs
	for _, x := range s.sources {
		st := s.state[x.ID]
		if x.Off || st == nil || !st.here {
			continue
		}
		c.titles[x.ID] = x.Title
		if len(st.got.apps) > 0 {
			with++
		}
		// One source's programs are used as they are, in their order; those of several are a copy.
		if with == 1 && c.apps == nil {
			c.apps = st.got.apps[:len(st.got.apps):len(st.got.apps)]
		} else {
			c.apps = append(c.apps, st.got.apps...)
		}
		c.plugins = append(c.plugins, st.got.plugins...)
		c.images = append(c.images, st.got.images...)
		for n, b := range st.got.icons {
			c.icons[x.ID+"/"+n] = b
		}
	}
	if with > 1 {
		slices.SortStableFunc(c.apps, byTitle)
	}
	slices.SortStableFunc(c.plugins, func(a, b Listed) int {
		return strings.Compare(strings.ToLower(a.Plugin.Name), strings.ToLower(b.Plugin.Name))
	})
	current.Store(c)
}

// Sources says what there is.
func (s *Store) Sources() []SourceSeen {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []SourceSeen{}
	for _, x := range s.sources {
		v := SourceSeen{Source: x, Usual: x.ID == Ours, Skipped: []string{}, Newer: []string{}}
		if st := s.state[x.ID]; st != nil {
			v.Here, v.When, v.Looked, v.Wrong = st.here, st.when, st.looked, st.wrong
			v.Apps, v.Plugins = len(st.got.apps), len(st.got.plugins)
			v.Skipped = append(v.Skipped, st.got.skipped...)
			v.Newer = append(v.Newer, st.got.newer...)
		}
		out = append(out, v)
	}
	return out
}

// Set changes the sources. Those that are new are fetched by the caller with Refresh.
func (s *Store) Set(l []Source) error {
	for i := range l {
		l[i].Title, l[i].Address = strings.TrimSpace(l[i].Title), strings.TrimSpace(l[i].Address)
	}
	if err := valid(l); err != nil {
		return err
	}
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).Encode(sourcesFile{l}); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.File), 0o755); err != nil {
		return err
	}
	if err := put(s.File, b.Bytes()); err != nil {
		return err
	}
	s.mu.Lock()
	old := s.sources
	s.sources = l
	for _, x := range l {
		was := slices.IndexFunc(old, func(o Source) bool { return o.ID == x.ID })
		if s.state[x.ID] == nil || was >= 0 && old[was].Address != x.Address {
			s.state[x.ID] = &state{}
			os.Remove(filepath.Join(s.Dir, x.ID+".tar.gz"))
		}
	}
	for _, o := range old {
		if !slices.ContainsFunc(l, func(x Source) bool { return x.ID == o.ID }) {
			delete(s.state, o.ID)
			os.Remove(filepath.Join(s.Dir, o.ID+".tar.gz"))
		}
	}
	s.build()
	s.mu.Unlock()
	return s.persist()
}

func (s *Store) persist() error {
	if s.Persist == nil {
		return nil
	}
	return s.Persist()
}

func put(f string, b []byte) error {
	t := f + ".new"
	if err := os.WriteFile(t, b, 0o644); err != nil {
		return err
	}
	return os.Rename(t, f)
}

// readFile reads a source's file from the disk.
func readFile(id, have, f string) (content, error) {
	r, err := os.Open(f)
	if err != nil {
		return content{}, err
	}
	defer r.Close()
	return read(id, have, r)
}

// copyFile copies a file, through a new one that takes its place at the end.
func copyFile(to, from string) error {
	r, err := os.Open(from)
	if err != nil {
		return err
	}
	defer r.Close()
	_, err = save(to, r, sourceSize)
	return err
}

// errLarge is a file of a source that is larger than sourceSize.
var errLarge = fmt.Errorf("it's larger than %d MB", sourceSize>>20)

// save writes a file through a new one, with at most most bytes, and gives its SHA-256. On an
// error nothing is left.
func save(f string, r io.Reader, most int64) ([32]byte, error) {
	t := f + ".new"
	w, err := os.Create(t)
	if err != nil {
		return [32]byte{}, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(r, most+1))
	if err != nil {
		err = fmt.Errorf("it can't be read: %w", err)
	}
	if err = errors.Join(err, w.Close()); err == nil && n > most {
		err = errLarge
	}
	if err == nil {
		err = os.Rename(t, f)
	}
	if err != nil {
		os.Remove(t)
		return [32]byte{}, err
	}
	return [32]byte(h.Sum(nil)), nil
}

// sum is the SHA-256 of a file, or nothing if it isn't there.
func sum(f string) ([32]byte, bool) {
	r, err := os.Open(f)
	if err != nil {
		return [32]byte{}, false
	}
	defer r.Close()
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return [32]byte{}, false
	}
	return [32]byte(h.Sum(nil)), true
}

// bring reads a source's file as it comes, into a new file beside the one there is. It gives
// that new file, read, and its SHA-256; the caller keeps it with keep or removes it.
func (s *Store) bring(id string, r io.Reader) (string, content, [32]byte, error) {
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return "", content{}, [32]byte{}, err
	}
	f := filepath.Join(s.Dir, id+".tar.gz.got")
	h, err := save(f, r, sourceSize)
	if err != nil {
		return "", content{}, h, err
	}
	c, err := readFile(id, s.Version, f)
	if err != nil {
		os.Remove(f)
	}
	return f, c, h, err
}

// keep puts a new file of a source in place, if it's another one. It says whether it was.
func (s *Store) keep(id, got string, h [32]byte, c content, etag string) (bool, error) {
	f := filepath.Join(s.Dir, id+".tar.gz")
	old, had := sum(f)
	same := had && old == h
	if same {
		os.Remove(got)
	} else if err := os.Rename(got, f); err != nil {
		os.Remove(got)
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.state[id]
	if st == nil { // it was taken away meanwhile
		os.Remove(f)
		return false, nil
	}
	st.got, st.here, st.wrong, st.etag = c, true, "", etag
	if !same {
		st.when = time.Now()
	}
	s.build()
	return !same, nil
}

// Upload puts a file in place of what a source has, for a server without the internet.
func (s *Store) Upload(id string, r io.Reader) error {
	s.mu.Lock()
	known := slices.ContainsFunc(s.sources, func(x Source) bool { return x.ID == id })
	s.mu.Unlock()
	if !known {
		return fmt.Errorf("there is no list %s", id)
	}
	f, c, h, err := s.bring(id, r)
	if errors.Is(err, errLarge) {
		return fmt.Errorf("the file is larger than %d MB", sourceSize>>20)
	}
	if err == nil && len(c.apps)+len(c.plugins) == 0 {
		os.Remove(f)
		err = errors.New("there is nothing in it: programs are in the folder apps, plugins in plugins")
	}
	if err != nil {
		return err
	}
	defer debug.FreeOSMemory()
	_, err = s.keep(id, f, h, c, "")
	return err
}

// Refresh asks the sources that are on for newer versions: all of them, or only one.
func (s *Store) Refresh(ctx context.Context, only string) {
	s.fetching.Lock()
	defer s.fetching.Unlock()
	s.mu.Lock()
	l := slices.Clone(s.sources)
	s.mu.Unlock()
	for _, x := range l {
		if x.Off || only != "" && x.ID != only {
			continue
		}
		changed, err := s.fetch(ctx, x)
		if changed {
			debug.FreeOSMemory() // a list read takes many times what is kept of it, for a moment
		}
		s.mu.Lock()
		if st := s.state[x.ID]; st != nil {
			st.looked = time.Now()
			if err != nil {
				st.wrong = err.Error()
			}
		}
		s.mu.Unlock()
		if err != nil {
			s.say(fmt.Sprintf("the list %s can't be fetched: %v", x.Title, err))
		}
	}
}

// fetch gets one source. It says whether its file changed.
func (s *Store) fetch(ctx context.Context, x Source) (bool, error) {
	at, err := Download(x.Address)
	if err != nil {
		return false, err
	}
	ctx, end := context.WithTimeout(ctx, 2*time.Minute)
	defer end()
	q, err := http.NewRequestWithContext(ctx, "GET", at, nil)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	if st := s.state[x.ID]; st != nil && st.here && st.etag != "" {
		q.Header.Set("If-None-Match", st.etag)
	}
	s.mu.Unlock()
	c := &http.Client{}
	if s.HTTP != nil {
		c = s.HTTP()
	}
	cc := *c
	cc.CheckRedirect = func(q *http.Request, via []*http.Request) error {
		if q.URL.Scheme != "https" || len(via) > 5 {
			return errors.New("it leads to an address without https://")
		}
		return nil
	}
	r, err := cc.Do(q)
	if err != nil {
		return false, fmt.Errorf("it can't be reached: %w", err)
	}
	defer r.Body.Close()
	if r.StatusCode == http.StatusNotModified {
		return false, nil
	}
	if r.StatusCode != http.StatusOK {
		return false, fmt.Errorf("the server answers %s", r.Status)
	}
	f, got, h, err := s.bring(x.ID, r.Body)
	if err != nil {
		return false, err
	}
	return s.keep(x.ID, f, h, got, r.Header.Get("ETag"))
}

// Keep fetches the sources soon after the start, and then once a day. While a source has
// never been fetched, it's tried again every half hour.
func (s *Store) Keep(ctx context.Context) {
	wait := 2 * time.Minute
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		s.Refresh(ctx, "")
		wait = 24 * time.Hour
		for _, x := range s.Sources() {
			if !x.Off && !x.Here {
				wait = 30 * time.Minute
			}
		}
	}
}
