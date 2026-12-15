// Package placement decides which array disk a new file or folder goes to,
// following Unraid's published user-share rules. It's the reference our
// mergerfs changes are tested against, so it favours clarity over speed.
//
// It was written from the public documentation only:
//
//	https://docs.unraid.net/unraid-os/using-unraid-to/manage-storage/shares/
//
// Where that is unclear, the reading we chose is in readings.go.
package placement

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Method is a share's allocation method. The zero value is Unraid's default.
type Method int

const (
	HighWater Method = iota
	MostFree
	FillUp
)

// Split levels. A positive number N means "split only the top N levels".
const (
	SplitAny    = -1
	SplitManual = 0 // the zero value, so a share must ask for SplitAny
)

// Disk is one array data disk. A folder's parents must be in Folders too.
type Disk struct {
	Slot       int   // 1 for disk1
	Size, Free int64 // bytes
	Folders    map[string]bool
}

// DiskSet is an included and excluded list of slots. An empty Include means all.
type DiskSet struct{ Include, Exclude []int }

// Has applies the included list first, then the excluded list.
func (s DiskSet) Has(slot int) bool {
	return (len(s.Include) == 0 || slices.Contains(s.Include, slot)) && !slices.Contains(s.Exclude, slot)
}

// Array is every data disk, with the lists from Global Share Settings.
type Array struct {
	Disks  []Disk
	Global DiskSet
}

// Share holds the settings that affect placement.
type Share struct {
	Method  Method
	Split   int   // SplitAny, SplitManual or a level
	MinFree int64 // bytes
	Disks   DiskSet
	// Where new files go first, and where they go once there is no room: a pool's
	// name, Nowhere, or "" for the array.
	First, Then string
}

// Nowhere means that a share has no second place.
const Nowhere = "-"

// Pool is storage beside the array. Below MinFree it gets nothing new.
type Pool struct {
	Name          string
	Free, MinFree int64
	Folders       map[string]bool
}

// Choice is the disk picked and why.
type Choice struct {
	Pool   string // or else:
	Slot   int
	Reason string
}

var (
	ErrInvalid  = errors.New("invalid input")
	ErrNoParent = errors.New("parent folder doesn't exist on any disk")
	ErrNoSpace  = errors.New("no space")
)

// Cause says which rule left no disk.
type Cause string

const (
	NoDiskAllowed Cause = "the included and excluded disks leave no disk to use"
	ParentBarred  Cause = "split level needs a disk that has the parent folder, and no disk this share may use has it"
	AllFull       Cause = "every disk the rules allow is full"
	BelowMinimum  Cause = "every disk the rules allow is below the minimum free space"
	FileTooBig    Cause = "the disk filled up during the write" // only from FS
)

// NoSpaceError matches ErrNoSpace.
type NoSpaceError struct{ Cause Cause }

func (e *NoSpaceError) Error() string        { return "no space: " + string(e.Cause) }
func (e *NoSpaceError) Is(target error) bool { return target == ErrNoSpace }

// Choose picks the disk for a new file or folder. The path starts with the
// share's name, as in "Movies/Title/film.mkv". A file's size isn't a parameter
// because Unraid doesn't know it when it picks the disk. The path's parent must
// already exist on at least one disk, unless the path is the share folder itself.
func Choose(a Array, s Share, path string) (Choice, error) {
	if err := check(a, s, path); err != nil {
		return Choice{}, err
	}
	parent := parentOf(path)
	if parent != "" && !slices.ContainsFunc(a.Disks, func(d Disk) bool { return d.Folders[parent] }) {
		return Choice{}, ErrNoParent
	}

	disks := keep(a.Disks, func(d Disk) bool { return allowed(a, s, d.Slot) })
	if len(disks) == 0 {
		return Choice{}, &NoSpaceError{NoDiskAllowed}
	}
	// Ties go to the lowest slot, whatever order the caller listed the disks in.
	slices.SortFunc(disks, func(x, y Disk) int { return x.Slot - y.Slot })

	note := ""
	tied := !maySplit(s.Split, parent)
	if tied {
		if disks = keep(disks, func(d Disk) bool { return d.Folders[parent] }); len(disks) == 0 {
			return Choice{}, &NoSpaceError{ParentBarred}
		}
		note = "; split level keeps it with its parent folder"
	}
	if disks = keep(disks, func(d Disk) bool { return d.Free > 0 }); len(disks) == 0 {
		return Choice{}, &NoSpaceError{AllFull}
	}
	roomy := keep(disks, func(d Disk) bool { return d.Free >= s.MinFree })
	switch {
	case len(roomy) > 0:
		disks = roomy
	case tied && splitBeatsMinimum:
		note += ", even though that is below the minimum free space"
	default:
		return Choice{}, &NoSpaceError{BelowMinimum}
	}

	var c Choice
	switch s.Method {
	case HighWater:
		c = highWater(disks, firstMark(a))
	case MostFree:
		d := slices.MaxFunc(disks, func(x, y Disk) int { return cmp.Compare(x.Free, y.Free) }) // first of equals
		c = Choice{Slot: d.Slot, Reason: fmt.Sprintf("most free space (%s)", size(d.Free))}
	case FillUp:
		c = Choice{Slot: disks[0].Slot, Reason: "lowest-numbered disk with room"}
	}
	c.Reason = fmt.Sprintf("disk%d: %s%s", c.Slot, c.Reason, note)
	return c, nil
}

// Place picks the pool or the array disk for a new file or folder.
func Place(a Array, pools []Pool, s Share, path string) (Choice, error) {
	if err := check(a, s, path); err != nil {
		return Choice{}, err
	}
	inArray := func(p string) bool { return slices.ContainsFunc(a.Disks, func(d Disk) bool { return d.Folders[p] }) }
	if p := parentOf(path); p != "" && !inArray(p) && !slices.ContainsFunc(pools, func(q Pool) bool { return q.Folders[p] }) {
		return Choice{}, ErrNoParent
	}
	one := func(where string) (Choice, error) {
		switch where {
		case Nowhere:
			return Choice{}, &NoSpaceError{NoDiskAllowed}
		case "":
			return Choose(a, s, missingPart(inArray, path))
		}
		i := slices.IndexFunc(pools, func(q Pool) bool { return q.Name == where })
		if i < 0 {
			return Choice{}, &NoSpaceError{NoDiskAllowed}
		}
		if q := pools[i]; q.Free <= 0 || q.Free < poolMinimum(q, s) {
			return Choice{}, &NoSpaceError{BelowMinimum}
		}
		return Choice{Pool: where, Reason: where + ": new files of this share go there first"}, nil
	}
	c, err := one(s.First)
	if err != nil && s.Then != s.First && s.Then != Nowhere {
		c, err = one(s.Then)
	}
	return c, err
}

// highWater halves the mark until a disk has more free space than it. Every
// disk here has some free space, so the mark reaching zero always ends this.
func highWater(disks []Disk, mark int64) Choice {
	for ; ; mark /= 2 {
		for _, d := range disks {
			if aboveMark(d.Free, mark) {
				return Choice{Slot: d.Slot, Reason: fmt.Sprintf("lowest-numbered disk above the high-water mark (%s)", size(mark))}
			}
		}
	}
}

func check(a Array, s Share, path string) error {
	bad := func(f string, v ...any) error { return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(f, v...)) }
	for _, part := range strings.Split(path, "/") {
		if part == "" || part == "." || part == ".." {
			return bad("path %q", path)
		}
	}
	if s.Method < HighWater || s.Method > FillUp {
		return bad("allocation method %d", s.Method)
	}
	if s.Split < SplitAny {
		return bad("split level %d", s.Split)
	}
	if s.MinFree < 0 {
		return bad("minimum free space %d", s.MinFree)
	}
	seen := map[int]bool{}
	for _, d := range a.Disks {
		if d.Slot < 1 || seen[d.Slot] {
			return bad("disk slot %d", d.Slot)
		}
		if d.Free < 0 || d.Free > d.Size {
			return bad("disk%d has %d bytes free of %d", d.Slot, d.Free, d.Size)
		}
		seen[d.Slot] = true
	}
	return nil
}

func keep(disks []Disk, ok func(Disk) bool) []Disk {
	var out []Disk
	for _, d := range disks {
		if ok(d) {
			out = append(out, d)
		}
	}
	return out
}

// parentOf returns "" for a share folder.
func parentOf(path string) string {
	return path[:max(strings.LastIndexByte(path, '/'), 0)]
}

func size(n int64) string {
	units := []string{"bytes", "KB", "MB", "GB", "TB", "PB", "EB"}
	f, i := float64(n), 0
	for ; f >= 1000 && i < len(units)-1; i++ {
		f /= 1000
	}
	return fmt.Sprintf("%.4g %s", f, units[i])
}
