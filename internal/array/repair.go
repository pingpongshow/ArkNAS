package array

import (
	"fmt"
	"strings"
	"time"

	"arrayinspect/internal/driver"
)

// Ailment is why a disk can't be mounted.
type Ailment string

const (
	Encrypted      Ailment = "encrypted"   // it needs its key, not a repair
	DamagedFiles   Ailment = "damaged"     // the filesystem's own check found errors
	PendingJournal Ailment = "journal"     // changes wait in the journal, and everything else is judged after that
	Foreign        Ailment = "unsupported" // a filesystem this system can't use
	Unrecognised   Ailment = "unknown"     // no filesystem was found
	Unreadable     Ailment = "unreadable"  // the disk itself fails
)

// Exam is what a look at a disk's filesystem found. Nothing is changed by it.
type Exam struct {
	ID      string    `json:"id"`
	Time    time.Time `json:"time"`
	Events  int       `json:"events"` // of the array file; it changes at every start
	FS      string    `json:"fs"`
	Kind    Ailment   `json:"kind,omitempty"` // "" if everything is in order
	Text    string    `json:"text,omitempty"` // what the check said
	Journal bool      `json:"journal,omitempty"`
	// Fixable says that a repair exists that is known to be reasonably safe.
	Fixable bool `json:"fixable,omitempty"`
}

// meaning explains an ailment to someone who just wants their files.
func (x Exam) meaning() string {
	switch x.Kind {
	case "":
		return "The filesystem is in order."
	case Encrypted:
		return "It's encrypted and locked. That isn't damage: it needs its key, and a repair would only do harm."
	case Foreign:
		return "Its filesystem can't be used by this system. " + x.Text
	case Unrecognised:
		return "No filesystem was found on it. If it should hold files, don't format it: another disk may be in the wrong place, or the beginning of this one was overwritten. " + x.Text
	case Unreadable:
		return "It can't be read: " + x.Text
	case PendingJournal:
		return "Its last changes are still in the filesystem's journal, because it wasn't closed properly or the journal can't be applied."
	}
	return "Its filesystem is damaged. Don't format it. What is known: " + x.Text
}

// emulated reports whether a running array works out a disk's contents from parity.
func emulated(s *driver.Status, i int) bool {
	return s.State == driver.Started && s.Slot[i].State&active != 0 && s.Slot[i].State&valid == 0
}

// explained says about each disk that isn't mounted why that is: because of its key,
// because of damage, and whether the disk is there at all.
func (e *Engine) explained(s *driver.Status, ds []DiskInfo) []DiskInfo {
	m, err := e.notes()
	if err != nil {
		return ds
	}
	for i := range ds {
		d := &ds[i]
		x, ok := m.Exams[d.Slot]
		if ok = ok && x.ID == s.Slot[d.Slot].ID && x.Events == s.Events; ok {
			d.Kind, d.Detail = x.Kind, x.meaning()
		} else if d.Kind != "" {
			d.Detail = Exam{Kind: d.Kind, Text: d.Detail}.meaning()
			if d.Kind == DamagedFiles {
				d.Detail = strings.TrimSuffix(d.Detail, ".") + ". \"disk check\" finds out more without changing anything."
			}
		}
		if d.Emulated = emulated(s, d.Slot); d.Emulated && d.Kind != "" {
			d.Detail = "This disk is out of use, and its contents come from parity and the other disks. " + d.Detail
		}
	}
	return ds
}

// dataDisk finds the disk that a command about a filesystem means.
func dataDisk(c Command, s *driver.Status, name string) (int, error) {
	slot, err := ParseSlot(name)
	if err != nil {
		return 0, refuse(c, err.Error())
	}
	if isParity(slot) {
		return 0, refuse(c, "a parity disk has no filesystem")
	}
	if d := s.Slot[slot]; d.State&active == 0 || d.SizeKB == 0 {
		return 0, refuse(c, SlotName(slot)+" isn't in use")
	}
	return slot, nil
}

// examine looks at a disk and remembers what was found.
func (e *Engine) examine(slot int) (x Exam, err error) {
	err = e.with(func(s *driver.Status) error {
		e.filesBegin(CmdDiskCheck)
		defer e.looking.Store(nil)
		if x, err = e.host.Examine(s, slot, e.pulse); err != nil {
			return err
		}
		x.ID, x.Events, x.Time, x.Text = s.Slot[slot].ID, s.Events, e.Now().UTC(), shorten(x.Text)
		return e.keep(func(m *memo) {
			if m.Exams == nil {
				m.Exams = map[int]Exam{}
			}
			m.Exams[slot] = x
		})
	})
	return x, err
}

func planDiskCheck(e *Engine, v View, a Args) (*draft, error) {
	slot, err := dataDisk(CmdDiskCheck, v.Status, a.Slot)
	if err != nil {
		return nil, err
	}
	d := &draft{steps: []step{{text: fmt.Sprintf("Check the filesystem of %s without changing anything", SlotName(slot)), do: func() error {
		if _, err := e.examine(slot); err != nil {
			return untouched{err}
		}
		return nil
	}}}}
	if v.State == Started {
		d.risks = append(d.risks, "If the disk is mounted, it can be read but not written during the check. That may take minutes")
	}
	return d, nil
}

// planRepair repairs a filesystem through the array's own device, so that parity
// stays right. The disk itself is never touched directly.
func planRepair(e *Engine, v View, a Args) (*draft, error) {
	no := func(why ...string) (*draft, error) { return nil, refuse(CmdDiskRepair, why...) }
	slot, err := dataDisk(CmdDiskRepair, v.Status, a.Slot)
	if err != nil {
		return nil, err
	}
	m, err := e.notes()
	if err != nil {
		return no(err.Error())
	}
	name := SlotName(slot)
	x, ok := m.Exams[slot]
	if !ok || x.ID != v.Status.Slot[slot].ID || x.Events != v.Status.Events {
		return no("the filesystem has to be checked first. Run \"disk check\" for " + name)
	}
	switch {
	case x.Kind == PendingJournal:
	case x.Kind != DamagedFiles:
		return no(x.meaning())
	case !x.Fixable:
		return no("there is no repair for this damage that is safe enough to offer. Copy what can still be read to another disk, and restore the rest from a backup. The check says: " + x.Text)
	case a.Discard && !x.Journal:
		return no("the journal doesn't have to be discarded for this repair")
	}
	d := &draft{}
	if emulated(v.Status, slot) {
		d.risks = append(d.risks, fmt.Sprintf("%s is out of use, and its contents come from parity and the other disks. The repair changes what parity says about it. "+
			"The disk that was taken out isn't touched. Keep it: its filesystem may still be in order", name))
	}
	if why, err := e.stale(); err != nil {
		return nil, err
	} else if why != "" && emulated(v.Status, slot) {
		d.risks = append(d.risks, "The damage may come from parity and not from the disk: "+why)
	}
	// From the first change on, the earlier check says nothing any more.
	changing := func(f func(*driver.Status) error) func() error {
		return func() error {
			if err := e.keep(func(m *memo) { delete(m.Exams, slot) }); err != nil {
				return untouched{err}
			}
			return e.with(f)
		}
	}
	repair := func(discard bool) func(*driver.Status) error {
		return func(s *driver.Status) error { return e.host.Repair(s, slot, x.FS, discard) }
	}
	switch {
	case x.Journal && !a.Discard:
		d.steps = append(d.steps, step{text: fmt.Sprintf("Mount %s once, so that the changes in its journal are applied, and unmount it", name), do: changing(func(s *driver.Status) error {
			if err := e.host.Replay(s, slot); err != nil {
				return fmt.Errorf("%w. The journal can't be applied. The only other way is to discard it, which loses the last changes. Ask for the repair again with that choice if you accept that", err)
			}
			return nil
		})}, step{text: "Check it again, and repair what is still damaged", do: func() error {
			now, err := e.examine(slot)
			if err == nil && now.Kind == DamagedFiles && now.Fixable {
				err = changing(repair(false))()
			}
			return err
		}})
	case x.Journal:
		d.erases = append(d.erases, fmt.Sprintf("The journal of %s. Files that were written or changed shortly before it was last in use may be lost or damaged", name))
		d.steps = append(d.steps, step{text: fmt.Sprintf("Discard the journal of %s and repair its filesystem", name), do: changing(repair(true))})
	default:
		d.steps = append(d.steps, step{text: fmt.Sprintf("Repair the filesystem of %s", name), do: changing(repair(false))})
	}
	d.risks = append(d.risks, "A repair makes the filesystem consistent again, but it can't bring back lost data. Files it can't place end up in the folder lost+found",
		"If there is a backup or another copy of these files, make sure that it's readable before you go on")
	d.steps = append(d.steps, step{text: "Check the result without changing anything", do: func() error {
		now, err := e.examine(slot)
		if err == nil && now.Kind != "" {
			err = fmt.Errorf("the repair didn't help. %s", now.meaning())
		}
		return err
	}})
	return d, nil
}

// Examined is what the last check of a disk found, if it's still worth something.
func (e *Engine) Examined(slot int) (Exam, bool) {
	s, err := e.g.Status()
	if err != nil {
		return Exam{}, false
	}
	m, err := e.notes()
	x, ok := m.Exams[slot]
	return x, err == nil && ok && x.ID == s.Slot[slot].ID && x.Events == s.Events
}

// tail keeps the end of a program's output, which has the result.
func tail(out string, lines int) string {
	l := strings.Split(strings.TrimSpace(out), "\n")
	return strings.Join(l[max(0, len(l)-lines):], " / ")
}
