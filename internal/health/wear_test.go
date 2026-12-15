package health

import (
	"testing"
	"time"
)

// What somebody doesn't want to hear about, and what they want to be watched besides.
func TestSigns(t *testing.T) {
	now := time.Now()
	see := func(r *record, c Counts, marks map[int]uint64, quiet []string, also ...int) map[string]Level {
		r.judge(&Reading{Counts: c, Marks: marks}, HDD, [2]int{50, 60}, now, quiet, also)
		out := map[string]Level{}
		for k, a := range r.Alerts {
			out[k] = a.Level
		}
		return out
	}
	r := &record{}
	see(r, Counts{Slow: 100}, map[int]uint64{3: 7}, nil, 3)
	if a := see(r, Counts{Slow: 104, Replaced: 2, Pending: 1}, map[int]uint64{3: 7}, nil, 3); len(a) != 1 || a[Sectors] != Warning {
		t.Error("some sectors", a)
	}
	if a := see(r, Counts{Slow: 105, Replaced: 2, Pending: 1}, map[int]uint64{3: 8}, []string{"pending", "replaced"}, 3); len(a) != 2 || a[Slow] != Note || a[Marks] != Warning {
		t.Error("too slow, and its own number", a)
	}
	r.accept()
	if a := see(r, Counts{Slow: 105, Replaced: 2}, map[int]uint64{3: 8}, nil, 3); len(a) != 0 {
		t.Error("they are known now", a)
	}
	if a := see(r, Counts{Slow: 105, Replaced: 2}, map[int]uint64{3: 9}, nil); len(a) != 0 || len(r.Marks) != 0 {
		t.Error("it isn't watched any more", a, r.Marks)
	}
}
