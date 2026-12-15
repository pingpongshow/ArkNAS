package array

import (
	"errors"
	"fmt"
	"strings"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/parttable"
)

// Swap is a new, larger disk that becomes parity, while the old parity disk takes the
// place of a data disk. Until the copy has been compared, the old parity disk is the
// only good one, and nothing may write to the array.
type Swap struct {
	Slot   int              `json:"slot"`   // the data disk that is replaced
	Parity int              `json:"parity"` // the parity slot
	OldID  string           `json:"old"`
	NewID  string           `json:"new"`
	Serial string           `json:"serial"`
	Layout parttable.Layout `json:"layout"`
	Job
}

func swapJob(m *memo) *Job {
	if m.Swap == nil {
		return nil
	}
	return &m.Swap.Job
}

const swapping = "swapping"

func planSwap(e *Engine, v View, a Args) (*draft, error) {
	no := func(why ...string) (*draft, error) { return nil, refuse(CmdParitySwap, why...) }
	slot, m, err := chosen(e, v, CmdParitySwap, a)
	if err != nil {
		return nil, err
	}
	if isParity(slot) {
		return no("choose the data disk to replace. The new disk becomes parity, and the old parity disk takes that place")
	}
	s, name := v.Status, SlotName(slot)
	par := -1
	for _, i := range []int{driver.SlotP, driver.SlotQ} {
		if s.Slot[i].SizeKB != 0 && fault(s, m, i) == "" && (par < 0 || s.Slot[i].SizeKB < s.Slot[par].SizeKB) {
			par = i // the smaller one is in the way
		}
	}
	if par < 0 {
		return no("the array has no parity disk that works")
	}
	old := s.Slot[par]
	c, err := e.offered(CmdParitySwap, v, m, a, false)
	if err != nil {
		return nil, err
	}
	lay, err := fit(c, false, old.SizeKB, 0)
	if err != nil {
		return no(err.Error())
	}
	if lay.KB() == old.SizeKB {
		return no("the new disk isn't larger than parity. Use \"disk replace\" instead")
	}

	d := &draft{erases: []string{erases(c), fmt.Sprintf("The old parity on %s, once its copy has been compared. Then %s is rebuilt on it", old.ID, name)}}
	d.estimate = 2*estimate(lay.KB()) + estimate(old.SizeKB)
	d.risks = e.advice(c)
	if why, err := e.stale(); err != nil {
		return nil, err
	} else if why != "" {
		d.risks = append(d.risks, why)
	}
	d.risks = append(d.risks, "The array can't be used while parity is copied and compared. Then it starts by itself",
		"If the copy is stopped or fails, the old parity disk is still as it was, and nothing is lost",
		fmt.Sprintf("If another disk fails before %s is rebuilt, the data of both can't be worked out any more, unless there is a second parity disk", name),
		"If this array came from another system, don't start it with that system's old stick afterwards. Its copy of the disk layout will be wrong, and using it could damage data")
	if was := m.Was[slot]; was != "" {
		d.risks = append(d.risks, fmt.Sprintf("The old disk (%s) isn't written to. Keep it as it is until the rebuild is done and the files have been checked", was))
	}
	d.steps = []step{
		{text: fmt.Sprintf("Start the array once without %s, check that its files can be read from parity, and stop it. Nothing is written to any disk", name), expect: Stopped,
			do: func() error { return e.without(slot, c) }},
		{text: fmt.Sprintf("Erase the disk %s and give it one partition for the array", c.Serial), expect: Stopped, do: func() error {
			if err := e.keep(func(m *memo) { delete(m.Wipes, c.ID) }); err != nil {
				return err
			}
			_, err := e.host.Prepare(c, lay)
			return err
		}},
		{text: fmt.Sprintf("Copy %s to it, and compare the two. After that the array starts by itself with the new parity disk, and %s is rebuilt on the old one", SlotName(par), name), expect: Stopped, do: func() error {
			if err := e.keep(func(m *memo) {
				m.Trial = nil // from here on "parity swap --stop" is the way back
				m.Swap = &Swap{Slot: slot, Parity: par, OldID: old.ID, NewID: c.ID, Serial: c.Serial, Layout: lay, Job: Job{Began: e.Now().UTC(), SizeKB: lay.KB()}}
			}); err != nil {
				return err
			}
			return e.goOnSwapping()
		}}}
	return d, nil
}

// swapped refuses everything that could change parity while it's being copied.
func (e *Engine) swapped(c Command) error {
	m, err := e.notes()
	if err != nil || m.Swap == nil {
		return nil
	}
	switch c {
	case CmdStatus, CmdSwitchBack, CmdSettle, CmdParitySwapStop, CmdDiskClear, CmdDiskClearStop, CmdDiskTest, CmdDiskTestStop:
		return nil
	}
	return refuse(c, "parity is being copied to a new disk, and nothing may change meanwhile. Wait for the end, or give it up with \"parity swap --stop\"")
}

// parts finds both disks of a swap, the old one through the array file.
func (e *Engine) parts(w *Swap) (from Member, to *Candidate, err error) {
	ms, err := e.host.Members()
	if err != nil {
		return from, nil, err
	}
	from, ok := ms[w.Parity]
	if !ok || from.ID != w.OldID {
		return from, nil, errors.New("the old parity disk isn't connected")
	}
	if to, err = e.host.Find(w.Serial); err != nil {
		return from, nil, err
	}
	if len(to.Refuse) > 0 {
		return from, nil, errors.New(strings.Join(to.Refuse, "; "))
	}
	if !to.Same(w.NewID) || to.Current == nil || to.Current.Start != w.Layout.Start || to.Current.Bytes != w.Layout.Bytes {
		return from, nil, errors.New("the new disk isn't as it was when the copy began")
	}
	return from, to, nil
}

// goOnSwapping continues the copy. If a disk isn't there, it waits for it.
func (e *Engine) goOnSwapping() error {
	m, err := e.notes()
	if err != nil || m.Swap == nil || !m.Swap.going() {
		return err
	}
	e.mu.Lock()
	on := e.active[swapping]
	e.mu.Unlock()
	if on || e.waits() {
		return nil
	}
	if s, err := e.g.Status(); err != nil || s.State == driver.Started {
		return err
	}
	from, to, err := e.parts(m.Swap)
	if err != nil {
		e.missing()
		return nil
	}
	e.background(swapping, swapJob, func(pos uint64, check bool, step func(uint64) error) error {
		return e.host.Copy(from, to, pos, check, step)
	})
	return nil
}

// endSwap uses the new parity disk once its copy has been compared. The daemon's
// clock calls it. e.change must be held.
func (e *Engine) endSwap() error {
	if err := e.settleLayout(); err != nil {
		return err
	}
	m, err := e.notes()
	if err != nil || m.Swap == nil || !m.Swap.Done {
		return err
	}
	w := m.Swap
	v := e.View()
	if v.State != Stopped && v.State != Changed && v.State != Unassigned || e.Finding() != "" || e.waits() {
		return nil
	}
	from, to, err := e.parts(w)
	if err != nil {
		e.missing()
		return nil // it waits for the disk
	}
	p := &pending{state: v.State, basis: fingerprint(v.Status), Plan: Plan{Command: CmdParitySwap, Args: Args{Slot: SlotName(w.Slot), Disk: w.Serial}}}
	name := SlotName(w.Slot)
	p.draft.steps = []step{
		{text: "Compare samples of both parity disks once more", do: func() error {
			// Since the copy the server may have been off, and the disks elsewhere.
			ok, err := e.host.Alike(from, to)
			if err == nil && !ok {
				err = errors.New("the old parity disk has changed since it was copied, so the copy is of no use")
			}
			if err != nil {
				why := shorten(err.Error())
				return untouched{errors.Join(err, e.keep(func(m *memo) { m.Swap.Done, m.Swap.Why = false, why }))}
			}
			return nil
		}},
		{text: fmt.Sprintf("Use the new disk as %s, and the old one as %s", SlotName(w.Parity), name), expect: Changed, do: func() error {
			lay := w.Layout
			lay.Kind = ""
			x, err := e.host.Prepare(to, lay) // writes nothing
			if err != nil {
				return err
			}
			x.ID = w.NewID
			ms, err := e.host.Members()
			if err != nil {
				return err
			}
			ms[w.Parity], ms[w.Slot] = x, from
			if err := e.give(ms); err != nil {
				return err
			}
			return e.with(func(s *driver.Status) error {
				if s.State != driver.SwapDisabled {
					return fmt.Errorf("%w: it says %s", ErrUncertain, s.State)
				}
				return nil
			})
		}},
		{text: "Start the array", do: func() error {
			if err := e.power(driver.SwapDisabled); err != nil {
				return err
			}
			if err := e.with(func(s *driver.Status) error {
				if p, d := s.Slot[w.Parity], s.Slot[w.Slot]; p.State != valid|enabled|active || p.ID != w.NewID || d.State != enabled|active || d.ID != w.OldID {
					return fmt.Errorf("%w: it didn't accept the new places of the disks", ErrUncertain)
				}
				return nil
			}); err != nil {
				return err
			}
			return e.keep(func(m *memo) { m.Swap = nil })
		}},
		{text: "Mount the disks", expect: Started, do: func() error { return e.mount(false) }},
		{text: "Rebuild " + name + " on the old parity disk", do: func() error { return e.rebuild([]int{w.Slot}) }},
	}
	if err := e.backup(v.Status); err != nil {
		return err
	}
	return e.run(p)
}

func planSwapStop(e *Engine, _ View, _ Args) (*draft, error) {
	m, err := e.notes()
	if err != nil {
		return nil, refuse(CmdParitySwapStop, err.Error())
	}
	w := m.Swap
	if w == nil {
		return nil, refuse(CmdParitySwapStop, "no parity disk is being copied")
	}
	return &draft{steps: []step{{text: "Give up the copy on " + w.NewID + ". The old parity disk is as it was", do: func() error {
		if err := e.keep(func(m *memo) { m.Swap = nil }); err != nil {
			return err
		}
		e.hush(swapping)()
		return nil
	}}}, risks: []string{SlotName(w.Slot) + " has no disk now. Its files come from parity until it's replaced"}}, nil
}
