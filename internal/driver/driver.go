// Package driver is how ArkNAS talks to the array driver. The same code works
// with the real NonRAID driver and with the simulated one in driver/sim.
package driver

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Driver is the whole interface the array driver offers: one-line commands and
// a status text. Nothing else in ArkNAS may reach it another way.
type Driver interface {
	Command(line string) error
	Status() (string, error)
}

// Array states reported as mdState.
const (
	Started            = "STARTED"
	Stopped            = "STOPPED"
	NewArray           = "NEW_ARRAY"
	ReconDisk          = "RECON_DISK"
	DisableDisk        = "DISABLE_DISK"
	SwapDisabled       = "SWAP_DSBL"
	InvalidExpansion   = "ERROR:INVALID_EXPANSION"
	ParityNotBiggest   = "ERROR:PARITY_NOT_BIGGEST"
	TooManyMissing     = "ERROR:TOO_MANY_MISSING_DISKS"
	NewDiskTooSmall    = "ERROR:NEW_DISK_TOO_SMALL"
	NoDataDisks        = "ERROR:NO_DATA_DISKS"
	DiskNone           = "DISK_NP"
	DiskOK             = "DISK_OK"
	DiskMissing        = "DISK_NP_MISSING"
	DiskInvalid        = "DISK_INVALID"
	DiskWrong          = "DISK_WRONG"
	DiskDisabled       = "DISK_DSBL"
	DiskNoneDisabled   = "DISK_NP_DSBL"
	DiskDisabledNew    = "DISK_DSBL_NEW"
	DiskNew            = "DISK_NEW"
	Slots              = 30
	SlotP              = 0
	SlotQ              = 29
	BlockSize          = 4096
	MaxCommand         = 255 // bytes in one command
	MaxName, MaxID     = 31, 79
	MaxLabel           = 31
	SyncInterruptedErr = -4 // sbSyncExit after a pause, cancel, stop or disk failure
)

// Real is the driver in the running kernel.
type Real struct{}

func (Real) Command(line string) error {
	f, err := os.OpenFile("/proc/nmdcmd", os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write([]byte(line)) // must arrive in a single write
	return err
}

func (Real) Status() (string, error) {
	b, err := os.ReadFile("/proc/nmdstat")
	return string(b), err
}

// Slot is one line group of the status text.
type Slot struct {
	State                    int // bits: 1 valid, 2 enabled, 4 active
	SizeKB                   uint64
	ID, Device               string
	Status, MemberName       string
	MemberID                 string
	MemberKB, MemberOffset   uint64
	Reads, Writes, NumErrors uint64
}

// Status is the parsed status text.
type Status struct {
	Super                                                   string
	State                                                   string
	Events                                                  int
	Width                                                   int // highest data slot plus 2
	Disks, Disabled, Replaced, Invalid, Missing, Wrong, New int
	SwapP, SwapQ                                            int
	Action                                                  string
	ResyncSizeKB, ResyncKB, ResyncPosKB                     uint64
	Correcting                                              bool
	SyncStart, SyncEnd                                      int64
	SyncErrors                                              int
	SyncExit                                                int
	Slot                                                    [Slots]Slot
}

// Syncing reports whether a check, rebuild or clear is running.
func (s *Status) Syncing() bool { return s.ResyncKB != 0 }

// Paused reports whether an operation stopped partway and can be resumed.
func (s *Status) Paused() bool { return s.ResyncKB == 0 && s.ResyncPosKB != 0 }

// Parse reads the status text. It fails on anything missing or unreadable,
// because acting on half a status is worse than not acting.
func Parse(text string) (*Status, error) {
	s, seen := &Status{}, map[string]string{}
	for _, l := range strings.Split(text, "\n") {
		if k, v, ok := strings.Cut(l, "="); ok {
			if _, dup := seen[k]; dup {
				return nil, fmt.Errorf("array status lists %s twice", k)
			}
			seen[k] = v
		}
	}
	var err error
	str := func(k string) string {
		v, ok := seen[k]
		if !ok && err == nil {
			err = fmt.Errorf("array status has no %s", k)
		}
		return v
	}
	num := func(k string) int64 {
		n, e := strconv.ParseInt(str(k), 10, 64)
		if e != nil && err == nil {
			err = fmt.Errorf("array status: %s isn't a number", k)
		}
		return n
	}
	in := func(k string) int { return int(num(k)) }
	u := func(k string) uint64 { return uint64(num(k)) }
	s.Super, s.State, s.Events, s.Width = str("sbName"), str("mdState"), in("sbEvents"), in("sbNumDisks")
	s.Disks, s.Disabled, s.Replaced, s.Invalid = in("mdNumDisks"), in("mdNumDisabled"), in("mdNumReplaced"), in("mdNumInvalid")
	s.Missing, s.Wrong, s.New = in("mdNumMissing"), in("mdNumWrong"), in("mdNumNew")
	s.SwapP, s.SwapQ, s.Action = in("mdSwapP"), in("mdSwapQ"), str("mdResyncAction")
	s.ResyncSizeKB, s.ResyncKB, s.ResyncPosKB = u("mdResyncSize"), u("mdResync"), u("mdResyncPos")
	s.Correcting = in("mdResyncCorr") != 0
	s.SyncStart, s.SyncEnd = num("sbSynced"), num("sbSynced2")
	s.SyncErrors, s.SyncExit = in("sbSyncErrs"), in("sbSyncExit")
	for i := range s.Slot {
		k := func(n string) string { return n + "." + strconv.Itoa(i) }
		s.Slot[i] = Slot{State: in(k("diskState")), SizeKB: u(k("diskSize")), ID: str(k("diskId")), Device: str(k("diskName")),
			Status: str(k("rdevStatus")), MemberName: str(k("rdevName")), MemberID: str(k("rdevId")), MemberKB: u(k("rdevSize")),
			MemberOffset: u(k("rdevOffset")), Reads: u(k("rdevReads")), Writes: u(k("rdevWrites")), NumErrors: u(k("rdevNumErrors"))}
	}
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Get asks a driver for its status.
func Get(d Driver) (*Status, error) {
	t, err := d.Status()
	if err != nil {
		return nil, err
	}
	return Parse(t)
}
