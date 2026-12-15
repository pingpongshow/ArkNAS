package array

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/superblock"
)

var (
	// Only these parts of the kernel say something about disks. Everything else
	// could name anything.
	telling = regexp.MustCompile(`^(nmd|md|ata\d|sd |scsi|nvme|blk_update_request|I/O error|critical|Buffer I/O|XFS|BTRFS|usb \d|mpt|ahci|device-mapper)`)
	// A path may be a file name. The array's own devices and folders aren't.
	paths   = regexp.MustCompile(`(^|[\s"'(=:,])(/[^\s"',;:)]+)`)
	ours    = regexp.MustCompile(`^(/dev/(nmd\d+(p1)?|(sd[a-z]+|nvme\d+n\d+|mmcblk\d+)(p?\d+)?)|/mnt/disk\d+)$`)
	quoted  = regexp.MustCompile(`"[^"]*"|'[^']*'|\([^()]*\.[A-Za-z0-9]{1,5}\)`)
	longHex = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f-]{27}\b|\b[0-9a-f]{16,}\b`)
	// Lines that are there to name a device, and the driver's echo of our commands.
	naming   = regexp.MustCompile(`(?i)serial|nqn\.|wwn|label`)
	imported = regexp.MustCompile(`^(nmdcmd \(\d+\): import \d+ \S+ \d+ \d+ \d+) .*|^(nmd: import disk\d+: \(\S+\)) \S+( size: \d+).*`)
	btrfsExt = regexp.MustCompile(`path|name|file`)
)

// Diagnostics is a report for someone who helps. It holds no file names, keys,
// passwords or serial numbers, and it's plain text, so its owner can read it first.
func (e *Engine) Diagnostics() ([]byte, error) {
	var b strings.Builder
	p := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	p("ArkNAS array report, %s", e.Now().UTC().Format(time.RFC3339))
	v := e.View()
	p("state: %s, busy: %v, error: %v", v.State, v.Busy, v.Err != nil)
	m, err := e.notes()
	if err != nil {
		p("the notes can't be read")
	}
	hide := hider(v.Status, m)
	if s := v.Status; s != nil {
		p("\ndriver: %s, events %d, disks %d, disabled %d, replaced %d, invalid %d, missing %d, wrong %d, new %d", s.State, s.Events, s.Disks, s.Disabled, s.Replaced, s.Invalid, s.Missing, s.Wrong, s.New)
		p("action: %q, size %d KB, running %v, at %d KB, correcting %v", s.Action, s.ResyncSizeKB, s.Syncing(), s.ResyncPosKB, s.Correcting)
		p("last run: %d to %d, errors %d, exit %d", s.SyncStart, s.SyncEnd, s.SyncErrors, s.SyncExit)
		for i, d := range s.Slot {
			if d.State == 0 && d.MemberKB == 0 || isParity(i) && d.SizeKB == 0 && d.MemberKB == 0 {
				continue
			}
			p("%s: bits %d, %d KB, %s, has %d KB from sector %d as %s, is %s, reads %d, writes %d, errors %d", SlotName(i), d.State, d.SizeKB, d.Status,
				d.MemberKB, d.MemberOffset, d.MemberName, hide(d.MemberID), d.Reads, d.Writes, d.NumErrors)
		}
	}
	for _, f := range v.Faults {
		p("fault: %s", hide(f.Text))
	}
	if h := m.Hold; h != nil {
		p("\nwriting stopped %s (%s): failing %v, lost %v. %s %s", h.Since.Format(time.RFC3339), h.Kind, h.Failing, h.Lost, hide(h.Why), hide(h.Open))
	}
	for _, r := range m.Rebuild.each() {
		p("rebuild of %s: %s to %s, %s, %s, %s", SlotName(r.Slot), r.Began.Format(time.RFC3339), r.Ended.Format(time.RFC3339), r.Verdict, hide(r.Why), hide(r.Files))
	}
	for i, x := range m.Exams {
		p("filesystem of %s at %s: %q %q journal %v", SlotName(i), x.Time.Format(time.RFC3339), x.FS, x.Kind, x.Journal) // the check's own words can name files
	}
	if h := e.host.Health(); h != nil {
		for _, x := range h.List() { // without the names of programs that woke a drive
			label := x.Label
			if strings.HasPrefix(label, "pool ") {
				label = "a pool" // its owner chose the name
			}
			p("drive %s (%s, %s): %s, woken %d times, trouble %v, stays awake %v", x.Name, x.Kind, label, x.Power, len(x.Wakes), x.Trouble != "", x.Restless != "")
			if r := x.Reading; r != nil {
				p("  %d degrees, %d hours, replaced %d, pending %d, lost %d, transfer errors %d, says it fails: %v", r.Temp, r.Hours, r.Counts.Replaced, r.Counts.Pending, r.Counts.Lost, r.Counts.Cable, r.Failing)
			}
			for _, t := range x.Results {
				p("  %s test of %s: %s", t.Kind, t.Began.UTC().Format(time.RFC3339), t.Outcome)
			}
			for _, a := range x.Alerts {
				p("  alert since %s: %s, %s", a.Since.UTC().Format(time.RFC3339), a.What, a.Level)
			}
		}
	}
	if cs, unclean, err := e.Checks(); err == nil {
		p("\nunclean stop: %v", !unclean.IsZero())
		for _, c := range cs[max(0, len(cs)-10):] {
			p("check: %s to %s by %s, correcting %v, %d of %d KB, errors %d, %q, places %v", c.Began.UTC().Format(time.RFC3339), c.Ended.UTC().Format(time.RFC3339), c.By, c.Correct, c.PosKB, c.SizeKB, c.Errors, c.Outcome, c.Places)
		}
	}
	p("")
	recs := e.History()
	for _, r := range recs[max(0, len(recs)-60):] {
		p("journal: %s op %d %s %q step %d %s", r.Time.Format(time.RFC3339), r.Op, r.Kind, string(r.Command), r.Step, hide(r.Text))
	}
	p("")
	var lines []string
	for _, l := range e.host.Messages() {
		if naming.MatchString(l) {
			continue
		}
		l = imported.ReplaceAllString(l, "$1$2 <a disk>$3")
		if telling.MatchString(l) && !(strings.HasPrefix(l, "BTRFS") && btrfsExt.MatchString(l)) {
			lines = append(lines, "kernel: "+hide(l))
		}
	}
	p("%s", strings.Join(lines[max(0, len(lines)-400):], "\n"))
	return []byte(b.String()), nil
}

// hider replaces serial numbers with slot names, and removes anything that could be
// a file name.
func hider(s *driver.Status, m memo) func(string) string {
	known := map[string]string{}
	add := func(id, name string) {
		if id == "" {
			return
		}
		known[id] = "<the disk of " + name + ">"
		if n := id[strings.LastIndexByte(id, '_')+1:]; len(n) > 3 {
			known[n] = "<serial number of " + name + ">"
		}
	}
	for i, id := range m.Was {
		add(id, SlotName(i))
	}
	for _, r := range m.Rebuild.each() {
		add(r.Old, SlotName(r.Slot)+" before")
		add(r.ID, SlotName(r.Slot)+" now")
	}
	for i, o := range m.Old {
		add(o.ID, SlotName(i)+" put back")
	}
	if a := m.Adding; a != nil {
		add(a.ID, "new "+SlotName(a.Slot))
		add("_"+a.Serial, "new "+SlotName(a.Slot))
	}
	for id, w := range m.Wipes {
		add(id, "a cleared disk")
		add("_"+w.Serial, "a cleared disk")
	}
	if w := m.Swap; w != nil {
		add(w.NewID, "new parity")
		add("_"+w.Serial, "new parity")
	}
	if n := m.New; n != nil {
		for i, p := range n.Slots {
			add(p.ID, "planned "+SlotName(i))
			add("_"+p.Serial, "planned "+SlotName(i))
		}
	}
	if o := m.Earlier; o != nil {
		if sb, err := superblock.Parse(o.File); err == nil {
			for _, d := range sb.Assigned() {
				add(d.ID, "earlier "+SlotName(d.Slot))
			}
		}
	}
	if s != nil {
		for i, d := range s.Slot {
			add(d.ID, SlotName(i))
			add(d.MemberID, SlotName(i))
		}
	}
	var ids []string
	for id := range known {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b string) int { return len(b) - len(a) }) // a whole ID before its part
	return func(t string) string {
		t = strings.Map(func(r rune) rune {
			if r == '\n' || r == '\r' {
				return ' '
			}
			return r
		}, t)
		for _, id := range ids {
			t = strings.ReplaceAll(t, id, known[id])
		}
		t = quoted.ReplaceAllString(t, "<hidden>")
		t = longHex.ReplaceAllString(t, "<hidden>")
		return paths.ReplaceAllStringFunc(t, func(x string) string {
			at := strings.IndexByte(x, '/')
			if ours.MatchString(strings.TrimRight(x[at:], ".")) {
				return x
			}
			return x[:at] + "<hidden>"
		})
	}
}
