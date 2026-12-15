package array

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/superblock"
)

// builders make the steps of each command. Permit has already allowed the state;
// these check everything that depends on the disks or choices. Commands missing
// here are added by later tasks of phase 2.
var builders map[Command]func(*Engine, View, Args) (*draft, error)

func init() { // not a literal, because the builders refer back to it
	builders = map[Command]func(*Engine, View, Args) (*draft, error){
		CmdSettle: planSettle,
		CmdImport: planImport,
		CmdRescan: planRescan,
		CmdStart:  func(e *Engine, v View, _ Args) (*draft, error) { return planStart(e, v, false) },
		CmdStartMaintenance: func(e *Engine, v View, _ Args) (*draft, error) {
			return planStart(e, v, true)
		},
		CmdStop:   planStop,
		CmdCheck:  planCheck,
		CmdPause:  planPause,
		CmdResume: planResume,
		CmdCancel: planCancel,

		CmdDiskReplace:  planReplace,
		CmdDiskUnassign: planUnassign,
		CmdDiskRebuild:  planRebuild,

		CmdDiskAdd:       planAdd,
		CmdDiskClear:     planClear,
		CmdDiskClearStop: planClearStop,
		CmdDiskFormat:    planFormat,
		CmdDiskTest:      planDiskTest,
		CmdDiskTestStop:  planTestStop,
		CmdDiskRestore:   planRestore,
		CmdDiskCheck:     planDiskCheck,
		CmdDiskRepair:    planRepair,
		CmdAllowWrites:   planAllowWrites,

		CmdUnlock:         planUnlock,
		CmdLock:           planLock,
		CmdChangeKey:      planChangeKey,
		CmdHeaderRestore:  planPutHeader,
		CmdDiskEncrypt:    planEncrypt,
		CmdDiskDecrypt:    planDecrypt,
		CmdConfigNew:      planConfigNew,
		CmdConfigRestore:  planConfigRestore,
		CmdDiskRemove:     planRemove,
		CmdDiskRemoveStop: planRemoveStop,
		CmdParitySwap:     planSwap,
		CmdParitySwapStop: planSwapStop,
	}
}

func planSettle(e *Engine, _ View, _ Args) (*draft, error) {
	found := e.Finding()
	e.mu.Lock()
	op := e.j.Unfinished()[0].Op
	e.mu.Unlock()
	d := &draft{risks: []string{found}}
	if m, err := e.notes(); err != nil {
		return nil, err
	} else if s, err := e.g.Status(); err != nil {
		return nil, err
	} else if m.Trial != nil && s.Slot[m.Trial.Slot].MemberKB == 0 { // otherwise the new disk is in its place, and starting goes on
		d.steps = append(d.steps, step{text: fmt.Sprintf("Put %s back (%s). It was only left out for a trial, and no disk has been written to since", SlotName(m.Trial.Slot), m.Trial.ID), do: e.goBack})
	}
	if m, err := e.notes(); err == nil && m.Recrypt != nil && !e.host.Maintenance() {
		text := "Mount " + SlotName(m.Recrypt.Slot) + " again"
		if m.Recrypt.Stage != running {
			text = "Undo " + m.Recrypt.String() + ", which was cut short before it really began, and mount the disk again"
		}
		if s, err := e.g.Status(); err == nil && s.State == driver.Started {
			d.steps = append(d.steps, step{text: text, do: func() error { return e.mount(false) }})
		}
	}
	d.steps = append(d.steps, step{text: "Accept the array as it is now, and allow changes again", do: func() error {
		_, err := e.note(Record{Op: op, Kind: Settled, Text: shorten(found)})
		return err
	}})
	return d, nil
}

func planRescan(e *Engine, _ View, _ Args) (*draft, error) {
	return &draft{steps: []step{{text: "Look for the array's disks and give them to the driver", do: e.rescan}}}, nil
}

func planImport(e *Engine, _ View, a Args) (*draft, error) {
	if a.From == "" || len(a.From) > 500 {
		return nil, refuse(CmdImport, "say which folder holds the copy of the Unraid stick's config folder")
	}
	o, err := e.host.Inspect(a.From)
	if err != nil {
		return nil, err
	}
	if len(o.Problems) > 0 {
		return nil, refuse(CmdImport, o.Problems...)
	}
	risks := append(o.Warnings, "Parity isn't a backup. Make sure you have one for anything you can't replace",
		"Run a parity check without correcting after the first start")
	return &draft{steps: []step{{
		text:   fmt.Sprintf("Copy the array's layout, and give its %d disks to the driver. Nothing is written to them", o.Disks),
		do:     func() error { return e.adopt(o) },
		expect: Stopped,
	}}, risks: risks}, nil
}

// markParity makes sure that both parity slots are marked as such, even without a
// disk. The driver always does that when it creates an array. If a file lacks the
// mark, the driver takes the missing disk for a working one and works out parity
// in memory that the whole system shares. Otherwise the file stays as it is.
func markParity(file []byte) ([]byte, error) {
	sb, err := superblock.Parse(file)
	if err != nil {
		return nil, err
	}
	changed := false
	for _, i := range []int{driver.SlotP, driver.SlotQ} {
		if d := &sb.Disks[i]; d.State&active == 0 {
			if d.SizeKB != 0 || d.ID != "" {
				return nil, fmt.Errorf("the array file contradicts itself about %s", SlotName(i))
			}
			d.State, changed = active, true
		}
	}
	if !changed {
		return file, nil
	}
	return sb.Encode(), nil
}

// adopt takes over an array, or puts everything back as it was.
func (e *Engine) adopt(o *Offer) error {
	old, err := e.g.File()
	if err != nil {
		return err
	}
	file, err := markParity(o.File)
	if err == nil {
		err = e.host.Install(file)
	}
	if err == nil {
		err = e.rescan()
	}
	if err == nil {
		s, e2 := e.g.Status()
		if err = e2; err == nil {
			if st := Classify(s, false); st != Stopped {
				err = fmt.Errorf("%w: %s", ErrUncertain, strings.Join(append(misplaced(s), because[st]), "; "))
			}
		}
	}
	if err == nil {
		return nil
	}
	if e2 := e.host.Install(old); e2 != nil {
		return errors.Join(err, e2)
	}
	if e2 := e.g.load(); e2 != nil {
		return errors.Join(err, e2)
	}
	return untouched{err}
}

func planStart(e *Engine, v View, maintenance bool) (*draft, error) {
	cmd, expect := CmdStart, Started
	if maintenance {
		cmd, expect = CmdStartMaintenance, Maintenance
	}
	if v.State == Empty {
		return planFirstStart(e, v, maintenance)
	}
	d := &draft{}
	how := v.Status.State
	switch how {
	case driver.Stopped:
	case driver.DisableDisk:
		for i, s := range v.Status.Slot {
			if s.Status == driver.DiskMissing {
				text := SlotName(i) + " is missing. The array will start without it"
				if !isParity(i) {
					text += " and work out its contents from parity"
				}
				d.risks = append(d.risks, text+". If you connect that disk again later, it has to be rebuilt")
			}
		}
		if left := parityLeft(v.Status); left > 0 {
			d.risks = append(d.risks, fmt.Sprintf("After this, the array can survive %d more failed disk(s)", left))
		} else {
			d.risks = append(d.risks, "After this, the next disk that fails will lose its data")
		}
	case driver.NewArray:
		return nil, refuse(cmd, "this would create a new array. Use \"config new\" for that")
	case driver.ReconDisk:
		if err := replaced(e, v.Status, cmd, d); err != nil {
			return nil, err
		}
	default:
		return nil, refuse(cmd, "a disk was added or replaced. Use \"disk add\" or \"disk replace\" for that")
	}
	rebuild := rebuildStep(e, v.Status, d)
	zeros, err := clearStep(e, v, cmd, d)
	if err != nil {
		return nil, err
	}
	mount := "Mount the disks"
	if m, err := e.notes(); err != nil {
		return nil, refuse(cmd, err.Error())
	} else if m.Hold != nil {
		mount = "Mount the disks so that they can only be read"
	}
	if maintenance {
		mount = "Leave the disks unmounted"
	}
	start := func() error { return e.power(how) }
	if slots, since := e.strange(v.Status); len(slots) > 0 {
		d.risks = append(d.risks, visited(slots, since))
		start = func() error {
			return errors.Join(e.power(how), e.edit(func(b *book) {
				if b.Started { // whether all was stopped properly there isn't known
					b.Unclean = e.Now()
				}
			}))
		}
	}
	d.steps = []step{
		{text: "Start the array", do: start},
		{text: mount, do: func() error {
			return e.mount(maintenance)
		}, expect: expect},
	}
	d.steps = append(append(d.steps, rebuild...), zeros...)
	return d, nil
}

// power starts the array from exactly the given driver state.
func (e *Engine) power(how string) error {
	if err := e.with(func(s *driver.Status) error { return e.host.Unlock(given(s)) }); err != nil {
		return untouched{errors.Join(err, e.host.Lock())}
	}
	// Noted first, so that a power cut from here on isn't taken for a clean stop.
	if err := e.edit(func(b *book) { b.Started = true }); err != nil {
		return untouched{errors.Join(err, e.host.Lock())}
	}
	err := e.begin()
	if err == nil {
		err = e.save()
	}
	if err != nil {
		return untouched{errors.Join(err, e.edit(func(b *book) { b.Started = false }), e.host.Lock())}
	}
	if err := e.g.Start(how); err != nil {
		if e3 := e.edit(func(b *book) { b.Started = false }); e3 != nil {
			return fmt.Errorf("%w, and then: %v", err, e3)
		}
		if e2 := e.host.Lock(); e2 != nil {
			return fmt.Errorf("%w, and then: %v", err, e2)
		}
		return err
	}
	return nil
}

// begin forgets a trial, because from now on disks are written to, and the disk that was
// left out gets old.
func (e *Engine) begin() error {
	if e.trying {
		return nil
	}
	m, err := e.notes()
	if err != nil || m.Trial == nil {
		return err
	}
	return e.keep(func(m *memo) { m.Trial = nil })
}

// parityLeft is how many more disks may fail once the missing ones are given up.
func parityLeft(s *driver.Status) int {
	n := 0
	for i, d := range s.Slot {
		good := d.State&valid != 0 && d.MemberKB != 0
		switch {
		case isParity(i) && good:
			n++
		case !isParity(i) && d.State&active != 0 && !good:
			n--
		}
	}
	return max(n, 0)
}

func planStop(e *Engine, v View, _ Args) (*draft, error) {
	goOn := func() {}
	d := &draft{steps: []step{
		{text: "Unmount the disks", do: func() error {
			goOn = e.hush(removing)
			err := e.with(e.host.Unmount)
			if err != nil {
				goOn()
			}
			return err
		}},
		{text: "Stop the array", do: func() error {
			defer func() { goOn() }()
			if err := e.park(); err != nil {
				return err
			}
			if err := e.g.Stop(); err != nil {
				return err
			}
			marks, at := e.marked()
			if err := errors.Join(e.edit(func(b *book) { b.Started, b.Marks, b.Marked = false, marks, at }), e.host.Lock()); err != nil {
				return err
			}
			return e.letGo()
		}, expect: Stopped},
	}}
	if v.Removing != nil && v.Removing.going() {
		d.risks = append(d.risks, "Emptying "+SlotName(v.Removing.Slot)+" waits, and goes on when the array is started again")
	}
	switch {
	case (v.State == Working || v.State == Paused) && work(v.Status) == "parity check":
		d.risks = append(d.risks, "The parity check stops too. It continues when the array is started again")
	case v.State == Working || v.State == Paused:
		d.risks = append(d.risks, fmt.Sprintf("The running %s is cancelled and has to start from the beginning", work(v.Status)))
	}
	return d, nil
}

// work names what the driver is doing or would do.
func work(s *driver.Status) string {
	switch {
	case strings.HasPrefix(s.Action, "recon"):
		return "rebuild"
	case strings.HasPrefix(s.Action, "clear"):
		return "clearing of new disks"
	}
	return "parity check"
}

// estimate assumes 150 MB/s, typical of a large hard drive from start to end.
func estimate(kb uint64) time.Duration {
	return (time.Duration(kb/150_000) * time.Second).Round(time.Minute)
}
