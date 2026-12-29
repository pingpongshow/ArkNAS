// Package home is the page with everything that runs on the server for the people who live
// with it: the containers' own pages. It has a port of its own. Whoever looks after the
// server sees all containers there, and decides what the others see.
package home

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/docker"
	"arrayinspect/internal/theme"
)

// Settings are what the administrator chooses.
type Settings struct {
	On     bool     `toml:"on" json:"on"`
	Port   int      `toml:"port" json:"port"`
	Title  string   `toml:"title,omitempty" json:"title,omitempty"`     // instead of the server's name
	SignIn bool     `toml:"sign_in,omitempty" json:"sign_in,omitempty"` // only for people with an account
	Groups []string `toml:"groups,omitempty" json:"groups"`             // in their order on the page
	Look   Look     `toml:"look,omitzero" json:"look,omitzero"`
	Apps   []Card   `toml:"app,omitempty" json:"apps"` // in their order, also across groups. Containers that aren't in it come after those that are
	// Widgets are boxes above the programs, such as the storage or the weather, in their order.
	Widgets []Widget `toml:"widget,omitempty" json:"widgets"`
	// Where the programs are on each page. Without a place they're below the widgets.
	AppsAt       *Spot `toml:"apps_at,omitempty" json:"apps_at,omitempty"`
	AppsAtPublic *Spot `toml:"apps_at_everyone,omitempty" json:"apps_at_everyone,omitempty"`
	// ThemeOf is the person whose theme the page has, also for visitors, if it has no look of its
	// own. Otherwise everybody sees it in their own theme.
	ThemeOf string `toml:"theme_of,omitempty" json:"theme_of,omitempty"`
}

// Card is what was decided about one container.
type Card struct {
	Name   string `toml:"name" json:"name"` // the container's
	Hidden bool   `toml:"hidden,omitempty" json:"hidden,omitempty"`
	Title  string `toml:"title,omitempty" json:"title,omitempty"`
	Group  string `toml:"group,omitempty" json:"group,omitempty"`
	Page   string `toml:"page,omitempty" json:"page,omitempty"` // its address, if the container doesn't say one
}

// Usual are the settings before somebody changes them.
var Usual = Settings{On: true, Port: 8800}

func line(s, what string, most int) error {
	if utf8.RuneCountInString(s) > most || strings.TrimSpace(s) != s || !utf8.ValidString(s) || strings.ContainsFunc(s, unicode.IsControl) {
		return fmt.Errorf("%s has at most %d letters", what, most)
	}
	return nil
}

func (s Settings) valid() error {
	if s.Port < 1024 || s.Port > 65535 {
		return errors.New("the port is a number from 1024 to 65535")
	}
	if err := line(s.Title, "the title", 60); err != nil {
		return err
	}
	if err := errors.Join(s.Look.valid(), line(s.ThemeOf, "the name of a person", 100), s.AppsAt.valid(), s.AppsAtPublic.valid()); err != nil {
		return err
	}
	if err := validWidgets(s.Widgets); err != nil {
		return err
	}
	if len(s.Apps) > 1000 || len(s.Groups) > 100 {
		return errors.New("that's too many")
	}
	for i, g := range s.Groups {
		if err := line(g, "the name of a group", 40); err != nil {
			return err
		}
		if g == "" || slices.Contains(s.Groups[:i], g) {
			return errors.New("each group needs a name of its own")
		}
	}
	seen := map[string]bool{}
	for _, c := range s.Apps {
		if c.Name == "" || seen[c.Name] {
			return errors.New("each container can be in it once")
		}
		seen[c.Name] = true
		if err := errors.Join(line(c.Name, "a container's name", 200), line(c.Title, "a title", 60), line(c.Group, "the name of a group", 40), line(c.Page, "an address", 500)); err != nil {
			return err
		}
		if c.Page != "" && !strings.HasPrefix(c.Page, "http://") && !strings.HasPrefix(c.Page, "https://") {
			return errors.New("the address of a page begins with http:// or https://")
		}
	}
	return nil
}

// Shown is a container on the page.
type Shown struct {
	Name    string `json:"name"`
	Title   string `json:"title"`
	Comment string `json:"comment,omitempty"`
	Group   string `json:"group,omitempty"`
	Page    string `json:"page,omitempty"`
	Icon    bool   `json:"icon"`
	Hidden  bool   `json:"hidden,omitempty"` // others don't see it. Only the administrator learns that
}

// View is the page.
type View struct {
	Title string  `json:"title"`
	Apps  []Shown `json:"apps"`
	Look  *Look   `json:"look,omitempty"`
	// Picture changes with the one that is behind everything. Empty if there is none.
	Picture string `json:"picture,omitempty"`
	// Theme is the one that the page follows. It has only what is needed for the colours.
	Theme *theme.Choice `json:"theme,omitempty"`
}

// List makes the page from the containers that there are now. Only those that run are on it.
// With all, it's the administrator's. The others see only those with a page of their own,
// because they couldn't do anything with a database.
func (s Settings) List(apps []docker.Seen, host string, all bool) []Shown {
	cards := map[string]Card{}
	for _, c := range s.Apps {
		cards[c.Name] = c
	}
	out := []Shown{}
	for _, a := range apps {
		if a.State != "running" {
			continue
		}
		c := cards[a.Name]
		x := Shown{Name: a.Name, Title: cmp.Or(c.Title, a.Name), Comment: a.Comment, Group: c.Group, Page: a.Page, Icon: a.Icon, Hidden: c.Hidden}
		if c.Page != "" {
			w := docker.App{Web: c.Page, Network: a.Network}
			for _, p := range a.Ports {
				w.Ports = append(w.Ports, docker.Port{Outside: p.Outside, Inside: p.Inside, Protocol: p.Protocol})
			}
			x.Page = w.Page(host, "")
		}
		if !all && (x.Hidden || x.Page == "") {
			continue
		}
		out = append(out, x)
	}
	place := func(i int) int { // what has no place comes last
		if i < 0 {
			return 1 << 20
		}
		return i
	}
	slices.SortFunc(out, func(a, b Shown) int {
		at := func(x Shown) int {
			return place(slices.IndexFunc(s.Apps, func(c Card) bool { return c.Name == x.Name }))
		}
		return cmp.Or(cmp.Compare(place(slices.Index(s.Groups, a.Group)), place(slices.Index(s.Groups, b.Group))), cmp.Compare(at(a), at(b)), cmp.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)), cmp.Compare(a.Name, b.Name))
	})
	return out
}

// Book keeps the settings.
type Book struct {
	File    string
	Keys    string // the keys and passwords of widgets, which are never shown again
	Persist func() error

	mu    sync.Mutex
	s     Settings
	keys  map[string]string // by widget
	fault error
}

type keyFile struct {
	Keys map[string]string `toml:"keys"`
}

// Secret is the key or password of a widget.
func (b *Book) Secret(id string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.keys[id]
}

// Load reads them. If that fails, there is no page, or something that was hidden could show.
func (b *Book) Load() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := Usual
	_, err := toml.DecodeFile(b.File, &s)
	if os.IsNotExist(err) {
		err = nil
	} else if err == nil {
		err = s.valid()
	}
	var k keyFile
	if b.Keys != "" {
		if _, e := toml.DecodeFile(b.Keys, &k); e != nil && !os.IsNotExist(e) && err == nil {
			err = e
		}
	}
	b.keys = k.Keys
	if b.s, b.fault = s, nil; err != nil {
		b.s, b.fault = Settings{Port: Usual.Port}, fmt.Errorf("the settings of the home page can't be read: %w", err)
	}
	return b.fault
}

// Settings are the present ones.
func (b *Book) Settings() Settings {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.s
	s.Apps, s.Groups, s.Widgets = append([]Card{}, s.Apps...), append([]string{}, s.Groups...), append([]Widget{}, s.Widgets...)
	for i, w := range s.Widgets {
		s.Widgets[i].Keep = b.keys[w.ID] != ""
	}
	return s
}

// Set changes them. taken are ports that the server needs for its own pages.
func (b *Book) Set(s Settings, taken ...int) error {
	s.Groups, s.Widgets = slices.Clone(s.Groups), slices.Clone(s.Widgets)
	for _, c := range s.Apps {
		if c.Group != "" && !slices.Contains(s.Groups, c.Group) {
			s.Groups = append(s.Groups, c.Group)
		}
	}
	if err := s.valid(); err != nil {
		return err
	}
	if slices.Contains(taken, s.Port) {
		return fmt.Errorf("the port %d is used by the server's own pages", s.Port)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	keys := map[string]string{}
	for i, w := range s.Widgets {
		s.Widgets[i].Secret, s.Widgets[i].Keep = "", false
		if _, asks := Services[w.Kind]; !asks {
			continue
		}
		if k := cmp.Or(w.Secret, b.keys[w.ID]); k != "" {
			if len(k) > 500 || strings.ContainsFunc(k, unicode.IsControl) {
				return errors.New("that key or password can't be right")
			}
			keys[w.ID] = k
		}
	}
	t, err := toml.Marshal(s)
	if err != nil {
		return err
	}
	old, had := os.ReadFile(b.File)
	put := func(t []byte) error {
		if err := os.MkdirAll(filepath.Dir(b.File), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(b.File+".new", t, 0o600); err != nil {
			return err
		}
		return os.Rename(b.File+".new", b.File)
	}
	if err := put(t); err != nil {
		return err
	}
	if b.Keys != "" && !maps.Equal(keys, b.keys) {
		k, _ := toml.Marshal(keyFile{keys})
		if err := os.WriteFile(b.Keys+".new", k, 0o600); err != nil {
			return err
		}
		if err := os.Rename(b.Keys+".new", b.Keys); err != nil {
			return err
		}
	}
	if err := b.Persist(); err != nil {
		if had == nil {
			put(old)
		} else {
			os.Remove(b.File)
		}
		return err
	}
	b.s, b.keys, b.fault = s, keys, nil
	return nil
}
