package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"arrayinspect/internal/health"
	"arrayinspect/internal/mover"
)

// Planned is something that the server does by a plan.
type Planned struct {
	// Kind is "mover", "parity", "scrub", "trim", "test-short", "test-long", "snapshots", "backup",
	// "containers", "updates", "system" or "script". With Of, it names the one that is meant.
	Kind string `json:"kind"`
	Of   string `json:"of,omitempty"`
	Name string `json:"name,omitempty"` // of a script, backup or dataset
	On   bool   `json:"on"`
	// How often it runs: in the form of cron, or every so many days, or in a word.
	Plan  string `json:"plan,omitempty"`
	Days  int    `json:"days,omitempty"`
	Every string `json:"every,omitempty"`

	Next time.Time `json:"next,omitzero"`
	// About says that it begins then or a little later, when nothing is in its way.
	About bool     `json:"about,omitempty"`
	Last  *LastRan `json:"last,omitempty"`
	Now   bool     `json:"running,omitempty"`
	// Percent is how far it is, if that's known.
	Percent float64 `json:"percent,omitempty"`
	Needed  bool    `json:"needed"`        // there is something on this server for which it's made
	Why     string  `json:"why,omitempty"` // it isn't needed, or it can't run
}

// LastRan is how it went the last time.
type LastRan struct {
	At    time.Time `json:"at"`
	Ended time.Time `json:"ended,omitzero"`
	State string    `json:"state"` // "done", "findings", "stopped" or "failed"
	Text  string    `json:"text,omitempty"`
}

func (s *Server) moverRuns(http.ResponseWriter, *http.Request) (any, error) {
	if s.Mover == nil {
		return nil, noMover
	}
	return s.Mover.Runs(), nil
}

func files(n int) string {
	if n == 1 {
		return "1 file"
	}
	return fmt.Sprintf("%d files", n)
}

func (s *Server) upkeep(http.ResponseWriter, *http.Request) (any, error) {
	now, set, out := time.Now(), s.Settings(), []Planned{}
	if s.Mover != nil && s.Shares != nil {
		x := Planned{Kind: "mover", On: set.Mover.Every != "never", Every: set.Mover.Every, Next: s.Mover.Next(now), Why: "no share has two places"}
		if set.Mover.Every != "never" {
			x.Plan = cronOf(set.Mover)
		}
		if all, _, err := s.Shares.List(); err == nil {
			for _, y := range all {
				if y.Place.Mover != "off" {
					x.Needed, x.Why = true, ""
				}
			}
		}
		run, last := s.Mover.State()
		if x.Now = run != nil && run.What == ""; x.Now && run.State == "waiting" {
			x.Why = run.Why
		}
		if last != nil && last.What == "" {
			l := LastRan{At: last.Began, Ended: last.Ended, State: map[string]string{"finished": "done", "failed": "failed"}[last.State], Text: last.Why}
			if l.State == "" {
				l.State = "stopped"
			}
			if l.Text == "" {
				if l.Text = files(last.Files) + " moved"; last.Left > 0 {
					l.State, l.Text = "findings", l.Text+", "+files(last.Left)+" stayed"
				}
			}
			x.Last = &l
		}
		out = append(out, x)
	}
	v := s.Look()
	parity := Planned{Kind: "parity", On: set.Parity.Every != "off", Every: set.Parity.Every, Why: "there is no parity disk"}
	for _, d := range v.Slots {
		if d.Parity && d.Disk != "" {
			parity.Needed, parity.Why = true, ""
		}
	}
	if at, ok := set.Parity.Next(now); ok {
		parity.Next = at
	}
	if c := v.Work; c != nil && strings.Contains(c.What, "check") {
		parity.Now, parity.Percent = true, float64(c.Percent)
	}
	if c := v.LastRun; c != nil {
		l := LastRan{At: c.Began, Ended: c.Ended, State: "done", Text: "no errors"}
		switch {
		case c.Outcome != "finished":
			l.State, l.Text = "stopped", ""
		case c.Errors == 1:
			l.State, l.Text = "findings", "1 error"
		case c.Errors > 0:
			l.State, l.Text = "findings", fmt.Sprintf("%d errors", c.Errors)
		}
		parity.Last = &l
	}
	out = append(out, parity)
	if s.Pools != nil {
		scrubs, trims := false, false
		us, err := s.Pools.Upkeeps()
		if err != nil {
			return nil, err
		}
		for _, u := range us {
			if u.Scrubs {
				scrubs = true
				x := Planned{Kind: "scrub", Of: u.Name, On: set.Pools.Scrub > 0, Days: set.Pools.Scrub, Next: u.ScrubAt, About: true, Needed: true}
				if c := u.Scrub; c != nil && c.Outcome == "" {
					x.Now, x.Percent = true, float64(u.Pass.Percent)
				} else if c != nil {
					l := LastRan{At: c.Began, Ended: c.Ended, State: map[string]string{"finished": "done", "failed": "failed"}[c.Outcome], Text: c.Why}
					if l.State == "" {
						l.State = "stopped"
					}
					if c.Lost > 0 {
						l.State, l.Text = "findings", fmt.Sprintf("%d places without any right copy", c.Lost)
					} else if l.State == "done" && c.Fixed > 0 {
						l.Text = "damaged copies were repaired"
					} else if l.State == "done" {
						l.Text = "every file is right"
					}
					x.Last = &l
				}
				out = append(out, x)
			}
			if u.Trims || u.Untold != "" {
				trims = true
				x := Planned{Kind: "trim", Of: u.Name, On: set.Pools.Trim > 0, Days: set.Pools.Trim, Next: u.TrimAt, About: true, Needed: true, Why: u.Untold}
				if !u.Trimmed.IsZero() {
					x.Last = &LastRan{At: u.Trimmed, State: "done"}
				}
				out = append(out, x)
			}
		}
		if !scrubs {
			out = append(out, Planned{Kind: "scrub", On: set.Pools.Scrub > 0, Days: set.Pools.Scrub, Why: "no open pool uses Btrfs or ZFS"})
		}
		if !trims {
			out = append(out, Planned{Kind: "trim", On: set.Pools.Trim > 0, Days: set.Pools.Trim, Why: "no open pool is on SSDs that can be told"})
		}
	}
	if s.Health != nil {
		for _, k := range []health.TestKind{health.Short, health.Extended} {
			x := Planned{Kind: "test-short", Days: set.Disks.Short, Next: s.Health.Next(k), About: true}
			if k == health.Extended {
				x.Kind, x.Days = "test-long", set.Disks.Extended
			}
			x.On = x.Days > 0
			for _, d := range s.Health.List() {
				x.Needed = true
				if d.Test != nil && d.Test.Kind == k {
					x.Now = true
				}
				for _, r := range d.Results {
					if r.Kind == k && (x.Last == nil || r.Ended.After(x.Last.Ended)) {
						l := LastRan{At: r.Began, Ended: r.Ended, State: "findings", Text: r.Text}
						switch r.Outcome {
						case health.Passed:
							l.State, l.Text = "done", ""
						case health.Aborted:
							l.State = "stopped"
						}
						if x.Last = &l; d.Label != "" {
							x.Last.Text = d.Label + map[bool]string{true: ": " + l.Text}[l.Text != ""]
						}
					}
				}
			}
			if !x.Needed {
				x.Why = "no drive can be tested"
			}
			out = append(out, x)
		}
	}
	return out, nil
}

// cronOf writes the mover's plan in the usual short form.
func cronOf(c mover.Care) string {
	at, err := time.Parse("15:04", c.At)
	if err != nil {
		return ""
	}
	switch c.Every {
	case "hour":
		return fmt.Sprintf("%d * * * *", at.Minute())
	case "week":
		for d := time.Sunday; d <= time.Saturday; d++ {
			if strings.EqualFold(c.Weekday, d.String()) {
				return fmt.Sprintf("%d %d * * %d", at.Minute(), at.Hour(), d)
			}
		}
	case "month":
		return fmt.Sprintf("%d %d %d * *", at.Minute(), at.Hour(), c.Day)
	}
	return fmt.Sprintf("%d %d * * *", at.Minute(), at.Hour())
}
