// Package keep says which of many things made one after the other are still wanted:
// snapshots, and versions of a backup.
package keep

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Rule keeps the last ones, and one for each of the latest hours, days and so on.
type Rule struct {
	Last   int `toml:"last,omitempty" json:"last,omitempty"`
	Hours  int `toml:"hours,omitempty" json:"hours,omitempty"`
	Days   int `toml:"days,omitempty" json:"days,omitempty"`
	Weeks  int `toml:"weeks,omitempty" json:"weeks,omitempty"`
	Months int `toml:"months,omitempty" json:"months,omitempty"`
	Years  int `toml:"years,omitempty" json:"years,omitempty"`
}

// Each unit of time has a name that all moments in it share.
func Hour(t time.Time) string  { return t.Format("2006-01-02 15 -0700") }
func Day(t time.Time) string   { return t.Format("2006-01-02") }
func Month(t time.Time) string { return t.Format("2006-01") }
func Year(t time.Time) string  { return t.Format("2006") }
func Week(t time.Time) string  { y, w := t.ISOWeek(); return fmt.Sprint(y, "w", w) }

type unit struct {
	n    int
	name string
	of   func(time.Time) string
}

func (r Rule) units() []unit {
	return []unit{{r.Hours, "hour", Hour}, {r.Days, "day", Day}, {r.Weeks, "week", Week}, {r.Months, "month", Month}, {r.Years, "year", Year}}
}

func (r Rule) Valid() error {
	n := r.Last
	if r.Last < 0 || r.Last > 1000 {
		return errors.New("the last 1 to 1000 can be kept")
	}
	for _, u := range r.units() {
		if u.n < 0 || u.n > 1000 {
			return fmt.Errorf("0 to 1000 %ss can be kept", u.name)
		}
		n += u.n
	}
	if n == 0 {
		return errors.New("at least one has to be kept")
	}
	return nil
}

func (r Rule) String() string {
	var out []string
	add := func(n int, one string) {
		if n == 1 {
			out = append(out, "1 "+one)
		} else if n > 1 {
			out = append(out, fmt.Sprintf("%d %ss", n, one))
		}
	}
	if r.Last > 0 {
		out = append(out, fmt.Sprintf("the last %d", r.Last))
	}
	for _, u := range r.units() {
		add(u.n, u.name)
	}
	return strings.Join(out, ", ")
}

// Wanted says for each moment whether it's kept. For each unit it's the oldest one of each of
// the latest hours, days and so on, so what is kept for a day is always the same. The newest
// one always stays.
func (r Rule) Wanted(all []time.Time) []bool {
	order := make([]int, len(all))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return all[a].Compare(all[b]) }) // the oldest first
	keep := make([]bool, len(all))
	for _, i := range order[max(0, len(order)-max(1, r.Last)):] {
		keep[i] = true
	}
	for _, u := range r.units() {
		first, names := map[string]int{}, []string{}
		for _, i := range order {
			n := u.of(all[i].Local())
			if _, ok := first[n]; !ok {
				first[n] = i
				names = append(names, n)
			}
		}
		for _, n := range names[max(0, len(names)-u.n):] {
			keep[first[n]] = true
		}
	}
	return keep
}
