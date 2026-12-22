// Package api is how other programs use the storage daemon: the command line and the
// management service. It's plain HTTP with JSON over a socket that only root can open.
//
// The types here are a promise: within version 1, fields may be added but never
// removed or given another meaning.
package api

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"arrayinspect/internal/array"
	"arrayinspect/internal/lan"
	"arrayinspect/internal/mover"
	"arrayinspect/internal/pool"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/share"
)

// Base is the beginning of every path.
const Base = rest.Base

// Array is everything a page about the array shows.
type Array struct {
	State    string         `json:"state"`
	Busy     bool           `json:"busy"`            // a change is being carried out right now
	Error    string         `json:"error,omitempty"` // why the state is unknown
	Cut      string         `json:"interrupted,omitempty"`
	Slots    []Slot         `json:"slots"`
	Work     *Work          `json:"work,omitempty"` // what the driver is doing
	Jobs     []Work         `json:"jobs"`           // what else is going on: disks being erased, emptied or copied
	Notices  []Notice       `json:"notices"`        // what isn't in order
	Alerts   []Alert        `json:"alerts"`         // what people should look into, the worst first
	Recovery *Recovery      `json:"recovery,omitempty"`
	Stick    string         `json:"stick_problem,omitempty"`
	Commands []string       `json:"commands"` // what could be asked for in this state
	LastRun  *Check         `json:"last_check,omitempty"`
	Unclean  bool           `json:"unclean,omitempty"` // it wasn't stopped once, and no complete parity check has followed
	Schedule array.Schedule `json:"schedule"`
}

type Slot struct {
	Name       string `json:"name"` // "parity", "parity 2", "disk 1" and so on
	Parity     bool   `json:"parity,omitempty"`
	Disk       string `json:"disk"`             // model and serial number the array expects
	Found      string `json:"found,omitempty"`  // the disk that is there, if it's another one
	Device     string `json:"device,omitempty"` // such as "sdb1"; it can change at every restart
	Condition  string `json:"condition"`        // "ok", "missing", "out of use", "being rebuilt", "new" or "wrong"
	Bytes      uint64 `json:"bytes"`            // its part of the array
	Reads      uint64 `json:"reads"`            // since the array was started, in 4 KB blocks
	Writes     uint64 `json:"writes"`           // likewise
	Errors     uint64 `json:"errors"`           // likewise
	Filesystem string `json:"filesystem,omitempty"`
	Mounted    string `json:"mounted,omitempty"`    // the folder with its files
	Room       uint64 `json:"room_bytes,omitempty"` // of the filesystem, if it's mounted
	Used       uint64 `json:"used_bytes,omitempty"`
	Encrypted  bool   `json:"encrypted,omitempty"`
	Locked     bool   `json:"locked,omitempty"`
	FromParity bool   `json:"from_parity,omitempty"` // its contents are worked out from the other disks
	Detail     string `json:"detail,omitempty"`      // why it isn't mounted
}

// Work is something that takes a while.
type Work struct {
	What    string `json:"what"`
	Disk    string `json:"disk,omitempty"`
	Done    uint64 `json:"done_bytes"`
	Total   uint64 `json:"total_bytes"`
	Percent int    `json:"percent"`
	Paused  bool   `json:"paused,omitempty"`
	Errors  int    `json:"errors,omitempty"`
	Ended   bool   `json:"ended,omitempty"`
	Problem string `json:"problem,omitempty"`
}

type Notice struct {
	Slot string `json:"slot,omitempty"`
	Disk string `json:"disk,omitempty"`
	Text string `json:"text"`
}

// Recovery is what can be done after several disks failed.
type Recovery struct {
	Text       string   `json:"text"`
	Safe       []string `json:"safe"`
	FromParity []string `json:"from_parity"`
	Doubtful   []string `json:"doubtful"`
	Options    []Option `json:"options"`
}

type Option struct {
	Command string     `json:"command,omitempty"`
	Args    array.Args `json:"args"`
	Text    string     `json:"text"`
	Best    bool       `json:"best,omitempty"`
}

// Check is a parity check, finished or not.
type Check struct {
	Began   time.Time `json:"began"`
	Ended   time.Time `json:"ended,omitzero"`
	By      string    `json:"by"`
	Correct bool      `json:"correct,omitempty"`
	Percent int       `json:"percent"`
	Errors  int       `json:"errors"`
	Places  []uint64  `json:"places,omitempty"` // of the first errors, in 512-byte sectors
	Outcome string    `json:"outcome,omitempty"`
	Advice  string    `json:"advice,omitempty"`
}

// Ask is a command and its choices. Nothing is done until the plan is confirmed.
type Ask struct {
	Command string `json:"command"`
	array.Args
	// For pools only:
	Pool     string   `json:"pool,omitempty"`
	Degraded bool     `json:"degraded,omitempty"`     // open it although a drive is missing
	Force    bool     `json:"force,omitempty"`        // although the system that used it last didn't close it
	Profile  string   `json:"profile,omitempty"`      // such as "raid1" or "mirror"
	Drives   []string `json:"drives,omitempty"`       // serial numbers of new drives
	Lost     []string `json:"erase_drives,omitempty"` // those again whose contents may be lost
	Old      string   `json:"old,omitempty"`          // the drive of the pool that leaves
	// The key of encrypted disks: text, or the bytes of a key file in base64. It's kept
	// in memory only, and appears in no answer, log or file.
	Key        string `json:"key,omitempty"`
	KeyFile    []byte `json:"key_file,omitempty"`
	NewKey     string `json:"new_key,omitempty"`
	NewKeyFile []byte `json:"new_key_file,omitempty"`
}

// Plan says what a command would do.
type Plan struct {
	Token   string    `json:"token"`
	Command string    `json:"command"`
	Steps   []string  `json:"steps"`
	Erases  []string  `json:"erases"` // what will be lost
	Risks   []string  `json:"risks"`
	Seconds int       `json:"estimate_seconds,omitempty"`
	Expires time.Time `json:"expires"`
}

// Operation is a plan that was confirmed.
type Operation struct {
	ID      string    `json:"id"`
	Command string    `json:"command"`
	Began   time.Time `json:"began"`
	Ended   time.Time `json:"ended,omitzero"`
	State   string    `json:"state"` // "running", "done" or "failed"
	Error   string    `json:"error,omitempty"`
}

// Event is one entry of the journal of changes.
type Event struct {
	Time    time.Time `json:"time"`
	Op      uint64    `json:"op"`
	Kind    string    `json:"kind"`
	Command string    `json:"command,omitempty"`
	Step    int       `json:"step,omitempty"`
	Text    string    `json:"text,omitempty"`
}

// Disk is a connected drive that isn't part of the array.
type Disk struct {
	Serial string   `json:"serial"`
	Model  string   `json:"model"`
	ID     string   `json:"id"`
	Device string   `json:"device"`
	Bytes  int64    `json:"bytes"`
	Holds  []string `json:"holds"`            // what would be lost if it was used
	Refuse []string `json:"refuse,omitempty"` // why it can't be used
	Other  string   `json:"other,omitempty"`  // another system starts from it, such as "Unraid 7.4.1 boot stick". It can be erased on purpose
	// Linux can't read it as it's formatted, such as with sectors of 520 bytes. It can be
	// formatted anew to sectors of this size.
	Reformat   int64    `json:"reformat,omitempty"`
	Formatting *float64 `json:"formatting,omitempty"` // it's being formatted, this far from 0 to 100, or -1
}

// Alert is raised once, and stays until what it's about is over.
type Alert struct {
	What  string    `json:"what"`
	Drive string    `json:"drive,omitempty"` // model and serial number, if it's about one drive
	Name  string    `json:"name,omitempty"`  // what people call it, such as "disk 1"
	Since time.Time `json:"since"`
	Level string    `json:"level"` // "note", "warning" or "urgent"
	Text  string    `json:"text"`
	Do    string    `json:"do"`
}

// Drive is any connected drive and its health.
type Drive struct {
	ID       string     `json:"id"` // model and serial number
	Device   string     `json:"device"`
	WWN      string     `json:"wwn,omitempty"` // the number that the maker gave it, if it has one
	Kind     string     `json:"kind"`
	Name     string     `json:"name,omitempty"`  // its place in the array
	Power    string     `json:"power,omitempty"` // "awake" or "asleep"
	Since    time.Time  `json:"since,omitzero"`  // when it fell asleep, or was last used
	Restless string     `json:"restless,omitempty"`
	Read     time.Time  `json:"read,omitzero"` // when the values below were read
	Silent   bool       `json:"silent,omitempty"`
	Celsius  int        `json:"celsius,omitempty"`
	Hours    int        `json:"hours,omitempty"`
	Wear     *int       `json:"wear_percent,omitempty"` // only for SSDs
	Replaced uint64     `json:"sectors_replaced"`
	Pending  uint64     `json:"sectors_unreadable"`
	Lost     uint64     `json:"errors_uncorrected"`
	Cable    uint64     `json:"transfer_errors"`
	Failing  bool       `json:"failing,omitempty"` // the drive says so itself
	Trouble  string     `json:"trouble,omitempty"` // why there are no newer values
	Testing  string     `json:"testing,omitempty"` // "short" or "extended"
	Left     int        `json:"test_percent_left,omitempty"`
	Tests    []DiskTest `json:"tests"` // newest last
	Wakes    []Wake     `json:"wakes"` // newest last
	Alerts   []Alert    `json:"alerts"`
}

type DiskTest struct {
	Kind    string    `json:"kind"`
	By      string    `json:"by"`
	Began   time.Time `json:"began"`
	Ended   time.Time `json:"ended"`
	Outcome string    `json:"outcome"`
	Text    string    `json:"text,omitempty"`
}

// Wake says when a sleeping drive was used again.
type Wake struct {
	Time  time.Time `json:"time"`
	Who   string    `json:"who,omitempty"` // the program, if it's known
	Slept int       `json:"slept_seconds"`
}

// Pool is a pool of drives outside the array.
type Pool struct {
	Name       string      `json:"name"`
	Known      bool        `json:"known"` // it's in the settings. The others were only found on drives
	State      string      `json:"state"` // "open", "closed", "locked" or "unusable"
	Busy       bool        `json:"busy,omitempty"`
	Filesystem string      `json:"filesystem"`
	Profile    string      `json:"profile,omitempty"`
	UUID       string      `json:"uuid,omitempty"`
	Encrypted  bool        `json:"encrypted,omitempty"`
	Degraded   bool        `json:"degraded,omitempty"`
	Mounted    string      `json:"mounted,omitempty"`
	Bytes      uint64      `json:"bytes,omitempty"` // what fits in, if it's open
	Used       uint64      `json:"used_bytes,omitempty"`
	Start      bool        `json:"open_at_start"`
	Drives     []PoolDrive `json:"drives"`
	Missing    []string    `json:"missing"`
	Problems   []string    `json:"problems"` // each of these forbids using it
	Notes      []string    `json:"notes"`
	Why        string      `json:"why,omitempty"`     // why it isn't open, or what isn't in order
	Health     string      `json:"health,omitempty"`  // of an open one: "errors", "degraded" or "failed"; empty if it's well
	Trouble    string      `json:"trouble,omitempty"` // what isn't well
	Do         string      `json:"do,omitempty"`      // what to do about it
	Scrub      *pool.Scrub `json:"scrub,omitempty"`   // the last one, or the one that runs
	ScrubDone  int         `json:"scrub_percent,omitempty"`
	Work       string      `json:"work,omitempty"` // what is being done with its drives
	Percent    int         `json:"work_percent,omitempty"`
	Moving     string      `json:"moving,omitempty"` // a move to another drive: "copying", or "copied" and waits for the switch
}

// Place is how programs may use a folder below /mnt right now. Whatever starts a program
// that keeps files there asks first.
type Place struct {
	Path   string `json:"path"`
	Ready  bool   `json:"ready"`
	On     string `json:"on,omitempty"`     // where the filesystem is mounted that the path is on
	Real   string `json:"real,omitempty"`   // the path without links, as far as it exists
	Health string `json:"health,omitempty"` // as for pools
	Why    string `json:"why,omitempty"`    // why it isn't ready
	Pool   string `json:"pool,omitempty"`   // the known pool that it is on
}

type PoolDrive struct {
	ID     string `json:"id"`
	Device string `json:"device"`
	Role   string `json:"role,omitempty"` // such as "logs" or "special"; empty for data
	Bytes  int64  `json:"bytes"`
	Errors uint64 `json:"errors,omitempty"` // what it did wrong, as far as the filesystem noticed
}

// Settings are the daemon's own.
type Settings struct {
	Autostart  bool           `json:"autostart"` // start the array when the server starts
	Writes     string         `json:"writes"`    // how parity is kept up to date: "usual", "fast" or "awake", which is fast while all disks are awake
	Parity     array.Schedule `json:"parity_check"`
	Disks      Care           `json:"disks"`
	Pools      pool.Care      `json:"pools"`
	Shares     share.Care     `json:"shares"`
	Mover      mover.Care     `json:"mover"`
	SMB        lan.SMB        `json:"smb"`
	NFS        lan.NFS        `json:"nfs"`
	Filesystem string         `json:"filesystem"` // what is suggested for new disks of the array
	Direct     []lan.Direct   `json:"direct"`     // whole disks and pools that some people see
	// Alone says that whole disks and pools aren't offered now. Who may see them is kept.
	Alone  bool   `json:"direct_off"`
	Expert Expert `json:"expert"`
}

// Expert are choices that hardly anybody needs. Zero and empty mean as it came.
type Expert struct {
	// Stripes are blocks of 4 KB for each disk of the array that it keeps in memory while it writes.
	Stripes int `json:"stripes" toml:"stripes,omitempty"`
	// Requests are how many a hard disk may have waiting at once, and Order who decides which
	// comes first: "none", "mq-deadline", "bfq" or "kyber".
	Requests int    `json:"requests" toml:"requests,omitempty"`
	Order    string `json:"order" toml:"order,omitempty"`
}

// Valid checks them.
func (x Expert) Valid() error {
	switch {
	case !slices.Contains(array.Stripes, x.Stripes):
		return fmt.Errorf("%d isn't a choice for the memory of the array", x.Stripes)
	case x.Requests != 0 && (x.Requests < 4 || x.Requests > 1024):
		return errors.New("a disk can have 4 to 1024 requests waiting")
	case !slices.Contains(Orders, x.Order):
		return fmt.Errorf("%q isn't an order of requests", x.Order)
	}
	return nil
}

// Orders are what the kernel knows.
var Orders = []string{"", "none", "mq-deadline", "bfq", "kyber"}

// Problem is the answer to a request that failed.
type Problem = rest.Problem
