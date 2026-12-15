package array

import (
	"fmt"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/superblock"
)

// Removing is a data disk that is filled with zeros so that it can leave the array
// while parity stays right.
type Removing struct {
	Slot int    `json:"slot"`
	ID   string `json:"id"`
	Job
}

func removingJob(m *memo) *Job {
	if m.Removing == nil {
		return nil
	}
	return &m.Removing.Job
}

const removing = "removing"

func planRemove(e *Engine, v View, a Args) (*draft, error) {
	no := func(why ...string) (*draft, error) { return nil, refuse(CmdDiskRemove, why...) }
	if !hasParity(v.Status) {
		return no("without parity a disk can simply be left out. Use \"config new\"")
	}
	slot, m, err := chosen(e, v, CmdDiskRemove, a)
	if err != nil {
		return nil, err
	}
	s, name := v.Status, SlotName(slot)
	if isParity(slot) {
		return no("a parity disk holds no files. Use \"disk unassign\" to take it out")
	}
	if f := fault(s, m, slot); f != "" {
		return no(name + " " + f)
	}
	data := 0
	for i, d := range s.Slot {
		if !isParity(i) && d.SizeKB != 0 && d.State&active != 0 {
			data++
		}
	}
	if data < 2 {
		return no("it's the only data disk")
	}
	id := s.Slot[slot].ID
	r := m.Removing
	if r != nil && (r.Slot != slot || r.ID != id) && s.Slot[r.Slot].ID == r.ID {
		return no(SlotName(r.Slot) + " is being removed now. Finish that first, or give it up with \"disk remove --stop\"")
	}
	mine := r != nil && r.Slot == slot && r.ID == id

	if v.State == Stopped {
		if !mine || !r.Done {
			return no("the disk has to be emptied first, so that parity stays right without it. Start the array, move its files to other disks, and run this again")
		}
		// Zeros that were written just before a power cut may not be in parity.
		if why, err := e.stale(); err != nil {
			return nil, err
		} else if why != "" {
			return no("parity has to be right before the disk goes. " + why)
		}
		c, err := e.host.Find(id)
		if err != nil {
			return nil, err
		}
		if ok, err := e.host.Blank(c); err != nil {
			return nil, err
		} else if !ok {
			return no("it isn't empty any more. Give this up with \"disk remove --stop\", and begin again")
		}
		return &draft{steps: []step{{text: fmt.Sprintf("Take %s (%s) out of the array's layout. It holds only zeros, so parity stays right", name, id), expect: Stopped,
			do: func() error { return e.drop(slot, id) }}},
			risks: []string{"If this array came from another system, don't start it with that system's old stick afterwards. Its copy of the disk layout will be wrong, and using it could damage data",
				"Run a parity check afterwards"}}, nil
	}

	if v.State != Started {
		return no("the array has to run normally for this")
	}
	if mine && r.going() {
		return no(name + " is being emptied already")
	}
	if mine && r.Done {
		return no(name + " is empty already. Stop the array and run this again")
	}
	if !mine {
		c, err := e.host.Find(a.Erase)
		if a.Erase == "" || err != nil || !c.Same(id) {
			return no(fmt.Sprintf("everything on %s (%s) will be erased, so move its files to other disks first. Then give its serial number to confirm", name, id))
		}
	}
	d := &draft{erases: []string{fmt.Sprintf("Everything on %s (%s), for good. Parity can't bring it back", name, id)},
		estimate: 4 * estimate(s.Slot[slot].SizeKB), // every block is read and written on two disks or more
		risks: []string{"The other disks stay protected the whole time", "It runs in the background. After a stop or restart it goes on where it was, once the array is started",
			"At the end, stop the array and run \"disk remove\" once more"}}
	d.steps = []step{
		{text: "Unmount " + name, expect: Started, do: func() error {
			return e.with(func(s *driver.Status) error { return e.host.Release(s, slot) })
		}},
		{text: fmt.Sprintf("Write zeros to all of %s, and then read everything back", name), do: func() error {
			now := e.Now().UTC()
			if err := e.keep(func(m *memo) {
				if !mine {
					m.Removing = &Removing{Slot: slot, ID: id, Job: Job{SizeKB: s.Slot[slot].SizeKB}}
				}
				m.Removing.Began, m.Removing.Why = now, ""
				delete(m.Fresh, slot)
			}); err != nil {
				return err
			}
			e.goOnRemoving()
			return nil
		}}}
	return d, nil
}

// goOnRemoving continues emptying a disk whenever the array runs.
func (e *Engine) goOnRemoving() {
	m, err := e.notes()
	if err != nil || m.Removing == nil || !m.Removing.going() || m.Hold != nil || e.quiet.Load() {
		return
	}
	r := m.Removing
	s, err := e.g.Status()
	if err != nil || s.State != driver.Started || s.Slot[r.Slot].ID != r.ID || len(others(s, m, -1)) > 0 || e.host.Maintenance() {
		return // it waits until everything is in order
	}
	e.background(removing, removingJob, func(from uint64, check bool, step func(uint64) error) error {
		return e.host.Empty(s, r.Slot, from, check, func(pos uint64) error {
			// If a disk fails meanwhile, the rest must not be written.
			now, err := e.g.Status()
			if err != nil {
				return err
			}
			m, err := e.notes()
			if err != nil {
				return err
			}
			if len(others(now, m, -1)) > 0 || m.Hold != nil {
				return errPause
			}
			return step(pos)
		})
	})
}

// drop takes an empty disk out of the array file. Zeros don't count in either
// parity, so nothing else changes.
func (e *Engine) drop(slot int, id string) error {
	f, err := e.g.File()
	if err != nil {
		return untouched{err}
	}
	sb, err := superblock.Parse(f)
	if err != nil {
		return untouched{err}
	}
	if sb.Disks[slot].ID != id {
		return untouched{fmt.Errorf("%w: the array file has another disk there", ErrUncertain)}
	}
	sb.Disks[slot] = superblock.Disk{Slot: slot}
	sb.NumDisks = 2
	for _, d := range sb.Disks {
		if !d.Parity() && d.Active() {
			sb.NumDisks = uint32(d.Slot + 2)
		}
	}
	if err := e.host.Install(sb.Encode()); err != nil {
		return err
	}
	if err := e.rescan(); err != nil {
		return err
	}
	return e.keep(func(m *memo) {
		m.Removing = nil
		delete(m.Was, slot)
	})
}

func planRemoveStop(e *Engine, v View, _ Args) (*draft, error) {
	m, err := e.notes()
	if err != nil {
		return nil, refuse(CmdDiskRemoveStop, err.Error())
	}
	r := m.Removing
	if r == nil || v.Status.Slot[r.Slot].ID != r.ID {
		return nil, refuse(CmdDiskRemoveStop, "no disk is being removed")
	}
	return &draft{steps: []step{{text: fmt.Sprintf("Stop emptying %s, and keep it in the array", SlotName(r.Slot)), do: func() error {
		defer e.hush(removing)()
		return e.keep(func(m *memo) {
			if m.Removing == nil {
				return
			}
			if m.Removing.PosKB > 0 || m.Removing.Check { // its files are gone, so it may be formatted
				if m.Fresh == nil {
					m.Fresh = map[int]string{}
				}
				m.Fresh[r.Slot] = r.ID
			}
			m.Removing = nil
		})
	}}}, risks: []string{"What was on it is gone already. Use \"disk format\" to use it again"}}, nil
}

// settleLayout finishes or forgets layout changes that a restart cut short.
func (e *Engine) settleLayout() error {
	m, err := e.notes()
	if err != nil {
		return err
	}
	sb, err := e.filed()
	if err != nil || sb == nil {
		return err
	}
	gone := m.Removing != nil && sb.Disks[m.Removing.Slot].ID != m.Removing.ID // it has left already
	used := m.Swap != nil && sb.Disks[m.Swap.Parity].ID == m.Swap.NewID
	// There is an array, so a new layout was started, or it never got that far, or
	// the earlier one is back.
	back := m.Earlier != nil && !m.Earlier.Written
	if !gone && !used && !back && m.New == nil {
		return nil
	}
	return e.keep(func(m *memo) {
		if gone {
			m.Removing = nil
		}
		if used {
			m.Swap = nil
		}
		if back {
			m.Earlier = nil
		}
		m.New = nil
	})
}
