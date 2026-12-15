package guard

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"arrayinspect/internal/disk"
)

// A file on the stick says that the drives of this computer are to be left alone, for trying
// ArkNAS on a computer that belongs to another system. The boot menu looks for it, so that it
// counts from the first moment, and nothing in the running system can end it. Drives named in
// the file may be used nevertheless, one serial number per line.
const (
	LeaveOption = "arknas.leave=1" // of the kernel
	LeaveFile   = "/run/arknas/leave-drives"
)

var ErrLeft = errors.New("the drives of this computer are left alone: ArkNAS only reads them, because the file leave-drives.txt is in the folder setup of its stick")

var left = sync.OnceValues(func() (bool, []string) {
	b, err := os.ReadFile("/proc/cmdline")
	if err != nil || !slices.Contains(strings.Fields(string(b)), LeaveOption) {
		return false, nil
	}
	b, _ = os.ReadFile(LeaveFile)
	return true, named(string(b))
})

// Left reports whether this computer's drives are left alone.
func Left() bool { on, _ := left(); return on }

// LeftBut lists the serial numbers of the drives that may be used nevertheless.
func LeftBut() []string { _, but := left(); return but }

func named(file string) (out []string) {
	for l := range strings.Lines(strings.TrimPrefix(file, "\xef\xbb\xbf")) {
		l, _, _ = strings.Cut(l, "#")
		if l = strings.ToUpper(strings.TrimSpace(l)); len(l) >= 4 { // a shorter one could fit by chance
			out = append(out, l)
		}
	}
	return out
}

// May gives ErrLeft if a drive has to be left alone.
func May(name string) error { return may("/sys", name, left) }

func may(sys, name string, left func() (bool, []string)) error {
	on, but := left()
	if !on {
		return nil
	}
	if _, err := os.Stat(filepath.Join(sys, "block", name, "device")); os.IsNotExist(err) {
		if _, err := os.Stat(filepath.Join(sys, "block", name)); err == nil {
			return nil // no drive, but something the kernel made, such as a file used as one
		}
	}
	ds, err := disk.Scan(sys)
	if err != nil {
		return errors.Join(ErrLeft, err)
	}
	for _, d := range ds {
		if d.Name == name && d.Serial != "" && slices.Contains(but, strings.ToUpper(d.Serial)) {
			return nil
		}
	}
	return ErrLeft
}

// MayGive gives ErrLeft if a PCI device leads to a drive that has to be left alone. A machine
// that gets such a device could write to the drive without asking anybody.
func MayGive(address string) error { return mayGive("/sys", address, left) }

func mayGive(sys, address string, left func() (bool, []string)) error {
	if on, _ := left(); !on {
		return nil
	}
	dir := filepath.Join(sys, "bus/pci/devices", address)
	class, err := os.ReadFile(filepath.Join(dir, "class"))
	if err != nil {
		return errors.Join(ErrLeft, err)
	}
	at, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return errors.Join(ErrLeft, err)
	}
	ents, err := os.ReadDir(filepath.Join(sys, "block"))
	if err != nil {
		return errors.Join(ErrLeft, err)
	}
	for _, e := range ents {
		if l, err := filepath.EvalSymlinks(filepath.Join(sys, "block", e.Name())); err == nil && strings.HasPrefix(l, at+"/") {
			if err := may(sys, e.Name(), left); err != nil {
				return err
			}
		}
	}
	// A controller for drives may lead to some that no driver here has found.
	if strings.HasPrefix(strings.TrimSpace(string(class)), "0x01") {
		return ErrLeft
	}
	return nil
}
