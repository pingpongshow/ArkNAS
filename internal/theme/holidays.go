package theme

import (
	"errors"
	"slices"
	"time"
)

// Holidays are themes that change with the date, if they're on. As holidays.ts in the pages,
// which choose them by the date of the browser.
type Holidays struct {
	On      bool     `toml:"on,omitempty" json:"on"`
	Seasons bool     `toml:"seasons,omitempty" json:"seasons"` // between the holidays
	South   bool     `toml:"south,omitempty" json:"south"`     // the seasons of the southern half of the earth
	Off     []string `toml:"off,omitempty" json:"off,omitempty"`         // holidays and seasons that are left out
	// Bare has no faint shapes of the holiday behind the pages. Those are drawn in the accent
	// over the page, with PatternShare of it (patterns.ts).
	Bare bool `toml:"no_backgrounds,omitempty" json:"no_backgrounds"`
}

// PatternShare is how much of the accent is in the shapes behind the page, in light and dark themes.
var PatternShare = [2]float64{.07, .1}

// Days are the holidays and seasons, by what holidays.ts calls them. A holiday comes before a season.
var Days = []string{"newyear", "valentine", "stpatrick", "easter", "halloween", "thanksgiving", "winterholidays", "spring", "summer", "autumn", "winter"}

func (h Holidays) valid() error {
	if len(h.Off) > len(Days) {
		return errors.New("there aren't so many holidays")
	}
	for i, d := range h.Off {
		if !slices.Contains(Days, d) || slices.Contains(h.Off[:i], d) {
			return errors.New("there is no such holiday")
		}
	}
	return nil
}

func date(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// Easter is Easter Sunday of a year, in the calendar of today.
func Easter(y int) time.Time {
	a, b, c := y%19, y/100, y%100
	d, e := b/4, b%4
	f := (b + 8) / 25
	g := (b - f + 1) / 3
	h := (19*a + b - d - g + 15) % 30
	i, k := c/4, c%4
	l := (32 + 2*e + 2*i - h - k) % 7
	m := (a + 11*h + 22*l) / 451
	return date(y, time.Month((h+l-7*m+114)/31), (h+l-7*m+114)%31+1)
}

// Thanksgiving is that of the United States: the fourth Thursday of November.
func Thanksgiving(y int) time.Time {
	first := date(y, time.November, 1)
	return first.AddDate(0, 0, (int(time.Thursday)-int(first.Weekday())+7)%7+21)
}

// window is when a holiday or season of the year y is, both days included.
func window(id string, y int) (from, to time.Time) {
	switch id {
	case "newyear":
		return date(y, time.December, 31), date(y+1, time.January, 2)
	case "valentine":
		return date(y, time.February, 12), date(y, time.February, 14)
	case "stpatrick":
		return date(y, time.March, 15), date(y, time.March, 17)
	case "easter":
		e := Easter(y)
		return e.AddDate(0, 0, -2), e.AddDate(0, 0, 1)
	case "halloween":
		return date(y, time.October, 24), date(y, time.October, 31)
	case "thanksgiving":
		t := Thanksgiving(y)
		return t.AddDate(0, 0, -3), t.AddDate(0, 0, 3)
	case "winterholidays":
		return date(y, time.December, 15), date(y, time.December, 30)
	}
	return
}

// Today is the holiday or season of a day, or "" when it's the person's own themes.
func Today(day time.Time, h Holidays) string {
	if !h.On {
		return ""
	}
	d := date(day.Year(), day.Month(), day.Day())
	for _, id := range Days[:7] {
		if slices.Contains(h.Off, id) {
			continue
		}
		for _, y := range []int{d.Year() - 1, d.Year()} {
			if from, to := window(id, y); !d.Before(from) && !d.After(to) {
				return id
			}
		}
	}
	if !h.Seasons {
		return ""
	}
	m := int(d.Month())
	if h.South {
		m = (m+5)%12 + 1
	}
	s := Days[7+(m+9)%12/3] // March is spring
	if slices.Contains(h.Off, s) {
		return ""
	}
	return s
}
