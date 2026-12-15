package array

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/parttable"
	"arrayinspect/internal/superblock"
)

// AddHost is what adding and clearing disks needs from the rest of the computer.
type AddHost interface {
	// Blank samples a drive's only partition. True means that it found only zeros.
	Blank(c *Candidate) (bool, error)
	// BlankSlot does the same with a disk of the running array.
	BlankSlot(s *driver.Status, slot int) (bool, error)
	// Wipe writes zeros to the drive's only partition, from the given place on, or
	// with check reads it and fails on anything else. It calls step after every
	// part that has safely reached the drive, and stops when that returns an error.
	Wipe(c *Candidate, fromKB uint64, check bool, step func(doneKB uint64) error) error
	// Format makes an empty filesystem on a disk of the running array and mounts it.
	Format(s *driver.Status, slot int, fs string, key Secret) error
}

// additions is the part of the memo about new disks.
type additions struct {
	Adding *Adding          `json:"adding,omitempty"`
	Wipes  map[string]*Wipe `json:"wipes,omitempty"` // by disk ID
	Fresh  map[int]string   `json:"fresh,omitempty"` // disks we added that never had files; only these may be formatted
}

// Adding is the latest data disk that was added. The driver forgets a new disk at
// every restart until it has been cleared, so we have to remember it.
type Adding struct {
	Slot    int       `json:"slot"`
	ID      string    `json:"id"`
	Serial  string    `json:"serial"`
	SizeKB  uint64    `json:"size_kb"`
	Began   time.Time `json:"began"`
	Ended   time.Time `json:"ended,omitzero"`
	Verdict Verdict   `json:"verdict"`
	Why     string    `json:"why,omitempty"`
	Closed  bool      `json:"closed,omitempty"`
	Writes  uint64    `json:"writes"` // the driver's counter when the clearing began
	Counted bool      `json:"counted,omitempty"`
}

// Wipe is the clearing of a disk outside the array.
type Wipe struct {
	ID     string           `json:"id"`
	Serial string           `json:"serial"`
	Layout parttable.Layout `json:"layout"`
	Began  time.Time        `json:"began"`
	Ended  time.Time        `json:"ended,omitzero"`
	Check  bool             `json:"check,omitempty"` // everything is written, and now it's read back
	PosKB  uint64           `json:"pos"`
	Clean  bool             `json:"clean,omitempty"` // every block was read back as zeros
	Why    string           `json:"why,omitempty"`   // why it stopped early
}

func (w *Wipe) running() bool { return !w.Clean && w.Why == "" }

// ---- new disks in the array

// newcomer returns the slot of a new disk that isn't part of the array yet, or -1.
func newcomer(s *driver.Status) int {
	for i, d := range s.Slot {
		if d.State&active == 0 && (d.Status == driver.DiskNew || s.State == driver.Started && d.State&enabled != 0) {
			return i
		}
	}
	return -1
}

// withNewcomer adds the disk whose clearing isn't finished to the array's own.
// Without it, or if anything is odd about it, the result is nil: the array does
// very well without.
func (e *Engine) withNewcomer(m map[int]Member) map[int]Member {
	n, err := e.notes()
	if err != nil || n.Adding == nil || n.Adding.Closed {
		return nil
	}
	a := n.Adding
	if f, err := e.g.File(); err != nil || f == nil {
		return nil
	} else if sb, err := superblock.Parse(f); err != nil || sb.Disks[a.Slot].Active() {
		return nil // it got its place just before a power cut
	}
	c, err := e.host.Find(a.Serial)
	if err != nil || len(c.Refuse) > 0 || !c.Same(a.ID) || c.Current == nil || c.Current.KB() != a.SizeKB || !c.Bare {
		return nil // not connected, or no longer the disk it was. Somebody may even have stored files on it
	}
	l := *c.Current
	l.Kind = ""
	x, err := e.host.Prepare(c, l) // writes nothing
	if err != nil {
		return nil
	}
	for _, y := range m {
		if y.Device == x.Device {
			return nil
		}
	}
	x.ID = a.ID
	m = maps.Clone(m)
	m[a.Slot] = x
	return m
}

// rescan gives the driver the array's disks, and the one that is being added if
// the driver can take it now.
func (e *Engine) rescan() error {
	m, err := e.host.Members()
	if err != nil {
		return err
	}
	if more := e.withNewcomer(m); more != nil {
		if err := e.give(more); err != nil {
			return err
		}
		if s, err := e.g.Status(); err != nil {
			return err
		} else if Classify(s, false) == Stopped {
			return nil
		}
	}
	return e.give(m)
}

// letGo takes a new disk that failed while it was cleared away from the driver.
// The driver has dropped it from the array, but still holds on to it.
func (e *Engine) letGo() error {
	s, err := e.g.Status()
	if err != nil {
		return err
	}
	for _, d := range s.Slot {
		if d.MemberKB != 0 && d.State == 0 && s.New == 0 {
			return e.rescan()
		}
	}
	return nil
}

// clearStep adds the clearing of a new disk to the start of the array.
func clearStep(e *Engine, v View, c Command, d *draft) ([]step, error) {
	slot := newcomer(v.Status)
	if slot < 0 {
		return nil, nil
	}
	m, err := e.notes()
	if err != nil {
		return nil, refuse(c, err.Error())
	}
	if a := m.Adding; a == nil || a.Closed || a.Slot != slot || a.ID != v.Status.Slot[slot].MemberID {
		return nil, refuse(c, "the new disk wasn't put in place the usual way. Run \"array rescan\", and then \"disk add\"")
	}
	if parities(v.Status, m, -1) == 0 || m.Hold != nil {
		return nil, nil
	}
	return []step{clearing(e, slot, v.Status.Slot[slot].MemberKB, d)}, nil
}

func clearing(e *Engine, slot int, kb uint64, d *draft) step {
	d.estimate = estimate(kb)
	d.risks = append(d.risks, "If the clearing is stopped or the power fails, it starts from the beginning. The other disks stay protected all the time")
	return step{text: fmt.Sprintf("Write zeros to all of %s, so that parity stays right. Then it joins the array. The other disks can be used meanwhile, but are slower", SlotName(slot)),
		do: func() error { return e.clear(slot) }}
}

// clear has the driver write zeros to the new disk. Nothing else is written.
func (e *Engine) clear(slot int) error {
	s, err := e.g.Status()
	if err != nil {
		return err
	}
	if newcomer(s) != slot || work(s) != "clearing of new disks" {
		return fmt.Errorf("%w: %s isn't waiting to be cleared", ErrUncertain, SlotName(slot))
	}
	err = e.keep(func(m *memo) {
		m.Adding.Verdict, m.Adding.Why, m.Adding.Writes, m.Adding.Counted = Running, "", s.Slot[slot].Writes, true
	})
	if err != nil {
		return err
	}
	return e.g.Check(false)
}

// welcome looks whether a new disk has joined the array, and whether that can be
// trusted. Like judge, it must run before the driver's counters are reset.
func (e *Engine) welcome() error {
	m, err := e.notes()
	if err != nil || m.Adding == nil || m.Adding.Closed {
		return err
	}
	s, err := e.g.Status()
	if err != nil || s.State != driver.Started || s.Syncing() || s.Paused() {
		return err
	}
	a := m.Adding
	was := *a
	switch d := s.Slot[a.Slot]; {
	case d.ID == a.ID && d.State == valid|enabled|active:
		a.Verdict, a.Closed, a.Why = Good, true, ""
		if parities(s, m, -1) == 0 {
			break // nothing has to match
		}
		ok, err := e.host.BlankSlot(s, a.Slot)
		switch {
		case err != nil:
			a.Verdict, a.Why = Doubtful, "it can't be read: "+err.Error()
		case !ok:
			a.Verdict, a.Why = Doubtful, "it isn't empty everywhere"
		case d.NumErrors > 0:
			a.Verdict, a.Why = Doubtful, fmt.Sprintf("it had %d read or write errors", d.NumErrors)
		case a.Counted && d.Writes >= a.Writes && d.Writes > 0 && (d.Writes-a.Writes)*4 < d.SizeKB:
			a.Verdict, a.Why = Doubtful, fmt.Sprintf("only %d of %d KB were written", (d.Writes-a.Writes)*4, d.SizeKB)
		}
	case d.ID == a.ID && d.State == enabled:
		a.Verdict, a.Why = Unfinished, "the clearing was cut short"
	case d.State&active == 0 && d.NumErrors > 0: // the driver dropped it after a write error
		a.Verdict, a.Closed, a.Why = Unfinished, true, "it couldn't be written, so it wasn't added. The array is as it was before"
	default: // the array was started without it
		a.Verdict, a.Why = Unfinished, "it isn't connected"
	}
	if *a == was {
		return nil
	}
	a.Ended = e.Now().UTC()
	return e.keep(func(m *memo) {
		m.Adding = a
		if a.Closed && s.Slot[a.Slot].State&active != 0 {
			if m.Fresh == nil {
				m.Fresh = map[int]string{}
			}
			m.Fresh[a.Slot] = a.ID
		}
	})
}

// news says what people should know about new disks.
func (e *Engine) news(s *driver.Status) (out []Fault) {
	m, err := e.notes()
	if s == nil || err != nil {
		return nil // the error is already among the faults
	}
	if a := m.Adding; a != nil {
		f := Fault{Slot: a.Slot, ID: a.ID, Text: fmt.Sprintf("%s (%s) ", SlotName(a.Slot), a.ID)}
		now := s.Slot[a.Slot]
		switch {
		case !a.Closed && s.Syncing() && work(s) == "clearing of new disks":
			f.Text += "is being cleared. It isn't part of the array yet, and the other disks are protected as before"
			out = append(out, f)
		case !a.Closed && now.State&active == 0:
			f.Text += "is waiting to be cleared, and isn't part of the array yet. Start the array or run \"disk clear\" to go on, or \"disk unassign\" to leave it out"
			out = append(out, f)
		case a.Closed && a.Verdict == Doubtful && now.ID == a.ID:
			f.Text += "was added, but " + a.Why + ". Parity may be wrong there. Run a parity check"
			out = append(out, f)
		case a.Closed && a.Verdict == Unfinished && now.State&active == 0:
			f.Text += "wasn't added: " + a.Why
			out = append(out, f)
		}
	}
	return out
}

// ---- commands

// wanted says why a disk may not be erased, or "". It knows more than the driver,
// which forgets the disks it gave up on.
func wanted(s *driver.Status, m memo, c *Candidate) string {
	for i, d := range s.Slot {
		if d.ID != "" && c.Same(d.ID) || d.MemberID != "" && c.Same(d.MemberID) {
			return "that disk belongs to this array, as " + SlotName(i)
		}
		if was := m.Was[i]; was != "" && c.Same(was) && d.State&active != 0 && d.SizeKB != 0 && fault(s, m, i) != "" {
			return fmt.Sprintf("that is the earlier disk of %s, which isn't in order. It may be the only good copy. Use \"disk replace\" to put it back into use", SlotName(i))
		}
	}
	for _, r := range m.Rebuild.each() {
		if r.Old != "" && c.Same(r.Old) && s.Slot[r.Slot].ID == r.ID && !(r.Closed && r.Files == "") {
			return fmt.Sprintf("that is the old disk of %s, and the files on the new one haven't been checked yet. It may still be needed", SlotName(r.Slot))
		}
	}
	if o := m.Earlier; o != nil && !o.Written {
		if sb, err := superblock.Parse(o.File); err == nil {
			for _, d := range sb.Assigned() {
				if c.Same(d.ID) {
					return "that disk belongs to the earlier layout, which can still be brought back with \"config restore\""
				}
			}
		}
	}
	return ""
}

// offered finds a drive that may be erased.
func (e *Engine) offered(cmd Command, v View, m memo, a Args, known bool) (*Candidate, error) {
	if a.Disk == "" {
		return nil, refuse(cmd, "say which disk to use, by its serial number")
	}
	for _, w := range m.Wipes {
		if w.running() && (strings.EqualFold(w.Serial, strings.TrimSpace(a.Disk)) || w.ID == strings.TrimSpace(a.Disk)) {
			return nil, refuse(cmd, "that disk is being cleared now")
		}
	}
	c, err := e.host.Find(a.Disk)
	if err != nil {
		return nil, err
	}
	if why := wanted(v.Status, m, c); why != "" {
		return nil, refuse(cmd, why)
	}
	if len(c.Refuse) > 0 {
		return nil, refuse(cmd, c.Refuse...)
	}
	if !known && len(c.Holds) > 0 && !strings.EqualFold(strings.TrimSpace(a.Erase), c.Serial) {
		return nil, refuse(cmd, fmt.Sprintf("the new disk isn't empty. It holds %s. If all of that may be erased, give its serial number (%s) to confirm", strings.Join(c.Holds, ", "), c.Serial))
	}
	return c, nil
}

func erases(c *Candidate) string {
	holds := "It's empty now"
	if len(c.Holds) > 0 {
		holds = "It now holds " + strings.Join(c.Holds, ", ")
	}
	return fmt.Sprintf("Everything on this disk: %s, serial number %s, %s. %s", c.Model, c.Serial, gb(c.Bytes), holds)
}

func planAdd(e *Engine, v View, a Args) (*draft, error) {
	no := func(why ...string) (*draft, error) { return nil, refuse(CmdDiskAdd, why...) }
	s := v.Status
	m, err := e.notes()
	if err != nil {
		return no(err.Error())
	}
	n := newcomer(s)
	if m.Adding != nil && !m.Adding.Closed {
		n = m.Adding.Slot
	}
	if n >= 0 {
		return no(SlotName(n) + " hasn't been cleared yet. Finish that first, or leave it out with \"disk unassign\". Several disks can be cleared at the same time with \"disk clear\", before adding them")
	}
	if bad := others(s, m, -1); len(bad) > 0 {
		return no("every disk has to be in order first, but " + strings.Join(bad, ", and "))
	}
	slot := -1
	if a.Slot == "" {
		for i := 1; i < driver.SlotQ && slot < 0; i++ {
			if s.Slot[i].State == 0 {
				slot = i
			}
		}
		if slot < 0 {
			return no("all 28 places for data disks are taken")
		}
	} else if slot, err = ParseSlot(a.Slot); err != nil {
		return no(err.Error())
	}
	if d := s.Slot[slot]; d.SizeKB != 0 || d.MemberKB != 0 || d.State&enabled != 0 || !isParity(slot) && d.State != 0 {
		return no(SlotName(slot) + " is already in use. Use \"disk replace\" to change its disk")
	}
	name := SlotName(slot)

	var largest, limit uint64
	for i, d := range s.Slot {
		switch {
		case d.SizeKB == 0:
		case !isParity(i):
			largest = max(largest, d.SizeKB)
		case !isParity(slot) && (limit == 0 || d.SizeKB < limit):
			limit = d.SizeKB
		}
	}
	// A disk we cleared and checked earlier is used as it is.
	var wipe *Wipe
	for _, w := range m.Wipes {
		if w.Clean && (strings.EqualFold(w.Serial, strings.TrimSpace(a.Disk)) || w.ID == strings.TrimSpace(a.Disk)) {
			wipe = w
		}
	}
	c, err := e.offered(CmdDiskAdd, v, m, a, wipe != nil)
	if err != nil {
		return nil, err
	}
	cleared := false
	if wipe != nil && !isParity(slot) && c.Current != nil && c.Current.Start == wipe.Layout.Start && c.Current.Bytes == wipe.Layout.Bytes && (limit == 0 || c.Current.KB() <= limit) {
		if cleared, err = e.host.Blank(c); err != nil {
			return nil, err
		}
	}
	if wipe != nil && !cleared { // something happened to it since, or it doesn't fit: it's like any other disk
		if c, err = e.offered(CmdDiskAdd, v, m, a, false); err != nil {
			return nil, err
		}
	}
	var lay parttable.Layout
	if cleared {
		lay = *c.Current
		lay.Kind = ""
	} else if lay, err = fit(c, false, max(largest*b2u(isParity(slot)), 1), limit); err != nil {
		return no(err.Error())
	}

	d := &draft{risks: e.advice(c)}
	var member Member
	prep := step{text: fmt.Sprintf("Erase the disk %s and give it one partition for the array", c.Serial), expect: Stopped}
	if cleared {
		prep.text = fmt.Sprintf("Use the disk %s as it is. It was cleared and checked on %s", c.Serial, wipe.Ended.Format("2 January 2006"))
		d.risks = append(d.risks, "Only samples of the disk are read now. If it has been connected to another computer since it was cleared, clear it again first")
	} else {
		d.erases = []string{erases(c)}
	}
	prep.do = func() (err error) {
		if member, err = e.host.Prepare(c, lay); err == nil && member.SizeKB != lay.KB() {
			err = fmt.Errorf("%w: the new partition has %d KB, not %d", ErrUncertain, member.SizeKB, lay.KB())
		}
		member.Cleared = cleared
		return err
	}
	mount := step{text: "Mount the disks", expect: Started, do: func() error {
		return e.mount(false)
	}}
	d.risks = append(d.risks, "If this array came from another system, don't start it with that system's old stick afterwards. Its copy of the disk layout will be wrong, and using it could damage data")

	if isParity(slot) {
		d.risks = append(d.risks, name+" is worked out from all the data disks, and no files can be stored on it")
		d.steps = []step{prep,
			{text: "Put it into the array as " + name, expect: Changed, do: func() error {
				s, err := e.place(slot, &member)
				if err == nil && (s.State != driver.ReconDisk || !slices.Equal(targets(s), []int{slot})) {
					err = fmt.Errorf("%w: it says %s, and %s for %s", ErrUncertain, s.State, s.Slot[slot].Status, name)
				}
				return err
			}},
			{text: "Start the array", do: func() error { return e.power(driver.ReconDisk) }}, mount}
		left := parities(s, m, slot)
		risks := len(d.risks)
		d.steps = append(d.steps, rebuilding(e, s, []int{slot}, lay.KB(), d))
		// Nothing is given up here: until the end the array is as safe as before.
		d.risks = append(d.risks[:risks], fmt.Sprintf("Until this is done, the array can survive %d failed disk(s), as before", left),
			"If this is stopped or the power fails, it starts from the beginning. No data is lost by that")
		return d, nil
	}

	d.risks = append(d.risks, name+" has no filesystem afterwards. Use \"disk format\" to make one")
	protected := parities(s, m, -1) > 0
	if !protected {
		d.risks = append(d.risks, "This array has no parity. If the new disk fails, its files are lost")
	}
	d.steps = []step{prep,
		{text: "Put it into the array as " + name, expect: Stopped, do: func() error {
			if err := e.keep(func(m *memo) {
				m.Adding = &Adding{Slot: slot, ID: member.ID, Serial: c.Serial, SizeKB: member.SizeKB, Began: e.Now().UTC(), Verdict: Unfinished}
				delete(m.Fresh, slot)
			}); err != nil {
				return err
			}
			s, err := e.place(slot, &member)
			if err == nil && newcomer(s) != slot {
				err = fmt.Errorf("%w: it says %s for %s", ErrUncertain, s.Slot[slot].Status, name)
			}
			return err
		}},
		{text: "Start the array", do: func() error {
			if err := e.power(driver.Stopped); err != nil {
				return err
			}
			return e.with(func(s *driver.Status) error {
				want := enabled
				if cleared || !protected {
					want = valid | enabled | active
				}
				if x := s.Slot[slot]; x.State != want || x.ID != member.ID || x.SizeKB != member.SizeKB {
					return fmt.Errorf("%w: it didn't accept the disk for %s", ErrUncertain, name)
				}
				return nil
			})
		}}, mount}
	if protected && !cleared {
		d.steps = append(d.steps, clearing(e, slot, lay.KB(), d))
	}
	return d, nil
}

func b2u(b bool) uint64 {
	if b {
		return 1
	}
	return 0
}

// dropNew leaves out a disk that was going to be added. It returns nil if the slot
// holds something else.
func dropNew(e *Engine, v View, a Args) *draft {
	m, err := e.notes()
	slot, e2 := ParseSlot(a.Slot)
	if err != nil || e2 != nil || m.Adding == nil || m.Adding.Closed || m.Adding.Slot != slot || v.Status.Slot[slot].State&active != 0 {
		return nil
	}
	return &draft{steps: []step{{text: fmt.Sprintf("Leave the new disk %s out of the array. The other disks aren't touched", m.Adding.ID), expect: v.State, do: func() error {
		if err := e.keep(func(m *memo) {
			m.Adding.Closed, m.Adding.Verdict, m.Adding.Why = true, Unfinished, "it was left out"
		}); err != nil {
			return err
		}
		return e.rescan()
	}}}}
}

// planClear clears a disk outside the array, or begins again with a new disk that
// is already in its slot.
func planClear(e *Engine, v View, a Args) (*draft, error) {
	m, err := e.notes()
	if err != nil {
		return nil, refuse(CmdDiskClear, err.Error())
	}
	if a.Slot != "" {
		slot, err := ParseSlot(a.Slot)
		if err != nil {
			return nil, refuse(CmdDiskClear, err.Error())
		}
		if v.State != Started && v.State != Maintenance || newcomer(v.Status) != slot || m.Adding == nil || m.Adding.Slot != slot {
			return nil, refuse(CmdDiskClear, SlotName(slot)+" isn't a new disk waiting to be cleared. A disk that is part of the array is never cleared")
		}
		d := &draft{erases: []string{"Everything on the new disk " + m.Adding.ID + ", which isn't part of the array yet"}}
		d.steps = []step{clearing(e, slot, v.Status.Slot[slot].SizeKB, d)}
		return d, nil
	}
	c, err := e.offered(CmdDiskClear, v, m, a, false)
	if err != nil {
		return nil, err
	}
	if len(c.Layouts) == 0 {
		return nil, refuse(CmdDiskClear, "that disk is too small, or has sectors of an unusual size")
	}
	lay := c.Layouts[0]
	for _, l := range c.Layouts { // if it would be larger than parity, the slightly smaller one may fit
		for _, i := range []int{driver.SlotP, driver.SlotQ} {
			if p := v.Status.Slot[i].SizeKB; p != 0 && lay.KB() > p && l.KB() <= p {
				lay = l
			}
		}
	}
	d := &draft{erases: []string{erases(c)}, estimate: 2 * estimate(lay.KB()), risks: []string{
		"This runs in the background and doesn't touch the array. After a restart it goes on where it was",
		"Afterwards the disk can be added to the array at once, without clearing it again"}}
	d.steps = []step{
		{text: fmt.Sprintf("Erase the disk %s and give it one partition for the array", c.Serial), do: func() error {
			if err := e.keep(func(m *memo) { delete(m.Wipes, c.ID) }); err != nil {
				return err
			}
			_, err := e.host.Prepare(c, lay)
			return err
		}},
		{text: "Write zeros to all of it, and then read everything back", do: func() error {
			w := &Wipe{ID: c.ID, Serial: c.Serial, Layout: lay, Began: e.Now().UTC()}
			if err := e.keep(func(m *memo) { m.Wipes[c.ID] = w }); err != nil {
				return err
			}
			return e.wipe(w)
		}}}
	return d, nil
}

var errAsked = errors.New("it was stopped")

func planClearStop(e *Engine, _ View, a Args) (*draft, error) {
	m, err := e.notes()
	if err != nil {
		return nil, refuse(CmdDiskClearStop, err.Error())
	}
	for id, w := range m.Wipes {
		if w.running() && (strings.EqualFold(w.Serial, strings.TrimSpace(a.Disk)) || id == strings.TrimSpace(a.Disk)) {
			return &draft{steps: []step{{text: "Stop clearing the disk " + w.Serial, do: func() error {
				return e.keep(func(m *memo) {
					if w := m.Wipes[id]; w != nil && w.running() {
						w.Why, w.Ended = errAsked.Error(), e.Now().UTC()
					}
				})
			}}}, risks: []string{"What was on the disk is gone already. Clearing it later starts from the beginning"}}, nil
		}
	}
	return nil, refuse(CmdDiskClearStop, "no disk with that serial number is being cleared")
}

// wipe starts or continues clearing in the background. What is remembered never
// runs ahead of what is on the disk.
func (e *Engine) wipe(w *Wipe) error {
	c, err := e.host.Find(w.Serial)
	if err != nil {
		return err
	}
	// Someone may have used the disk in the meantime, in another computer too.
	if why := strings.Join(c.Refuse, "; "); why != "" {
		return errors.New(why)
	}
	if !c.Same(w.ID) || !c.Bare || c.Current == nil || c.Current.Start != w.Layout.Start || c.Current.Bytes != w.Layout.Bytes {
		return errors.New("the disk isn't as it was when the clearing began, so nothing more was written to it")
	}
	e.jobs.Add(1)
	go func() {
		defer e.jobs.Done()
		pos, check, saved := w.PosKB, w.Check, w.PosKB
		step := func(done uint64) error {
			m, err := e.notes()
			if err != nil {
				return err
			}
			if now := m.Wipes[w.ID]; now == nil || !now.running() || !now.Began.Equal(w.Began) {
				return errAsked
			}
			pos = done
			if pos-saved < w.Layout.KB()/100 {
				return nil
			}
			saved = pos
			return e.progress(w, func(x *Wipe) { x.PosKB, x.Check = pos, check })
		}
		err := error(nil)
		if !check {
			if err = e.host.Wipe(c, pos, false, step); err == nil {
				pos, saved, check = 0, 0, true
				err = e.progress(w, func(x *Wipe) { x.PosKB, x.Check = 0, true })
			}
		}
		if err == nil {
			err = e.host.Wipe(c, pos, true, step)
		}
		if errors.Is(err, errAsked) || errors.Is(err, errGone) {
			return
		}
		e.progress(w, func(x *Wipe) {
			x.PosKB, x.Ended, x.Clean = pos, e.Now().UTC(), err == nil
			if err != nil {
				x.Why = shorten(err.Error())
			}
		})
	}()
	return nil
}

// errGone stands for the end of the daemon in tests.
var errGone = errors.New("the daemon has ended")

func (e *Engine) progress(w *Wipe, f func(*Wipe)) error {
	return e.keep(func(m *memo) {
		if x := m.Wipes[w.ID]; x != nil && x.running() && x.Began.Equal(w.Began) {
			f(x)
		}
	})
}

// goOnWiping continues what a restart cut short.
func (e *Engine) goOnWiping() error {
	m, err := e.notes()
	if err != nil {
		return err
	}
	for _, id := range slices.Sorted(maps.Keys(m.Wipes)) {
		w := m.Wipes[id]
		if !w.running() {
			continue
		}
		if err := e.wipe(w); err != nil {
			if err := e.progress(w, func(x *Wipe) { x.Why, x.Ended = shorten(err.Error()), e.Now().UTC() }); err != nil {
				return err
			}
		}
	}
	return nil
}

func planFormat(e *Engine, v View, a Args) (*draft, error) {
	no := func(why string) (*draft, error) { return nil, refuse(CmdDiskFormat, why) }
	slot, err := ParseSlot(a.Slot)
	if err != nil {
		return no(err.Error())
	}
	fs := a.FS
	if fs == "" {
		fs = "xfs"
	}
	inner, vault := strings.CutPrefix(fs, "luks:")
	if inner != "xfs" && inner != "btrfs" && inner != "zfs" {
		return no(fmt.Sprintf("an array disk can have xfs, btrfs or zfs, with luks: before it if it's encrypted, not %q", fs))
	}
	m, err := e.notes()
	if err != nil {
		return no(err.Error())
	}
	d := v.Status.Slot[slot]
	if isParity(slot) || d.ID == "" || m.Fresh[slot] != d.ID {
		return no(SlotName(slot) + " isn't a new disk. A disk that may hold files is never formatted. If it can't be mounted, it has to be repaired")
	}
	if f := fault(v.Status, m, slot); f != "" {
		return no(SlotName(slot) + " " + f)
	}
	what := "an empty " + inner + " filesystem"
	risks := []string{}
	if vault {
		// One key for all of them, as Unraid expects.
		vs, err := e.host.Vaults(v.Status)
		if err != nil {
			return nil, err
		}
		key := a.Key
		if ks := e.host.Keys(); len(key) == 0 && len(ks) > 0 {
			key = ks[len(ks)-1]
		}
		if len(key) < 8 {
			return no("an encrypted disk needs a key of at least 8 characters. Unlock the other disks first, or give a new one")
		}
		for _, x := range vs {
			if err := e.host.Try(v.Status, x.Slot, key); errors.Is(err, ErrKey) {
				return no("that key doesn't open " + SlotName(x.Slot) + ". All encrypted disks have to have the same key")
			} else if err != nil {
				return nil, err
			}
		}
		key = slices.Clone(key)
		what = "an encrypted disk with " + what + " in it"
		risks = append(risks, "Without the key nobody can read this disk again, not even you. Make sure that you have it in a safe place",
			"Back up its header afterwards. If the beginning of the disk is lost, only that backup helps")
		a.Key = key
	}
	return &draft{risks: risks, erases: []string{fmt.Sprintf("Nothing. %s (%s) was added by ArkNAS and hasn't held any files since", SlotName(slot), d.ID)},
		steps: []step{{text: fmt.Sprintf("Make %s on %s, and mount it", what, SlotName(slot)), do: func() error {
			if vault {
				e.host.Hold(a.Key)
				if err := e.keep(func(m *memo) {
					if m.Keyed == nil {
						m.Keyed = map[string]time.Time{}
					}
					m.Keyed[d.ID] = e.Now().UTC()
				}); err != nil {
					return untouched{err}
				}
			}
			err := e.with(func(s *driver.Status) error { return e.host.Format(s, slot, fs, a.Key) })
			if err != nil {
				return err
			}
			return e.keep(func(m *memo) { delete(m.Fresh, slot) })
		}}}}, nil
}
