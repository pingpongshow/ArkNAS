package home

import (
	"errors"
	"regexp"
	"slices"
)

// Look is how the page looks for everybody. Without one, it follows the theme that each
// person or device has here.
type Look struct {
	On     bool   `toml:"on" json:"on"`
	Dark   bool   `toml:"dark" json:"dark"`                       // light text on a dark background
	Back   string `toml:"back" json:"back"`                       // what is behind everything: "colour", "gradient" or "picture"
	One    string `toml:"one" json:"one"`                         // its colour, such as "#101418". With a picture, the one until that is there
	Two    string `toml:"two,omitempty" json:"two,omitempty"`     // where the gradient ends
	Angle  int    `toml:"angle,omitempty" json:"angle,omitempty"` // of the gradient, in degrees
	Dim    int    `toml:"dim,omitempty" json:"dim,omitempty"`     // how far the picture is darkened, or lightened, in percent
	Blur   int    `toml:"blur,omitempty" json:"blur,omitempty"`   // and blurred, in pixels
	Accent string `toml:"accent" json:"accent"`
	Tiles  string `toml:"tiles" json:"tiles"`                       // what is behind each icon: "card", "glass" or "none"
	Round  int    `toml:"round" json:"round"`                       // its corners, in pixels
	Size   string `toml:"size,omitempty" json:"size,omitempty"`     // of the icons: "small", "" or "large"
	Clock  string `toml:"clock,omitempty" json:"clock,omitempty"`   // "large" in the middle, "none", or "" in the corner
	Middle bool   `toml:"middle,omitempty" json:"middle,omitempty"` // icons are in the middle of the page
	Name   string `toml:"name,omitempty" json:"name,omitempty"`     // the ready-made one that it began with
}

var colour = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// Only plain values get through, because the page is for everybody.
func (l Look) valid() error {
	if l == (Look{}) {
		return nil
	}
	if !colour.MatchString(l.One) || !colour.MatchString(l.Accent) || l.Two != "" && !colour.MatchString(l.Two) || l.Back == "gradient" && l.Two == "" {
		return errors.New("a colour of the home page has to look like #1c7a43")
	}
	if !slices.Contains([]string{"colour", "gradient", "picture"}, l.Back) || !slices.Contains([]string{"card", "glass", "none"}, l.Tiles) ||
		!slices.Contains([]string{"", "small", "large"}, l.Size) || !slices.Contains([]string{"", "large", "none"}, l.Clock) {
		return errors.New("the home page can't look like that")
	}
	if l.Angle < 0 || l.Angle > 360 || l.Dim < 0 || l.Dim > 90 || l.Blur < 0 || l.Blur > 40 || l.Round < 0 || l.Round > 48 {
		return errors.New("a number for the look of the home page is too large or too small")
	}
	return line(l.Name, "the name of a look", 40)
}
