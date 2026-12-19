package docker

import (
	"testing"
	"time"
)

// What a failed change said isn't shown any more once the container was started after it.
func TestFailureCleared(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	d.there["c/d:latest"], d.fails = "bad", "bad"
	a := app("db")
	a.Image = "c/d:latest"
	d.made = append(d.made, "/mnt/cache/db")
	x, err := m.SetApp("", a, "anna")
	if y := m.done(t, x, err); y.State != "failed" {
		t.Fatal(y, d.states())
	}
	why := func() string {
		v, _ := m.Look(t.Context(), "x")
		for _, s := range v.Apps {
			if s.Name == "db" && s.Task != nil {
				return s.Task.Error
			}
		}
		return ""
	}
	if why() == "" {
		t.Fatal("the failure isn't shown")
	}
	time.Sleep(5 * time.Millisecond)
	d.fails = ""
	if _, err := m.Do(t.Context(), "db", "start", "anna"); err != nil {
		t.Fatal(err)
	}
	if w := why(); w != "" || d.states() != "db running bad" {
		t.Error(w, d.states())
	}
}
