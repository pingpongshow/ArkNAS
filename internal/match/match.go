// Package match pairs array slots and pool members with real drives.
package match

import (
	"fmt"
	"strings"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/superblock"
)

// norm makes IDs comparable: letters and digits only, with single underscores.
func norm(s string) string {
	var b strings.Builder
	gap := false
	for _, r := range strings.ToUpper(s) {
		if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			if gap && b.Len() > 0 {
				b.WriteByte('_')
			}
			gap = false
			b.WriteRune(r)
		} else {
			gap = true
		}
	}
	return b.String()
}

func hasToken(id, tok string) bool {
	return tok != "" && strings.Contains("_"+id+"_", "_"+tok+"_")
}

// Same reports whether an Unraid disk ID describes this drive.
//
// Unraid IDs are MODEL_SERIAL, and SAS drives add the drive's world-wide name.
// Serial and model must both agree, or the world-wide name must. A serial alone
// isn't enough, because USB enclosures often reuse short ones.
func Same(id string, d *disk.Disk) bool {
	n, m, s := norm(id), norm(d.Model), norm(d.Serial)
	if n == "" {
		return false
	}
	if len(d.WWN) >= 16 && (hasToken(n, strings.ToUpper(d.WWN)) || hasToken(n, "3"+strings.ToUpper(d.WWN))) {
		return true
	}
	if len(s) < 4 || m == "" {
		return false
	}
	return hasToken(n, s) && (strings.HasPrefix(n, m) || strings.Contains(n, "_"+m+"_"))
}

// Find returns every drive that matches an ID.
func Find(id string, ds []*disk.Disk) []*disk.Disk {
	var out []*disk.Disk
	for _, d := range ds {
		if Same(id, d) {
			out = append(out, d)
		}
	}
	return out
}

// Slot is the result for one array slot.
type Slot struct {
	superblock.Disk
	Drive  *disk.Disk
	Start  int64 // byte offset of the data area on the drive
	Bytes  int64 // size the array expects
	Errors []string
	// Misfit means a drive with this slot's ID is connected but can't be used as
	// it is, which is very different from a drive that is missing.
	Misfit bool
}

// Array matches every assigned slot.
func Array(sb *superblock.Superblock, ds []*disk.Disk) []Slot {
	var out []Slot
	used := map[*disk.Disk]string{}
	for _, a := range sb.Assigned() {
		s := Slot{Disk: a, Bytes: int64(a.SizeKB) * 1024}
		bad := func(f string, v ...any) { s.Errors = append(s.Errors, fmt.Sprintf(f, v...)) }
		if !a.Healthy() {
			switch {
			case !a.Enabled():
				bad("Unraid has disabled this disk")
			default:
				bad("Unraid doesn't trust this disk's contents (a rebuild or sync is unfinished)")
			}
		}
		found := Find(a.ID, ds)
		switch {
		case a.ID == "":
			bad("the array file has no ID for this slot")
		case len(found) == 0:
			bad("drive not found")
		case len(found) > 1:
			bad("%d drives have the same ID", len(found))
			s.Misfit = true
		case used[found[0]] != "":
			bad("the same drive is also assigned to %s", used[found[0]])
			s.Misfit = true
		default:
			s.Drive = found[0]
			used[s.Drive] = a.Name()
			s.checkSize(func(f string, v ...any) { bad(f, v...); s.Misfit = true })
		}
		out = append(out, s)
	}
	return out
}

func (s *Slot) checkSize(bad func(string, ...any)) {
	d := s.Drive
	if d.TableErr != nil {
		bad("partition table: %v", d.TableErr)
		return
	}
	if d.Table.Kind == "" {
		bad("no partition table")
		return
	}
	p, ok := d.DataPart()
	if !ok {
		bad("no first partition")
		return
	}
	s.Start = p.Start
	// The driver works in 4 KB units, so a partition is rounded down to one.
	if have := p.Bytes / 4096 * 4096; have != s.Bytes {
		bad("size mismatch: the array expects %d KB but the partition has %d KB", s.Bytes/1024, have/1024)
	}
}
