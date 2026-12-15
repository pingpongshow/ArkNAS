package pool

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/fsprobe"
	"arrayinspect/internal/luks"
)

// form is what is on one drive while encryption is added or taken away.
type form struct {
	kept          bool   // its old start is saved
	start         string // "plain", "torn" or "header"
	tail          bool   // there is a header at the end
	dark          int    // how much of it is encrypted, in tenths
	open, touched bool   // it's unlocked; the filesystem was used since the start was overwritten
}

// turner is a toy whose drives can change their encryption in place.
type turner struct {
	*toy
	f     []form
	small bool
	busy  bool
	held  bool // a program uses the pool
}

func (w *turner) moving(i int) bool {
	f := w.f[i]
	return f.start == "header" && f.dark < 10 || f.tail && f.dark > 0
}

func (w *turner) Drives() ([]Drive, func(), error) {
	out := slices.Clone(w.drives)
	for i := range out {
		f, x := w.f[i], w.drives[i].On[0]
		switch {
		case f.tail && (f.dark > 0 || f.open):
			x.Vault, x.Tail = true, true
		case f.start == "header":
			x.Vault = true
		case f.start == "torn":
			x.Info = fsprobe.Info{State: fsprobe.Unknown}
			out[i].On = nil
			continue
		}
		if x.Vault && !f.open {
			x.Info = fsprobe.Info{Type: "luks", State: fsprobe.Locked}
		}
		out[i].On = []Device{x}
	}
	return out, func() {}, nil
}

func (w *turner) at(d Device) *form {
	i := slices.IndexFunc(w.drives, func(x Drive) bool { return x.Name == d.Drive })
	return &w.f[i]
}

func (w *turner) Shrink(*Pool) error { w.step(); w.small = true; w.step(); return w.broken }
func (w *turner) Grow(p *Pool) error {
	for i := range w.f {
		if w.f[i].start != "plain" || w.f[i].tail && w.f[i].dark > 0 {
			w.t.Error("grown into the space of a header")
		}
	}
	w.small = false
	return nil
}
func (w *turner) Save(p *Pool, c *Change) error {
	for _, d := range p.Devices {
		w.step()
		w.at(d).kept, w.at(d).touched = true, false
	}
	return nil
}
func (w *turner) Turn(p *Pool, c *Change, k luks.Secret) error {
	if len(w.opened) > 0 || !w.small {
		w.t.Fatal("the pool is open, or there is no room")
	}
	for _, d := range p.Devices {
		f := w.at(d)
		if !f.kept {
			w.t.Fatal("nothing was saved")
		}
		was := f.start
		w.step()
		f.start = "torn"
		w.step()
		if c.What == "encrypt" {
			f.start, f.dark = "header", 0
		} else {
			if was != "header" || f.dark != 10 {
				w.t.Fatal("it isn't encrypted")
			}
			f.start = "plain"
			w.step()
			f.tail = true
		}
		w.step()
	}
	return w.broken
}
func (w *turner) Undo(ids []string, c *Change) error {
	for _, id := range ids {
		f := &w.f[w.index(id)]
		if f.touched || !f.kept {
			w.t.Fatal("undone, although that isn't possible any more")
		}
		f.open = false
		w.step()
		if c.What == "encrypt" {
			f.start, f.dark = "plain", 0
		} else {
			f.start, f.dark, f.tail = "header", 10, false
		}
		w.step()
	}
	return nil
}
func (w *turner) Work(p *Pool, c *Change, k luks.Secret) error {
	if string(k) != toyKey {
		w.t.Fatal("the wrong key")
	}
	w.step()
	w.busy = true
	return nil
}
func (w *turner) Progress(p *Pool, c *Change) (g Progress, err error) {
	w.step()
	for i := range w.f {
		if !w.moving(i) {
			continue
		}
		if !w.busy {
			return Progress{State: Waiting}, nil
		}
		if w.f[i].dark += 5; w.f[i].tail {
			w.f[i].dark -= 10
		}
		return Progress{State: Running}, nil
	}
	w.busy = false
	return Progress{State: Done}, nil
}
func (w *turner) Clean(p *Pool) error {
	for _, d := range p.Devices {
		f := w.at(d)
		if f.open || w.moving(slices.IndexFunc(w.drives, func(x Drive) bool { return x.Name == d.Drive })) {
			w.t.Fatal("cleaned too early")
		}
		w.step()
		f.tail, f.kept = false, false
	}
	return nil
}
func (w *turner) Opens(d Device, k luks.Secret) error {
	if string(k) != toyKey {
		return luks.ErrKey
	}
	return nil
}
func (w *turner) Unlock(p *Pool, k luks.Secret, ro bool) error {
	for _, d := range p.Devices {
		if f := w.at(d); d.Vault {
			if string(k) != toyKey {
				return luks.ErrKey
			}
			if ro && w.moving(w.index(d.ID)) {
				w.t.Error("looked into a drive that has to be repaired first")
			}
			f.open = true
		}
	}
	return nil
}
func (w *turner) Lock(p *Pool) error {
	if w.stuck > 0 {
		w.stuck--
		return errors.New("device or resource busy")
	}
	for _, d := range p.Devices {
		w.at(d).open = false
	}
	return nil
}
func (w *turner) Open(p *Pool, degraded, force bool) ([]string, error) {
	w.step()
	for i := range w.f {
		f := &w.f[i]
		if f.start == "torn" || (f.start == "header" || f.tail && f.dark > 0) && !f.open {
			w.t.Fatalf("opened although %s isn't ready: %+v", w.drives[i].Name, *f)
		}
		if f.start == "plain" && f.dark > 0 && !f.tail {
			w.t.Fatal("half of the files can't be read")
		}
	}
	for i := range w.f {
		w.f[i].touched = true
	}
	w.opened[p.UUID] = "/mnt/" + p.Name
	return nil, w.broken
}
func (w *turner) Shut(p *Pool) error {
	if w.held {
		return errors.New("in use")
	}
	w.busy = false
	delete(w.opened, p.UUID)
	return w.Lock(p)
}

func turned(t *testing.T, encrypted bool) (*turner, *Manager) {
	a, _ := newToy(t)
	w := &turner{toy: a, f: make([]form, 2)}
	for i := range w.f {
		if w.f[i].start = "plain"; encrypted {
			w.f[i] = form{start: "header", dark: 10}
		}
	}
	s := Saved{Name: "cache", FS: "btrfs", UUID: "u", Vault: encrypted, Start: true, Profile: "raid1",
		Scrub: &Scrub{Outcome: "finished", Ended: time.Now()}}
	for _, id := range ids(1, 2) {
		s.Drives = append(s.Drives, SavedDrive{ID: id})
	}
	w.stored = []Saved{s}
	m := New(w)
	if encrypted {
		refuses(t, m.Boot(true), "waits for its key")
		must(t, do(m, CmdOpen, Args{Name: "cache", Key: luks.Secret(toyKey)}))
	} else {
		must(t, m.Boot(true))
	}
	return w, m
}

// Cut short at every step, and several times: the pool always opens again, and the change
// is either undone completely or reaches its end.
func TestRecryptCut(t *testing.T) {
	cuts, undone := 0, 0
	for _, encrypt := range []bool{true, false} {
		cmd := map[bool]Command{true: CmdEncrypt, false: CmdDecrypt}[encrypt]
		for _, power := range []bool{true, false} {
			for at, ended := 1, false; !ended; at++ {
				w, m := turned(t, !encrypt)
				key := luks.Secret(toyKey)
				run := func(f func()) (cut bool) {
					defer func() {
						if x := recover(); x != nil {
							if cut = true; x != "cut" {
								panic(x)
							}
						}
					}()
					f()
					return false
				}
				w.fuse = at
				ended = !run(func() {
					must(t, do(m, cmd, Args{Name: "cache", Key: key}))
					finish(t, m)
				})
				for n := 0; n < 3 && !ended; n++ { // what comes afterwards is cut short too
					cuts++
					if power {
						clear(w.opened)
						w.busy = false
						for i := range w.f {
							w.f[i].open = false
						}
					}
					m = New(w)
					w.fuse = []int{at%7 + 1, at%11 + 3, 0}[n]
					if !run(func() {
						m.Boot(true)
						if p := m.get("cache"); p != nil && p.Locked && w.opened["u"] == "" {
							must(t, do(m, CmdOpen, Args{Name: "cache", Key: key}))
						}
						if m.changing("cache") != nil {
							if !w.busy {
								do(m, cmd, Args{Name: "cache", Key: key}) // a daemon that crashed has lost it
							}
							finish(t, m)
						}
					}) {
						break
					}
				}
				w.fuse = 0
				s, p := w.stored[0], m.get("cache")
				if w.opened["u"] == "" || s.Change != nil || len(p.Problems) > 0 || p.Degraded {
					t.Fatalf("%s cut at %d (power %v): %+v %+v", cmd, at, power, s, p)
				}
				for _, f := range w.f {
					now := f.start == "header" && f.dark == 10 && !f.tail
					if !now && (f.start != "plain" || f.dark != 0 || f.tail) || now != s.Vault {
						t.Fatalf("%s cut at %d (power %v): %+v, and the settings say %v", cmd, at, power, f, s.Vault)
					}
				}
				if s.Vault != encrypt {
					if undone++; ended {
						t.Fatal("it did nothing")
					}
				}
			}
		}
	}
	t.Logf("%d cuts, %d changes were undone", cuts, undone)
	if cuts < 150 || undone == 0 {
		t.Error("the test didn't do enough")
	}
}

func TestRecryptRules(t *testing.T) {
	key := luks.Secret(toyKey)
	w, m := turned(t, false)
	a := Args{Name: "cache", Key: key}
	refuses(t, do(m, CmdDecrypt, a), "isn't encrypted")
	refuses(t, do(m, CmdEncrypt, Args{Name: "cache"}), "key is needed")
	refuses(t, do(m, CmdEncrypt, Args{Name: "cache", Key: luks.Secret("short")}), "too short")
	set := func(f func(*Saved)) { f(&w.stored[0]); must(t, m.look()) }
	set(func(s *Saved) { s.Scrub = nil })
	refuses(t, do(m, CmdEncrypt, a), "pool scrub")
	set(func(s *Saved) { s.Scrub = &Scrub{Outcome: "finished", Ended: time.Now(), Lost: 1} })
	refuses(t, do(m, CmdEncrypt, a), "damaged files")
	set(func(s *Saved) { s.Scrub.Lost = 0 })
	w.ill = Condition{Grade: Errors, Text: "SER0001 made mistakes"}
	m.watch()
	refuses(t, do(m, CmdEncrypt, a), "made mistakes")
	w.ill = Condition{}
	m.watch()
	p, err := m.Plan(CmdEncrypt, a)
	must(t, err)
	if x := strings.Join(p.Risks, " "); !strings.Contains(x, "backup") || !strings.Contains(x, "header") || len(p.Steps) != 3 {
		t.Errorf("%+v", p)
	}
	// Preparing fails: nothing has changed, and the pool is open.
	w.broken = errors.New("no space")
	refuses(t, m.Confirm(p.Token), "no space")
	w.broken = nil
	if w.opened["u"] == "" || w.stored[0].Change != nil || w.f[0].start != "plain" {
		t.Errorf("%+v %+v", w.f, w.stored[0])
	}
	must(t, do(m, CmdEncrypt, a))
	_, err = m.Tick()
	must(t, err)
	refuses(t, do(m, CmdEncrypt, a), "being")
	refuses(t, do(m, CmdScrub, Args{Name: "cache"}), "wait for the end")
	if a := m.Alerts(); len(a) > 0 {
		t.Errorf("%+v", a)
	}
	w.busy = false // the service died, and only its owner knows the key
	_, err = m.Tick()
	must(t, err)
	if a := m.Alerts(); len(a) != 1 || !strings.Contains(a[0].Text, "needs the key to go on") {
		t.Errorf("%+v", a)
	}
	must(t, do(m, CmdEncrypt, a))
	finish(t, m)
	refuses(t, do(m, CmdDecrypt, Args{Name: "cache", Key: luks.Secret("another key")}), "doesn't open")

	// A program uses the pool when its encryption is gone: that is finished later.
	must(t, do(m, CmdDecrypt, a))
	for range 12 {
		w.held = true
		_, err := m.Tick()
		must(t, err)
	}
	if m.changing("cache") == nil || w.opened["u"] == "" {
		t.Error("closed although a program uses it")
	}
	w.held = false
	finish(t, m)
	if w.opened["u"] == "" || w.stored[0].Vault {
		t.Errorf("%+v", w.stored[0])
	}

	// Something still looks at the drives after the pool was unmounted for the last step.
	must(t, do(m, CmdEncrypt, a))
	finish(t, m)
	must(t, do(m, CmdDecrypt, a))
	w.stuck = 4
	for range 40 {
		if m.away["cache"] {
			break
		}
		_, err := m.Tick()
		must(t, err)
	}
	if w.opened["u"] != "" || !m.away["cache"] {
		t.Error("the test didn't reach its case")
	}
	for range 6 {
		_, err := m.Tick()
		must(t, err)
	}
	if w.opened["u"] == "" || w.stored[0].Vault || w.stored[0].Change != nil || len(m.away) > 0 || w.f[0].tail {
		t.Errorf("%+v %+v", w.stored[0], w.f)
	}
}
