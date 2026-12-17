// Package theme keeps how the pages look for each person. A theme is a list of values and
// nothing else, so one that comes from a stranger can do no harm.
package theme

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
)

// Theme is one look.
type Theme struct {
	Name    string            `toml:"name" json:"name"`
	Dark    bool              `toml:"dark" json:"dark"`
	Colours map[string]string `toml:"colours" json:"colours"`               // such as "card": "#ffffff"
	Round   int               `toml:"round" json:"round"`                   // corners, in pixels
	Space   int               `toml:"space" json:"space"`                   // in percent
	Text    int               `toml:"text" json:"text"`                     // size, in pixels
	Width   int               `toml:"width" json:"width"`                   // of the page in pixels. 0 for the whole window
	Glass   int               `toml:"glass,omitempty" json:"glass"`         // how far surfaces are see-through, in percent of what is possible
	Bars    string            `toml:"bars,omitempty" json:"bars,omitempty"` // bars of use: "" by how full they are, or "grey"
}

var tongue = regexp.MustCompile(`^([a-z]{2,3}(-[A-Za-z]{2,4})?)?$`)

// Choice is what somebody uses.
type Choice struct {
	Mode  string  `toml:"mode" json:"mode"`   // "light", "dark", or "auto" to follow the device
	Light string  `toml:"light" json:"light"` // the name of the theme
	Dark  string  `toml:"dark" json:"dark"`
	Own   []Theme `toml:"own,omitempty" json:"own"` // themes that they have made or brought
	// How things are written. "" is as the browser does it.
	Dates    string `toml:"dates,omitempty" json:"dates,omitempty"`       // "iso", "dots", "day" or "month", by what comes first
	Clock    string `toml:"clock,omitempty" json:"clock,omitempty"`       // "24" or "12"
	Numbers  string `toml:"numbers,omitempty" json:"numbers,omitempty"`   // "point", "comma" or "space"
	Degrees  string `toml:"degrees,omitempty" json:"degrees,omitempty"`   // "f" for Fahrenheit
	Language string `toml:"language,omitempty" json:"language,omitempty"` // such as "de". The pages know which there are, and show English otherwise
	Start    string `toml:"start,omitempty" json:"start,omitempty"`       // the first page, such as "main"
	// What is read stays the same in every theme.
	Size    string `toml:"size,omitempty" json:"size,omitempty"`                       // of text: "small" or "large", on top of the theme's
	Units   string `toml:"units,omitempty" json:"units,omitempty"`                     // "1024" for TiB and so on
	Gauge   string `toml:"gauge,omitempty" json:"gauge,omitempty"`                     // a bar of use has its number before it, "after" it, or "none"
	Devices string `toml:"devices,omitempty" json:"devices,omitempty"`                 // "system" for names such as disk1
	WWN     bool   `toml:"wwn,omitempty" json:"wwn,omitempty"`                         // drives are shown with their worldwide name
	Alone   bool   `toml:"no_totals,omitempty" json:"no_totals,omitempty"`             // Main has no lines with totals
	Full    bool   `toml:"top_full,omitempty" json:"top_full,omitempty"`               // how full storage is, at the top of each page
	Says    bool   `toml:"top_description,omitempty" json:"top_description,omitempty"` // and what the server is called
	Users   string `toml:"users_in,omitempty" json:"users_in,omitempty"`               // "settings" has the page Users there, and not at the top
	// Holidays are themes by the date, instead of Light and Dark.
	Holidays Holidays `toml:"holidays,omitempty" json:"holidays"`
	// Common is what applies to whoever has chosen nothing of it. It's the same for all.
	Common Common `toml:"-" json:"everybody"`
}

// Common is chosen once for the server: for the page to sign in, new people, and all who
// don't choose their own.
type Common struct {
	Language string `toml:"language,omitempty" json:"language,omitempty"`
	Dates    string `toml:"dates,omitempty" json:"dates,omitempty"`
	Clock    string `toml:"clock,omitempty" json:"clock,omitempty"`
}

var (
	dates  = []string{"", "iso", "dots", "day", "month"}
	clocks = []string{"", "24", "12"}
)

func (c Common) valid() error {
	if !slices.Contains(dates, c.Dates) || !slices.Contains(clocks, c.Clock) {
		return errors.New("dates or times can't be written like that")
	}
	if !tongue.MatchString(c.Language) {
		return fmt.Errorf("%q isn't a language", c.Language)
	}
	return nil
}

// Names of the colours.
var Names = []string{"page", "card", "sunk", "line", "ink", "soft", "bar", "bar-ink", "bar-soft", "bar-accent", "link", "accent", "accent-ink", "accent-wash", "good", "warn", "bad", "good-wash", "warn-wash", "bad-wash"}

// Pairs are text and what is behind it.
var Pairs = [][2]string{{"ink", "page"}, {"ink", "card"}, {"ink", "sunk"}, {"soft", "page"}, {"soft", "card"}, {"bar-ink", "bar"}, {"bar-soft", "bar"}, {"link", "page"}, {"link", "card"}, {"link", "sunk"}, {"accent", "page"}, {"accent", "card"}, {"good", "page"}, {"warn", "page"}, {"bad", "page"}, {"good", "sunk"}, {"accent-ink", "accent"}, {"ink", "accent-wash"}, {"good", "card"}, {"warn", "card"}, {"bad", "card"}, {"good", "good-wash"}, {"warn", "warn-wash"}, {"bad", "bad-wash"}, {"ink", "good-wash"}, {"ink", "warn-wash"}, {"ink", "bad-wash"}}

var colour = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// Contrast is between 1 and 21, as the rules for readable pages (WCAG) define it.
func Contrast(a, b string) float64 {
	light := func(c string) float64 {
		n, _ := strconv.ParseUint(strings.TrimPrefix(c, "#"), 16, 32)
		f := func(x uint64) float64 {
			v := float64(x&255) / 255
			if v <= 0.04045 {
				return v / 12.92
			}
			return math.Pow((v+0.055)/1.055, 2.4)
		}
		return 0.2126*f(n>>16) + 0.7152*f(n>>8) + 0.0722*f(n)
	}
	x, y := light(a), light(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

// mix is the colour a with this share of b over it.
func mix(a, b string, share float64) string {
	x, _ := strconv.ParseUint(strings.TrimPrefix(a, "#"), 16, 32)
	y, _ := strconv.ParseUint(strings.TrimPrefix(b, "#"), 16, 32)
	out := "#"
	for _, s := range []int{16, 8, 0} {
		out += fmt.Sprintf("%02x", int(math.Round(float64(x>>s&255)*(1-share)+float64(y>>s&255)*share)))
	}
	return out
}

// Behind are the colours that a surface can have: with glass, what is behind it shines
// through. The shares are those of the style sheet (web/ui/src/style.css, "glass").
func (t Theme) Behind(name string) []string {
	c, g := t.Colours, float64(t.Glass)/100
	if g == 0 {
		return []string{c[name]}
	}
	shine := .16 * g // light text on dark leaves more room
	if t.Dark {
		shine = .28 * g
	}
	glow := []string{c["page"], mix(c["page"], c["accent"], shine), mix(c["page"], c["link"], shine)}
	switch name {
	case "page":
		return glow
	case "card", "sunk":
		for i, x := range glow {
			glow[i] = mix(c[name], x, .5*g)
		}
		for _, x := range glow { // the light on its upper edge
			glow = append(glow, mix(x, "#ffffff", .06*g))
		}
		return glow
	case "bar":
		return []string{c["bar"], mix(c["bar"], c["page"], .16*g), mix(c["bar"], c["ink"], .16*g)}
	}
	return []string{c[name]}
}

// Poor names the pairs that are hard to read.
func (t Theme) Poor(least float64) (out []string) {
	for _, p := range Pairs {
		c := 21.0
		for _, b := range t.Behind(p[1]) {
			c = min(c, Contrast(t.Colours[p[0]], b))
		}
		if c < least {
			out = append(out, fmt.Sprintf("%s on %s: %.1f", p[0], p[1], c))
		}
	}
	return out
}

// Valid checks a theme, wherever it comes from. Only plain values get through.
func (t Theme) Valid() error {
	if n := utf8.RuneCountInString(t.Name); n < 1 || n > 40 || strings.TrimSpace(t.Name) != t.Name || !utf8.ValidString(t.Name) || strings.ContainsFunc(t.Name, func(r rune) bool { return r < 32 || r == 127 }) {
		return errors.New("a theme needs a name of at most 40 letters")
	}
	if len(t.Colours) != len(Names) {
		return fmt.Errorf("a theme has exactly these colours: %s", strings.Join(Names, ", "))
	}
	for _, n := range Names {
		if !colour.MatchString(t.Colours[n]) {
			return fmt.Errorf("the colour %q has to look like #1c7a43", n)
		}
	}
	if t.Round < 0 || t.Round > 20 || t.Space < 50 || t.Space > 150 || t.Text < 12 || t.Text > 22 || t.Width != 0 && (t.Width < 800 || t.Width > 4000) || t.Glass < 0 || t.Glass > 100 {
		return errors.New("a size in the theme is out of range")
	}
	if t.Bars != "" && t.Bars != "grey" {
		return errors.New("bars of use are grey, or have a colour by how full they are")
	}
	return nil
}

func (c Choice) valid(built []string) error {
	if c.Mode != "auto" && c.Mode != "light" && c.Mode != "dark" {
		return errors.New("choose auto, light or dark")
	}
	for _, x := range [][]string{append([]string{c.Dates}, dates...), append([]string{c.Clock}, clocks...), {c.Size, "", "small", "large"}, {c.Units, "", "1024"}, {c.Gauge, "", "after", "none"}, {c.Devices, "", "system"}, {c.Users, "", "settings"}, {c.Numbers, "", "point", "comma", "space"}, {c.Degrees, "", "f"}, {c.Start, "", "main", "shares", "docker", "vms"}} {
		if !slices.Contains(x[1:], x[0]) {
			return fmt.Errorf("%q isn't one of the choices", x[0])
		}
	}
	if !tongue.MatchString(c.Language) {
		return fmt.Errorf("%q isn't a language", c.Language)
	}
	if err := c.Holidays.valid(); err != nil {
		return err
	}
	if len(c.Own) > 20 {
		return errors.New("there can be at most 20 themes of your own")
	}
	names := slices.Clone(built)
	for _, t := range c.Own {
		if err := t.Valid(); err != nil {
			return err
		}
		if slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, t.Name) }) {
			return fmt.Errorf("there is already a theme with the name %s", t.Name)
		}
		names = append(names, t.Name)
	}
	if !slices.Contains(names, c.Light) || !slices.Contains(names, c.Dark) {
		return errors.New("there is no such theme")
	}
	return nil
}

// Built are the names of those that come with the pages. They are in web/ui/src/themes.json.
var Built = []string{"ArkNAS light", "ArkNAS dark", "High contrast light", "High contrast dark", "Black", "Compact light", "Compact dark", "Ocean light", "Ocean dark", "Forest light", "Forest dark", "Slate light", "Slate dark", "Sand light", "Sand dark", "Violet light", "Violet dark", "Rose light", "Rose dark", "Night", "Paper"}

// Usual is for those who have chosen nothing.
var Usual = Choice{Mode: "auto", Light: "ArkNAS light", Dark: "ArkNAS dark", Own: []Theme{}}

// Book remembers everybody's choice.
type Book struct {
	File    string
	Built   []string // names of those that come with the pages
	Persist func() error

	mu    sync.Mutex
	s     shelf
	fault error
}

type shelf struct {
	Common  Common            `toml:"everybody,omitempty"`
	Default *Choice           `toml:"default,omitempty"` // for the page to sign in, and for those who have chosen nothing
	People  map[string]Choice `toml:"people,omitempty"`
}

// Load reads them. If that fails, everybody gets the usual look, and nothing is overwritten.
func (b *Book) Load() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	var s shelf
	if _, err := toml.DecodeFile(b.File, &s); err != nil && !os.IsNotExist(err) {
		b.fault = fmt.Errorf("the themes can't be read: %w", err)
		return b.fault
	}
	b.s, b.fault = s, nil
	return nil
}

// Of is somebody's choice. Without a name, it's the one for everybody.
func (b *Book) Of(name string) Choice {
	b.mu.Lock()
	defer b.mu.Unlock()
	c, ok := b.s.People[name]
	if name == "" || !ok {
		c = Usual
		if b.s.Default != nil {
			c = *b.s.Default
		}
	}
	if c.valid(b.Built) != nil { // a newer version may have other ones
		c = Usual
	}
	if c.Common = b.s.Common; c.Common.valid() != nil {
		c.Common = Common{}
	}
	if c.Own == nil {
		c.Own = []Theme{}
	}
	return c
}

// Set keeps somebody's choice. Without a name, it's for everybody who has chosen nothing.
func (b *Book) Set(name string, c Choice) error {
	if err := c.valid(b.Built); err != nil {
		return err
	}
	c.Common = Common{}
	return b.change(func(s *shelf) {
		if name != "" {
			s.People[name] = c
			return
		}
		// What there is only once for all is kept there.
		for from, to := range map[*string]*string{&c.Language: &s.Common.Language, &c.Dates: &s.Common.Dates, &c.Clock: &s.Common.Clock} {
			if *from != "" {
				*to, *from = *from, ""
			}
		}
		s.Default = &c
	})
}

// SetCommon keeps what is chosen for the whole server.
func (b *Book) SetCommon(c Common) error {
	if err := c.valid(); err != nil {
		return err
	}
	return b.change(func(s *shelf) { s.Common = c })
}

func (b *Book) change(do func(*shelf)) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.fault != nil {
		return b.fault
	}
	s := shelf{Common: b.s.Common, Default: b.s.Default, People: maps.Clone(b.s.People)}
	if s.People == nil {
		s.People = map[string]Choice{}
	}
	do(&s)
	t, err := toml.Marshal(s)
	if err != nil {
		return err
	}
	old, had := os.ReadFile(b.File)
	put := func(t []byte) error {
		if err := os.WriteFile(b.File+".new", t, 0o600); err != nil {
			return err
		}
		return os.Rename(b.File+".new", b.File)
	}
	if err = put(t); err == nil {
		err = b.Persist()
	}
	if err != nil {
		if had == nil {
			return errors.Join(err, put(old))
		}
		return errors.Join(err, os.Remove(b.File))
	}
	b.s = s
	return nil
}
