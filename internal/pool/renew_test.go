package pool

import (
	"fmt"
	"testing"

	"arrayinspect/internal/fsprobe"
	"arrayinspect/internal/luks"
)

// renewer is a toy ZFS pool whose drives leave one after another.
type renewer struct {
	*toy
	tree  []uint64 // the numbers in the pool
	on    []uint64 // the number in the label of each drive, 0 if there is none
	crypt []bool
	open  []bool
	full  []bool // it has all files
	empty []bool // it was emptied completely
	busy  string
	next  uint64
	least int // so many full drives are needed
}

func (w *renewer) tops() fsprobe.Vdev {
	t := fsprobe.Vdev{Type: "raidz", GUID: 9, Parity: 1}
	for i, n := range w.tree {
		v := fsprobe.Vdev{Type: "disk", GUID: n}
		if w.on[i] == n && !w.full[i] { // ZFS keeps the old number until the drive is full
			v = fsprobe.Vdev{Type: "replacing", GUID: 100 + n, Children: []fsprobe.Vdev{{Type: "disk", GUID: 200 + n}, v}}
		}
		t.Children = append(t.Children, v)
	}
	return t
}

func (w *renewer) Drives() ([]Drive, func(), error) {
	var out []Drive
	for i := range w.on {
		in := fsprobe.Info{State: fsprobe.Empty, Detail: "No filesystem was found."}
		if w.on[i] > 0 {
			in = zfs(w.on[i], 9, w.tops(), 1, "")
		}
		if w.crypt[i] && !w.open[i] {
			in = fsprobe.Info{Type: "luks", State: fsprobe.Locked, UUID: fmt.Sprint("l", i)}
		}
		d := drive(i + 1)
		if w.on[i] > 0 || w.crypt[i] {
			d = drive(i+1, in)
			d.On[0].Vault = w.crypt[i]
		}
		out = append(out, d)
	}
	return out, func() {}, nil
}

func (w *renewer) i(id string) int { return int(id[len(id)-1] - '1') }

func (w *renewer) safe() {
	n := 0
	for i := range w.full {
		if w.full[i] && w.on[i] > 0 {
			n++
		}
	}
	if n < w.least {
		w.t.Fatal("files were lost")
	}
}

func (w *renewer) Opens(d Device, k luks.Secret) error {
	if string(k) != toyKey {
		return luks.ErrKey
	}
	return nil
}
func (w *renewer) Unlock(p *Pool, k luks.Secret, ro bool) error {
	for _, d := range p.Devices {
		if d.Vault {
			w.open[w.i(d.ID)] = true
		}
	}
	return w.Opens(Device{}, k)
}
func (w *renewer) Lock(p *Pool) error {
	for _, d := range p.Devices {
		w.open[int(d.Drive[2]-'b')] = false
	}
	return nil
}
func (w *renewer) Open(p *Pool, degraded, force bool) ([]string, error) {
	w.step()
	if p.Locked || len(p.Missing) > 0 && !degraded || len(p.Missing) > 1 {
		w.t.Fatalf("opened too early: %+v", p)
	}
	w.opened[p.UUID] = "/mnt/" + p.Name
	return nil, nil
}
func (w *renewer) Shut(p *Pool) error {
	w.busy = ""
	delete(w.opened, p.UUID)
	return w.Lock(p)
}
func (w *renewer) Number(p *Pool, d *Device) (string, error) {
	return fmt.Sprint(d.Info.ZFS.GUID), nil
}
func (w *renewer) Renew(p *Pool, c *Change, k luks.Secret) error {
	i := w.i(c.Old)
	if string(k) != toyKey || len(w.opened) == 0 || w.busy != "" {
		w.t.Fatal("too early")
	}
	if w.full[i] && w.on[i] > 0 && fmt.Sprint(w.on[i]) != c.Device {
		w.t.Fatal("that one was filled already")
	}
	w.step()
	w.on[i], w.full[i], w.crypt[i], w.open[i], w.empty[i] = 0, false, false, false, false
	w.safe()
	w.step()
	if c.What == "encrypt" {
		w.crypt[i], w.open[i] = true, true
	}
	w.busy = "empty"
	return nil
}
func (w *renewer) Fill(p *Pool, c *Change, k luks.Secret) error {
	i := w.i(c.Old)
	if w.crypt[i] != (c.What == "encrypt") || !w.empty[i] {
		w.t.Fatal("filled although it isn't prepared")
	}
	if w.crypt[i] && !w.open[i] {
		if len(k) == 0 {
			return ErrKeyless
		}
		w.open[i] = true
	}
	w.step()
	if w.on[i] == 0 {
		w.next++
		w.on[i] = w.next
		w.tree[i] = w.next
	}
	w.busy = "fill"
	w.step()
	return nil
}
func (w *renewer) Progress(p *Pool, c *Change) (g Progress, err error) {
	w.step()
	g.State = Waiting
	if c.Old == "" {
		return g, nil
	}
	i := w.i(c.Old)
	switch c.Stage {
	case stageRenew:
		if w.empty[i] {
			return Progress{State: Done}, nil
		}
		if w.busy == "empty" {
			w.empty[i], w.busy = true, ""
			return Progress{State: Running}, nil
		}
	case stageFill:
		if w.full[i] {
			return Progress{State: Done}, nil
		}
		if w.busy == "fill" {
			w.full[i], w.busy = true, ""
			return Progress{State: Running}, nil
		}
	}
	return g, nil
}

func TestRenewCut(t *testing.T) {
	cuts := 0
	for _, encrypt := range []bool{true, false} {
		cmd := map[bool]Command{true: CmdEncrypt, false: CmdDecrypt}[encrypt]
		for _, power := range []bool{true, false} {
			for at, ended := 1, false; !ended; at++ {
				a, _ := newToy(t)
				w := &renewer{toy: a, tree: []uint64{11, 12, 13}, on: []uint64{11, 12, 13}, crypt: []bool{!encrypt, !encrypt, !encrypt},
					open: make([]bool, 3), full: []bool{true, true, true}, empty: make([]bool, 3), next: 20, least: 2}
				s := Saved{Name: "tank", FS: "zfs", UUID: "77", Vault: !encrypt, Start: true, Profile: "raidz1", Scrub: &Scrub{Outcome: "finished", Ended: New(a).Now()}}
				for _, id := range ids(1, 2, 3) {
					s.Drives = append(s.Drives, SavedDrive{ID: id})
				}
				w.stored, w.ours = []Saved{s}, true
				key := luks.Secret(toyKey)
				m := New(w)
				m.Boot(true)
				if !encrypt {
					must(t, do(m, CmdOpen, Args{Name: "tank", Key: key}))
				}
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
				ticks := func() {
					for range 80 {
						_, err := m.Tick()
						must(t, err)
						if m.changing("tank") == nil {
							return
						}
					}
					t.Fatalf("%s cut at %d (power %v): it never ends: %+v %q\n%+v", cmd, at, power, w.stored[0].Change, m.said["tank"], w)
				}
				w.fuse = at
				ended = !run(func() {
					must(t, do(m, cmd, Args{Name: "tank", Key: key}))
					ticks()
				})
				for n := 0; n < 3 && !ended; n++ {
					cuts++
					if power {
						clear(w.opened)
						w.busy = ""
						w.open = make([]bool, 3)
					}
					m = New(w)
					w.fuse = []int{at%7 + 1, at%11 + 3, 0}[n]
					if !run(func() {
						m.Boot(true)
						if p := m.get("tank"); w.opened["77"] == "" {
							if !p.Locked {
								t.Fatalf("%s cut at %d (power %v): not opened: %+v", cmd, at, power, p)
							}
							if err := do(m, CmdOpen, Args{Name: "tank", Key: key}); err != nil {
								t.Fatalf("%s cut at %d (power %v): %v\n%+v\n%+v %+v", cmd, at, power, err, p, w.stored[0], w.stored[0].Change)
							}
						}
						if m.changing("tank") != nil {
							do(m, cmd, Args{Name: "tank", Key: key})
							ticks()
						}
					}) {
						break
					}
				}
				w.fuse = 0
				p := m.get("tank")
				if w.stored[0].Change == nil && w.stored[0].Vault != encrypt && !ended {
					continue // cut before it was noted at all
				}
				if w.opened["77"] == "" || w.stored[0].Change != nil || p.Degraded || len(p.Problems) > 0 || w.stored[0].Vault != encrypt {
					t.Fatalf("%s cut at %d (power %v): %+v %+v", cmd, at, power, w.stored[0], p)
				}
				for i := range w.on {
					if w.crypt[i] != encrypt || !w.full[i] || !w.empty[i] {
						t.Fatalf("%s cut at %d (power %v): drive %d: %+v", cmd, at, power, i, w)
					}
				}
			}
		}
	}
	t.Logf("%d cuts", cuts)
}
