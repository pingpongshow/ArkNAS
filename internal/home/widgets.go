package home

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// Kinds are the widgets there are, in the order they're offered.
var Kinds = []string{"status", "storage", "load", "network", "apps", "notices", "backups", "drives", "clock", "search", "bookmarks", "pihole", "media", "downloads"}

// Services are the programs that the media and downloads widgets can ask.
var Services = map[string][]string{"media": {"jellyfin", "plex"}, "downloads": {"qbittorrent", "transmission", "sabnzbd"}}

// Spot is a place on the page: columns from the left, rows from the top, and the size. The page
// has 12 columns. A box is as high as what is in it, unless its height is fixed; if it grows,
// what is below it moves down.
type Spot struct {
	X int `toml:"x" json:"x"`
	Y int `toml:"y" json:"y"`
	W int `toml:"w" json:"w"`
	H int `toml:"h" json:"h"`
	// Fixed keeps the height. What is longer can be scrolled.
	Fixed bool `toml:"fixed,omitempty" json:"fixed,omitempty"`
}

// Columns is how many the page has.
const Columns = 12

func (s *Spot) valid() error {
	if s != nil && (s.X < 0 || s.Y < 0 || s.Y > 20000 || s.W < 1 || s.H < 1 || s.H > 5000 || s.W > Columns || s.X > Columns-s.W) {
		return errors.New("a place on the home page is outside of it")
	}
	return nil
}

// Widget is one box on the page. Those without a place come in the order of the list, above the
// programs.
type Widget struct {
	ID       string `toml:"id" json:"id"`
	Kind     string `toml:"kind" json:"kind"`
	Admin    bool   `toml:"admin,omitempty" json:"admin,omitempty"`       // on the administrator's page
	Everyone bool   `toml:"everyone,omitempty" json:"everyone,omitempty"` // on the page for everybody
	Wide     bool   `toml:"wide,omitempty" json:"wide,omitempty"`
	// Where it is on the administrator's page, and on the one for everybody.
	At       *Spot `toml:"at,omitempty" json:"at,omitempty"`
	AtPublic *Spot `toml:"at_everyone,omitempty" json:"at_everyone,omitempty"`
	// Details lets the page for everybody show the names in it: of apps, notifications, backups,
	// drives, what plays and what downloads. Otherwise it says only how many. Addresses, people
	// and keys are never shown there.
	Details bool `toml:"details,omitempty" json:"details,omitempty"`

	Public  bool    `toml:"public_address,omitempty" json:"public_address,omitempty"` // network: the public address, on the administrator's page
	Place   string  `toml:"place,omitempty" json:"place,omitempty"`                   // clock: the place of the weather, as people call it
	Lat     float64 `toml:"lat,omitempty" json:"lat,omitempty"`
	Lon     float64 `toml:"lon,omitempty" json:"lon,omitempty"`
	Weather bool    `toml:"weather,omitempty" json:"weather,omitempty"` // asks open-meteo.com
	Engine  string  `toml:"engine,omitempty" json:"engine,omitempty"`   // search: "" for the apps, or an address with %s
	Links   []Link  `toml:"link,omitempty" json:"links,omitempty"`      // bookmarks
	Service string  `toml:"service,omitempty" json:"service,omitempty"` // media and downloads: one of Services
	To      string  `toml:"to,omitempty" json:"to,omitempty"`           // its address, such as http://192.168.1.20:8096
	User    string  `toml:"user,omitempty" json:"user,omitempty"`
	// Secret is only given when it's changed: an API key or password. It's kept elsewhere, and
	// never shown again. Keep says that one is kept.
	Secret string `toml:"-" json:"secret,omitempty"`
	Keep   bool   `toml:"-" json:"kept,omitempty"`
}

// Link is a bookmark.
type Link struct {
	Title string `toml:"title" json:"title"`
	To    string `toml:"to" json:"to"`
}

func web(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil
}

func (w Widget) valid() error {
	if !slices.Contains(Kinds, w.Kind) {
		return fmt.Errorf("%q isn't a widget", w.Kind)
	}
	if w.ID == "" || len(w.ID) > 20 || strings.Trim(w.ID, "abcdefghijklmnopqrstuvwxyz0123456789") != "" {
		return errors.New("a widget needs a number of its own")
	}
	if err := errors.Join(line(w.Place, "the place", 80), line(w.User, "the user", 100), line(w.Engine, "the search address", 300), line(w.To, "the address", 300), w.At.valid(), w.AtPublic.valid()); err != nil {
		return err
	}
	switch w.Kind {
	case "clock":
		if w.Weather && (w.Lat < -90 || w.Lat > 90 || w.Lon < -180 || w.Lon > 180 || w.Lat == 0 && w.Lon == 0) {
			return errors.New("the weather needs the place's latitude and longitude, such as 52.52 and 13.41")
		}
	case "search":
		if w.Engine != "" && (!strings.HasPrefix(w.Engine, "https://") || strings.Count(w.Engine, "%s") != 1 || !web(strings.Replace(w.Engine, "%s", "x", 1))) {
			return errors.New("a search address begins with https:// and has %s where the words go, such as https://duckduckgo.com/?q=%s")
		}
	case "bookmarks":
		if len(w.Links) > 40 {
			return errors.New("at most 40 bookmarks")
		}
		for _, l := range w.Links {
			if err := line(l.Title, "a bookmark's title", 60); err != nil || l.Title == "" {
				return errors.New("each bookmark needs a title of at most 60 letters")
			}
			if !web(l.To) {
				return fmt.Errorf("the address of %s begins with http:// or https://", l.Title)
			}
		}
	case "media", "downloads":
		if !slices.Contains(Services[w.Kind], w.Service) {
			return fmt.Errorf("%q can't be asked", w.Service)
		}
		if !web(w.To) {
			return errors.New("the program's address begins with http:// or https://, such as http://192.168.1.20:8096")
		}
	}
	return nil
}

// Valid says what is wrong with it.
func (w Widget) Valid() error { return w.valid() }

func validWidgets(ws []Widget) error {
	if len(ws) > 40 {
		return errors.New("at most 40 widgets")
	}
	seen := map[string]bool{}
	for _, w := range ws {
		if err := w.valid(); err != nil {
			return err
		}
		if seen[w.ID] {
			return errors.New("each widget needs a number of its own")
		}
		seen[w.ID] = true
	}
	return nil
}

// Shows says whether a widget is on one of the pages.
func (w Widget) Shows(admin bool) bool {
	if admin {
		return w.Admin
	}
	return w.Everyone
}

// Plain is the widget without anything that only the administrator may see: what the page for
// everybody learns of its settings.
func (w Widget) Plain() Widget {
	return Widget{ID: w.ID, Kind: w.Kind, Wide: w.Wide, Everyone: true, AtPublic: w.AtPublic, Place: w.Place, Weather: w.Weather, Engine: w.Engine, Links: w.Links, Service: w.Service}
}
