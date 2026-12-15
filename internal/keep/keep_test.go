package keep

import (
	"testing"
	"time"
)

func TestWanted(t *testing.T) {
	var all []time.Time
	for d := time.Date(2024, 1, 1, 2, 0, 0, 0, time.Local); d.Before(time.Date(2026, 12, 14, 0, 0, 0, 0, time.Local)); d = d.AddDate(0, 0, 1) {
		all = append(all, d)
	}
	count := func(r Rule) (n int, days map[string]bool) {
		days = map[string]bool{}
		for i, k := range r.Wanted(all) {
			if k {
				n++
				days[Day(all[i])] = true
			}
		}
		return
	}
	if n, d := count(Rule{Last: 5}); n != 5 || !d["2026-12-13"] || !d["2026-12-09"] {
		t.Error(n, d)
	}
	// Seven days, of which one is also the first of a week; four weeks, twelve months, three years.
	_, d := count(Rule{Days: 7, Weeks: 4, Months: 12, Years: 3})
	for _, x := range []string{"2026-12-13", "2026-12-07", "2026-11-30", "2026-11-16", "2026-12-01", "2026-01-01", "2025-01-01", "2024-01-01"} {
		if !d[x] {
			t.Error(x, "isn't kept")
		}
	}
	for _, x := range []string{"2026-12-06", "2025-12-01", "2026-11-09"} {
		if d[x] {
			t.Error(x, "is kept")
		}
	}
	if n, _ := count(Rule{}); n != 1 {
		t.Error("the newest one has to stay")
	}
	if len((Rule{Last: 3}).Wanted(nil)) != 0 || (Rule{}).Valid() == nil || (Rule{Days: -1, Last: 2}).Valid() == nil || (Rule{Years: 2}).Valid() != nil {
		t.Error("rules")
	}
}
