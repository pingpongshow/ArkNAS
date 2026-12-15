package array

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/driver"
)

// RecryptHost adds encryption to a disk that holds files, and takes it away. Everything
// goes through the array's own device, so parity stays right, and it even goes on with a
// disk that failed. See the package recrypt.
type RecryptHost interface {
	// Shrink makes room for a header behind the filesystem of a mounted disk.
	Shrink(s *driver.Status, slot int) error
	Widen(s *driver.Status, slot int) error
	// Stow keeps what Turn overwrites, and Undo brings that back. They need a disk that
	// isn't mounted.
	Stow(s *driver.Status, slot int, encrypt bool) error
	Turn(s *driver.Status, slot int, encrypt bool, key Secret) error
	Undo(s *driver.Status, slot int, encrypt bool) error
	// Convert begins the long part on a mounted disk. It ends when the disk is unmounted.
	Convert(s *driver.Status, slot int, encrypt bool, key Secret) error
	Converted(s *driver.Status, slot int, encrypt bool) (Turned, error)
	// Tidy removes the rest of the encryption from a disk that isn't mounted.
	Tidy(s *driver.Status, slot int) error
}

// Turned is how far the long part is.
type Turned struct {
	Running, Done bool
	Percent       int
	Why           string // why it ended early
}

// Recrypt is a disk whose encryption is being added or taken away. It belongs to the
// slot: if the disk is replaced meanwhile, the new one gets the same contents.
type Recrypt struct {
	Slot  int       `json:"slot"`
	What  string    `json:"what"`  // "encrypt" or "decrypt"
	Stage string    `json:"stage"` // what was being done
	Began time.Time `json:"began"`

	Percent int    `json:"-"`
	Why     string `json:"-"` // why it waits
}

// Until the last stage, nobody has used the filesystem since it began, so that everything
// can be brought back.
const (
	stowing = "stow"
	turning = "turn"
	running = "run"
)

func (r *Recrypt) String() string {
	if r.What == "encrypt" {
		return "encrypting " + SlotName(r.Slot)
	}
	return "taking the encryption away from " + SlotName(r.Slot)
}

func planEncrypt(e *Engine, v View, a Args) (*draft, error) { return planRecrypt(e, v, a, true) }
func planDecrypt(e *Engine, v View, a Args) (*draft, error) { return planRecrypt(e, v, a, false) }

func planRecrypt(e *Engine, v View, a Args, encrypt bool) (*draft, error) {
	cmd, what := CmdDiskDecrypt, "decrypt"
	if encrypt {
		cmd, what = CmdDiskEncrypt, "encrypt"
	}
	no := func(why ...string) (*draft, error) { return nil, refuse(cmd, why...) }
	slot, err := dataDisk(cmd, v.Status, a.Slot)
	if err != nil {
		return nil, err
	}
	m, err := e.notes()
	if err != nil {
		return no(err.Error())
	}
	name := SlotName(slot)
	switch {
	case m.Recrypt != nil:
		return no(m.Recrypt.String() + " has to end first")
	case m.Removing != nil || m.Swap != nil || m.Adding != nil && !m.Adding.Closed:
		return no("another disk is being added or removed. Finish that first")
	}
	if bad := others(v.Status, m, -1); len(bad) > 0 {
		return no("every disk has to be in order first, but " + strings.Join(bad, ", and "))
	}
	if hasParity(v.Status) {
		if why, err := e.stale(); err != nil {
			return nil, err
		} else if why != "" {
			return no("parity has to be right first. " + why)
		}
	}
	vs, err := e.host.Vaults(v.Status)
	if err != nil {
		return nil, err
	}
	var rest []int
	have := slices.IndexFunc(vs, func(x Vault) bool { return x.Slot == slot })
	for _, x := range vs {
		if x.Slot != slot && !x.Damaged {
			rest = append(rest, x.Slot)
		}
	}
	switch {
	case encrypt && have >= 0:
		return no(name + " is encrypted already")
	case !encrypt && have < 0:
		return no(name + " isn't encrypted")
	case len(a.Key) == 0 && encrypt:
		return no("a key is needed")
	case len(a.Key) == 0:
		return no("its key is needed")
	case encrypt && len(a.Key) < 8:
		return no("the key is too short. Use at least 8 characters")
	}
	for _, d := range e.host.Disks(v.Status) {
		if d.Slot == slot && d.Where == "" {
			return no(name + " has to be mounted first. " + d.Detail)
		} else if d.Slot == slot && d.FS != "xfs" && d.FS != "btrfs" {
			return no("that isn't possible with " + d.FS)
		}
	}
	if !encrypt {
		rest = []int{slot}
	}
	for _, i := range rest { // Unraid knows only one key for all of them
		if err := e.host.Try(v.Status, i, a.Key); errors.Is(err, ErrKey) && encrypt {
			return no("use the same key as the other encrypted disks. This one doesn't open " + SlotName(i))
		} else if errors.Is(err, ErrKey) {
			return no("that key doesn't open " + name)
		} else if err != nil {
			return nil, err
		}
	}

	key := slices.Clone(a.Key)
	r := Recrypt{Slot: slot, What: what}
	d := &draft{estimate: 4 * estimate(v.Status.Slot[slot].SizeKB), risks: []string{
		"Have a backup of everything that you can't replace, as before any change of this kind"}}
	if encrypt {
		d.risks = append(d.risks, "Without the key, nobody can ever read this disk again. Keep a copy of it somewhere else",
			"Afterwards, back up the header of the disk. Without it, its files are lost")
	} else {
		d.risks = append(d.risks, "Afterwards, whoever has the disk can read its files")
	}
	d.risks = append(d.risks, "It's slow, because parity is written too. It goes on after a restart, as soon as the disk is unlocked",
		"Don't start this array with another system before it has ended")
	// One step, so that nothing has to be settled if it can't even begin, such as while a
	// program uses the disk.
	first := fmt.Sprintf("Make the filesystem on %s 48 MB smaller, unmount the disk for about a minute, prepare it, and mount it again. Programs must not use it then", name)
	if encrypt && e.Learn != nil {
		first += ". The other ways to unlock get the key too, if there are any"
	}
	d.steps = append(d.steps,
		step{text: first, expect: Started, do: func() error {
			if encrypt && e.Learn != nil {
				if err := e.Learn(key); err != nil {
					return untouched{err}
				}
			}
			if err := e.with(func(s *driver.Status) error {
				if err := e.host.Shrink(s, slot); err != nil {
					return errors.Join(err, e.host.Widen(s, slot))
				}
				return nil
			}); err != nil {
				return untouched{err}
			}
			return e.turn(r, key)
		}},
		step{text: map[bool]string{true: "Encrypt everything on it", false: "Decrypt everything on it"}[encrypt] + ". It can be used meanwhile", do: func() error {
			return e.with(func(s *driver.Status) error { return e.host.Convert(s, slot, encrypt, key) })
		}})
	return d, nil
}

// turn puts the header in place while the disk isn't mounted.
func (e *Engine) turn(r Recrypt, key Secret) error {
	encrypt := r.What == "encrypt"
	stage := func(s string) error {
		r.Stage = s
		return e.keep(func(m *memo) { x := r; m.Recrypt = &x })
	}
	err := e.with(func(s *driver.Status) error { return e.host.Release(s, r.Slot) })
	if err != nil {
		return untouched{errors.Join(err, e.with(func(s *driver.Status) error { return e.host.Widen(s, r.Slot) }))}
	}
	e.host.Hold(key)
	r.Began = e.Now().UTC()
	err = stage(stowing)
	if err == nil {
		err = e.with(func(s *driver.Status) error { return e.host.Stow(s, r.Slot, encrypt) })
	}
	if err == nil {
		err = stage(turning)
	}
	if err == nil {
		err = e.with(func(s *driver.Status) error { return e.host.Turn(s, r.Slot, encrypt, key) })
	}
	if err == nil {
		err = stage(running)
	}
	if err != nil { // mount brings everything back
		if e2 := e.mount(false); e2 != nil {
			return errors.Join(err, e2)
		}
		return untouched{err}
	}
	return e.mount(false)
}

// mend undoes a change of encryption that was cut short before the disk was mounted
// again. It comes before any disk is mounted. slot is -1 if there was nothing.
func (e *Engine) mend(s *driver.Status) (slot int, err error) {
	m, err := e.notes()
	if err != nil || m.Recrypt == nil || m.Recrypt.Stage == running {
		return -1, err
	}
	r := m.Recrypt
	if m.Hold != nil {
		return -1, fmt.Errorf("%s was cut short, and can't be undone while nothing may be written", r)
	}
	if r.Stage == turning { // before that, only free space was written to
		if err := e.host.Undo(s, r.Slot, r.What == "encrypt"); err != nil {
			return -1, fmt.Errorf("%s was cut short, and can't be undone: %w", r, err)
		}
	}
	return r.Slot, e.keep(func(m *memo) { m.Recrypt = nil })
}

// conflicts says why a command has to wait for a change of encryption, or "".
func (r *Recrypt) conflicts(c Command) string {
	switch c {
	case CmdDiskRemove, CmdDiskFormat, CmdHeaderRestore, CmdChangeKey, CmdDiskRepair, CmdParitySwap, CmdDiskAdd, CmdConfigNew, CmdConfigRestore:
		return r.String() + " has to end first"
	}
	return ""
}

// goOnRecrypting continues after a restart, and finishes. Tick calls it.
func (e *Engine) goOnRecrypting(s *driver.Status) error {
	m, err := e.notes()
	if err != nil || m.Recrypt == nil || m.Recrypt.Stage != running || m.Hold != nil || s.State != driver.Started || e.host.Maintenance() {
		return err
	}
	r := *m.Recrypt
	encrypt := r.What == "encrypt"
	t, err := e.host.Converted(s, r.Slot, encrypt)
	if err != nil {
		return err
	}
	r.Percent = t.Percent
	defer func() { x := r; e.recrypting.Store(&x) }()
	if t.Running {
		return nil
	}
	if bad := others(s, m, -1); len(bad) > 0 {
		r.Why = "It waits until every disk is in order: " + strings.Join(bad, ", and ")
		return nil
	}
	if t.Done {
		return e.recrypted(s, &r)
	}
	if t.Why != "" { // unlocking it again puts it in order
		r.Why = "It was interrupted (" + t.Why + "), and tries again as soon as no program uses the disk"
		if e.Now().Sub(e.retried) < time.Minute {
			return nil
		}
		e.retried = e.Now()
		if err := e.host.Release(s, r.Slot); err != nil {
			return nil
		}
		if err := e.mount(false); err != nil {
			return err
		}
	}
	for _, k := range e.host.Keys() {
		if e.host.Try(s, r.Slot, k) != nil {
			continue
		}
		vs, err := e.host.Vaults(s)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(vs, func(x Vault) bool { return x.Slot == r.Slot && x.Open }) {
			if err := e.mount(false); err != nil {
				return err
			}
		}
		return e.host.Convert(s, r.Slot, encrypt, k)
	}
	r.Why = "It needs the key to go on. Use \"unlock\""
	return nil
}

// recrypted ends the change. Every part of it can be repeated.
func (e *Engine) recrypted(s *driver.Status, r *Recrypt) error {
	id := s.Slot[r.Slot].ID
	if r.What == "encrypt" {
		return e.keep(func(m *memo) {
			m.Recrypt = nil
			if m.Keyed == nil {
				m.Keyed = map[string]time.Time{}
			}
			m.Keyed[id] = e.Now().UTC()
			delete(m.Headers, id)
		})
	}
	if err := e.host.Release(s, r.Slot); err != nil {
		r.Why = "Its encryption is gone. That is finished as soon as no program uses the disk for a moment"
		return nil
	}
	err := e.host.Tidy(s, r.Slot)
	if e2 := e.mount(false); err != nil || e2 != nil {
		return errors.Join(err, e2)
	}
	if err := e.host.Widen(s, r.Slot); err != nil {
		return err
	}
	return e.keep(func(m *memo) {
		m.Recrypt = nil
		delete(m.Keyed, id)
		delete(m.Headers, id)
		delete(m.Names, id)
	})
}

func (e *Engine) recryptingSlot(slot int) bool {
	m, err := e.notes()
	return err != nil || m.Recrypt != nil && m.Recrypt.Slot == slot
}
