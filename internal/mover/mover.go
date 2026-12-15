// Package mover moves files of a share between a pool and the array, while programs use
// them. A file is never half there, and it's never gone: at every moment, also after a
// power cut, at least one complete copy has its usual name.
//
// For each group of files:
//
//  1. Take a lease on the file. That works only if nobody has it open, and from then on the
//     kernel holds back whoever opens it until we let go.
//  2. Copy it into a file without a name, which vanishes by itself after a crash.
//  3. Flush the target. Note what comes next in a journal on the source.
//  4. Give the copy its name. This never replaces another file. Flush the target again.
//  5. Rename the original to a hidden name. From now on everyone finds the copy.
//  6. Wait a moment for those who had found the original just before, and then delete it.
//
// Whoever opens a file in steps 1 to 4 gets the original, and that file stays this time.
package mover

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Care says when files are moved, and which.
type Care struct {
	Every       string `toml:"every" json:"every"`                             // "hour", "day", "week", "month" or "never"
	Weekday     string `toml:"weekday" json:"weekday"`                         // for "week"
	Day         int    `toml:"day,omitempty" json:"day,omitempty"`             // for "month": 1 to 31, in shorter months the last day
	At          string `toml:"at" json:"at"`                                   // such as 03:40. For "hour" only the minutes count
	OnlyAbove   int    `toml:"only_above_percent" json:"only_above_percent"`   // a pool that is less full is left alone
	OlderThan   int    `toml:"older_than_days" json:"older_than_days"`         // younger files stay
	DuringCheck bool   `toml:"during_parity_check" json:"during_parity_check"` // otherwise it waits for the end of the check
	Compare     bool   `toml:"compare" json:"compare"`                         // read both again before the original is deleted
}

// Usual moves files every night.
var Usual = Care{Every: "day", Weekday: "sunday", At: "03:40"}

func (c Care) Valid() error {
	if _, err := time.Parse("15:04", c.At); err != nil {
		return fmt.Errorf("mover: %q isn't a time such as 03:40", c.At)
	}
	if _, ok := weekday(c.Weekday); !ok {
		return fmt.Errorf("mover: %q isn't a weekday", c.Weekday)
	}
	switch c.Every {
	case "hour", "day", "week", "never":
	case "month":
		if c.Day < 1 || c.Day > 31 {
			return errors.New("mover: the day is 1 to 31")
		}
	default:
		return fmt.Errorf("mover: %q isn't a choice: hour, day, week, month or never", c.Every)
	}
	if c.OnlyAbove < 0 || c.OnlyAbove > 99 || c.OlderThan < 0 || c.OlderThan > 3650 {
		return errors.New("mover: the fill level is 0 to 99 percent, and the age is 0 to 3650 days")
	}
	return nil
}

func weekday(s string) (time.Weekday, bool) {
	for d := time.Sunday; d <= time.Saturday; d++ {
		if strings.EqualFold(s, d.String()) {
			return d, true
		}
	}
	return 0, false
}

// last returns when a run should have begun most recently.
func (c Care) last(now time.Time) time.Time {
	at, err := time.Parse("15:04", c.At)
	if err != nil || c.Every == "never" {
		return time.Time{}
	}
	if c.Every == "hour" {
		t := time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), at.Minute(), 0, 0, now.Location())
		if t.After(now) {
			t = t.Add(-time.Hour)
		}
		return t
	}
	t := time.Date(now.Year(), now.Month(), now.Day(), at.Hour(), at.Minute(), 0, 0, now.Location())
	for t.After(now) || !c.on(t) {
		t = t.AddDate(0, 0, -1)
	}
	return t
}

// on says whether it's a day for it.
func (c Care) on(t time.Time) bool {
	switch c.Every {
	case "week":
		d, _ := weekday(c.Weekday)
		return t.Weekday() == d
	case "month":
		return t.Day() == min(c.Day, time.Date(t.Year(), t.Month()+1, 0, 12, 0, 0, 0, t.Location()).Day())
	}
	return true
}

// Next returns when the next run by plan begins, or nothing if there is none.
func (c Care) Next(now time.Time) time.Time {
	at, err := time.Parse("15:04", c.At)
	if err != nil || c.Every == "never" || c.Valid() != nil {
		return time.Time{}
	}
	if c.Every == "hour" {
		t := c.last(now)
		for !t.After(now) {
			t = t.Add(time.Hour)
		}
		return t
	}
	for i := 0; ; i++ {
		if t := time.Date(now.Year(), now.Month(), now.Day()+i, at.Hour(), at.Minute(), 0, 0, now.Location()); t.After(now) && c.on(t) {
			return t
		}
	}
}

// Place is a pool or an array disk.
type Place struct {
	Name string `json:"name"` // such as cache or disk1
	Dir  string `json:"dir"`
}

// Route says where one share's files have to go.
type Route struct {
	Share  string
	From   []Place
	Into   []Place // where they may go
	Others []Place // every other place that could have a file with the same name
	// To picks the place for a file or folder that takes so much room. The path begins with the share's name.
	To func(path string, size int64) (Place, error)
	// Whole removes the uppermost folder as well when nothing is left in it.
	Whole bool
}

// Stayed is a file that wasn't moved.
type Stayed struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

// Run is one run of the mover.
type Run struct {
	By      string    `json:"by"`
	What    string    `json:"what,omitempty"`  // "plan" or "disks" if files go between disks of the array, and not by a share's direction
	Total   int64     `json:"total,omitempty"` // bytes, if that's known
	Began   time.Time `json:"began"`
	Ended   time.Time `json:"ended,omitzero"`
	State   string    `json:"state"` // "moving", "waiting", "finished", "stopped" or "failed"
	Why     string    `json:"why,omitempty"`
	File    string    `json:"file,omitempty"` // the one that is being copied
	Files   int       `json:"files"`          // that were moved
	Bytes   int64     `json:"bytes"`
	Left    int       `json:"stayed"` // how many files weren't moved
	Reasons []Stayed  `json:"stayed_files"`
	Moved   []string  `json:"moved_files,omitempty"` // the first of them
}

// Runs are kept until the computer is started again: so many, each with so many names.
const runs, named = 10, 500

// Secret begins every name that only the mover uses.
const Secret = ".arknas-"

// most is how many files that stayed are listed.
const most = 200

// Why a file stays.
const (
	inUse   = "a program has it open"
	changed = "it was changed while it was being copied"
)
