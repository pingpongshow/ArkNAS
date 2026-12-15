// Package sim imitates the NonRAID array driver (version 2.9.40) without disks,
// a kernel or root access. It follows the driver's observed behaviour, quirks
// included, because the storage daemon has to cope with those.
//
// It was written for ArkNAS from the driver's documented interface and from
// what the driver does; it doesn't contain the driver's code. The scripts in
// driver/script are run on both, and their transcripts must match.
//
// Differences on purpose:
//   - No cache: every read reaches the disk. The driver may answer from memory.
//   - Checks only move when Advance is called, so tests can stop them anywhere.
//   - Commands that would damage the kernel's memory return ErrUnsafe.
package sim

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/superblock"
)

// ErrCrashed means the real driver would have crashed the whole system here. The
// storage daemon must never cause it.
var ErrCrashed = errors.New("the real driver would have crashed the system")

// ErrSpoiled means the real driver would have written parity into the page of
// zeros that the whole system shares. From then on any program can find garbage
// where it expects blank memory. It happens after "set invalidslot 98" with only
// one parity disk; "set invalidslot 98 29" is the safe way to say so.
var ErrSpoiled = errors.New("the real driver would have damaged the system's memory")

// ErrUnsafe means the real driver would have written outside its own memory.
var ErrUnsafe = errors.New("this command would corrupt memory in the real driver")

const (
	valid   = 1
	enabled = 2
	active  = 4
)

// member is the physical disk assigned to a slot since the driver was loaded.
type member struct {
	status, name, id    string
	offset, size        uint64
	erased              bool
	reads, writes, errs uint64
	failRead, failWrite bool
}

func (m *member) present() bool { return !strings.Contains(m.status, "DISK_NP") }

// Sim is one loaded driver.
type Sim struct {
	mu sync.Mutex
	// Disks are the devices that exist now, by name under /dev.
	Disks map[string]*Disk
	// Save receives the array file each time the driver writes it. May be nil.
	Save func([]byte)
	// Now may be replaced in tests.
	Now func() time.Time

	name                                                      string
	sb                                                        *superblock.Superblock
	m                                                         [driver.Slots]member
	state                                                     string
	running                                                   bool
	crashed                                                   error
	device                                                    [driver.Slots]uint64 // sizes of the devices made at start
	open                                                      int
	disks, disabled, replaced, invalid, missing, wrong, fresh int
	swapP, swapQ                                              int
	badA, badB                                                int // slots that start out untrusted in a new array

	action      string
	actionKB    uint64 // only worked out when the status is read, as in the driver
	syncKB, pos uint64 // pos counts 1 KB blocks
	fix, stop   bool
	rebuildMode bool // rebuild-write instead of the default read-modify-write
}

// Load starts the driver with an array file. A missing or damaged file gives an
// empty array, silently, exactly like the driver.
func Load(name string, file []byte, disks map[string]*Disk) *Sim {
	s := &Sim{Disks: disks, Now: time.Now, name: name, state: driver.Stopped, badA: driver.SlotP, badB: driver.SlotQ}
	sb, err := superblock.Parse(file)
	if err != nil {
		sb = &superblock.Superblock{Major: 2, Minor: 9, Patch: 40, Created: s.Now(), Clean: true}
	}
	if sb.Major != 2 {
		sb.Major, sb.Minor, sb.Patch = 2, 9, 40
		for i := range sb.Disks {
			if sb.Disks[i].ID == "" {
				sb.Disks[i].ID = "_" // an empty model and serial, joined
			}
		}
	}
	if sb.Disks[driver.SlotP].State&active != 0 {
		sb.Disks[driver.SlotQ].State |= active
	}
	for i := range s.m {
		sb.Disks[i].Slot, s.m[i].status = i, driver.DiskNone
	}
	sb.NumDisks, s.sb = 2, sb
	return s
}

func isParity(slot int) bool { return slot == driver.SlotP || slot == driver.SlotQ }

func (s *Sim) save() {
	s.sb.Updated = s.Now()
	s.sb.Events++
	if s.Save != nil {
		s.Save(s.sb.Encode())
	}
}

// number reads leading digits the way the kernel does: anything else is zero.
func number(t string) int64 {
	neg := strings.HasPrefix(t, "-")
	t = strings.TrimPrefix(t, "-")
	n := 0
	for n < len(t) && t[n] >= '0' && t[n] <= '9' {
		n++
	}
	v, _ := strconv.ParseUint(t[:n], 10, 64)
	if neg {
		return -int64(v)
	}
	return int64(v)
}

func cut(t string, n int) string { return t[:min(len(t), n)] }

func (s *Sim) Command(line string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.crashed != nil {
		return s.crashed
	}
	if len(line) > driver.MaxCommand {
		return syscall.EINVAL
	}
	line, _, _ = strings.Cut(line, "\x00")
	f := strings.FieldsFunc(line, func(r rune) bool { return strings.ContainsRune(" ,\t\n", r) })
	if len(f) == 0 {
		return syscall.EINVAL
	}
	arg := func(i int, def string) string {
		if i < len(f) {
			return f[i]
		}
		return def
	}
	var e syscall.Errno
	switch f[0] {
	case "status":
	case "set":
		return s.set(f[1:])
	case "import":
		slot := number(arg(1, "0"))
		if slot >= driver.Slots {
			return syscall.EPERM
		}
		if slot < 0 {
			return ErrUnsafe
		}
		e = s.assign(int(slot), member{name: cut(arg(2, ""), driver.MaxName), offset: uint64(number(arg(3, "0"))),
			size: uint64(number(arg(4, "0"))), erased: number(arg(5, "0")) != 0, id: cut(arg(6, ""), driver.MaxID)})
	case "start":
		e = s.start(arg(1, driver.Stopped))
	case "stop":
		e = s.halt()
	case "check":
		e = s.check(strings.ToUpper(arg(1, "CORRECT")), uint64(number(arg(2, "0"))))
	case "nocheck":
		e = s.nocheck(strings.ToUpper(arg(1, "CANCEL")))
	case "label":
		if s.running || len(arg(1, "")) > driver.MaxLabel {
			return syscall.EINVAL
		}
		s.sb.Label = arg(1, "")
		s.save()
	case "dump":
	default:
		return syscall.EINVAL
	}
	if e != 0 {
		return e
	}
	return nil
}

func (s *Sim) set(f []string) error {
	if len(f) == 0 {
		return syscall.EINVAL
	}
	v := int64(0)
	if len(f) > 1 {
		v = number(f[1])
	}
	switch f[0] {
	case "md_trace", "md_num_stripes", "md_queue_limit", "md_sync_limit", "md_restrict", "resync_start", "resync_end":
	case "md_write_method":
		if v != 0 && v != 1 {
			return syscall.EINVAL
		}
		s.rebuildMode = v == 1
	case "invalidslot":
		s.badA, s.badB = driver.SlotP, driver.SlotQ
		if len(f) > 1 {
			s.badA, s.badB = int(v), 99
		}
		if len(f) > 2 {
			s.badB = int(number(f[2]))
		}
	case "rderror", "wrerror":
		if v < 0 || v >= driver.Slots {
			return ErrUnsafe
		}
		if f[0] == "rderror" {
			s.m[v].failRead = true
		} else {
			s.m[v].failWrite = true
		}
	default:
		return syscall.EINVAL
	}
	return nil
}

// serial is the part of an ID after the last underscore. Only that part and the
// size decide whether a disk is the one on record.
func serial(id string) string { return id[strings.LastIndexByte(id, '_')+1:] }

func matches(d *superblock.Disk, m *member) bool {
	return d.SizeKB == m.size && serial(d.ID) == serial(m.id)
}

// assign handles "import": a disk, or nothing, is put in a slot. Counters only
// ever go up here, so assigning a slot twice counts it twice. Reload to reset.
func (s *Sim) assign(slot int, m member) syscall.Errno {
	if s.running {
		return syscall.EINVAL
	}
	if m.size == 0 || s.Disks[m.name] == nil {
		m = member{} // a disk that can't be opened counts as absent, without an error
	}
	here := m.size != 0
	if here {
		s.disks++
	}
	d := &s.sb.Disks[slot]
	on, good, same := d.State&enabled != 0, d.State&valid != 0, matches(d, &m)
	inUse := d.State&active != 0
	switch {
	case !inUse:
		*d = superblock.Disk{Slot: slot}
		m.status = driver.DiskNone
		if here {
			m.status = driver.DiskNew
			s.fresh++
		}
	case on && good:
		switch {
		case !here:
			m.status = driver.DiskMissing
			s.missing++
		case !same:
			m.status = driver.DiskWrong
			s.wrong++
		default:
			m.status = driver.DiskOK
		}
	case on && here:
		m.status = driver.DiskInvalid
	case on: // a rebuild target that has gone: give up on it
		m.status = driver.DiskNoneDisabled
		d.State &^= enabled
		s.disabled++
	default:
		s.disabled++
		switch {
		case !here:
			m.status = driver.DiskNoneDisabled
		case same:
			m.status = driver.DiskDisabled
		default:
			m.status = driver.DiskDisabledNew
			s.replaced++
		}
	}
	if inUse && !good {
		s.invalid++
	}
	s.m[slot] = m
	if (inUse || here) && !isParity(slot) {
		s.sb.NumDisks = max(s.sb.NumDisks, uint32(slot)+2)
	}
	s.state = s.judge()
	return 0
}

// judge decides what the assigned disks mean together.
func (s *Sim) judge() string {
	if s.disks != 0 && s.sb.NumDisks == 2 {
		return driver.NoDataDisks
	}
	var biggest, parity uint64
	for i := range s.m {
		if !isParity(i) {
			biggest = max(biggest, s.m[i].size, s.sb.Disks[i].SizeKB)
		} else if n := s.m[i].size; n != 0 && (parity == 0 || n < parity) {
			parity = n
		}
	}
	if parity != 0 && parity < biggest {
		return driver.ParityNotBiggest
	}
	if s.fresh != 0 {
		if s.fresh == s.disks {
			return driver.NewArray
		}
		if s.missing != 0 || s.wrong != 0 || s.replaced != 0 || s.invalid != s.disabled {
			return driver.InvalidExpansion
		}
		return driver.Stopped
	}
	if s.missing != 0 {
		if s.missing+s.invalid <= 2 && s.replaced == 0 && s.wrong == 0 {
			return driver.DisableDisk
		}
		return driver.TooManyMissing
	}
	if s.wrong == 0 && s.replaced == 0 {
		return driver.Stopped
	}
	// Replaced disks. A former parity disk now in a failed data slot, with a new
	// parity disk in its place, is a parity swap: that parity counts as a copy.
	state, wrong := driver.ReconDisk, s.wrong
	for _, p := range []struct {
		slot int
		swap *int
	}{{driver.SlotP, &s.swapP}, {driver.SlotQ, &s.swapQ}} {
		if s.m[p.slot].status != driver.DiskWrong {
			continue
		}
		for i := 1; i < driver.SlotQ; i++ {
			if matches(&s.sb.Disks[p.slot], &s.m[i]) {
				if s.m[i].status == driver.DiskDisabledNew {
					*p.swap = i
					state = driver.SwapDisabled
					wrong--
				}
				break
			}
		}
	}
	if wrong+s.invalid > 2 {
		return driver.TooManyMissing
	}
	for i := 1; i < driver.SlotQ; i++ {
		m := &s.m[i]
		if (m.status == driver.DiskDisabledNew || m.status == driver.DiskWrong) && m.size < s.sb.Disks[i].SizeKB {
			return driver.NewDiskTooSmall
		}
	}
	return state
}

func (s *Sim) start(expect string) syscall.Errno {
	if s.running || strings.Contains(s.state, "ERROR:") || expect != s.state {
		return syscall.EINVAL
	}
	for i := range s.m {
		d, m := &s.sb.Disks[i], &s.m[i]
		if d.State&active != 0 && m.status == driver.DiskNone && (d.State&(enabled|valid) == enabled|valid || !isParity(i)) {
			return syscall.EINVAL // never assigned since the driver was loaded
		}
	}
	changed := false
	adopt := func(i int) {
		s.sb.Disks[i].ID, s.sb.Disks[i].SizeKB = s.m[i].id, s.m[i].size
		changed = true
	}
	switch s.state {
	case driver.NewArray:
		s.create()
		changed = true
	case driver.DisableDisk:
		for i := range s.m {
			if s.m[i].status == driver.DiskMissing {
				s.m[i].status = driver.DiskNoneDisabled
				s.sb.Disks[i].State &^= enabled | valid
				s.sb.Disks[i].ID = "" // the size stays, so a replacement can be judged
				s.disabled++
				s.invalid++
				s.missing--
				changed = true
			}
		}
	case driver.ReconDisk, driver.SwapDisabled:
		for i := range s.m {
			d, m := &s.sb.Disks[i], &s.m[i]
			switch m.status {
			case driver.DiskWrong:
				swap := &s.swapP
				if i == driver.SlotQ {
					swap = &s.swapQ
				}
				if isParity(i) && *swap != 0 {
					*swap, m.status = 0, driver.DiskOK
				} else {
					if d.State&valid != 0 {
						d.State &^= valid
						s.invalid++
					}
					m.status = driver.DiskInvalid
				}
				s.wrong--
				adopt(i)
			case driver.DiskDisabledNew:
				d.State |= enabled
				m.status = driver.DiskInvalid
				s.disabled--
				s.replaced--
				adopt(i)
			}
		}
	}
	for i := range s.m {
		if d, m := &s.sb.Disks[i], &s.m[i]; s.disabled != 0 && m.status == driver.DiskNoneDisabled && (d.SizeKB != m.size || d.ID != m.id) {
			d.ID, changed = m.id, true
		}
	}
	if s.fresh != 0 {
		protected := (s.sb.Disks[driver.SlotP].State|s.sb.Disks[driver.SlotQ].State)&valid != 0
		for i := range s.m {
			if s.m[i].status == driver.DiskNew {
				s.sb.Disks[i].State |= enabled
				if s.m[i].erased || !protected {
					s.sb.Disks[i].State |= active | valid
					s.m[i].status = driver.DiskOK
					s.fresh--
				}
				adopt(i)
			}
		}
	}
	if s.sb.NumDisks > 2 {
		for i := range s.m {
			if s.m[i].present() && s.Disks[s.m[i].name] == nil {
				return syscall.ENOENT // the changes above stay in memory, unsaved
			}
		}
		s.running = true
		for i := range s.m {
			d := s.sb.Disks[i]
			s.device[i] = 0
			if d.State&(active|enabled) != 0 && !isParity(i) {
				s.device[i] = d.SizeKB
				// Linux looks at every new device straight away. That reaches a slot
				// that counts as working but has no disk, and the system is gone.
				if d.State&enabled != 0 && !s.m[i].present() {
					s.crashed = ErrCrashed
				}
			}
		}
	}
	s.state = driver.Started
	if changed {
		s.save()
	}
	return 0
}

func (s *Sim) create() {
	s.disabled, s.replaced, s.invalid, s.missing, s.wrong, s.fresh, s.swapP, s.swapQ = 0, 0, 0, 0, 0, 0, 0, 0
	s.sb.NumDisks = 2
	for i := range s.m {
		d, m := &s.sb.Disks[i], &s.m[i]
		here := m.size != 0
		d.State = 0
		switch {
		case i == s.badA || i == s.badB:
			d.State = active
			s.invalid++
			if here {
				d.State |= enabled
				m.status = driver.DiskInvalid
			} else {
				m.status = driver.DiskNoneDisabled
				s.disabled++
			}
		case here:
			d.State = active | enabled | valid
			m.status = driver.DiskOK
		default:
			m.status = driver.DiskNone
		}
		d.ID, d.SizeKB = m.id, m.size
		if d.State != 0 && !isParity(i) {
			s.sb.NumDisks = uint32(i) + 2
		}
	}
}

// halt handles "stop". It also clears an error state when nothing is running.
// After that "start" is accepted even with disks missing, and crashes the
// system. The daemon must only send "stop" to a started array.
func (s *Sim) halt() syscall.Errno {
	if s.open != 0 {
		return syscall.EBUSY
	}
	s.interrupt()
	s.pos, s.running, s.state = 0, false, driver.Stopped
	return 0
}

func (s *Sim) check(option string, sector uint64) syscall.Errno {
	if !s.running || s.sb.NumDisks <= 2 || (option != "NOCORRECT" && option != "CORRECT" && option != "RESUME") {
		return syscall.EINVAL
	}
	// actionKB is zero until the status has been read, so a check sent first fails.
	if sector >= s.actionKB*2 || sector%8 != 0 {
		return syscall.EINVAL
	}
	if s.syncKB != 0 || (option == "RESUME" && s.pos == 0) {
		return 0
	}
	if option != "RESUME" {
		s.fix, s.pos, s.sb.SyncErrors = option == "CORRECT", sector/2, 0
	}
	s.syncKB, s.stop = s.actionKB, false
	s.sb.SyncStart, s.sb.SyncEnd, s.sb.SyncExit = s.Now(), time.Time{}, 0
	s.save()
	return 0
}

func (s *Sim) nocheck(option string) syscall.Errno {
	if !s.running || (option != "CANCEL" && option != "PAUSE") {
		return syscall.EINVAL
	}
	s.interrupt()
	if option == "CANCEL" {
		s.pos = 0
	}
	return 0
}

func (s *Sim) interrupt() {
	if s.syncKB != 0 {
		s.endSync(driver.SyncInterruptedErr)
	}
}

func (s *Sim) endSync(exit int32) {
	s.sb.SyncExit, s.sb.SyncEnd = exit, s.Now()
	if exit == 0 {
		// Note that this happens even if some blocks could not be rebuilt. Only
		// the error count tells. The daemon must look at it.
		for i := range s.m {
			d, m := &s.sb.Disks[i], &s.m[i]
			if d.State&(enabled|valid) == enabled {
				if m.status == driver.DiskNew {
					d.State |= active
					s.fresh--
				} else {
					s.invalid--
				}
				d.State |= valid
				m.status = driver.DiskOK
			}
		}
		s.pos = 0
	}
	s.syncKB, s.stop = 0, false
	s.save()
}

// Advance moves a running check, rebuild or clear by at most n blocks of 4 KB
// and reports whether it's still running.
func (s *Sim) Advance(n int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ; n > 0 && s.syncKB != 0; n-- {
		if s.pos < s.syncKB {
			s.syncBlock(int64(s.pos / 4))
			s.pos += 4
		}
		if s.stop {
			s.endSync(driver.SyncInterruptedErr)
		} else if s.pos >= s.syncKB {
			s.endSync(0)
		}
	}
	return s.syncKB != 0
}

// plan works out what "check" would do now.
func (s *Sim) plan() {
	has := func(slot int) bool { return s.sb.Disks[slot].State&valid != 0 }
	s.action, s.actionKB = "", 0
	name := func(i int) string {
		switch i {
		case driver.SlotP:
			return " P"
		case driver.SlotQ:
			return " Q"
		}
		return fmt.Sprintf(" D%d", i)
	}
	switch {
	case s.state == driver.NewArray:
		s.action = "check"
		if s.m[driver.SlotP].size != 0 || s.m[driver.SlotQ].size != 0 {
			s.action = "recon"
		}
		for _, i := range []int{driver.SlotP, driver.SlotQ} {
			if s.m[i].size != 0 {
				s.action += name(i)
			}
		}
	case s.invalid != s.disabled:
		s.action = "recon"
		for i := range s.m {
			if d := s.sb.Disks[i]; d.State&(enabled|valid) == enabled {
				s.action += name(i)
				s.actionKB = max(s.actionKB, d.SizeKB)
			}
		}
	case s.fresh != 0 && (has(driver.SlotP) || has(driver.SlotQ)):
		s.action = "clear"
		for i := range s.m {
			if s.m[i].status == driver.DiskNew {
				s.actionKB = max(s.actionKB, s.m[i].size)
			}
		}
	case s.sb.NumDisks > 2:
		s.action = "check"
		for _, i := range []int{driver.SlotP, driver.SlotQ} {
			if has(i) && s.disabled <= 1 {
				s.action += name(i)
			}
		}
		for i := range s.m {
			s.actionKB = max(s.actionKB, s.m[i].size)
		}
	}
}

func (s *Sim) Status() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.crashed != nil {
		return "", s.crashed
	}
	s.plan()
	var b strings.Builder
	p := func(k string, v any) { fmt.Fprintf(&b, "%s=%v\n", k, v) }
	ts := func(t time.Time) int64 {
		if t.IsZero() {
			return 0
		}
		return t.Unix()
	}
	bit := func(x bool) int {
		if x {
			return 1
		}
		return 0
	}
	sb := s.sb
	p("sbName", s.name)
	p("sbVersion", fmt.Sprintf("%d.%d.%d", sb.Major, sb.Minor, sb.Patch))
	p("sbCreated", ts(sb.Created))
	p("sbUpdated", ts(sb.Updated))
	p("sbEvents", sb.Events)
	p("sbState", bit(sb.Clean))
	p("sbNumDisks", sb.NumDisks)
	p("sbLabel", sb.Label)
	p("sbSynced", ts(sb.SyncStart))
	p("sbSynced2", ts(sb.SyncEnd))
	p("sbSyncErrs", sb.SyncErrors)
	p("sbSyncExit", sb.SyncExit)
	p("mdVersion", "2.9.40")
	p("mdState", s.state)
	p("mdNumDisks", s.disks)
	p("mdNumDisabled", s.disabled)
	p("mdNumReplaced", s.replaced)
	p("mdNumInvalid", s.invalid)
	p("mdNumMissing", s.missing)
	p("mdNumWrong", s.wrong)
	p("mdNumNew", s.fresh)
	p("mdSwapP", s.swapP)
	p("mdSwapQ", s.swapQ)
	p("mdResyncAction", s.action)
	p("mdResyncSize", s.actionKB)
	p("mdResyncCorr", bit(s.fix))
	p("mdResync", s.syncKB)
	p("mdResyncPos", s.pos)
	p("mdResyncDt", bit(s.syncKB != 0))
	p("mdResyncDb", 0)
	for i := range s.m {
		d, m := &sb.Disks[i], &s.m[i]
		k := func(n string, v any) { p(n+"."+strconv.Itoa(i), v) }
		dev := ""
		if d.State&(active|enabled) != 0 && !isParity(i) {
			dev = fmt.Sprintf("nmd%dp1", i)
		}
		k("diskNumber", i)
		k("diskName", dev)
		k("diskSize", d.SizeKB)
		k("diskState", d.State)
		k("diskId", d.ID)
		k("rdevNumber", i)
		k("rdevStatus", m.status)
		k("rdevName", m.name)
		k("rdevOffset", m.offset)
		k("rdevSize", m.size)
		k("rdevId", m.id)
		k("rdevReads", m.reads)
		k("rdevWrites", m.writes)
		k("rdevNumErrors", m.errs)
	}
	return b.String(), nil
}
