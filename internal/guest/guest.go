// Package guest opens drives that belong neither to the array nor to a pool, such as a USB
// disk that somebody plugs in. Nothing on such a drive can
// be written unless somebody has said so.
package guest

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"arrayinspect/internal/luks"
	"arrayinspect/internal/share"
)

// Drives is the folder below which they are opened. Unraid's plugin uses the same one, so
// containers find them in the same place.
const Drives = "disks"

// Known is what is remembered about a filesystem.
type Known struct {
	ID    string    `toml:"id" json:"id"`                 // the filesystem's own, so that it's found again in another socket
	Name  string    `toml:"name" json:"name"`             // the folder's
	Auto  bool      `toml:"auto,omitempty" json:"auto"`   // it's opened as soon as it's plugged in
	Write bool      `toml:"write,omitempty" json:"write"` // and may be changed
	SMB   share.SMB `toml:"smb" json:"smb"`               // who may use it over the network
}

// Part is something with files on a drive.
type Part struct {
	ID     string `json:"id"`     // of the filesystem
	Device string `json:"device"` // the kernel's name of it
	FS     string `json:"filesystem"`
	Label  string `json:"label,omitempty"`
	Bytes  int64  `json:"bytes"`
	Why    string `json:"why,omitempty"`       // it can't be opened
	Only   string `json:"read_only,omitempty"` // why it can only be read
	Risk   string `json:"risk,omitempty"`      // what could happen if it's changed

	// Locked means that it needs a key, and Ours that it was prepared for backups here.
	Locked bool `json:"locked,omitempty"`
	Ours   bool `json:"ours,omitempty"`
	key    luks.Secret

	At    string `json:"at,omitempty"` // where it's open
	Write bool   `json:"write"`        // and can be changed
	Used  uint64 `json:"used_bytes,omitempty"`
	Known Known  `json:"settings"`
}

// Drive is one that belongs to nothing.
type Drive struct {
	Device string `json:"device"`
	Model  string `json:"model"`
	Serial string `json:"serial"`
	Bytes  int64  `json:"bytes"`
	USB    bool   `json:"usb"`
	Parts  []Part `json:"parts"`
}

// View is everything.
type View struct {
	Drives   []Drive  `json:"drives"`
	Problems []string `json:"problems"`
}

type saved struct {
	Drives []Known `toml:"drive"`
}

// Refused says why something isn't done. It's no fault of the server.
type Refused struct{ Text string }

func (r *Refused) Error() string { return r.Text }

func refuse(f string, a ...any) error { return &Refused{fmt.Sprintf(f, a...)} }

var (
	goodName = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}._+-]{0,39}$`)
)

func validName(n string) error {
	if !goodName.MatchString(n) || strings.HasSuffix(n, ".") || strings.Contains(n, "..") {
		return refuse("%q can't be a folder's name. Use letters, digits and . _ + -, but no spaces", n)
	}
	return nil
}

// tidy makes a folder's name of a label.
func tidy(s string) string {
	s = strings.Map(func(r rune) rune {
		if goodName.MatchString("x" + string(r)) {
			return r
		}
		return '_'
	}, strings.TrimSpace(s))
	for _, x := range []string{"..", "__"} {
		for strings.Contains(s, x) {
			s = strings.ReplaceAll(s, x, "_")
		}
	}
	s = strings.Trim(s, "._+-")
	for utf8.RuneCountInString(s) > 40 {
		_, n := utf8.DecodeLastRuneInString(s)
		s = strings.TrimRight(s[:len(s)-n], "._")
	}
	return s
}
func (k *Known) valid() error {
	if err := validName(k.Name); err != nil {
		return err
	}
	s := share.Usual(k.Name)
	if k.SMB.Export == "" {
		k.SMB = s.SMB
	}
	s.SMB = k.SMB
	if s.SMB.TimeMachine {
		return refuse("Time Machine needs a share on a pool or the array")
	}
	if err := s.Valid(); err != nil {
		return errors.Join(err)
	}
	return nil
}

// Mine is the name of the partition on drives that were prepared for backups.
const Mine = "ArkNAS backup"

// kind is how a filesystem is opened.
type kind struct {
	module      string
	read, write string // options
	owner       bool   // it doesn't know who owns a file
	only        string // why it's never changed
}

var kinds = map[string]kind{
	"xfs":     {module: "xfs", read: "norecovery,nouuid", write: "nouuid"},
	"btrfs":   {module: "btrfs", read: "rescue=nologreplay"},
	"ext4":    {module: "ext4", read: "noload"},
	"ext3":    {module: "ext4", read: "noload"},
	"ext2":    {module: "ext4"},
	"vfat":    {module: "vfat", read: "utf8=1", write: "utf8=1", owner: true},
	"exfat":   {module: "exfat", read: "iocharset=utf8", write: "iocharset=utf8", owner: true},
	"ntfs":    {module: "ntfs3", read: "iocharset=utf8", write: "iocharset=utf8,windows_names", owner: true},
	"hfsplus": {module: "hfsplus", read: "nls=utf8", owner: true, only: "Linux can damage a Mac's filesystem when it changes it"},
	"iso9660": {module: "isofs", read: "iocharset=utf8,mode=0444,dmode=0555", only: "It's like a CD"},
	"udf":     {module: "udf", read: "iocharset=utf8", owner: true, only: "It's like a DVD"},
}

// judge makes a part of what blkid says. alone means that nothing else is on the drive.
func judge(v map[string]string, alone bool) (p Part, ok bool) {
	fs := v["TYPE"]
	if fs == "" || fs == "swap" || strings.EqualFold(v["PART_ENTRY_TYPE"], "c12a7328-f81f-11d2-ba4b-00a0c93ec93b") && !alone { // the last is what a computer starts from
		return p, false
	}
	p = Part{ID: v["UUID"], FS: fs, Label: v["LABEL"]}
	if p.ID == "" {
		p.ID = v["PART_ENTRY_UUID"]
	}
	k, known := kinds[fs]
	switch {
	case known && p.ID == "":
		p.Why = "it has no number of its own by which it could be recognised"
	case known:
		p.Only = k.only
	case fs == "crypto_LUKS":
		p.FS, p.Why, p.Locked = "encrypted", "encrypted drives can't be opened here yet", true
	case fs == "zfs_member":
		p.FS, p.Why = "zfs", "it's a pool, or a part of one. Import it on the page Main"
	case fs == "apfs":
		p.Why = "Linux has no reliable way to read the newer filesystem of Macs"
	case strings.HasSuffix(fs, "_member"):
		p.Why = "it's a part of a storage system that isn't known here (" + fs + ")"
	default:
		p.Why = "this filesystem isn't known here"
	}
	p.Ours = v["PART_ENTRY_NAME"] == Mine
	switch {
	case p.Ours:
	case fs == "vfat" && strings.EqualFold(p.Label, "UNRAID"):
		p.Only = "another system starts from this stick"
	case fs == "xfs" || fs == "btrfs":
		p.Risk = "If this disk is in the array of another server, its parity doesn't fit any more as soon as something is changed here. A failed disk couldn't be rebuilt there"
	}
	return p, true
}

// free makes a name that nothing else has.
func free(name string, taken []string) string {
	n := name
	for i := 2; slices.ContainsFunc(taken, func(t string) bool { return strings.EqualFold(t, n) }); i++ {
		n = fmt.Sprintf("%s-%d", name, i)
	}
	return n
}
