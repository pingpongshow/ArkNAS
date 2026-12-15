package health

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Level says how bad something is.
type Level string

const (
	Note    Level = "note"    // worth knowing
	Warning Level = "warning" // look into it soon
	Urgent  Level = "urgent"  // data is at risk now
)

// What an alert about a drive is about. There is at most one of each per drive.
const (
	Sectors = "sectors" // places that went bad
	Tests   = "test"    // the drive's own test failed
	Failing = "failing" // the drive says it will fail soon
	Hot     = "hot"
	Cable   = "cable"
	Mute    = "mute" // it stopped answering
	Slow    = "slow" // commands took too long
	Marks   = "mark" // a number that the owner wants to be watched has grown
)

// Signs of wear that can be switched off one by one. That a drive itself says that it will
// fail is always told.
var Signs = []string{"replaced", "pending", "lost", "slow", "cable", "test"}

// Alert is something a person should know. It's raised once, and stays until it's
// over.
type Alert struct {
	What  string    `json:"what"`
	Drive string    `json:"drive,omitempty"` // model and serial number, or "" if it isn't about one drive
	Since time.Time `json:"since"`
	Level Level     `json:"level"`
	Text  string    `json:"text"`
	Do    string    `json:"do"` // what to do now
	// Told means that the sender has passed it on.
	Told bool `json:"told,omitempty"`
}

// Sender passes alerts on to people. If it fails it's asked again later, so in rare
// cases the same alert arrives twice, but none gets lost.
type Sender interface {
	Raised(Alert) error
	Over(Alert) error
}

const (
	cableCalm = 7 * 24 * time.Hour // no new transfer errors for this long: the cable is fine
	cooler    = 5                  // degrees below the limit before the heat is over
	many      = 50                 // bad sectors
	slows     = 5                  // commands that took too long. A few come with every loss of power
)

// record is what is remembered about a drive.
type record struct {
	First time.Time `json:"first"`
	Seen  time.Time `json:"seen"`
	// Base holds the counts that people know about already, Last the latest ones.
	Base    Counts         `json:"base"`
	Last    Counts         `json:"last"`
	Settled int            `json:"settled,omitempty"` // the passed extended test that Base takes into account
	CableAt time.Time      `json:"cable_at,omitzero"` // when the transfer errors last rose
	Known   bool           `json:"known,omitempty"`   // the counts above were read
	Marks   map[int]uint64 `json:"marks,omitempty"`   // what people know about the numbers they chose
	Now     map[int]uint64 `json:"marks_now,omitempty"`
	// When each test was last done or, at first, when it would have been.
	Done    map[TestKind]time.Time `json:"done,omitempty"`
	Tried   time.Time              `json:"tried,omitzero"` // the last scheduled test that didn't get to its end
	Test    *Test                  `json:"test,omitempty"`
	Results []Result               `json:"results,omitempty"` // newest last
	Alerts  map[string]*Alert      `json:"alerts,omitempty"`
}

func (r *record) raise(now time.Time, what string, l Level, text, do string) {
	if r.Alerts == nil {
		r.Alerts = map[string]*Alert{}
	}
	a := r.Alerts[what]
	if a == nil {
		a = &Alert{What: what, Since: now}
		r.Alerts[what] = a
	}
	if rank(l) > rank(a.Level) {
		a.Told = false // it got worse, which is news
	}
	a.Level, a.Text, a.Do = l, text, do
}

func rank(l Level) int { return map[Level]int{Note: 1, Warning: 2, Urgent: 3}[l] }

// plural writes a number with its noun.
func plural(n uint64, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// judge compares a reading with what is known about the drive, and raises or ends
// alerts. An alert that ends is taken out of the record.
// quiet are the signs that aren't told, and also are numbers of SATA drives that are watched too.
func (r *record) judge(x *Reading, k Kind, lim [2]int, now time.Time, quiet []string, also []int) {
	off := func(sign string) bool { return slices.Contains(quiet, sign) }
	end := func(what string) { delete(r.Alerts, what) }
	end(Mute)
	if x.Silent {
		return
	}
	c := x.Counts
	if !r.Known {
		// The first look. Old transfer errors say nothing about the cable of today, and
		// replaced sectors that stay as they are do no harm.
		r.Base, r.Known = Counts{Replaced: c.Replaced, Cable: c.Cable, Slow: c.Slow}, true
		if k != HDD {
			r.Base.Lost = c.Lost
		}
		if e := x.last(Extended); e != nil {
			r.Settled = e.Hours // it was before we looked
		}
	}
	if x.Judged && x.Failing {
		r.raise(now, Failing, Urgent, "The drive says that it will fail soon",
			"Replace it now, before another one fails. Until then, don't begin anything that uses it heavily")
	} else if x.Judged {
		end(Failing)
	}

	more := func(now, before uint64) uint64 { return now - min(now, before) }
	replaced, lost := more(c.Replaced, r.Base.Replaced), more(c.Lost, r.Base.Lost)
	// A complete test that found nothing after the last change settles it.
	if e := x.last(Extended); e != nil && e.Outcome == Passed && e.Hours != r.Settled {
		if r.Settled = e.Hours; c.Pending == 0 {
			r.Base.Replaced, r.Base.Lost, replaced, lost = c.Replaced, c.Lost, 0, 0
		}
	}
	pending := c.Pending
	if off("pending") {
		pending = 0
	}
	if off("replaced") {
		replaced = 0
	}
	if off("lost") {
		lost = 0
	}
	level := Warning
	if pending+replaced+lost >= many {
		level = Urgent
	}
	switch {
	case pending > 0:
		r.raise(now, Sectors, level, plural(pending, "sector", "sectors")+" can't be read",
			"Run a parity check without correcting if the drive is in the array, and then an extended test. If the number grows, replace the drive")
	case replaced+lost > 0:
		text := plural(replaced, "new bad sector was", "new bad sectors were") + " replaced by the drive"
		if replaced == 0 {
			text = plural(lost, "new error", "new errors") + " couldn't be corrected by the drive"
		}
		r.raise(now, Sectors, level, text, "Run an extended test. If it fails or the number grows, replace the drive")
	default:
		end(Sectors)
	}

	if c.Cable > r.Last.Cable && c.Cable > r.Base.Cable {
		r.CableAt = now
	}
	if n := more(c.Cable, r.Base.Cable); n > 0 && now.Sub(r.CableAt) < cableCalm && !off("cable") {
		r.raise(now, Cable, Warning, plural(n, "new transfer error", "new transfer errors")+" between the drive and the computer",
			"This is usually the cable and not the drive. Switch the server off, and change or reconnect the cable. This ends by itself after a week without new errors")
	} else {
		r.Base.Cable = c.Cable
		end(Cable)
	}
	if n := more(c.Slow, r.Base.Slow); n >= slows && !off("slow") {
		r.raise(now, Slow, Note, fmt.Sprintf("The drive was too slow to answer %d times", n),
			"Often the cable or the power is the cause. Reconnect both when the server is off. If the number goes on growing with another cable, the drive itself is wearing out")
	} else {
		end(Slow)
	}
	r.Last = c
	if x.Marks != nil {
		r.Now = map[int]uint64{}
		var grown []string
		for _, id := range also {
			n, there := x.Marks[id]
			if !there {
				continue
			}
			r.Now[id] = n
			if was, known := r.Marks[id]; !known {
				if r.Marks == nil {
					r.Marks = map[int]uint64{}
				}
				r.Marks[id] = n
			} else if n > was {
				grown = append(grown, fmt.Sprintf("%d from %d to %d", id, was, n))
			}
		}
		for id := range r.Marks { // so that it begins anew if it's chosen again
			if !slices.Contains(also, id) {
				delete(r.Marks, id)
			}
		}
		if len(grown) > 0 {
			r.raise(now, Marks, Warning, "A number of the drive that you watch has grown: "+strings.Join(grown, ", "), "Look at the drive's readings on the page Main. “I know about these” takes the present numbers as normal")
		} else {
			end(Marks)
		}
	}

	// A short test can't make up for an extended one that failed.
	bad := x.last(Extended)
	if bad == nil || bad.Outcome == Passed {
		bad = x.last(Short, Extended)
	}
	if bad != nil && bad.Outcome == Failed && !off("test") {
		r.raise(now, Tests, Urgent, fmt.Sprintf("The drive's %s test failed (%s)", bad.Kind, bad.Text),
			"Replace the drive. Check first that every other drive is in order, because a rebuild reads all of them")
	} else {
		end(Tests)
	}

	switch {
	case x.Temp == 0 || lim[0] == 0:
		end(Hot)
	case x.Temp >= lim[1]:
		r.raise(now, Hot, Urgent, fmt.Sprintf("The drive is far too hot: %d °C", x.Temp), "Stop heavy work, such as a parity check, and look at the fans and the airflow now")
	case x.Temp >= lim[0]:
		if a := r.Alerts[Hot]; a == nil || a.Level != Urgent || x.Temp < lim[1]-cooler {
			r.raise(now, Hot, Warning, fmt.Sprintf("The drive is too hot: %d °C", x.Temp), "Check the fans, the dust filters and the airflow")
		}
	case x.Temp <= lim[0]-cooler:
		end(Hot)
	}
}

// accept makes the present counts the normal ones.
func (r *record) accept() {
	r.Base.Replaced, r.Base.Lost = r.Last.Replaced, r.Last.Lost
	r.Base.Cable, r.Base.Slow = r.Last.Cable, r.Last.Slow
	if r.Last.Pending == 0 {
		delete(r.Alerts, Sectors)
	}
	for id, n := range r.Now {
		if r.Marks == nil {
			r.Marks = map[int]uint64{}
		}
		r.Marks[id] = n
	}
	delete(r.Alerts, Cable)
	delete(r.Alerts, Slow)
	delete(r.Alerts, Marks)
}
