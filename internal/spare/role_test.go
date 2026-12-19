package spare

import "testing"

func TestRole(t *testing.T) {
	p := Pair{Main: Drive{ID: "aaaa"}, Spare: Drive{ID: "bbbb"}}
	for _, c := range []struct {
		id, running string
		paired      bool
		want        string
	}{
		{"aaaa", "aaaa", true, "running"},
		{"bbbb", "aaaa", true, "spare"},
		{"aaaa", "bbbb", true, "spare"}, // it runs from the spare, so the other one is the spare now
		{"cccc", "aaaa", true, "other"},
		{"bbbb", "aaaa", false, "other"},
	} {
		if got := Role(c.id, c.running, p, c.paired); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}
