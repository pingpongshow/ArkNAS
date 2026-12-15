package stick

import (
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// ErrAbsent means the stick isn't plugged in.
var ErrAbsent = errors.New("the ArkNAS stick isn't plugged in")

// ErrNoTable means a drive has no partition table, so it can't be one of our sticks.
var ErrNoTable = errors.New("no partition table")

// DiskID reads the 4-byte disk signature that names a stick.
func DiskID(disk string) (string, error) {
	f, err := os.Open("/dev/" + disk)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b := make([]byte, 512)
	if _, err := f.ReadAt(b, 0); err != nil {
		return "", err
	}
	if b[510] != 0x55 || b[511] != 0xaa {
		return "", ErrNoTable
	}
	return hex.EncodeToString([]byte{b[443], b[442], b[441], b[440]}), nil
}

// IsOurs reports whether a disk has our layout: three FAT32 partitions, the
// first labelled ARKNAS, and the expected ID. An empty id matches any.
func IsOurs(disk, id string) bool {
	got, err := DiskID(disk)
	if err != nil || (id != "" && got != id) {
		return false
	}
	p, err := Partition(disk, 1)
	if err != nil {
		return false
	}
	f, err := os.Open("/dev/" + p)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, 512)
	if _, err := f.ReadAt(b, 0); err != nil {
		return false
	}
	return string(b[71:82]) == "ARKNAS     " && string(b[82:87]) == "FAT32"
}

// Partition gives the name of a disk's nth partition.
func Partition(disk string, n int) (string, error) {
	m, _ := filepath.Glob("/sys/block/" + disk + "/" + disk + "*/partition")
	for _, f := range m {
		if b, _ := os.ReadFile(f); strings.TrimSpace(string(b)) == fmt.Sprint(n) {
			return filepath.Base(filepath.Dir(f)), nil
		}
	}
	return "", fmt.Errorf("%s has no partition %d", disk, n)
}

// Plugged returns the disk names of all ArkNAS sticks, also of spare ones, and the internal
// drive from which the server was started. Of others it only looks at USB, because looking at
// a disk would wake it.
func Plugged() ([]string, error) {
	out, err := all("", usb)
	if id := Inside(); err == nil && id != "" {
		d, e := Find(id)
		if e != nil {
			return nil, e
		}
		out = append(out, d)
	}
	return out, err
}

// known is where the name of the internal drive is kept, so that others aren't looked at.
const known = "/run/arknas/start-drive"

func usb(name string) bool {
	at, err := filepath.EvalSymlinks("/sys/block/" + name)
	return err == nil && strings.Contains(at, "/usb")
}

func all(id string, look func(string) bool) (found []string, err error) {
	d, err := os.ReadDir("/sys/block")
	if err != nil {
		return nil, err
	}
	for _, e := range d {
		if _, err := os.Stat("/sys/block/" + e.Name() + "/device"); err == nil && look(e.Name()) && IsOurs(e.Name(), id) {
			found = append(found, e.Name())
		}
	}
	return found, nil
}

// Find returns the stick's disk name. With two matching sticks it refuses to choose.
func Find(id string) (string, error) {
	found, err := all(id, usb)
	if err == nil && len(found) == 0 && id != "" && Inside() == id { // others only then, because looking at a disk wakes it
		if b, e := os.ReadFile(known); e == nil && IsOurs(string(b), id) {
			return string(b), nil
		}
		if found, err = all(id, func(name string) bool { return !usb(name) }); err == nil && len(found) == 1 {
			os.WriteFile(known, []byte(found[0]), 0o644)
		}
	}
	if err != nil {
		return "", err
	}
	switch len(found) {
	case 0:
		return "", ErrAbsent
	case 1:
		return found[0], nil
	}
	return "", errors.New("two ArkNAS sticks are plugged in; remove one")
}

// Region is a file's place on the stick, opened for direct reading and writing.
// Nothing outside it can be reached.
type Region struct {
	f    *os.File
	base int64
	size int64
}

// OpenRegion opens a fixed file on the stick's first partition.
func OpenRegion(disk, path string, write bool) (*Region, error) {
	p, err := Partition(disk, 1)
	if err != nil {
		return nil, err
	}
	r, err := os.OpenFile("/dev/"+p, os.O_RDONLY|syscall.O_DIRECT, 0)
	if err != nil {
		return nil, err
	}
	x, err := Locate(direct{r}, path)
	if err != nil || !write {
		if err != nil {
			r.Close()
			return nil, err
		}
		return &Region{r, x.Offset, x.Size}, nil
	}
	r.Close()
	w, err := os.OpenFile("/dev/"+p, os.O_RDWR|syscall.O_DIRECT, 0)
	if err != nil {
		return nil, err
	}
	return &Region{w, x.Offset, x.Size}, nil
}

const block = 4096

// aligned gives memory that the drive can write to or read from directly.
func aligned(n int) []byte {
	b := make([]byte, n+block)
	o := block - int(uintptr(unsafe.Pointer(&b[0]))%block)
	return b[o : o+n : o+n]
}

// direct reads past the system's cache, so results are what the stick holds.
type direct struct{ f *os.File }

func (d direct) ReadAt(p []byte, off int64) (int, error) {
	start := off / block * block
	end := (off + int64(len(p)) + block - 1) / block * block
	b := aligned(int(end - start))
	n, err := d.f.ReadAt(b, start)
	if int64(n) < off-start+int64(len(p)) {
		if err == nil {
			err = errors.New("short read")
		}
		return 0, err
	}
	return copy(p, b[off-start:]), nil
}

func (r *Region) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off+int64(len(p)) > r.size {
		return 0, errors.New("outside the file")
	}
	return direct{r.f}.ReadAt(p, r.base+off)
}

// WriteAt writes whole 512-byte sectors.
func (r *Region) WriteAt(p []byte, off int64) (int, error) {
	if off < 0 || off+int64(len(p)) > r.size || off%512 != 0 || len(p)%512 != 0 {
		return 0, errors.New("writes must be whole sectors inside the file")
	}
	b := aligned(len(p))
	copy(b, p)
	return r.f.WriteAt(b, r.base+off)
}

func (r *Region) Sync() error  { return r.f.Sync() }
func (r *Region) Close() error { return r.f.Close() }
func (r *Region) Size() int64  { return r.size }

// ReadBoot and WriteBoot handle the boot menu's state.
func ReadBoot(disk string) (Boot, error) {
	m, err := readEnv(disk)
	if err != nil {
		return Boot{}, err
	}
	return BootFrom(m), nil
}

func WriteBoot(disk string, b Boot) error { return writeEnv(disk, b.Env()) }

func readEnv(disk string) (map[string]string, error) {
	r, err := OpenRegion(disk, EnvPath, false)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b := make([]byte, EnvSize)
	if _, err := r.ReadAt(b, 0); err != nil {
		return nil, err
	}
	return ParseEnv(b)
}

// writeEnv changes these parts of the state, and leaves the others.
func writeEnv(disk string, part map[string]string) error {
	m, err := readEnv(disk)
	if err != nil {
		m = map[string]string{} // a damaged one is made anew
	}
	maps.Copy(m, part)
	e, err := FormatEnv(m)
	if err != nil {
		return err
	}
	r, err := OpenRegion(disk, EnvPath, true)
	if err != nil {
		return err
	}
	defer r.Close()
	if _, err := r.WriteAt(e, 0); err != nil {
		return err
	}
	if err := r.Sync(); err != nil {
		return err
	}
	got := make([]byte, EnvSize)
	if _, err := r.ReadAt(got, 0); err != nil || string(got) != string(e) {
		return errors.New("the stick didn't keep the boot state; replace it soon")
	}
	return nil
}
