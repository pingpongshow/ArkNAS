// Package array is the part of the storage daemon that changes the array. Every
// change is planned, confirmed and then carried out step by step, with a journal
// that survives power cuts. Nothing else may send commands to the array driver.
package array

import (
	"fmt"
	"slices"
	"strings"

	"arrayinspect/internal/driver"
)

// State is what the array is doing, as far as deciding what may happen next.
type State string

const (
	Unknown     State = "unknown"     // the driver can't be read, or says something we don't understand
	Unsettled   State = "unsettled"   // a change was cut short and hasn't been looked into yet
	Empty       State = "empty"       // no array has been set up
	Unassigned  State = "unassigned"  // set up, but its disks haven't been given to the driver correctly
	Stopped     State = "stopped"     // every disk is in place
	Changed     State = "changed"     // a disk is missing, new or replaced; starting would act on that
	Blocked     State = "blocked"     // the driver refuses this set of disks
	Started     State = "started"     //
	Maintenance State = "maintenance" // started, with no filesystem mounted
	Working     State = "working"     // a check, rebuild or clear is running
	Paused      State = "paused"      // one of those stopped partway and can continue
)

// States lists every state.
var States = []State{Unknown, Unsettled, Empty, Unassigned, Stopped, Changed, Blocked, Started, Maintenance, Working, Paused}

// Driver bits of a slot.
const (
	valid   = 1
	enabled = 2
	active  = 4
)

func isParity(slot int) bool { return slot == driver.SlotP || slot == driver.SlotQ }

// SlotName is what people call a slot.
func SlotName(slot int) string {
	switch slot {
	case driver.SlotP:
		return "parity"
	case driver.SlotQ:
		return "parity 2"
	}
	return fmt.Sprintf("disk %d", slot)
}

// Classify works out the state from the driver's status alone.
func Classify(s *driver.Status, maintenance bool) State {
	switch {
	case s.State == driver.Started && s.Syncing():
		return Working
	case s.State == driver.Started && s.Paused():
		return Paused
	case s.State == driver.Started && maintenance:
		return Maintenance
	case s.State == driver.Started:
		return Started
	}
	configured, given := false, false
	for _, d := range s.Slot {
		configured = configured || d.State&active != 0 && d.SizeKB != 0
		given = given || d.MemberKB != 0
	}
	switch s.State {
	case driver.NewArray, driver.ReconDisk, driver.DisableDisk, driver.SwapDisabled:
		return Changed
	case driver.Stopped, driver.NoDataDisks:
		if !configured && !given {
			return Empty
		}
		// The driver also says STOPPED before any disk is assigned, and after a
		// stray "stop" wiped an error. Only our own check can tell.
		if s.State == driver.Stopped && len(misplaced(s)) == 0 {
			return Stopped
		}
		if s.State == driver.Stopped {
			return Unassigned
		}
		return Blocked
	case driver.InvalidExpansion, driver.ParityNotBiggest, driver.TooManyMissing, driver.NewDiskTooSmall:
		return Blocked
	}
	return Unknown
}

// misplaced lists what is wrong with the disks given to the driver. The driver
// compares only size and serial number, and not even that after some errors.
func misplaced(s *driver.Status) (wrong []string) {
	var largest uint64
	for i, d := range s.Slot {
		if !isParity(i) && d.State&active != 0 {
			largest = max(largest, d.SizeKB)
		}
	}
	for i, d := range s.Slot {
		name := SlotName(i)
		switch {
		case d.State&enabled == 0 && d.MemberKB == 0:
		case d.MemberKB == 0:
			wrong = append(wrong, name+" is missing")
		case d.State&active == 0 && d.Status == driver.DiskNew && s.New == 1: // being added
		case d.State&active == 0:
			wrong = append(wrong, name+" isn't part of the array")
		case d.MemberID != d.ID:
			wrong = append(wrong, fmt.Sprintf("%s should be %s, not %s", name, d.ID, d.MemberID))
		case d.MemberKB != d.SizeKB:
			wrong = append(wrong, fmt.Sprintf("%s should be %d KB, not %d KB", name, d.SizeKB, d.MemberKB))
		case isParity(i) && d.State&enabled != 0 && d.MemberKB < largest:
			wrong = append(wrong, name+" is smaller than a data disk")
		}
	}
	return wrong
}

// Command is something a person or a schedule can ask for.
type Command string

const (
	CmdStatus           Command = "array status"
	CmdSwitchBack       Command = "switch-back check"
	CmdSettle           Command = "array settle" // look into a change that was cut short
	CmdRescan           Command = "array rescan" // give the disks to the driver again
	CmdImport           Command = "array import"
	CmdStart            Command = "array start"
	CmdStartMaintenance Command = "array start --maintenance"
	CmdStop             Command = "array stop"
	CmdDiskAdd          Command = "disk add"
	CmdDiskReplace      Command = "disk replace"
	CmdDiskUnassign     Command = "disk unassign"
	CmdDiskRebuild      Command = "disk rebuild" // begin again after one that was cut short
	CmdDiskRestore      Command = "disk restore" // put back the disk that was replaced
	CmdDiskCheck        Command = "disk check"   // look at a filesystem without changing it
	CmdDiskRepair       Command = "disk repair"
	CmdAllowWrites      Command = "array allow-writes" // after they were stopped because of failures
	CmdDiskTest         Command = "disk test"
	CmdDiskTestStop     Command = "disk test --stop"
	CmdDiskClear        Command = "disk clear"
	CmdDiskClearStop    Command = "disk clear --stop"
	CmdDiskFormat       Command = "disk format"    // only a new disk that never held files
	CmdUnlock           Command = "unlock"         // open encrypted disks
	CmdLock             Command = "lock"           // forget the key
	CmdChangeKey        Command = "key change"     // for all encrypted disks
	CmdHeaderRestore    Command = "header restore" // of one encrypted disk, from a backup
	CmdDiskEncrypt      Command = "disk encrypt"   // with everything on it
	CmdDiskDecrypt      Command = "disk decrypt"
	CmdCheck            Command = "parity check"
	CmdPause            Command = "parity pause"
	CmdResume           Command = "parity resume"
	CmdCancel           Command = "parity cancel"
	CmdParitySwap       Command = "parity swap"
	CmdParitySwapStop   Command = "parity swap --stop"
	CmdDiskRemove       Command = "disk remove" // empty a disk and take it out, while parity stays right
	CmdDiskRemoveStop   Command = "disk remove --stop"
	CmdConfigNew        Command = "config new"
	CmdConfigRestore    Command = "config restore"
)

var (
	offline = []State{Stopped, Changed, Blocked}
	online  = []State{Started, Maintenance, Working, Paused}
)

// allowed says in which states each command may be planned. Anything not listed
// is refused. Individual commands check more than this, never less.
var allowed = map[Command][]State{
	CmdStatus:           States,
	CmdSwitchBack:       States,
	CmdSettle:           {Unsettled},
	CmdRescan:           {Unassigned, Stopped, Changed, Blocked},
	CmdImport:           {Empty},
	CmdStart:            {Empty, Stopped, Changed},
	CmdStartMaintenance: {Empty, Stopped, Changed},
	CmdStop:             online,
	CmdDiskAdd:          {Stopped},
	CmdDiskReplace:      offline,
	CmdDiskUnassign:     offline,
	CmdDiskRebuild:      {Started, Maintenance},
	CmdDiskRestore:      offline,
	CmdDiskCheck:        {Started, Maintenance},
	CmdDiskRepair:       {Maintenance},
	CmdAllowWrites:      {Stopped, Changed},
	CmdDiskTest:         {Empty, Unassigned, Stopped, Changed, Blocked, Started, Maintenance, Working, Paused},
	CmdDiskTestStop:     {Empty, Unassigned, Stopped, Changed, Blocked, Started, Maintenance, Working, Paused},
	CmdDiskClear:        {Empty, Unassigned, Stopped, Changed, Blocked, Started, Maintenance, Working, Paused},
	CmdDiskClearStop:    {Empty, Unassigned, Stopped, Changed, Blocked, Started, Maintenance, Working, Paused},
	CmdDiskFormat:       {Started, Working, Paused},
	CmdUnlock:           {Stopped, Changed, Started, Maintenance, Working, Paused},
	CmdLock:             {Empty, Unassigned, Stopped, Changed, Blocked, Started, Maintenance, Working, Paused},
	CmdChangeKey:        {Started, Maintenance},
	CmdHeaderRestore:    {Started, Maintenance},
	CmdDiskEncrypt:      {Started},
	CmdDiskDecrypt:      {Started},
	CmdCheck:            {Started, Maintenance},
	CmdPause:            {Working},
	CmdResume:           {Started, Maintenance, Paused},
	CmdCancel:           {Started, Maintenance, Working, Paused},
	CmdParitySwap:       offline,
	CmdParitySwapStop:   offline,
	CmdDiskRemove:       {Stopped, Started},
	CmdDiskRemoveStop:   {Stopped, Started, Maintenance, Working, Paused},
	CmdConfigNew:        {Empty, Unassigned, Stopped, Changed, Blocked},
	CmdConfigRestore:    {Empty, Unassigned, Stopped, Changed, Blocked},
}

// because explains a state to someone whose command was refused.
var because = map[State]string{
	Unknown:     "the array driver can't be read, so nothing may be changed",
	Unsettled:   "an earlier change was cut short. Look into that first with \"array settle\"",
	Empty:       "no array has been set up",
	Unassigned:  "the array's disks aren't all in place. Check the connections and run \"array rescan\"",
	Stopped:     "the array is stopped",
	Changed:     "a disk is missing, new or replaced",
	Blocked:     "the driver refuses this set of disks",
	Started:     "the array is started",
	Maintenance: "the array is started in maintenance mode",
	Working:     "a check, rebuild or clear is running",
	Paused:      "a check, rebuild or clear is paused. Resume or cancel it first",
}

// Refused says why a command can't be done now.
type Refused struct {
	Command Command
	Reason  string
}

func (r *Refused) Error() string {
	return fmt.Sprintf("%q isn't possible: %s", string(r.Command), r.Reason)
}

func refuse(c Command, why ...string) error { return &Refused{c, strings.Join(why, "; ")} }

// Permit refuses a command the state doesn't allow.
func Permit(c Command, s State) error {
	states, ok := allowed[c]
	if !ok {
		return refuse(c, "there is no such command")
	}
	if !slices.Contains(states, s) {
		return refuse(c, because[s])
	}
	return nil
}
