package array

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/luks"
)

type Secret = luks.Secret

// CryptHost is what encrypted disks need from the rest of the computer. Everything
// goes through the array's own device while the array runs, so parity stays right.
type CryptHost interface {
	// Vaults lists the encrypted disks of the array.
	Vaults(*driver.Status) ([]Vault, error)
	Try(s *driver.Status, slot int, key Secret) error // ErrKey if it's the wrong one
	// Hold keeps a key in memory. Mount and Format use it. An empty one forgets all.
	Hold(Secret)
	Keys() []Secret
	AddKey(s *driver.Status, slot int, old, new Secret) error
	DropKey(s *driver.Status, slot int, key Secret) error
	// Header reads what is needed to open a disk whose beginning was lost.
	// Its name is a random one that the disk got when it was encrypted.
	Header(s *driver.Status, slot int) (b []byte, name string, err error)
	// Fits reports whether a header from a file opens the disk with a key, what is
	// inside, and the header's name. It changes nothing.
	Fits(s *driver.Status, slot int, header []byte, key Secret) (fs, name string, err error)
	PutHeader(s *driver.Status, slot int, header []byte) error
}

// Vault is an encrypted disk.
type Vault struct {
	Slot int
	Open bool
	// Damaged means that it was encrypted, but its header can't be used any more.
	Damaged bool
}

var (
	// ErrKey means that a key doesn't open a disk.
	ErrKey = luks.ErrKey
	// ErrLocked means that something has to wait until a disk is unlocked.
	ErrLocked = errors.New("the disk is encrypted and locked. This goes on once it's unlocked")
)

// encryption is the part of the memo about encrypted disks.
type encryption struct {
	// Headers says when each disk's header was last backed up, by disk ID, and Keyed
	// when its keys last changed.
	Headers map[string]time.Time `json:"headers,omitempty"`
	Keyed   map[string]time.Time `json:"keyed,omitempty"`
	// Names are those of the headers that were backed up, by disk ID.
	Names map[string]string `json:"names,omitempty"`
}

func slotsOf(vs []Vault, f func(Vault) bool) (out []int) {
	for _, v := range vs {
		if f(v) {
			out = append(out, v.Slot)
		}
	}
	return out
}

func planUnlock(e *Engine, v View, a Args) (*draft, error) {
	no := func(why ...string) (*draft, error) { return nil, refuse(CmdUnlock, why...) }
	if len(a.Key) == 0 {
		return no("give the passphrase or key")
	}
	vs, err := e.host.Vaults(v.Status)
	if err != nil {
		return nil, err
	}
	locked := slotsOf(vs, func(x Vault) bool { return !x.Open && !x.Damaged })
	if len(locked) == 0 {
		if m, err := e.notes(); err == nil && m.Recrypt != nil && e.host.Try(v.Status, m.Recrypt.Slot, a.Key) == nil {
			key := slices.Clone(a.Key)
			return &draft{steps: []step{{text: "Keep the key in memory, and go on with " + m.Recrypt.String(), do: func() error { e.host.Hold(key); return nil }}}}, nil
		}
		if len(vs) == 0 {
			return no("no disk of the array is encrypted")
		}
		return no("no disk is locked")
	}
	ok := false
	for _, i := range locked {
		if err := e.host.Try(v.Status, i, a.Key); err == nil {
			ok = true
			break
		} else if !errors.Is(err, ErrKey) {
			return nil, err
		}
	}
	if !ok {
		return no("that key doesn't open any of the locked disks")
	}
	key := slices.Clone(a.Key)
	d := &draft{risks: []string{"The key is kept in memory only, until the server restarts or \"lock\" is used"}}
	if v.Status.State != driver.Started {
		d.steps = []step{{text: "Keep the key in memory. " + capital(names(locked)) + " will be unlocked when the array is started", do: func() error { e.host.Hold(key); return nil }}}
		return d, nil
	}
	d.steps = []step{{text: "Unlock " + names(locked) + ", and mount what is inside", do: func() error {
		e.host.Hold(key)
		if err := e.mount(e.host.Maintenance()); err != nil {
			return err
		}
		return e.with(func(s *driver.Status) error {
			vs, err := e.host.Vaults(s)
			if err == nil && len(slotsOf(vs, func(x Vault) bool { return x.Open && slices.Contains(locked, x.Slot) })) == 0 {
				err = errors.New("the key is right, but no disk could be unlocked")
			}
			return err
		})
	}}}
	return d, nil
}

func planLock(e *Engine, v View, _ Args) (*draft, error) {
	if len(e.host.Keys()) == 0 {
		return nil, refuse(CmdLock, "no key is in memory")
	}
	return &draft{steps: []step{{text: "Forget the key. Encrypted disks stay locked until it's given again", do: func() error { e.host.Hold(nil); return nil }}}}, nil
}

// planChangeKey gives every encrypted disk a new key. The old one is removed only
// after the new one has been tried on every disk, so that a power cut never leaves a
// disk that neither opens.
func planChangeKey(e *Engine, v View, a Args) (*draft, error) {
	no := func(why ...string) (*draft, error) { return nil, refuse(CmdChangeKey, why...) }
	switch {
	case len(a.Key) == 0 || len(a.NewKey) == 0:
		return no("give both the present key and the new one")
	case bytes.Equal(a.Key, a.NewKey):
		return no("the new key is the same as the old one")
	case len(a.NewKey) < 8:
		return no("the new key is too short. Use at least 8 characters")
	}
	m, err := e.notes()
	if err != nil {
		return no(err.Error())
	}
	if bad := others(v.Status, m, -1); len(bad) > 0 {
		return no("every disk has to be in order first, or one might keep the old key: " + strings.Join(bad, ", and "))
	}
	vs, err := e.host.Vaults(v.Status)
	if err != nil {
		return nil, err
	}
	if len(vs) == 0 {
		return no("no disk of the array is encrypted")
	}
	if bad := slotsOf(vs, func(x Vault) bool { return x.Damaged }); len(bad) > 0 {
		return no("the header of " + names(bad) + " is damaged. Restore it first")
	}
	all := slotsOf(vs, func(Vault) bool { return true })
	var todo, both []int // both: an earlier change was cut short
	for _, i := range all {
		e1 := e.host.Try(v.Status, i, a.NewKey)
		if e1 != nil && !errors.Is(e1, ErrKey) {
			return nil, e1
		}
		e2 := e.host.Try(v.Status, i, a.Key)
		if e2 != nil && !errors.Is(e2, ErrKey) {
			return nil, e2
		}
		switch {
		case e1 != nil && e2 != nil:
			return no("neither key opens " + SlotName(i))
		case e1 != nil:
			todo = append(todo, i)
		case e2 == nil:
			both = append(both, i)
		}
	}
	old := append(slices.Clone(todo), both...)
	if len(old) == 0 {
		return no("every encrypted disk opens with the new key already")
	}
	from, to := slices.Clone(a.Key), slices.Clone(a.NewKey)
	noted := func(s *driver.Status, slots []int) error {
		return e.keep(func(m *memo) {
			if m.Keyed == nil {
				m.Keyed = map[string]time.Time{}
			}
			for _, i := range slots {
				m.Keyed[s.Slot[i].ID] = e.Now().UTC()
			}
		})
	}
	d := &draft{estimate: time.Duration(len(all)*8) * time.Second, erases: []string{"The old key. Once this is done it no longer opens these disks"}, risks: []string{
		"If this is cut short, some disks open with both keys. Nothing is lost, and the same command finishes it",
		"Every earlier backup of a header still opens its disk with the old key. If the old key may be known to someone, destroy those backups",
		"Back up the headers again afterwards. Without its header a disk can't be read by anyone"}}
	if none := unsaved(v.Status, m, all); len(none) > 0 {
		d.risks = append(d.risks, "There is no up-to-date backup of the header of "+names(none)+". Make one first: this changes the headers")
	}
	if e.Learn != nil {
		d.steps = append(d.steps, step{text: "Give the new key to the other ways to unlock, if there are any", do: func() error {
			if err := e.Learn(to); err != nil {
				return untouched{err}
			}
			return nil
		}})
	}
	if len(todo) > 0 {
		d.steps = append(d.steps, step{text: "Add the new key to " + names(todo), do: func() error {
			return e.with(func(s *driver.Status) error {
				for _, i := range todo {
					if err := noted(s, []int{i}); err != nil {
						return err
					}
					if err := e.host.AddKey(s, i, from, to); err != nil {
						return fmt.Errorf("%s: %w", SlotName(i), err)
					}
				}
				return nil
			})
		}})
	}
	d.steps = append(d.steps, step{text: "Try the new key on " + names(all), do: func() error {
		return e.with(func(s *driver.Status) error {
			for _, i := range all {
				if err := e.host.Try(s, i, to); err != nil {
					return fmt.Errorf("%s: %w. The old key still works", SlotName(i), err)
				}
			}
			e.host.Hold(to)
			return nil
		})
	}}, step{text: "Remove the old key from " + names(old), do: func() error {
		return e.with(func(s *driver.Status) error {
			if err := noted(s, old); err != nil {
				return err
			}
			for _, i := range old {
				if err := e.host.Try(s, i, to); err != nil { // never the last one
					return fmt.Errorf("%s: %w. The old key still works", SlotName(i), err)
				}
				if err := e.host.DropKey(s, i, from); err != nil {
					return fmt.Errorf("%s: %w", SlotName(i), err)
				}
			}
			e.host.Hold(nil)
			e.host.Hold(to)
			return nil
		})
	}})
	return d, nil
}

// unsaved lists encrypted disks without a header backup that is up to date.
func unsaved(s *driver.Status, m memo, slots []int) (out []int) {
	for _, i := range slots {
		id := s.Slot[i].ID
		if at, ok := m.Headers[id]; !ok || !at.After(m.Keyed[id]) {
			out = append(out, i)
		}
	}
	return out
}

// Header returns a backup of an encrypted disk's header, for its owner to keep away
// from the server. It isn't stored here. Together with the key it opens the disk.
func (e *Engine) Header(slot int) ([]byte, error) {
	if !e.take("") {
		return nil, ErrBusy
	}
	defer e.change.Unlock()
	s, err := e.g.Status()
	if err != nil {
		return nil, err
	}
	vs, err := e.host.Vaults(s)
	if err != nil {
		return nil, err
	}
	if m, err := e.notes(); err == nil && m.Recrypt != nil && m.Recrypt.Slot == slot {
		return nil, errors.New(m.Recrypt.String() + " has to end first. A backup from now would be useless then")
	}
	if !slices.ContainsFunc(vs, func(x Vault) bool { return x.Slot == slot && !x.Damaged }) {
		return nil, fmt.Errorf("%s isn't encrypted, or its header is damaged", SlotName(slot))
	}
	b, name, err := e.host.Header(s, slot)
	if err != nil {
		return nil, err
	}
	return b, e.keep(func(m *memo) {
		if m.Headers == nil {
			m.Headers = map[string]time.Time{}
		}
		if m.Names == nil {
			m.Names = map[string]string{}
		}
		m.Headers[s.Slot[slot].ID], m.Names[s.Slot[slot].ID] = e.Now().UTC(), name
	})
}

// planPutHeader brings back a header from a backup. Only one that demonstrably opens
// this disk is accepted.
func planPutHeader(e *Engine, v View, a Args) (*draft, error) {
	no := func(why ...string) (*draft, error) { return nil, refuse(CmdHeaderRestore, why...) }
	slot, err := dataDisk(CmdHeaderRestore, v.Status, a.Slot)
	if err != nil {
		return nil, err
	}
	if a.From == "" || len(a.From) > 500 {
		return no("say which file holds the backup of the header")
	}
	if len(a.Key) == 0 {
		return no("give the key that the disk had when the backup was made")
	}
	vs, err := e.host.Vaults(v.Status)
	if err != nil {
		return nil, err
	}
	name, good := SlotName(slot), false
	for _, x := range vs {
		if x.Slot == slot {
			if x.Open {
				return no(name + " is unlocked and works")
			}
			good = !x.Damaged
		}
	}
	for _, d := range e.host.Disks(v.Status) {
		if d.Slot == slot && d.Where != "" {
			return no(name + " is in use")
		}
	}
	// Read once: the file could be another one by the time the plan is confirmed.
	var b []byte
	if i, err := os.Stat(a.From); err != nil {
		return no(err.Error())
	} else if !i.Mode().IsRegular() || i.Size() > 64<<20 {
		return no("that file isn't a backup of a header")
	} else if b, err = os.ReadFile(a.From); err != nil {
		return no(err.Error())
	}
	fs, header, err := e.host.Fits(v.Status, slot, b, a.Key)
	if errors.Is(err, ErrKey) {
		return no("that key doesn't open the backup")
	} else if err != nil {
		return nil, err
	}
	m, err := e.notes()
	if err != nil {
		return no(err.Error())
	}
	inside := "there is " + fs + " inside"
	risks := []string{"The disk then opens with the keys it had when the backup was made, and no others"}
	if fs == "" && header != "" && m.Names[v.Status.Slot[slot].ID] == header {
		// More than the header was lost, but it's certainly this disk's own.
		inside = "it's the header that this disk had"
		risks = append(risks, "The beginning of the filesystem inside is damaged too. Check the disk after unlocking it, and don't format it")
	} else if fs == "" {
		return no("with that header, nothing readable appears on " + name + ". It belongs to another disk, or the disk was encrypted anew since")
	}
	d := &draft{erases: []string{"The present header of " + name}, risks: risks}
	if good {
		d.risks = append(d.risks, "The present header looks undamaged. If the disk only has another key than you thought, don't do this")
	}
	d.steps = []step{{text: fmt.Sprintf("Write the header from the backup to %s. It was tried first, and opens the disk: %s", name, inside), do: func() error {
		return e.with(func(s *driver.Status) error {
			if err := e.keep(func(m *memo) {
				if m.Keyed == nil {
					m.Keyed = map[string]time.Time{}
				}
				m.Keyed[s.Slot[slot].ID] = e.Now().UTC()
				delete(m.Exams, slot)
			}); err != nil {
				return untouched{err}
			}
			return e.host.PutHeader(s, slot, b)
		})
	}}}
	return d, nil
}

// sealed says what people should know about encrypted disks.
func (e *Engine) sealed(s *driver.Status) (out []Fault) {
	m, err := e.notes()
	if err != nil || s == nil {
		return nil
	}
	for i, d := range s.Slot {
		at, changed := m.Keyed[d.ID]
		if d.ID == "" || !changed || m.Headers[d.ID].After(at) {
			continue
		}
		out = append(out, Fault{Slot: i, ID: d.ID, Text: fmt.Sprintf("The keys of %s (%s) were changed, and its header hasn't been backed up since. If the beginning of the disk is lost, nobody can read the rest without that backup", SlotName(i), d.ID)})
	}
	return out
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
