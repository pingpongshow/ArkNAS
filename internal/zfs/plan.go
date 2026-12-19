package zfs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/keep"
)

// smallest is how often the schedule makes one.
func (r Rule) smallest() func(time.Time) string {
	switch {
	case r.Hours > 0:
		return keep.Hour
	case r.Days > 0:
		return keep.Day
	case r.Weeks > 0:
		return keep.Week
	case r.Months > 0:
		return keep.Month
	}
	return keep.Year
}

// Planned is a schedule of snapshots for a dataset.
type Planned struct {
	Dataset string
	Every   string // "hour", "day", "week", "month" or "year"
	Next    time.Time
	Why     string // what didn't work the last time
}

// Plans lists all of them.
func (m *Manager) Plans(now time.Time) (out []Planned) {
	m.mu.Lock()
	defer m.mu.Unlock()
	y, mo, d := now.Date()
	for n, r := range m.rules {
		p := Planned{Dataset: n, Why: m.why[n]}
		switch day := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, now.Location()) }; {
		case r.Hours > 0:
			p.Every, p.Next = "hour", now.Truncate(time.Hour).Add(time.Hour)
		case r.Days > 0:
			p.Every, p.Next = "day", day(y, mo, d+1)
		case r.Weeks > 0:
			p.Every, p.Next = "week", day(y, mo, d+7-(int(now.Weekday())+6)%7)
		case r.Months > 0:
			p.Every, p.Next = "month", day(y, mo+1, 1)
		default:
			p.Every, p.Next = "year", day(y+1, 1, 1)
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Planned) int { return strings.Compare(a.Dataset, b.Dataset) })
	return out
}

// spare picks those that the schedule no longer needs. For each unit it keeps the oldest one
// of each of the latest hours, days and so on, so what is kept for a day is always the same.
func (r Rule) spare(all []Snapshot) (out []Snapshot) {
	var mine []Snapshot
	for _, s := range all {
		if s.Auto && !s.Held {
			mine = append(mine, s)
		}
	}
	at := make([]time.Time, len(mine))
	for i, s := range mine {
		at[i] = s.Made
	}
	for i, wanted := range (keep.Rule{Hours: r.Hours, Days: r.Days, Weeks: r.Weeks, Months: r.Months, Years: r.Years}).Wanted(at) {
		if !wanted {
			out = append(out, mine[i])
		}
	}
	return out
}

// Work makes and removes snapshots by schedule until ctx ends.
func (m *Manager) Work(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	var seen []string
	for n := 0; ; n++ {
		if m.Pools != nil {
			// Once for each pool that was opened, and later only if something is left to do.
			if now := m.Pools(); !slices.Equal(now, seen) || len(now) > 0 && n%15 == 0 && m.unsettled.Load() {
				seen = now
				if _, err := m.tidy(ctx, now); err != nil && ctx.Err() == nil {
					m.Log(fmt.Sprintf("folders that became datasets: %v", err))
				}
			}
		}
		m.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick does what is due.
func (m *Manager) Tick(ctx context.Context) {
	m.mu.Lock()
	none := len(m.rules) == 0
	m.mu.Unlock()
	if none {
		return
	}
	m.work.Lock()
	defer m.work.Unlock()
	all, err := m.Look(ctx)
	if err != nil {
		m.Log(fmt.Sprintf("snapshots: %v", err))
		return
	}
	now := m.Now()
	type job struct {
		rule Rule
		sets []Dataset
	}
	jobs := map[string]*job{}
	m.mu.Lock()
	for _, d := range all {
		top := d.Name
		if d.Rule == nil {
			top = d.From
		}
		if top == "" || d.System || d.Copy != "" {
			continue
		}
		r := m.rules[top]
		if at := r.smallest()(now); m.tried[top] == at {
			continue
		}
		if jobs[top] == nil {
			jobs[top] = &job{rule: r}
		}
		jobs[top].sets = append(jobs[top].sets, d)
	}
	m.mu.Unlock()
	for top, j := range jobs {
		err := m.due(ctx, j.rule, j.sets, now)
		m.mu.Lock()
		delete(m.why, top)
		if err != nil {
			if ctx.Err() == nil {
				m.why[top] = err.Error()
				m.Log(fmt.Sprintf("snapshots of %s: %v", top, err))
			}
		}
		// Also after a mistake it only tries again when the next one is due: a full pool
		// isn't empty a minute later.
		m.tried[top] = j.rule.smallest()(now)
		m.mu.Unlock()
	}
}

// due makes one for each of these, if there is none yet for this hour or day, and removes
// what isn't needed any more.
func (m *Manager) due(ctx context.Context, r Rule, sets []Dataset, now time.Time) error {
	unit := r.smallest()
	var names []string
	have := map[string][]Snapshot{}
	for _, d := range sets {
		ss, err := m.snapshots(ctx, d)
		if err != nil {
			return err
		}
		have[d.Name] = ss
		i := slices.IndexFunc(ss, func(s Snapshot) bool { return s.Auto })
		if i >= 0 && (unit(ss[i].Made.Local()) == unit(now.Local()) || ss[i].Made.After(now)) {
			continue
		}
		names = append(names, d.Name+"@"+auto+now.UTC().Format("2006-01-02-1504"))
	}
	var bad error
	if len(names) > 0 {
		if _, err := m.Run(ctx, "zfs", append(slices.Clone(snap), names...)...); err != nil {
			return err // then nothing old is removed either
		}
	}
	for _, d := range sets {
		ss := have[d.Name]
		if slices.ContainsFunc(names, func(n string) bool { return strings.HasPrefix(n, d.Name+"@") }) {
			var err error
			if ss, err = m.snapshots(ctx, d); err != nil {
				bad = errors.Join(bad, err)
				continue
			}
		}
		var old []string
		for _, s := range r.spare(ss) {
			if m.trying() && !s.Ours { // Unraid's own schedule may have made it
				continue
			}
			_, n, _ := strings.Cut(s.Name, "@")
			old = append(old, n)
		}
		if len(old) > 0 {
			bad = errors.Join(bad, m.drop(ctx, map[string][]string{d.Name: old}))
		}
	}
	return bad
}
