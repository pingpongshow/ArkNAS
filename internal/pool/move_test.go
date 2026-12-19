package pool

import (
	"slices"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/fsprobe"
	"arrayinspect/internal/unraidcfg"
)

func xfs(uuid string) fsprobe.Info {
	return fsprobe.Info{Type: "xfs", State: fsprobe.Clean, UUID: uuid}
}

func (w *toy) beginMove(c *Change) error {
	if len(w.stored) == 0 || !w.stored[0].Change.moves() {
		w.t.Error("a move began that isn't in the settings")
	}
	w.log = append(w.log, "copy to "+c.New[0])
	w.copying = 2
	return w.broken
}

func (w *toy) progressMove() Progress {
	switch {
	case w.copying < 0:
		return Progress{State: Waiting}
	case w.copying > 0:
		w.copying--
		return Progress{State: Running, Percent: 40}
	}
	return Progress{State: Done, Percent: 100}
}

func (w *toy) Finish(p *Pool, c *Change, from string) error {
	if w.looking != p.UUID || len(w.opened) > 0 {
		w.t.Error("the last copying needs the pool closed, and only looked at")
	}
	w.log = append(w.log, "last copy to "+c.New[0])
	return nil
}

func (w *toy) Unmove(p *Pool, c *Change) error {
	w.log = append(w.log, "stop copying")
	w.copying = -1
	return nil
}

// A pool on one XFS drive, and two empty drives.
func xfsToy(t *testing.T) (*toy, *Manager) {
	w := &toy{t: t, opened: map[string]string{}, used: 4e11,
		drives: []Drive{drive(1, xfs("old")), drive(2), drive(3)},
		cfg:    []unraidcfg.Pool{}}
	w.drives[0].On[0].Bytes = 5e11
	w.stored = []Saved{{Name: "fast", FS: "xfs", UUID: "old", Start: true, Drives: []SavedDrive{{ID: ids(1)[0]}}}}
	m := New(w)
	must(t, m.Boot(true))
	if w.opened["old"] != "/mnt/fast" {
		t.Fatal("not open", w.opened)
	}
	return w, m
}

func TestMove(t *testing.T) {
	defer func(a, b time.Duration) { moveWait, movePause = a, b }(moveWait, movePause)
	moveWait, movePause = 0, 0
	w, m := xfsToy(t)
	refuses(t, do(m, CmdMove, Args{Name: "fast"}), "say which drive")
	refuses(t, do(m, CmdMove, Args{Name: "nope", Disks: []string{"SER0002"}}), "no pool named")
	refuses(t, do(m, CmdMoveStop, Args{Name: "fast"}), "isn't being moved")
	w.used = 99e10
	refuses(t, do(m, CmdMove, Args{Name: "fast", Disks: []string{"SER0002"}}), "has room for 1.0 TB, but 990.0 GB are used")
	w.used = 4e11

	p, err := m.Plan(CmdMove, Args{Name: "fast", Disks: []string{"SER0002"}})
	must(t, err)
	if len(p.Steps) != 3 || !strings.Contains(strings.Join(p.Risks, ". "), "The old drive isn't changed") {
		t.Errorf("%+v", p)
	}
	must(t, m.Confirm(p.Token))
	if c := w.stored[0].Change; !c.moves() || c.Old != ids(1)[0] || c.New[0] != ids(2)[0] || w.stored[0].UUID != "old" {
		t.Fatalf("%+v", w.stored[0])
	}
	ss, _ := m.List()
	if len(ss) != 1 || ss[0].Moving() != "copying" || ss[0].Where != "/mnt/fast" || ss[0].UUID != "old" {
		t.Fatalf("the pool should stay as it is while it's copied, and the new drive isn't another pool: %+v", ss)
	}
	refuses(t, do(m, CmdMove, Args{Name: "fast", Disks: []string{"SER0003"}}), "being copied to")
	news, err := m.Tick()
	must(t, err)
	news2, err := m.Tick()
	must(t, err)
	news3, err := m.Tick()
	must(t, err)
	if len(news)+len(news2) != 0 || len(news3) != 1 || !strings.Contains(news3[0], "every file is copied") || w.stored[0].Change.Stage != moveReady {
		t.Fatal(news, news2, news3, w.stored[0].Change)
	}
	if ss, _ := m.List(); ss[0].Moving() != "copied" || !strings.Contains(ss[0].Change.String(), "waiting for the switch") {
		t.Error(ss[0].Change)
	}

	// Something doesn't let go: nothing changes.
	w.inUse = true
	refuses(t, do(m, CmdMove, Args{Name: "fast"}), "in use by a program. Stop it")
	if w.opened["old"] != "/mnt/fast" || w.stored[0].UUID != "old" || w.stored[0].Change.Stage != moveReady {
		t.Fatal("it should have stayed as it was", w.opened, w.stored[0])
	}
	w.inUse = false
	p, err = m.Plan(CmdMove, Args{Name: "fast"})
	must(t, err)
	if len(p.Steps) != 3 || !strings.Contains(p.Steps[2], "Open fast from "+ids(2)[0]+" at /mnt/fast") {
		t.Errorf("%+v", p.Steps)
	}
	must(t, m.Confirm(p.Token))
	s := w.stored[0]
	if s.Change != nil || s.UUID != "new" || len(s.Drives) != 1 || s.Drives[0].ID != ids(2)[0] || w.opened["new"] != "/mnt/fast" || len(w.opened) != 1 {
		t.Fatalf("%+v %v", s, w.opened)
	}
	if w.drives[0].On[0].Info.UUID != "old" {
		t.Error("the old drive was changed")
	}
	if !slices.Contains(w.log, "last copy to "+ids(2)[0]) {
		t.Error(w.log)
	}
	ss, _ = m.List()
	if len(ss) != 2 || ss[0].Name != "fast" || ss[0].Moving() != "" || ss[0].Where != "/mnt/fast" || ss[1].Listed {
		t.Errorf("the old drive is only found, as any other: %+v", ss)
	}
}

func TestMoveStop(t *testing.T) {
	w, m := xfsToy(t)
	must(t, do(m, CmdMove, Args{Name: "fast", Disks: []string{"SER0002"}}))
	must(t, do(m, CmdMoveStop, Args{Name: "fast"}))
	if w.stored[0].Change != nil || w.stored[0].UUID != "old" || w.opened["old"] != "/mnt/fast" || !slices.Contains(w.log, "stop copying") {
		t.Fatalf("%+v %v", w.stored[0], w.log)
	}
	// A copying that was cut short by a restart begins again.
	must(t, do(m, CmdMove, Args{Name: "fast", Disks: []string{"SER0003"}, Erase: []string{"SER0003"}}))
	w.copying = -1
	_, err := m.Tick()
	must(t, err)
	if w.stored[0].Change.Tries != 1 || w.copying != 2 {
		t.Error(w.stored[0].Change, w.copying)
	}
}

func TestMoveRefuses(t *testing.T) {
	_, m := newToy(t)
	must(t, m.Boot(true))
	must(t, do(m, CmdImport, Args{From: "x"}))
	refuses(t, do(m, CmdMove, Args{Name: "cache", Disks: []string{"SER0003"}}), "Replace its drive instead")
}
