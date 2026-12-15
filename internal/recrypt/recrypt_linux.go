package recrypt

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/luks"
)

// With opens a partition that nothing else uses.
func With(dev string, f func(d Device, size int64) error) error {
	x, err := os.OpenFile(dev, os.O_RDWR|syscall.O_EXCL, 0)
	if err != nil {
		return err
	}
	disk.Fresh(x)
	n, err := x.Seek(0, 2)
	if err == nil {
		err = f(file{x}, n)
	}
	if e := x.Sync(); err == nil {
		err = e
	}
	disk.Fresh(x)
	return errors.Join(err, x.Close())
}

// file forgets what the kernel remembers of it after each write, so that reading it back
// proves something.
type file struct{ *os.File }

func (f file) Sync() error { err := f.File.Sync(); disk.Fresh(f.File); return err }

// See looks at a device that may be in use.
func See(dev string) (s State, size int64, err error) {
	f, err := os.Open(dev)
	if err != nil {
		return s, 0, err
	}
	defer f.Close()
	disk.Fresh(f)
	if size, err = f.Seek(0, 2); err != nil {
		return s, 0, err
	}
	return Look(f, size), size, nil
}

// finish is Finish for a partition that may be in use. It says whether more is to be done.
func finish(dev string) (moving bool, err error) {
	s, size, err := See(dev)
	if err != nil || !s.Moving || s.Tail || s.Share < 1 {
		return s.Moving, err
	}
	f, err := os.OpenFile(dev, os.O_RDWR, 0)
	if err != nil {
		return true, err
	}
	defer f.Close()
	disk.Fresh(f)
	if err := Finish(file{f}, size); err != nil {
		return true, fmt.Errorf("the last step of encrypting: %w", err)
	}
	s, _, err = See(dev)
	return s.Moving, err
}

// Turn replaces the start of a partition after Save: with a header, or with the filesystem's
// own start. Nothing else moves yet. run is a folder in memory.
func Turn(dev, run string, encrypt bool, key luks.Secret) error {
	if encrypt {
		return luks.Run([]luks.Secret{key}, "reencrypt", "--encrypt", "--type", "luks2", "--reduce-device-size", "32M", "--init-only", "--key-file", "KEY0", dev)
	}
	dir, err := os.MkdirTemp(run, "header-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	h := filepath.Join(dir, "header")
	if err := luks.Run([]luks.Secret{key}, "reencrypt", "--decrypt", "--header", h, "--init-only", "--key-file", "KEY0", dev); err != nil {
		return err
	}
	b, err := os.ReadFile(h)
	if err != nil {
		return err
	}
	if len(b) > Slot {
		return fmt.Errorf("the header is too long (%d bytes)", len(b))
	}
	if err := With(dev, func(d Device, size int64) error {
		_, err := d.WriteAt(b, size-Slot)
		return errors.Join(err, d.Sync())
	}); err != nil {
		return err
	}
	if s, _, err := See(dev); err != nil || !s.Tail {
		return errors.Join(errors.New("the header can't be read back"), err)
	}
	return nil
}

// Tail offers the header at the end of a partition as a device of its own.
func Tail(dev string, f func(header string) error) error {
	if err := loose(dev); err != nil {
		return err
	}
	_, size, err := See(dev)
	if err != nil {
		return err
	}
	out, err := exec.Command("losetup", "-f", "--show", "-o", strconv.FormatInt(size-Slot, 10), "--sizelimit", strconv.Itoa(Slot), dev).Output()
	if err != nil {
		return fmt.Errorf("losetup: %w", err)
	}
	loop := strings.TrimSpace(string(out))
	err = f(loop)
	if e := exec.Command("losetup", "-d", loop).Run(); e != nil {
		err = errors.Join(err, fmt.Errorf("losetup -d: %w", e))
	}
	return err
}

// loose removes what a crash left behind.
func loose(dev string) error {
	out, err := exec.Command("losetup", "-n", "-O", "NAME", "-j", dev).Output()
	if err != nil {
		return fmt.Errorf("losetup: %w", err)
	}
	for _, l := range strings.Fields(string(out)) {
		exec.Command("losetup", "-d", l).Run()
	}
	return nil
}

// Work is a command for a service of its own that does the long part, one partition after
// another. Each is a partition and the name under which it's unlocked. The service must
// have the key as a credential named "key".
func Work(parts [][2]string, encrypt bool) []string {
	// Arguments only, so that no name can be taken for a part of the program.
	const on = `for x; do d=${x%%|*}; n=${x##*|}; cryptsetup reencrypt --batch-mode --resume-only --active-name "$n" --key-file "$CREDENTIALS_DIRECTORY/key" "$d" || exit 1; done`
	const off = `for x; do d=${x%%|*}; n=${x##*|}; s=$(blockdev --getsize64 "$d") || exit 1
h=$(losetup -f --show -o $((s-16777216)) --sizelimit 16777216 "$d") || exit 1
cryptsetup reencrypt --batch-mode --resume-only --active-name "$n" --header "$h" --key-file "$CREDENTIALS_DIRECTORY/key" "$d"; r=$?; sync; losetup -d "$h"; [ $r = 0 ] || exit 1; done`
	s := off
	if encrypt {
		s = on
	}
	a := []string{"sh", "-c", s, "sh"}
	for _, p := range parts {
		a = append(a, p[0]+"|"+p[1])
	}
	return a
}
