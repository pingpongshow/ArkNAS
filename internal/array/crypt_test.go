package array

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/driver"
)

// safe is the test computer's encrypted disks. Only their keys are simulated.
type safe struct {
	boxes map[int]*box
	ring  []Secret
}

type box struct {
	keys          []string
	open, damaged bool
	hollow        bool // the beginning of the filesystem inside is gone too
}

func (w *world) lockAll() {
	for _, b := range w.boxes {
		b.open = false
	}
}

func (w *world) unlockAll() {
	for _, b := range w.boxes {
		for _, k := range w.ring {
			b.open = b.open || !b.damaged && slices.Contains(b.keys, string(k))
		}
	}
}

func (w *world) Vaults(*driver.Status) (out []Vault, _ error) {
	for i := range 29 {
		if b := w.boxes[i]; b != nil {
			out = append(out, Vault{i, b.open, b.damaged})
		}
	}
	return out, nil
}

func (w *world) Try(_ *driver.Status, slot int, key Secret) error {
	if b := w.boxes[slot]; b == nil || b.damaged {
		return errors.New("no header")
	} else if !slices.Contains(b.keys, string(key)) {
		return ErrKey
	}
	return nil
}

func (w *world) Hold(k Secret) {
	if len(k) == 0 {
		w.ring = nil
	} else {
		w.ring = append(slices.DeleteFunc(w.ring, func(x Secret) bool { return string(x) == string(k) }), slices.Clone(k)) // as on the real one
	}
}
func (w *world) Keys() []Secret { return w.ring }

func (w *world) AddKey(s *driver.Status, slot int, old, new Secret) error {
	w.spark()
	if err := w.Try(s, slot, old); err != nil {
		return err
	}
	w.boxes[slot].keys = append(w.boxes[slot].keys, string(new))
	w.spark()
	return nil
}

func (w *world) DropKey(s *driver.Status, slot int, key Secret) error {
	w.spark()
	b := w.boxes[slot]
	if len(b.keys) < 2 {
		return errors.New("test: the last key would be gone")
	}
	b.keys = slices.DeleteFunc(b.keys, func(k string) bool { return k == string(key) })
	w.spark()
	return nil
}

func (w *world) Header(_ *driver.Status, slot int) ([]byte, string, error) {
	b, err := json.Marshal(append([]string{fmt.Sprint(slot)}, w.boxes[slot].keys...))
	return b, fmt.Sprint(slot), err
}

func (w *world) read(b []byte) (k []string) {
	json.Unmarshal(b, &k)
	return k
}

func (w *world) Fits(_ *driver.Status, slot int, file []byte, key Secret) (string, string, error) {
	k := w.read(file)
	if len(k) == 0 {
		return "", "", errors.New("that isn't a backup of a header")
	}
	if !slices.Contains(k[1:], string(key)) {
		return "", "", ErrKey
	}
	if k[0] != fmt.Sprint(slot) || w.boxes[slot].hollow {
		return "", k[0], nil
	}
	return "xfs", k[0], nil
}

func (w *world) PutHeader(_ *driver.Status, slot int, file []byte) error {
	w.boxes[slot].keys, w.boxes[slot].damaged = w.read(file)[1:], false
	return nil
}

const (
	oldKey = "correct horse battery"
	newKey = "staple and some more"
)

// vaults is an array in which some disks are encrypted.
func vaults(t testing.TB, slots ...int) *world {
	w := newWorld(t, 0, 1, 2, 3)
	w.boxes = map[int]*box{}
	for _, i := range slots {
		w.boxes[i] = &box{keys: []string{oldKey}}
	}
	w.create(t)
	return w
}

// silent looks for the keys wherever something is stored or shown.
func (w *world) silent(t testing.TB) {
	t.Helper()
	d, err := w.e.Diagnostics()
	must(t, err)
	v := w.e.View()
	j, err := json.Marshal(v)
	must(t, err)
	h, _ := json.Marshal(w.e.History())
	for what, text := range map[string]string{"the report": string(d), "the status": fmt.Sprintf("%v %+v %#v", v, v, v) + string(j), "the journal": string(h) + fmt.Sprintf("%+v", w.e.History()),
		"the journal's file": string(w.store.b[:]), "the notes": string(w.notes) + string(w.ledger), "the array file": string(w.file)} {
		for _, k := range []string{oldKey, newKey, "horse", "staple", fmt.Sprint([]byte(oldKey))[1:20]} {
			if strings.Contains(text, k) {
				t.Error("a key is in ", what)
			}
		}
	}
}

func TestSecret(t *testing.T) {
	a := Args{Slot: "disk 1", Key: Secret(oldKey), NewKey: Secret(newKey)}
	p := &pending{Plan: Plan{Args: a}}
	b, err := json.Marshal(struct {
		A Args
		K Secret
	}{a, a.Key})
	must(t, err)
	for _, s := range []string{string(b), fmt.Sprint(a), fmt.Sprintf("%v %+v %#v", a, a, a), fmt.Sprintf("%s %x %q %d %#v %v", a.Key, a.Key, a.Key, a.Key, a.Key, &a.Key), fmt.Sprintf("%+v %+v", p, *p)} {
		if strings.Contains(s, "horse") || strings.Contains(s, "staple") || strings.Contains(s, "636f7272") || strings.Contains(s, "99 111 114") {
			t.Error("shown: ", s)
		}
	}
}

func TestUnlock(t *testing.T) {
	w := vaults(t, 1, 3)
	w.refuses(t, "give the passphrase", CmdUnlock, Args{})
	w.refuses(t, "doesn't open any", CmdUnlock, Args{Key: Secret("wrong horse battery")})
	must(t, w.do(CmdStart, Args{}))
	if w.boxes[1].open {
		t.Error("open without a key")
	}
	p := w.plan(t, CmdUnlock, Args{Key: Secret(oldKey)})
	if !strings.Contains(p.Steps[0], "Unlock disk 1 and disk 3") {
		t.Errorf("%q", p.Steps)
	}
	must(t, w.e.Confirm(p.Token))
	if !w.boxes[1].open || !w.boxes[3].open {
		t.Error("still locked")
	}
	w.refuses(t, "no disk is locked", CmdUnlock, Args{Key: Secret(oldKey)})
	w.silent(t)
	// The key stays for the next start, until it's forgotten or the server restarts.
	must(t, w.do(CmdStop, Args{}))
	w.lockAll()
	must(t, w.do(CmdStart, Args{}))
	if !w.boxes[1].open {
		t.Error("locked although the key is in memory")
	}
	must(t, w.do(CmdLock, Args{}))
	w.refuses(t, "no key is in memory", CmdLock, Args{})
	// Given while the array is stopped.
	must(t, w.do(CmdStop, Args{}))
	w.lockAll()
	must(t, w.do(CmdUnlock, Args{Key: Secret(oldKey)}))
	must(t, w.do(CmdStart, Args{}))
	if !w.boxes[3].open {
		t.Error("locked although the key was given before the start")
	}
	w.boot(t)
	if len(w.ring) != 0 {
		t.Error("the key survived a restart")
	}
	w = vaults(t)
	w.refuses(t, "no disk of the array is encrypted", CmdUnlock, Args{Key: Secret(oldKey)})
	// Reading isn't writing: it's allowed after failures, too.
	w = vaults(t, 1)
	must(t, w.do(CmdStart, Args{}))
	must(t, w.e.keep(func(m *memo) { m.Hold = &Hold{Kind: BeyondParity, Why: "Test."} }))
	must(t, w.do(CmdUnlock, Args{Key: Secret(oldKey)}))
	w.refuses(t, "nothing may be written", CmdChangeKey, Args{Key: Secret(oldKey), NewKey: Secret(newKey)})
}

func TestChangeKey(t *testing.T) {
	a := Args{Key: Secret(oldKey), NewKey: Secret(newKey)}
	cuts := 0
	for cut := 1; ; cut++ {
		w := vaults(t, 1, 2, 3)
		must(t, w.do(CmdStart, Args{}))
		if cut == 1 {
			w.refuses(t, "give both", CmdChangeKey, Args{Key: a.Key})
			w.refuses(t, "the same", CmdChangeKey, Args{Key: a.Key, NewKey: a.Key})
			w.refuses(t, "too short", CmdChangeKey, Args{Key: a.Key, NewKey: Secret("short")})
			w.refuses(t, "neither key opens", CmdChangeKey, Args{Key: Secret("not this one"), NewKey: a.NewKey})
			w.boxes[2].damaged = true
			w.refuses(t, "header of disk 2 is damaged", CmdChangeKey, a)
			w.boxes[2].damaged = false
			if p := w.plan(t, CmdChangeKey, a); !risky(p, "no up-to-date backup of the header of disk 1, disk 2 and disk 3") {
				t.Errorf("%q", p.Risks)
			}
			for i := 1; i < 4; i++ {
				_, err := w.e.Header(i)
				must(t, err)
			}
			p := w.plan(t, CmdChangeKey, a)
			if risky(p, "no up-to-date backup") {
				t.Errorf("%q", p.Risks)
			}
			t.Logf("%q\nerases %q\nrisks %q", p.Steps, p.Erases, p.Risks)
		}
		w.fuse = cut
		err := func() (err error) {
			defer func() {
				if r := recover(); r == errPower {
					err = errPower
				} else if r != nil {
					panic(r)
				}
			}()
			return w.do(CmdChangeKey, a)
		}()
		w.fuse = 0
		if err != nil && err != errPower {
			t.Fatal(cut, err)
		}
		if err == errPower {
			cuts++
			for i, b := range w.boxes {
				if !slices.Contains(b.keys, oldKey) && !slices.Contains(b.keys, newKey) {
					t.Fatalf("cut %d: nothing opens disk %d", cut, i)
				}
			}
			w.boot(t)
			must(t, w.e.Boot())
			if w.e.View().State == Unsettled {
				must(t, w.do(CmdSettle, Args{}))
			}
			must(t, w.do(CmdStart, Args{}))
			for w.sim.Advance(1000) {
			}
			var no *Refused
			if err := w.do(CmdChangeKey, a); err != nil && !(errors.As(err, &no) && strings.Contains(no.Reason, "already")) {
				t.Fatal(cut, err)
			}
		}
		for i, b := range w.boxes {
			if len(b.keys) != 1 || b.keys[0] != newKey {
				t.Fatalf("cut %d: disk %d opens with %q", cut, i, b.keys)
			}
		}
		w.silent(t)
		n := 0
		for _, f := range w.e.View().Faults {
			if strings.Contains(f.Text, "hasn't been backed up since") {
				n++
			}
		}
		if n != 3 {
			t.Errorf("cut %d: %d of 3 headers need a backup: %+v", cut, n, w.e.View().Faults)
		}
		w.now = w.now.Add(time.Second)
		if _, err := w.e.Header(1); err != nil || len(w.e.View().Faults) != 2 {
			t.Error("the backup isn't noted ", err)
		}
		if err == nil {
			break
		}
	}
	if cuts < 12 {
		t.Error("only ", cuts, " cuts")
	}
}

func TestHeaderRestore(t *testing.T) {
	w := vaults(t, 1, 2)
	f := t.TempDir() + "/header"
	must(t, w.do(CmdStart, Args{}))
	b, err := w.e.Header(1)
	must(t, err)
	must(t, os.WriteFile(f, b, 0o600))
	if _, err := w.e.Header(3); err == nil {
		t.Error("backed up the header of a disk that has none")
	}
	a := Args{Slot: "disk 1", From: f, Key: Secret(oldKey)}
	p := w.plan(t, CmdHeaderRestore, a)
	if !risky(p, "looks undamaged") {
		t.Errorf("%q", p.Risks)
	}
	w.refuses(t, "another disk", CmdHeaderRestore, Args{Slot: "disk 2", From: f, Key: Secret(oldKey)})
	w.boxes[1].damaged = true
	w.refuses(t, "doesn't open the backup", CmdHeaderRestore, Args{Slot: "disk 1", From: f, Key: Secret(newKey)})
	w.refuses(t, "which file", CmdHeaderRestore, Args{Slot: "disk 1", Key: Secret(newKey)})
	w.refuses(t, "give the key", CmdHeaderRestore, Args{Slot: "disk 1", From: f})
	w.boxes[1].hollow = true
	if p := w.plan(t, CmdHeaderRestore, a); !risky(p, "damaged too") {
		t.Errorf("%q", p.Risks)
	}
	w.boxes[2].damaged, w.boxes[2].hollow = true, true
	w.refuses(t, "another disk", CmdHeaderRestore, Args{Slot: "disk 2", From: f, Key: Secret(oldKey)})
	must(t, w.do(CmdHeaderRestore, a))
	must(t, w.do(CmdUnlock, Args{Key: Secret(oldKey)}))
	w.refuses(t, "unlocked and works", CmdHeaderRestore, a)
	w.silent(t)
}

func TestFormatEncrypted(t *testing.T) {
	w := vaults(t, 1)
	w.spare("N1", testKB)
	must(t, w.do(CmdDiskAdd, Args{Disk: "N1"}))
	for w.sim.Advance(1000) {
	}
	w.tick(t)
	a := Args{Slot: "disk 4", FS: "luks:xfs"}
	w.refuses(t, "needs a key", CmdDiskFormat, a)
	a.Key = Secret(newKey)
	w.refuses(t, "All encrypted disks have to have the same key", CmdDiskFormat, a)
	a.Key = Secret(oldKey)
	p := w.plan(t, CmdDiskFormat, a)
	if !risky(p, "Back up its header") {
		t.Errorf("%q", p.Risks)
	}
	must(t, w.e.Confirm(p.Token))
	w.silent(t)
}
