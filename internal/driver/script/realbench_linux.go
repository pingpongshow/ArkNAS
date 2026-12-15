package script

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"arrayinspect/internal/driver"
)

// RealBench runs scripts on the real driver, with files as disks. It loads and
// unloads the driver, so it must only run in a test machine: NewRealBench
// refuses if the driver already has an array.
type RealBench struct {
	driver.Real
	dir   string
	loops map[string]string
	nodes map[string]string
	slow  []string
	held  int
	hasty bool // read the status straight after "check"
}

func run(name string, a ...string) (string, error) {
	out, err := exec.Command(name, a...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s %s: %v: %s", name, strings.Join(a, " "), err, out)
	}
	return strings.TrimSpace(string(out)), nil
}

func NewRealBench(dir string) (*RealBench, error) {
	if s, err := driver.Get(driver.Real{}); err == nil && s.State != driver.Stopped {
		return nil, errors.New("the array driver is in use; these tests are for test machines only")
	}
	dir, err := os.MkdirTemp(dir, "array")
	return &RealBench{dir: dir, loops: map[string]string{}, nodes: map[string]string{}}, err
}

func (b *RealBench) path() string { return filepath.Join(b.dir, "array.dat") }

func (b *RealBench) NewDisk(name string, bytes int64, slow bool) error {
	f := filepath.Join(b.dir, name)
	if err := os.WriteFile(f, nil, 0o600); err != nil {
		return err
	}
	if err := os.Truncate(f, bytes); err != nil {
		return err
	}
	l, err := run("losetup", "-f", "--show", f)
	if err != nil {
		return err
	}
	b.loops[name], b.nodes[name] = l, l
	if slow {
		if _, err = run("dmsetup", "create", name, "--table", fmt.Sprintf("0 %d delay %s 0 100", bytes/512, l)); err != nil {
			return err
		}
		b.slow = append(b.slow, name)
		minor, err := run("dmsetup", "info", "-c", "--noheadings", "-o", "minor", name)
		if err != nil {
			return err
		}
		b.nodes[name] = "/dev/dm-" + minor
	}
	return b.Plug(name, true)
}

func (b *RealBench) Plug(name string, in bool) error {
	os.Remove("/dev/" + name)
	if in {
		return os.Symlink(b.nodes[name], "/dev/"+name)
	}
	return nil
}

func (b *RealBench) unload() error {
	if _, err := os.Stat("/proc/nmdstat"); err != nil {
		return nil
	}
	b.held = 0
	b.Command("stop")
	var err error
	for i := 0; i < 50; i++ {
		if _, err = run("rmmod", "md_nonraid"); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

func (b *RealBench) Load(file []byte) error {
	if err := b.unload(); err != nil {
		return err
	}
	os.Remove(b.path())
	if file != nil {
		if err := os.WriteFile(b.path(), file, 0o600); err != nil {
			return err
		}
	}
	_, err := run("modprobe", "md-nonraid", "super="+b.path())
	return err
}

func (b *RealBench) File() []byte { f, _ := os.ReadFile(b.path()); return f }

func (b *RealBench) Command(line string) error {
	before := b.File()
	err := b.Real.Command(line)
	// Reading the status sets the size of the work to zero for a moment. A check
	// or rebuild that starts in that moment does nothing and reports success. The
	// driver saves its file once the size is settled, so nobody may read the
	// status before that. (A check that doesn't start saves nothing.)
	for i := 0; i < 100 && strings.HasPrefix(line, "check") && err == nil && !b.hasty && bytes.Equal(before, b.File()); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	// The system looks at new devices by itself, which keeps them open for a moment.
	for i := 0; i < 50 && line == "stop" && b.held == 0 && errors.Is(err, syscall.EBUSY); i++ {
		time.Sleep(100 * time.Millisecond)
		err = b.Real.Command(line)
	}
	if strings.HasPrefix(line, "start") && err == nil {
		// Let the system finish looking at the new devices, or it might be the one
		// to run into an error meant for the script.
		_, err = run("udevadm", "settle")
	}
	return err
}

func (b *RealBench) until(what string, ok func(*driver.Status) bool) error {
	for end := time.Now().Add(3 * time.Minute); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		s, err := driver.Get(b.Real)
		if err != nil {
			return err
		}
		if ok(s) {
			return nil
		}
	}
	return errors.New("gave up waiting for " + what)
}

func (b *RealBench) Partly() error {
	return b.until("the check to get going", func(s *driver.Status) bool { return s.Syncing() && s.ResyncPosKB > 0 })
}

// Wait relies on the driver saving its file when a check starts and when it ends.
func (b *RealBench) Wait(since int) error {
	return b.until("the check to end", func(s *driver.Status) bool { return !s.Syncing() && s.Events >= since+2 })
}

func (b *RealBench) Close() error {
	err := b.unload()
	for n := range b.loops {
		os.Remove("/dev/" + n)
	}
	for _, n := range b.slow {
		_, e := run("dmsetup", "remove", "--retry", n)
		err = errors.Join(err, e)
	}
	for _, l := range b.loops {
		_, e := run("losetup", "-d", l)
		err = errors.Join(err, e)
	}
	return errors.Join(err, os.RemoveAll(b.dir))
}

// direct bypasses the system's cache, so every access reaches the driver.
type direct struct {
	f    *os.File
	done func()
}

func openDirect(path string, done func()) (*direct, error) {
	var f *os.File
	var err error
	for i := 0; i < 20; i++ {
		if f, err = os.OpenFile(path, os.O_RDWR|syscall.O_DIRECT, 0); err == nil || !errors.Is(err, syscall.ENOENT) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		return nil, err
	}
	return &direct{f, done}, nil
}

func aligned(n int) []byte {
	b := make([]byte, n+driver.BlockSize)
	skip := (driver.BlockSize - int(uintptr(unsafe.Pointer(&b[0]))%driver.BlockSize)) % driver.BlockSize
	return b[skip : skip+n]
}

func (d *direct) ReadAt(p []byte, off int64) (int, error) {
	b := aligned(len(p))
	n, err := d.f.ReadAt(b, off)
	copy(p, b)
	return n, err
}

func (d *direct) WriteAt(p []byte, off int64) (int, error) {
	b := aligned(len(p))
	copy(b, p)
	return d.f.WriteAt(b, off)
}

func (d *direct) Close() error {
	if d.done != nil {
		d.done()
	}
	return d.f.Close()
}

func (b *RealBench) Open(slot int) (Device, error) {
	d, err := openDirect(fmt.Sprintf("/dev/nmd%dp1", slot), func() { b.held-- })
	if err != nil {
		return nil, err
	}
	b.held++
	return d, nil
}

type once struct{ path string }

func (o once) with(f func(d *direct) (int, error)) (int, error) {
	d, err := openDirect(o.path, nil)
	if err != nil {
		return 0, err
	}
	defer d.Close()
	return f(d)
}
func (o once) ReadAt(p []byte, off int64) (int, error) {
	return o.with(func(d *direct) (int, error) { return d.ReadAt(p, off) })
}
func (o once) WriteAt(p []byte, off int64) (int, error) {
	return o.with(func(d *direct) (int, error) { return d.WriteAt(p, off) })
}

func (b *RealBench) Disk(name string) ReadWriter { return once{b.loops[name]} }
