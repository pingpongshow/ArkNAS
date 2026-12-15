package array

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"unsafe"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/driver"
	"arrayinspect/internal/guard"
	"arrayinspect/internal/mnt"
)

func (y *System) Blank(c *Candidate) (bool, error) {
	if c.Current == nil {
		return false, nil
	}
	ds, err := disk.Scan("/sys")
	if err != nil {
		return false, err
	}
	defer closeAll(ds)
	for _, d := range ds {
		if d.Name == c.Name && d.Serial == c.Serial {
			if err := d.Open(); err != nil {
				return false, err
			}
			return blank(d.R, c.Current.Start, c.Current.Start+c.Current.Bytes)
		}
	}
	return false, fmt.Errorf("the disk %s has gone", c.Serial)
}

func (y *System) BlankSlot(s *driver.Status, slot int) (bool, error) {
	f, err := os.Open(device(slot))
	if err != nil {
		return false, err
	}
	defer f.Close()
	return blank(f, 0, int64(s.Slot[slot].SizeKB)*1024)
}

const wipeChunk = 4 << 20

// wipeSafe is how much may have to be done again after a power cut.
var wipeSafe = int64(1 << 30)

func (y *System) Wipe(c *Candidate, fromKB uint64, check bool, step func(uint64) error) (err error) {
	if c.Current == nil {
		return errors.New("the disk has no partition")
	}
	part, err := partition(c.Name, c.Current.Start)
	if err != nil {
		return err
	}
	// Claimed for as long as this runs, so that nothing can mount or use it.
	f, err := os.OpenFile("/dev/"+part, os.O_RDONLY|syscall.O_EXCL, 0)
	if err != nil {
		return fmt.Errorf("the disk %s is in use: %w", c.Serial, err)
	}
	defer f.Close()
	// The name may belong to another drive by now.
	ds, err := disk.Scan("/sys")
	if err != nil {
		return err
	}
	ok := false
	for _, d := range ds {
		ok = ok || d.Name == c.Name && d.Serial == c.Serial && d.Bytes == c.Bytes
	}
	closeAll(ds)
	if !ok {
		return fmt.Errorf("the disk %s has gone", c.Serial)
	}
	mode := os.O_RDONLY
	if !check {
		mode = os.O_RDWR
		if err := guard.Unlock(c.Name); err != nil {
			return err
		}
		defer func() { err = errors.Join(err, guard.LockNew(c.Name)) }()
	}
	// Past the memory of the system, so that reading back really asks the drive.
	w, err := os.OpenFile("/dev/"+part, mode|syscall.O_DIRECT, 0)
	if err != nil {
		return err
	}
	defer w.Close()
	raw := make([]byte, wipeChunk+4096)
	b := raw[4096-int(uintptr(unsafe.Pointer(&raw[0]))&4095):][:wipeChunk]
	size := c.Current.Bytes &^ 4095 // the array doesn't use an odd end either
	since := int64(0)
	for at := int64(fromKB) * 1024; at < size; {
		n := min(int64(wipeChunk), size-at)
		if check {
			k, err := w.ReadAt(b[:n], at)
			if err != nil && err != io.EOF || int64(k) != n {
				return fmt.Errorf("the disk can't be read at %d MB: %w", at>>20, err)
			}
			for _, x := range unsafe.Slice((*uint64)(unsafe.Pointer(&b[0])), n/8) {
				if x != 0 {
					return fmt.Errorf("the disk didn't keep the zeros it was given, at %d MB. Don't use it", at>>20)
				}
			}
		} else if _, err := w.WriteAt(b[:n], at); err != nil {
			return fmt.Errorf("the disk can't be written at %d MB: %w", at>>20, err)
		}
		at += n
		if since += n; since >= wipeSafe || at >= size {
			since = 0
			if !check {
				if err := w.Sync(); err != nil { // the drive's own memory too
					return err
				}
			}
			if err := step(uint64(at) / 1024); err != nil {
				return err
			}
		}
	}
	return nil
}

func (y *System) Format(s *driver.Status, slot int, fs string, key Secret) error {
	// Once more, right before it: nothing may be there.
	y.unknow(slot)
	inner, vault := strings.CutPrefix(fs, "luks:")
	k, sealed := y.look(slot, 0), false
	if vault && k.vault && !k.broken && !unlocked(slot) {
		// Encrypting it may have been the last thing before a power cut. Then there is
		// nothing inside yet.
		if err := y.open(slot, k, false); err != nil {
			return untouched{fmt.Errorf("%s is encrypted already: %w", SlotName(slot), err)}
		}
		y.unknow(slot)
		in, err := probe(node(slot))
		if err != nil || in.Type != "" {
			return untouched{errors.Join(fmt.Errorf("%s is encrypted already and has something inside (%s), so it wasn't formatted", SlotName(slot), in.Type), err, y.shut(slot))}
		}
		sealed = true
	}
	if !sealed && (k.Type != "" || k.vault || mounts()[y.folder(slot)] != "") {
		return untouched{fmt.Errorf("%s already has a filesystem (%s), so it wasn't formatted", SlotName(slot), k.Type)}
	}
	defer y.unknow(slot)
	if vault && !sealed {
		if err := y.encrypt(slot, key); err != nil {
			return err
		}
	}
	fs = inner
	var err error
	switch fs {
	case "zfs":
		err = y.zmake(slot)
	case "btrfs":
		err = tool("mkfs.btrfs", "-q", "-f", node(slot)) // -f: ignore remains of an older one
	default:
		err = tool("mkfs.xfs", "-q", "-f", node(slot))
	}
	if err != nil || y.Maintenance() {
		return err
	}
	if err := y.mount(slot, fs); err != nil {
		mnt.Drop(y.folder(slot))
		return err
	}
	return nil
}
