package share

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/mover"
)

func TestShift(t *testing.T) {
	m, h, st := world(t)
	films := Usual("Films")
	films.Place.Exclude = []string{"disk3"}
	must(t, m.Set(films))
	must(t, m.Set(Usual("Books")))
	d1 := st.Disks[0].Dir
	file := func(dir, name string, mb int) {
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755))
		must(t, os.WriteFile(filepath.Join(dir, name), make([]byte, mb<<20), 0o644))
	}
	file(d1, "Films/A/a.mkv", 6)
	file(d1, "Films/B/b.mkv", 4)
	file(d1, "Films/B/b.txt", 0)
	file(d1, "Books/one", 1)
	file(d1, "loose.txt", 1)
	mv := &mover.Manager{Places: func() []mover.Place { return m.Storage().Places() }, Busy: func() string { return "" }}
	mv.Load(time.Now())
	x := &Shifter{Shares: m, Mover: mv}
	plan := func(s Shift) *ShiftPlan {
		t.Helper()
		must(t, x.Plan(s))
		for mv.Moving() {
			time.Sleep(time.Millisecond)
		}
		p, err := x.State()
		if p == nil {
			t.Fatal(err)
		}
		return p
	}
	show := func(p *ShiftPlan) string {
		var out []string
		for _, b := range p.Parts {
			out = append(out, b.Path+">"+b.To)
		}
		return strings.Join(out, " ")
	}

	// Everything leaves disk 1. Films may not go to disk 3.
	p := plan(Shift{From: []string{"disk1"}})
	if s := show(p); s != "Books>disk3 Films>disk2" || p.Files != 4 || len(p.Stay) != 1 || p.Stay[0].Path != "disk1/loose.txt" {
		t.Error(s, p)
	}
	if d := p.Disks[0]; d.Then >= d.Used || p.Disks[1].Then <= p.Disks[1].Used {
		t.Error(p.Disks)
	}

	// Where a whole share has no room, its folders go to different disks, or stay.
	films.Place.Exclude = nil
	must(t, m.Set(films))
	h.free["disk2"], h.free["disk3"] = 100e6+7<<20, 100e6+5<<20
	p = plan(Shift{From: []string{"disk1"}, Paths: []string{"Films"}})
	if s := show(p); s != "Films/A>disk2 Films/B>disk3" {
		t.Error(s)
	}
	routes, _ := x.routes(p.Ask, x.whole)
	if len(routes) != 1 || len(routes[0].Into) != 2 {
		t.Fatal(routes)
	}
	for path, want := range map[string]string{"Films/A/a.mkv": "disk2", "Films/B/b.txt": "disk3", "Films/B": "disk3"} {
		if to, err := routes[0].To(path, 1000); err != nil || to.Name != want {
			t.Error(path, to, err)
		}
	}
	if _, err := routes[0].To("Films/new", 1); err == nil {
		t.Error("a new file has a place")
	}
	if _, err := routes[0].To("Films/A/big", 8<<20); err != ErrFull {
		t.Error(err)
	}
	h.free["disk2"] = 100e6
	p = plan(Shift{From: []string{"disk1"}, Into: []string{"disk2", "disk3"}, Paths: []string{"Films", "Films/B"}})
	if s := show(p); s != "Films/B>disk3" || len(p.Stay) != 1 || p.Stay[0].Path != "Films/A/a.mkv" {
		t.Error(s, p.Stay)
	}

	for want, s := range map[string]Shift{
		"choose the disks":  {},
		"isn't a disk":      {From: []string{"disk9"}},
		"from disk1 to":     {From: []string{"disk1"}, Into: []string{"disk1"}},
		"no share":          {From: []string{"disk1"}, Paths: []string{"Music"}},
		"isn't a folder in": {From: []string{"disk1"}, Paths: []string{"Films/../../etc"}},
	} {
		if err := x.Plan(s); err == nil || !strings.Contains(err.Error(), want) {
			t.Error(want, err)
		}
	}
	if x.Start("other") == nil {
		t.Error("another plan was carried out")
	}
}
