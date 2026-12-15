package array

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/health"
)

// HealthHost connects the array with what watches the drives.
type HealthHost interface {
	Health() *health.Monitor         // nil if nothing does
	DriveOf(device string) string    // the kernel's name of the drive that a partition is on, or ""
	DriveNamed(serial string) string // the same for a serial number
	Connected() string               // changes whenever a drive comes or goes. Asks no drive
	// SampleFiles reads some files of a mounted disk completely, past what the system
	// remembers. It says how many there were, and how many couldn't be read.
	SampleFiles(slot int) (read, bad int, err error)
}

// Watch keeps an eye on the drives. The daemon's clock calls it every few seconds,
// after Tick. It returns quickly, whatever the drives do.
func (e *Engine) Watch() error {
	m := e.host.Health()
	if m == nil {
		return nil
	}
	return m.Tick(e.use())
}

// use tells the monitor what the drives are doing, and what people should know about
// the array.
func (e *Engine) use() health.Use {
	u := health.Use{Labels: map[string]string{}, Above: map[string][]string{}, Busy: map[string]health.Work{}}
	v := e.View()
	s := v.Status
	e.mu.Lock()
	job := e.active[removing] || e.active[swapping]
	e.mu.Unlock()
	var w health.Work
	switch {
	case s != nil && s.Syncing() && work(s) != "parity check":
		w = health.Work{What: "the " + work(s), Alone: true}
	case job:
		w = health.Work{What: "emptying or copying a disk", Alone: true}
	case s != nil && s.Syncing():
		w.What = "the parity check"
	case v.Busy:
		w.What = "a change of the array"
	}
	if s != nil {
		for i, d := range s.Slot {
			if d.MemberKB == 0 {
				continue
			}
			name := e.host.DriveOf(d.MemberName)
			if name == "" {
				continue
			}
			u.Labels[name] = SlotName(i)
			if d.Device != "" && !isParity(i) && s.State == driver.Started {
				u.Above[name] = []string{d.Device}
			}
			if w.What != "" {
				u.Busy[name] = w
			}
		}
	}
	for _, w := range v.Wipes {
		if w.running() {
			u.Busy[e.host.DriveNamed(w.Serial)] = health.Work{What: "clearing it", Alone: true}
		}
	}
	if v.Swap != nil && v.Swap.going() && job {
		u.Busy[e.host.DriveNamed(v.Swap.Serial)] = w
	}
	u.Other = e.alerts(v)
	if e.More != nil {
		e.More(&u)
	}
	return u
}

// alerts lists what people should know about the array itself.
func (e *Engine) alerts(v View) (out []health.Alert) {
	add := func(what, drive string, l health.Level, text, do string) {
		out = append(out, health.Alert{What: what, Drive: drive, Level: l, Text: text, Do: do})
	}
	if v.State == Unknown && !v.Busy {
		add("array", "", health.Urgent, "The state of the array isn't known: "+shorten(fmt.Sprint(v.Err)), "Don't change anything on the disks. Save the diagnostics")
	}
	if v.State == Unsettled {
		add("change", "", health.Warning, e.Finding(), "Look into it, and then run \"array settle\"")
	}
	if r := v.Recovery; r != nil {
		do := "See what to do on the array's page"
		if len(r.Options) > 0 {
			do = r.Options[0].Text
		}
		add("failures", "", health.Urgent, r.Text, do)
	}
	fs, _ := e.faults(v.Status)
	for _, f := range fs {
		l, what := health.Warning, "notes"
		if f.Slot >= 0 {
			what = SlotName(f.Slot)
		}
		if f.FromParity {
			l = health.Urgent // another failure may cost data
		}
		add(what, f.ID, l, f.Text, "Check the cables and power of this disk first. If it has really failed, replace it")
	}
	cs, _, err := e.Checks()
	if err != nil {
		return out
	}
	for _, c := range slices.Backward(cs) {
		if c.Outcome != Finished {
			continue
		}
		if c.Errors > 0 {
			l, text := health.Warning, fmt.Sprintf("The parity check of %s found %d errors", c.Ended.Format("2 January 2006"), c.Errors)
			if c.Correct {
				l, text = health.Note, text+" and corrected parity"
			}
			add("parity check", "", l, text, c.Advice)
		}
		break
	}
	return out
}

// advice says what is known about the health of a disk that is about to get a place in
// the array. It only warns: the decision is a person's.
func (e *Engine) advice(c *Candidate) (out []string) {
	m := e.host.Health()
	if m == nil {
		return nil
	}
	x, err := m.Fresh(c.Name)
	if err != nil {
		return []string{fmt.Sprintf("Nothing is known about the health of the disk %s: %v", c.Serial, err)}
	}
	for _, s := range x.Advice() {
		out = append(out, fmt.Sprintf("The disk %s: %s", c.Serial, s))
	}
	return out
}

// waits reports whether work that a missing disk holds up should still wait. Looking
// for the disk reads every drive, which would keep all of them awake. So it's tried
// only when a drive was connected, and otherwise once an hour.
func (e *Engine) waits() bool {
	return e.missed != "" && e.missed == e.host.Connected() && e.Now().Sub(e.missedAt) < time.Hour
}

func (e *Engine) missing() { e.missed, e.missedAt = e.host.Connected(), e.Now() }

// ---- testing a disk

// tested finds the drive that a test is about, by its slot or serial number.
func (e *Engine) tested(c Command, v View, a Args) (m *health.Monitor, name, label string, err error) {
	if m = e.host.Health(); m == nil {
		return nil, "", "", refuse(c, "nothing watches the health of the disks now")
	}
	switch {
	case a.Disk != "":
		label = "the disk " + strings.TrimSpace(a.Disk)
		name = e.host.DriveNamed(strings.TrimSpace(a.Disk))
	case a.Slot != "":
		slot, err := ParseSlot(a.Slot)
		if err != nil {
			return nil, "", "", refuse(c, err.Error())
		}
		label = SlotName(slot)
		if v.Status != nil && v.Status.Slot[slot].MemberKB != 0 {
			name = e.host.DriveOf(v.Status.Slot[slot].MemberName)
		}
	default:
		return nil, "", "", refuse(c, "say which disk, by its slot or serial number")
	}
	if name == "" {
		return nil, "", "", refuse(c, label+" isn't connected")
	}
	return m, name, label, nil
}

func planDiskTest(e *Engine, v View, a Args) (*draft, error) {
	m, name, label, err := e.tested(CmdDiskTest, v, a)
	if err != nil {
		return nil, err
	}
	k := health.TestKind(a.Test)
	if k == "" {
		k = health.Short
	}
	if k != health.Short && k != health.Extended {
		return nil, refuse(CmdDiskTest, fmt.Sprintf("a test is \"short\" or \"extended\", not %q", a.Test))
	}
	if w := e.use().Busy[name]; w.Alone {
		return nil, refuse(CmdDiskTest, "that has to wait for the end of "+w.What)
	}
	x, err := m.Fresh(name)
	if err != nil {
		return nil, refuse(CmdDiskTest, err.Error())
	}
	if x.Test != nil || x.Reading != nil && x.Reading.Running {
		return nil, refuse(CmdDiskTest, "a test is running on this disk already. \"disk test --stop\" ends it")
	}
	if x.Reading != nil && x.Reading.Silent {
		return nil, refuse(CmdDiskTest, "this disk doesn't report its health, so it can't be tested this way")
	}
	d := &draft{risks: []string{"Nothing on the disk is changed, and it can be used meanwhile. It's slower, and so is the test"}}
	if x.Power == health.Asleep {
		d.risks = append(d.risks, "The disk is asleep. The test wakes it")
	}
	if x.Reading != nil {
		d.estimate = time.Duration(x.Reading.Minutes[k]) * time.Minute
	}
	if k == health.Extended {
		d.risks = append(d.risks, "It reads the whole disk, which takes many hours on a large one. A rebuild, clearing or copying stops it")
	}
	d.steps = []step{{text: fmt.Sprintf("Start the %s test of %s. The disk does it by itself", k, label), do: func() error {
		if err := m.Start(name, k); err != nil {
			return untouched{err}
		}
		return nil
	}}}
	return d, nil
}

func planTestStop(e *Engine, v View, a Args) (*draft, error) {
	m, name, label, err := e.tested(CmdDiskTestStop, v, a)
	if err != nil {
		return nil, err
	}
	x, err := m.Fresh(name)
	if err != nil {
		return nil, refuse(CmdDiskTestStop, err.Error())
	}
	if x.Test == nil && (x.Reading == nil || !x.Reading.Running) {
		return nil, refuse(CmdDiskTestStop, "no test is running on "+label)
	}
	return &draft{steps: []step{{text: "Stop the test of " + label, do: func() error {
		if err := m.Stop(name); err != nil {
			return untouched{err}
		}
		return nil
	}}}}, nil
}
