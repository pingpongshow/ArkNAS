package array

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/driver"
	"arrayinspect/internal/guard"
	"arrayinspect/internal/mnt"
	"arrayinspect/internal/parity"
)

// compared is how many places of every disk are read before parity is trusted.
const compared = 2000

func (y *System) Compare(ms map[int]Member) (parity.Result, error) {
	var data []parity.Column
	var p, q *parity.Column
	for slot, m := range ms {
		f, err := os.Open("/dev/" + m.Device)
		if err != nil {
			return parity.Result{}, err
		}
		defer f.Close()
		ioctl(f, blkFlush) // the driver writes past what Linux remembers of a disk
		c := parity.Column{Name: SlotName(slot), Index: slot - 1, Bytes: int64(m.SizeKB) * 1024, R: f}
		switch slot {
		case driver.SlotP:
			p = &c
		case driver.SlotQ:
			q = &c
		default:
			data = append(data, c)
		}
	}
	return parity.Check(data, p, q, compared, 64<<10, nil)
}

func (y *System) Release(s *driver.Status, slot int) error {
	dir := y.folder(slot)
	if !y.mounted(slot) {
		return y.shut(slot)
	}
	defer mnt.Leaving(dir)()
	var err error
	for range 10 {
		if err = detach(dir); !errors.Is(err, syscall.EBUSY) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		who := mnt.Users(dir)
		if len(who) == 0 {
			who = []string{"something unknown"}
		}
		return fmt.Errorf("%s can't be unmounted (%w). In use by %s", SlotName(slot), err, strings.Join(who, ", "))
	}
	mnt.Drop(dir)
	y.unknow(slot)
	return y.shut(slot)
}

// aligned makes a buffer that a disk can be read into directly.
func aligned(n int) []byte {
	raw := make([]byte, n+4096)
	return raw[4096-int(uintptr(unsafe.Pointer(&raw[0]))&4095):][:n]
}

// allZero expects an aligned buffer of whole blocks.
func allZero(b []byte) bool {
	return !slices.ContainsFunc(unsafe.Slice((*uint64)(unsafe.Pointer(&b[0])), len(b)/8), func(x uint64) bool { return x != 0 })
}

// full reads all of b, or says why not.
func full(f *os.File, b []byte, at int64, who string) error {
	n, err := f.ReadAt(b, at)
	if n == len(b) {
		return nil
	}
	if err == nil {
		err = io.ErrUnexpectedEOF
	}
	return fmt.Errorf("%s can't be read at %d MB: %w", who, at>>20, err)
}

// pieces goes through a disk and calls step whenever everything before it is safe.
func pieces(fromKB uint64, size, safe int64, part func(at int64, n int) error, sync func() error, step func(uint64) error) error {
	since := int64(0)
	for at := int64(fromKB) * 1024; at < size; {
		n := min(int64(wipeChunk), size-at)
		if err := part(at, int(n)); err != nil {
			return err
		}
		at += n
		if since += n; since >= safe || at >= size {
			since = 0
			if err := sync(); err != nil {
				return err
			}
			if err := step(uint64(at) / 1024); err != nil {
				return err
			}
		}
	}
	return nil
}

// emptySafe is smaller than wipeSafe, because stopping the array waits for it.
var emptySafe = int64(128 << 20)

func (y *System) Empty(s *driver.Status, slot int, fromKB uint64, check bool, step func(uint64) error) error {
	d := s.Slot[slot]
	size := int64(d.SizeKB) * 1024
	b := aligned(wipeChunk)
	if check {
		f, err := os.OpenFile("/dev/"+d.MemberName, os.O_RDONLY|syscall.O_DIRECT, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		return pieces(fromKB, size, emptySafe, func(at int64, n int) error {
			if err := full(f, b[:n], at, SlotName(slot)); err != nil {
				return err
			}
			if !allZero(b[:n]) {
				return fmt.Errorf("%s didn't keep the zeros it was given, at %d MB", SlotName(slot), at>>20)
			}
			return nil
		}, func() error { return nil }, step)
	}
	// Claimed, so that nothing can mount it meanwhile.
	f, err := os.OpenFile(device(slot), os.O_RDWR|syscall.O_DIRECT|syscall.O_EXCL, 0)
	if err != nil {
		return fmt.Errorf("%s is in use: %w", SlotName(slot), err)
	}
	defer f.Close()
	y.mu.Lock()
	delete(y.known, slot)
	y.mu.Unlock()
	return pieces(fromKB, size, emptySafe, func(at int64, n int) error {
		if _, err := f.WriteAt(b[:n], at); err != nil {
			return fmt.Errorf("%s can't be written at %d MB: %w", SlotName(slot), at>>20, err)
		}
		return nil
	}, f.Sync, step)
}

// still makes sure that a name belongs to the same drive as before.
func (c *Candidate) still() error {
	ds, err := disk.Scan("/sys")
	if err != nil {
		return err
	}
	defer closeAll(ds)
	for _, d := range ds {
		if d.Name == c.Name && d.Serial == c.Serial && d.Bytes == c.Bytes {
			return nil
		}
	}
	return fmt.Errorf("the disk %s has gone", c.Serial)
}

func (y *System) Copy(from Member, to *Candidate, fromKB uint64, check bool, step func(uint64) error) (err error) {
	part, err := partition(to.Name, to.Current.Start)
	if err != nil {
		return err
	}
	if part == from.Device {
		return errors.New("that is the same disk")
	}
	// Both are claimed for as long as this runs, so that nothing can change them.
	for _, p := range []string{from.Device, part} {
		f, err := os.OpenFile("/dev/"+p, os.O_RDONLY|syscall.O_EXCL, 0)
		if err != nil {
			return fmt.Errorf("%s is in use: %w", p, err)
		}
		defer f.Close()
	}
	if err := to.still(); err != nil {
		return err
	}
	mode := os.O_RDONLY
	if !check {
		mode = os.O_RDWR
		if err := guard.Unlock(to.Name); err != nil {
			return err
		}
		defer func() { err = errors.Join(err, guard.LockNew(to.Name)) }()
	}
	r, err := os.OpenFile("/dev/"+from.Device, os.O_RDONLY|syscall.O_DIRECT, 0)
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := os.OpenFile("/dev/"+part, mode|syscall.O_DIRECT, 0)
	if err != nil {
		return err
	}
	defer w.Close()
	have := int64(from.SizeKB) * 1024
	a, b := aligned(wipeChunk), aligned(wipeChunk)
	return pieces(fromKB, int64(to.Current.KB())*1024, wipeSafe, func(at int64, n int) error {
		m := int(max(0, min(int64(n), have-at)))
		if m > 0 {
			if err := full(r, a[:m], at, "the old parity disk"); err != nil {
				return err
			}
		}
		clear(a[m:n])
		if !check {
			if _, err := w.WriteAt(a[:n], at); err != nil {
				return fmt.Errorf("the new disk can't be written at %d MB: %w", at>>20, err)
			}
			return nil
		}
		if err := full(w, b[:n], at, "the new disk"); err != nil {
			return err
		}
		if !bytes.Equal(a[:n], b[:n]) {
			return fmt.Errorf("the copy isn't identical at %d MB. Don't use the new disk", at>>20)
		}
		return nil
	}, func() error {
		if check {
			return nil
		}
		return w.Sync()
	}, step)
}

func (y *System) Alike(from Member, to *Candidate) (bool, error) {
	part, err := partition(to.Name, to.Current.Start)
	if err != nil {
		return false, err
	}
	var f [2]*os.File
	for i, p := range []string{from.Device, part} {
		if f[i], err = os.OpenFile("/dev/"+p, os.O_RDONLY|syscall.O_DIRECT, 0); err != nil {
			return false, err
		}
		defer f[i].Close()
	}
	const size = 64 << 10
	a, b := aligned(size), aligned(size)
	end := int64(from.SizeKB)*1024 - size
	for i := range int64(compared) {
		at := (end / (compared - 1) * i) &^ 4095
		if i == compared-1 {
			at = end &^ 4095
		}
		if err := errors.Join(full(f[0], a, at, "the old parity disk"), full(f[1], b, at, "the new disk")); err != nil {
			return false, err
		}
		if !bytes.Equal(a, b) {
			return false, nil
		}
	}
	return true, nil
}
