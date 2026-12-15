package array

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/parity"
	"arrayinspect/internal/parttable"
	"arrayinspect/internal/superblock"
)

// LayoutHost is what changing the array's layout needs from the rest of the computer.
type LayoutHost interface {
	// Compare reads samples of all disks and compares them with parity.
	Compare(m map[int]Member) (parity.Result, error)
	// Release unmounts one disk of the running array.
	Release(s *driver.Status, slot int) error
	// Empty writes zeros to a disk of the running array, through the driver so that
	// parity stays right. With check it reads the disk itself, past the driver.
	Empty(s *driver.Status, slot int, fromKB uint64, check bool, step func(uint64) error) error
	// Copy copies a disk that nothing writes to onto a larger one, and fills the rest
	// with zeros. With check it compares both.
	Copy(from Member, to *Candidate, fromKB uint64, check bool, step func(uint64) error) error
	// Alike compares samples of both.
	Alike(from Member, to *Candidate) (bool, error)
}

// Place says which disk goes into a slot of a new layout.
type Place struct {
	Slot  string `json:"slot"`
	Disk  string `json:"disk"`
	Erase string `json:"erase,omitempty"` // the serial number again, if what is on it may be lost
}

// Planned is a disk of the new layout.
type Planned struct {
	ID     string           `json:"id"`
	Serial string           `json:"serial"`
	Layout parttable.Layout `json:"layout"` // a Kind means that the disk is erased first
}

// NewLayout is a layout that was decided on, but hasn't been started yet. Until then
// no disk is touched.
type NewLayout struct {
	Slots map[int]Planned `json:"slots"`
	Trust bool            `json:"trust,omitempty"` // parity is right already
	Made  time.Time       `json:"made"`
}

// Earlier is the layout before that.
type Earlier struct {
	File    []byte          `json:"file"`
	Notes   json.RawMessage `json:"notes"`
	Made    time.Time       `json:"made"`
	Written bool            `json:"written,omitempty"` // a disk was written since, so going back isn't safe
}

// layouts is the part of the memo about changing the layout.
type layouts struct {
	New      *NewLayout `json:"new,omitempty"`
	Earlier  *Earlier   `json:"earlier,omitempty"`
	Removing *Removing  `json:"removing,omitempty"`
	Swap     *Swap      `json:"swap,omitempty"`
}

// filed reads the array file. It's nil if there is no array.
func (e *Engine) filed() (*superblock.Superblock, error) {
	f, err := e.g.File()
	if err != nil || f == nil {
		return nil, err
	}
	sb, err := superblock.Parse(f)
	if err != nil {
		return nil, err
	}
	if len(sb.Assigned()) == 0 {
		return nil, nil
	}
	return sb, nil
}

// awaiting returns the new layout if it still has to be started.
func (e *Engine) awaiting() (*NewLayout, error) {
	m, err := e.notes()
	if err != nil || m.New == nil {
		return nil, err
	}
	if sb, err := e.filed(); err != nil || sb != nil {
		return nil, err
	}
	return m.New, nil
}

// onlyParity lists the data slots whose contents exist only as parity now.
func onlyParity(s *driver.Status, m memo) (out []int) {
	for i, d := range s.Slot {
		if !isParity(i) && d.State&active != 0 && d.SizeKB != 0 && fault(s, m, i) != "" {
			out = append(out, i)
		}
	}
	return out
}

// given2 reports whether a person gave up the files of a slot in so many words.
func givenUp(lose []string, slot int) bool {
	return slices.ContainsFunc(lose, func(x string) bool { n, err := ParseSlot(x); return err == nil && n == slot })
}

func planConfigNew(e *Engine, v View, a Args) (*draft, error) {
	no := func(why ...string) (*draft, error) { return nil, refuse(CmdConfigNew, why...) }
	s := v.Status
	m, err := e.notes()
	if err != nil {
		return no(err.Error())
	}
	sb, err := e.filed()
	if err != nil {
		return no("the array file can't be read: " + err.Error())
	}
	d := &draft{}

	// This is never a way to repair anything.
	for _, i := range onlyParity(s, m) {
		name := SlotName(i)
		kept := false
		for _, p := range a.Places { // only not connected before, or not given to the driver
			if c, err := e.host.Find(p.Disk); err == nil && s.Slot[i].State&(valid|enabled) == valid|enabled && c.Same(s.Slot[i].ID) {
				kept = true
			}
		}
		if kept {
			continue
		}
		if !givenUp(a.Lose, i) {
			return no(fmt.Sprintf("%s %s. Its files exist only as parity, and a new layout would destroy them for good. Use \"disk replace\" instead. To give its files up, name it as lost", name, fault(s, m, i)))
		}
		d.risks = append(d.risks, "All files of "+name+" are given up for good")
	}

	if r := m.Adding; r != nil && !r.Closed {
		d.risks = append(d.risks, "The new disk "+r.ID+" that was being added is forgotten")
	}
	// Without disks, every slot is empty again, as on a new server. Its disks can then be
	// used for pools, for example.
	if len(a.Places) == 0 {
		if sb == nil && m.New == nil {
			return no("there is no array, so say which disk goes into which slot")
		}
		d.risks = append(d.risks, "No disk stays in the array. Their files stay on them, but aren't in the shares while the disks aren't in an array",
			"The present layout is kept. \"config restore\" brings it back as long as no new one has been started")
		d.steps = []step{{text: "Keep a copy of the present layout, and leave every slot empty. No disk is touched", do: func() error { return e.layOut(nil) }}}
		return d, nil
	}
	plan := &NewLayout{Slots: map[int]Planned{}, Trust: a.Trust, Made: e.Now().UTC()}
	type chosen struct {
		slot  int
		c     *Candidate
		erase bool
	}
	var all []chosen
	var largest uint64
	for _, p := range a.Places {
		slot, err := ParseSlot(p.Slot)
		if err != nil {
			return no(err.Error())
		}
		if _, dup := plan.Slots[slot]; dup {
			return no(SlotName(slot) + " is listed twice")
		}
		for _, w := range m.Wipes {
			if w.running() && strings.EqualFold(w.Serial, strings.TrimSpace(p.Disk)) {
				return no("the disk " + w.Serial + " is being cleared now")
			}
		}
		c, err := e.host.Find(p.Disk)
		if err != nil {
			return no(fmt.Sprintf("%s: %v", SlotName(slot), err))
		}
		if len(c.Refuse) > 0 {
			return no(c.Refuse...)
		}
		for i, q := range plan.Slots {
			if c.Same(q.ID) {
				return no(fmt.Sprintf("the disk %s is listed for both %s and %s", c.Serial, SlotName(i), SlotName(slot)))
			}
		}
		// Keep what is on a data disk if that is possible, and the partition of a
		// parity disk. Its contents are worked out again anyway.
		was := -1
		if sb != nil {
			for _, x := range sb.Assigned() {
				if c.Same(x.ID) {
					was = x.Slot
					c.ID = x.ID // exactly as Unraid wrote it
				}
			}
		}
		kept := c.Current != nil && c.Usable && !isParity(slot)
		if isParity(slot) && c.Current != nil && was >= 0 && isParity(was) {
			kept = true
		}
		ok := strings.EqualFold(strings.TrimSpace(p.Erase), c.Serial)
		if kept && ok && !isParity(slot) {
			kept = false // asked for in so many words
		}
		if !kept && !ok && len(c.Holds) > 0 {
			why := "what is on it can't be used in an array"
			if isParity(slot) {
				why = "a parity disk can't keep its contents"
			}
			return no(fmt.Sprintf("the disk %s for %s isn't empty, and %s. It holds %s. If all of that may be erased, give its serial number to confirm", c.Serial, SlotName(slot), why, strings.Join(c.Holds, ", ")))
		}
		if !kept { // it would be erased, but it may be the only good copy of something
			for _, r := range m.Rebuild.each() {
				if r.Old != "" && r.Old != r.ID && c.Same(r.Old) && s.Slot[r.Slot].ID == r.ID && !(r.Closed && r.Files == "") && !givenUp(a.Lose, r.Slot) {
					return no(fmt.Sprintf("the disk %s is the old one of %s, and the new one isn't certain to have all its files yet. Leave it out, or name %s as lost if you don't need them", c.Serial, SlotName(r.Slot), SlotName(r.Slot)))
				}
			}
		}
		q := Planned{ID: c.ID, Serial: c.Serial}
		if kept {
			q.Layout = *c.Current
			q.Layout.Kind = ""
			if !isParity(slot) {
				largest = max(largest, q.Layout.KB())
			}
		}
		plan.Slots[slot] = q
		all = append(all, chosen{slot, c, !kept})
		d.risks = append(d.risks, e.advice(c)...)
	}
	slices.SortFunc(all, func(a, b chosen) int { return a.slot - b.slot })
	if !slices.ContainsFunc(all, func(c chosen) bool { return !isParity(c.slot) }) {
		return no("an array needs at least one data disk")
	}

	// New data disks must fit the parity disks, and new parity disks the data disks.
	var limit uint64
	room := func(c chosen) (most uint64) {
		if !c.erase {
			return c.c.Current.KB()
		}
		for _, l := range c.c.Layouts {
			most = max(most, l.KB())
		}
		return most
	}
	for _, c := range all {
		if isParity(c.slot) && (limit == 0 || room(c) < limit) {
			limit = room(c)
		}
	}
	for pass := range 2 {
		for _, c := range all {
			if !c.erase || isParity(c.slot) != (pass == 1) {
				continue
			}
			need, most := uint64(1), limit
			if pass == 1 {
				need, most = largest, 0
			}
			l, err := fit(c.c, false, max(need, 1), most)
			if err != nil {
				return no(fmt.Sprintf("%s: %v", SlotName(c.slot), err))
			}
			q := plan.Slots[c.slot]
			q.Layout = l
			plan.Slots[c.slot] = q
			if pass == 0 {
				largest = max(largest, l.KB())
			}
			d.erases = append(d.erases, SlotName(c.slot)+": "+erases(c.c))
		}
	}
	parities := 0
	for _, c := range all {
		if !isParity(c.slot) {
			continue
		}
		parities++
		if kb := plan.Slots[c.slot].Layout.KB(); kb < largest {
			return no(fmt.Sprintf("%s has room for %d KB, and the largest data disk has %d KB. Parity has to be at least as large as every other disk", SlotName(c.slot), kb, largest))
		}
		if !c.erase && !a.Trust {
			d.erases = append(d.erases, fmt.Sprintf("%s (%s): the old parity, which is worked out again", SlotName(c.slot), c.c.ID))
		}
	}

	if sb != nil {
		for _, x := range sb.Assigned() {
			if slices.ContainsFunc(all, func(c chosen) bool { return c.c.Same(x.ID) }) {
				continue
			}
			if x.Parity() {
				d.risks = append(d.risks, fmt.Sprintf("%s (%s) leaves the array", SlotName(x.Slot), x.ID))
			} else {
				d.risks = append(d.risks, fmt.Sprintf("%s (%s) leaves the array. Its files stay on it, but nothing protects them any more", SlotName(x.Slot), x.ID))
			}
		}
	}
	switch {
	case a.Trust:
		if parities == 0 {
			return no("there is no parity disk to trust")
		}
		for _, c := range all {
			if c.erase {
				return no(fmt.Sprintf("parity can't be right already, because %s is erased first", SlotName(c.slot)))
			}
		}
		if why, err := e.stale(); err != nil || why != "" {
			return no("parity can't be trusted. " + why)
		}
		members := map[int]Member{}
		for _, c := range all {
			x, err := e.host.Prepare(c.c, plan.Slots[c.slot].Layout) // writes nothing
			if err != nil {
				return nil, err
			}
			members[c.slot] = x
		}
		r, err := e.host.Compare(members)
		if err != nil {
			return nil, err
		}
		if j, why := r.Judge(); j != parity.Proven {
			return no("parity isn't right for this layout, so it has to be worked out again. " + why)
		} else {
			d.risks = append(d.risks, why+" The rest isn't proven, so a full check that changes nothing begins with the first start. Don't rely on parity before it's done")
		}
	case parities == 0:
		d.risks = append(d.risks, "This array has no parity. If a disk fails, its files are lost")
	default:
		d.risks = append(d.risks, "Parity is worked out from the beginning when the array is started. Until that is done, nothing is protected: if a disk fails, its files are lost")
	}
	if sb != nil {
		d.risks = append(d.risks, "The present layout is kept. \"config restore\" brings it back until the new one is started",
			"After the first start, don't use these disks with the old stick of another system. Its copy of the layout will be wrong, and using it could damage data")
	}
	d.steps = []step{{text: fmt.Sprintf("Keep a copy of the present layout, and note the new one with %d disks. No disk is touched until the array is started", len(all)), expect: Empty,
		do: func() error { return e.layOut(plan) }}}
	return d, nil
}

// layOut stores the new layout. The notes come first, so that the old layout can
// always be found again.
func (e *Engine) layOut(plan *NewLayout) error {
	file, err := e.g.File()
	if err != nil {
		return untouched{err}
	}
	m, err := e.notes()
	if err != nil {
		return untouched{err}
	}
	if old := m.Earlier; old == nil || m.New == nil || old.Written { // not when one plan replaces another
		m.New, m.Earlier = nil, nil
		n, err := json.Marshal(m)
		if err != nil {
			return untouched{err}
		}
		m.Earlier = &Earlier{File: file, Notes: n, Made: e.Now().UTC()}
	}
	old := m.Earlier
	if err := e.keep(func(m *memo) { m.New, m.Earlier = plan, old }); err != nil {
		return untouched{err}
	}
	if err := e.host.Install(nil); err != nil {
		return err
	}
	if err := e.g.load(); err != nil {
		return err
	}
	return e.keep(clean)
}

// clean forgets what was known about the disks of the layout before.
func clean(m *memo) {
	*m = memo{layouts: layouts{New: m.New, Earlier: m.Earlier}, additions: additions{Wipes: m.Wipes}}
}

func planConfigRestore(e *Engine, v View, _ Args) (*draft, error) {
	m, err := e.notes()
	if err != nil {
		return nil, refuse(CmdConfigRestore, err.Error())
	}
	old := m.Earlier
	if old == nil || old.File == nil {
		return nil, refuse(CmdConfigRestore, "there is no earlier layout")
	}
	if old.Written {
		return nil, refuse(CmdConfigRestore, "the array has been started with the new layout, so parity and the disks no longer match the earlier one")
	}
	sb, err := superblock.Parse(old.File)
	if err != nil {
		return nil, refuse(CmdConfigRestore, "the copy of the earlier layout is damaged: "+err.Error())
	}
	return &draft{steps: []step{{text: fmt.Sprintf("Bring back the layout from before %s, with %d disks. No disk is written to", old.Made.Format("2 January 2006"), len(sb.Assigned())), do: func() error {
		if now, err := e.notes(); err != nil || now.Earlier == nil || now.Earlier.Written {
			return untouched{errors.Join(ErrMoved, err)}
		}
		var was memo
		if err := json.Unmarshal(old.Notes, &was); err != nil {
			return untouched{err}
		}
		// The earlier layout stays in the notes until its file is back.
		if err := e.keep(func(m *memo) {
			wipes := m.Wipes
			*m = was
			m.Wipes, m.Earlier, m.New = wipes, old, nil
		}); err != nil {
			return untouched{err}
		}
		if err := e.host.Install(old.File); err != nil {
			return err
		}
		if err := e.rescan(); err != nil {
			return err
		}
		return e.keep(func(m *memo) { m.Earlier = nil })
	}}}}, nil
}

// planFirstStart creates the array of a new layout.
func planFirstStart(e *Engine, v View, maintenance bool) (*draft, error) {
	cmd, expect := CmdStart, Started
	if maintenance {
		cmd, expect = CmdStartMaintenance, Maintenance
	}
	plan, err := e.awaiting()
	if err != nil {
		return nil, refuse(cmd, err.Error())
	}
	if plan == nil {
		return nil, refuse(cmd, "there is no array yet. Use \"array import\" or \"config new\" first")
	}
	d := &draft{}
	slots := slices.Sorted(maps.Keys(plan.Slots))
	found := map[int]*Candidate{}
	var parities []int
	var kb uint64
	for _, i := range slots {
		p := plan.Slots[i]
		c, err := e.host.Find(p.Serial)
		if err != nil {
			return nil, refuse(cmd, fmt.Sprintf("%s: %v", SlotName(i), err))
		}
		if len(c.Refuse) > 0 || !c.Same(p.ID) {
			return nil, refuse(cmd, SlotName(i)+" isn't as it was when the layout was made. "+strings.Join(c.Refuse, "; "))
		}
		if p.Layout.Kind == "" && (c.Current == nil || c.Current.Start != p.Layout.Start || c.Current.Bytes != p.Layout.Bytes || !isParity(i) && !c.Usable) {
			return nil, refuse(cmd, SlotName(i)+" isn't as it was when the layout was made. Run \"config new\" again")
		}
		found[i] = c
		if isParity(i) {
			parities = append(parities, i)
			kb = max(kb, p.Layout.KB())
		}
		if p.Layout.Kind != "" {
			d.erases = append(d.erases, SlotName(i)+": "+erases(c))
		} else if isParity(i) && !plan.Trust {
			d.erases = append(d.erases, SlotName(i)+": the old parity on "+p.ID)
		}
	}
	members := map[int]Member{}
	for _, i := range slots {
		p := plan.Slots[i]
		text := fmt.Sprintf("Erase the disk %s for %s and give it one partition for the array", p.Serial, SlotName(i))
		if p.Layout.Kind == "" {
			text = fmt.Sprintf("Take the disk %s for %s as it is", p.Serial, SlotName(i))
		}
		d.steps = append(d.steps, step{text: text, do: func() error {
			if p.Layout.Kind != "" { // from here on the earlier layout can't come back
				if err := e.keep(func(m *memo) {
					if m.Earlier != nil {
						m.Earlier.Written = true
					}
					delete(m.Wipes, p.ID)
				}); err != nil {
					return untouched{err}
				}
			}
			x, err := e.host.Prepare(found[i], p.Layout)
			if err == nil && x.SizeKB != p.Layout.KB() {
				err = fmt.Errorf("%w: the partition has %d KB, not %d", ErrUncertain, x.SizeKB, p.Layout.KB())
			}
			x.ID = p.ID
			members[i] = x
			return err
		}})
	}
	d.steps = append(d.steps,
		step{text: fmt.Sprintf("Give the %d disks to the driver as a new array", len(slots)), expect: Changed, do: func() error {
			if err := e.give(members); err != nil {
				return err
			}
			return e.with(func(s *driver.Status) error {
				if s.State != driver.NewArray {
					return fmt.Errorf("%w: it says %s", ErrUncertain, s.State)
				}
				return nil
			})
		}},
		step{text: "Start the array", do: func() error {
			if err := e.keep(func(m *memo) {
				clean(m)
				if m.Earlier != nil {
					m.Earlier.Written = true
				}
				m.Fresh = map[int]string{}
				for i, p := range plan.Slots {
					delete(m.Wipes, p.ID)
					if p.Layout.Kind != "" && !isParity(i) {
						m.Fresh[i] = p.ID
					}
				}
			}); err != nil {
				return err
			}
			if plan.Trust {
				_, p := plan.Slots[driver.SlotP]
				_, q := plan.Slots[driver.SlotQ]
				if err := e.g.trust(p, q); err != nil {
					return err
				}
			}
			if err := e.power(driver.NewArray); err != nil {
				return err
			}
			if err := e.with(func(s *driver.Status) error {
				for i, p := range plan.Slots {
					want := valid | enabled | active
					if isParity(i) && !plan.Trust {
						want = enabled | active
					}
					if x := s.Slot[i]; x.State != want || x.ID != p.ID || x.SizeKB != p.Layout.KB() {
						return fmt.Errorf("%w: it has %s in state %d", ErrUncertain, SlotName(i), x.State)
					}
				}
				return nil
			}); err != nil {
				return err
			}
			return e.keep(func(m *memo) { m.New = nil })
		}},
		step{text: "Mount the disks", expect: expect, do: func() error { return e.mount(maintenance) }})
	switch {
	case plan.Trust:
		d.estimate = estimate(kb)
		d.steps = append(d.steps, step{text: "Compare every disk with parity, and change nothing", do: func() error {
			x, err := planCheck(e, e.View(), Args{})
			if err != nil {
				return err
			}
			return x.steps[0].do()
		}})
	case len(parities) > 0:
		d.estimate = estimate(kb)
		d.risks = append(d.risks, "Until parity is done nothing is protected: if a disk fails, its files are lost",
			"If this is stopped or the power fails, parity starts from the beginning. No files are lost by that")
		d.steps = append(d.steps, step{text: "Work out " + names(parities) + " from all data disks. The array can be used meanwhile, but is slower",
			do: func() error { return e.rebuild(parities) }})
	default:
		d.risks = append(d.risks, "This array has no parity. If a disk fails, its files are lost")
	}
	return d, nil
}

// trust tells the driver that parity is right already. Naming an empty parity slot
// matters: otherwise it would work out that one in memory the whole system shares.
// The setting is gone after the next load.
func (g *Guard) trust(p, q bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.expect(driver.NewArray); err != nil {
		return err
	}
	switch {
	case p && q:
		return g.command("set invalidslot 98 99")
	case p:
		return g.command("set invalidslot 98 %d", driver.SlotQ)
	case q:
		return g.command("set invalidslot %d 99", driver.SlotP)
	}
	return errors.New("there is no parity disk")
}

// layoutNews says what people should know about layout changes.
func (e *Engine) layoutNews(s *driver.Status) (out []Fault) {
	m, err := e.notes()
	if s == nil || err != nil {
		return nil
	}
	if p, err := e.awaiting(); err == nil && p != nil {
		text := fmt.Sprintf("A new layout with %d disks is ready. Start the array to use it", len(p.Slots))
		if o := m.Earlier; o != nil && o.File != nil && !o.Written {
			text += ", or run \"config restore\" to go back"
		}
		out = append(out, Fault{Slot: -1, Text: text})
	}
	if r := m.Removing; r != nil && s.Slot[r.Slot].ID == r.ID {
		f := Fault{Slot: r.Slot, ID: r.ID, Text: fmt.Sprintf("%s (%s) is being emptied so that it can leave the array, %d%% done", SlotName(r.Slot), r.ID, r.percent())}
		switch {
		case r.Done:
			f.Text = fmt.Sprintf("%s (%s) is empty and can leave the array. Stop the array and run \"disk remove\" once more", SlotName(r.Slot), r.ID)
		case r.Why != "":
			f.Text = fmt.Sprintf("Emptying %s (%s) has ended: %s. Run \"disk remove\" to go on", SlotName(r.Slot), r.ID, r.Why)
		}
		out = append(out, f)
	}
	if r := m.Recrypt; r != nil {
		if x := e.recrypting.Load(); x != nil && x.Began.Equal(r.Began) {
			r = x
		}
		f := Fault{Slot: r.Slot, ID: s.Slot[r.Slot].ID, Text: fmt.Sprintf("%s, %d%% done. Don't start this array with another system before it has ended", capital(r.String()), r.Percent)}
		if r.Why != "" {
			f.Text += ". " + r.Why
		}
		out = append(out, f)
	}
	if w := m.Swap; w != nil {
		f := Fault{Slot: w.Slot, ID: w.NewID, Text: fmt.Sprintf("Parity is being copied to %s, %d%% done. The array can't be started before that. \"parity swap --stop\" gives it up", w.NewID, w.percent())}
		if w.Why != "" {
			f.Text = fmt.Sprintf("Copying parity to %s has failed: %s. Nothing was lost, and the old parity disk is as it was. Run \"parity swap --stop\" to go back", w.NewID, w.Why)
		}
		out = append(out, f)
	}
	return out
}
