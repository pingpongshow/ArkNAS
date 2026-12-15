package array

import "testing"

func TestWrites(t *testing.T) {
	w := newWorld(t, 0, 1, 2, 3)
	w.create(t)
	sleeping := map[string]bool{}
	set := func(how string, want any) {
		t.Helper()
		must(t, w.e.Writes(how, func(d string) bool { return sleeping[d] }))
		if want == nil && w.e.fast != nil || want != nil && (w.e.fast == nil || *w.e.fast != want.(bool)) {
			t.Errorf("%s: %v, not %v", how, w.e.fast, want)
		}
	}
	set(WritesFast, nil) // it's stopped
	must(t, w.do(CmdStart, Args{}))
	set(WritesUsual, false)
	set(WritesFast, true)
	set(WritesAwake, true)
	sleeping["sdc"] = true
	set(WritesAwake, false)
	set(WritesFast, true)
	must(t, w.do(CmdStop, Args{}))
	set(WritesFast, nil)
	if ValidWrites("") == nil || ValidWrites(WritesAwake) != nil {
		t.Error("wrong check")
	}
}
