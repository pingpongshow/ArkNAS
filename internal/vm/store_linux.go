package vm

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"arrayinspect/internal/mnt"
)

// Server counts the memory that ZFS would give back as free.
func (l *Linux) Server() (total, free int64) {
	look := func(file string, f func(name string, v int64)) {
		b, _ := os.ReadFile(file)
		for _, x := range strings.Split(string(b), "\n") {
			if p := strings.Fields(x); len(p) >= 2 {
				v, _ := strconv.ParseInt(p[len(p)-1], 10, 64)
				if p[len(p)-1] == "kB" {
					v, _ = strconv.ParseInt(p[1], 10, 64)
					v *= 1024
				}
				f(p[0], v)
			}
		}
	}
	look("/proc/meminfo", func(n string, v int64) {
		switch n {
		case "MemTotal:":
			total = v
		case "MemAvailable:":
			free += v
		}
	})
	var size, least int64
	look("/proc/spl/kstat/zfs/arcstats", func(n string, v int64) {
		switch n {
		case "size":
			size = v
		case "c_min":
			least = v
		}
	})
	return total, min(total, free+max(0, size-least))
}

func (l *Linux) There(file string) bool { _, err := os.Lstat(file); return err == nil }

func (l *Linux) Room(dir string) int64 {
	var s unix.Statfs_t
	if unix.Statfs(dir, &s) != nil {
		return 0
	}
	return int64(s.Bavail) * int64(s.Bsize)
}

func (l *Linux) Touch(file string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o711); err != nil {
		return err
	}
	return os.WriteFile(file, nil, 0o600)
}

func (l *Linux) Drop(file string) error {
	if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (l *Linux) Rename(from, to string) error { return os.Rename(from, to) }

func (l *Linux) List(dir string) map[string]int64 {
	out := map[string]int64{}
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		if i, err := e.Info(); err == nil && i.Mode().IsRegular() {
			out[e.Name()] = i.Size()
		}
	}
	return out
}

func (l *Linux) Log(name string) (string, error) {
	f, err := os.Open("/var/log/libvirt/qemu/" + filepath.Base(name) + ".log")
	if os.IsNotExist(err) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	defer f.Close()
	const most = 256 << 10
	if i, err := f.Stat(); err == nil && i.Size() > most {
		f.Seek(-most, io.SeekEnd)
	}
	b, err := io.ReadAll(io.LimitReader(f, most))
	return strings.ToValidUTF8(string(b), "?"), err
}

func (l *Linux) Draws() bool {
	a, _ := filepath.Glob("/usr/lib/*/qemu/hw-display-virtio-*gl.so")
	b, _ := filepath.Glob("/usr/lib/*/qemu/ui-egl-headless.so")
	c, _ := filepath.Glob("/dev/dri/renderD*")
	return len(a) > 0 && len(b) > 0 && len(c) > 0
}

func (l *Linux) Answers(address string) bool {
	c, err := net.DialTimeout("tcp", address, time.Second)
	if err == nil {
		c.Close()
	}
	return err == nil
}

func (l *Linux) Elsewhere(address, bridge string) bool {
	nets := map[string][]netip.Prefix{}
	is, _ := net.Interfaces()
	for _, i := range is {
		as, _ := i.Addrs()
		for _, a := range as {
			if p, err := netip.ParsePrefix(a.String()); err == nil {
				nets[i.Name] = append(nets[i.Name], p)
			}
		}
	}
	return elsewhere(address, bridge, nets)
}

// tool runs qemu-img. The files are handed over open, so nobody can exchange them meanwhile.
func tool(ctx context.Context, out io.Writer, files []*os.File, args ...string) error {
	c := exec.CommandContext(ctx, "qemu-img", args...)
	var bad bytes.Buffer
	c.ExtraFiles, c.Stdout, c.Stderr = files, out, &bad
	if err := c.Run(); err != nil {
		return fmt.Errorf("qemu-img: %s", cmp.Or(strings.TrimSpace(bad.String()), err.Error()))
	}
	return nil
}

func (l *Linux) Grow(file, format string, gb int) error {
	f, err := beneath(file, unix.O_RDWR)
	if err != nil {
		return err
	}
	defer f.Close()
	if format == "qcow2" {
		return tool(context.Background(), nil, []*os.File{f}, "resize", "-q", "-f", "qcow2", "/proc/self/fd/3", fmt.Sprintf("%dG", gb))
	}
	i, err := f.Stat()
	if err != nil {
		return err
	}
	if !i.Mode().IsRegular() || i.Size() > int64(gb)*gib {
		return errors.New("a disk can only become larger")
	}
	return f.Truncate(int64(gb) * gib)
}

func (l *Linux) Look(ctx context.Context, file string) (x Image, err error) {
	f, i, err := plainFile(file)
	if err != nil {
		return x, err
	}
	defer f.Close()
	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return x, fmt.Errorf("%s is empty", file)
	}
	x = Image{File: file, Used: i.Size()}
	if x.Packed, err = packed(head[:n]); err != nil || x.Packed != "" {
		return x, err
	}
	var b bytes.Buffer
	if err := tool(ctx, &b, []*os.File{f}, "info", "--output=json", "-U", "/proc/self/fd/3"); err != nil {
		return x, err
	}
	var o struct {
		Format  string `json:"format"`
		Bytes   int64  `json:"virtual-size"`
		Used    int64  `json:"actual-size"`
		Backing string `json:"backing-filename"`
	}
	if err := json.Unmarshal(b.Bytes(), &o); err != nil {
		return x, err
	}
	if o.Backing != "" {
		return x, errNeeds
	}
	x.Format, x.Bytes, x.Used = o.Format, o.Bytes, o.Used
	return x, nil
}

func (l *Linux) fresh(file string) (dir, f *os.File, err error) {
	if dir, err = mnt.MakeFolder("/mnt", filepath.Dir(file)); err != nil {
		return nil, nil, err
	}
	if f, err = mnt.MakeFile(dir, filepath.Base(file), 0o660); err != nil {
		dir.Close()
		if os.IsExist(err) {
			err = fmt.Errorf("%s is there already", file)
		}
		return nil, nil, err
	}
	return dir, f, nil
}

func (l *Linux) Convert(ctx context.Context, x Image, to, format string, step func(done, total int64)) (err error) {
	if x.Packed != "" {
		part := filepath.Join(filepath.Dir(to), ".unpacked-"+filepath.Base(to))
		l.Drop(part)
		defer l.Drop(part)
		if err := l.unpack(ctx, x, part, step); err != nil {
			return err
		}
		y, err := l.Look(ctx, part)
		if err != nil {
			return err
		}
		if y.Packed != "" {
			return errors.New("there is another packed file in it")
		}
		return l.Convert(ctx, y, to, format, step)
	}
	if x.Format == "" {
		return errors.New("it isn't known what kind of disk this is")
	}
	src, _, err := plainFile(x.File)
	if err != nil {
		return err
	}
	defer src.Close()
	dir, dst, err := l.fresh(to)
	if err != nil {
		return err
	}
	defer dir.Close()
	defer dst.Close()
	if l.Room(filepath.Dir(to)) < x.Used {
		err = errors.New("there isn't enough room for the copy")
	} else {
		args := []string{"convert", "-p", "-f", x.Format, "-O", format, "/proc/self/fd/3", "/proc/self/fd/4"}
		err = tool(ctx, &percent{step: step, total: x.Bytes}, []*os.File{src, dst}, args...)
	}
	if err == nil {
		err = dst.Sync()
	}
	if err != nil {
		unix.Unlinkat(int(dir.Fd()), filepath.Base(to), 0)
	}
	return err
}

func (l *Linux) unpack(ctx context.Context, x Image, to string, step func(done, total int64)) error {
	src, i, err := plainFile(x.File)
	if err != nil {
		return err
	}
	defer src.Close()
	in := bufio.NewReaderSize(&through{src, 0, func(n int64) { step(n, i.Size()) }}, 1<<20)
	if x.Packed == "gz" {
		r, err := gzip.NewReader(in)
		if err != nil {
			return err
		}
		return l.Write(ctx, to, r)
	}
	c := exec.CommandContext(ctx, "xz", "-dc", "--threads=0", "--memlimit-decompress=25%")
	c.Stdin = in
	out, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return err
	}
	err = l.Write(ctx, to, out)
	if err != nil {
		c.Process.Kill()
	}
	if e := c.Wait(); err == nil && e != nil {
		return fmt.Errorf("it can't be unpacked: %w", e)
	}
	return err
}

func (l *Linux) Write(ctx context.Context, file string, r io.Reader) error {
	part := filepath.Join(filepath.Dir(file), ".part-"+filepath.Base(file))
	l.Drop(part)
	dir, f, err := l.fresh(part)
	if err != nil {
		return err
	}
	defer dir.Close()
	defer f.Close()
	// What is only zeros needs no room: disks are mostly empty.
	b, at, hole := make([]byte, 1<<20), int64(0), make([]byte, 1<<20)
	for err == nil {
		var n int
		n, err = io.ReadFull(r, b)
		if ctx.Err() != nil {
			err = ctx.Err()
			break
		}
		if n > 0 && !bytes.Equal(b[:n], hole[:n]) {
			if _, e := f.WriteAt(b[:n], at); e != nil {
				err = e
				break
			}
		}
		at += int64(n)
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		err = f.Truncate(at)
	}
	if err == nil {
		err = f.Sync()
	}
	if err == nil {
		err = unix.Renameat2(int(dir.Fd()), filepath.Base(part), int(dir.Fd()), filepath.Base(file), unix.RENAME_NOREPLACE)
		if errors.Is(err, unix.EINVAL) { // shares can't do that
			err = unix.Renameat(int(dir.Fd()), filepath.Base(part), int(dir.Fd()), filepath.Base(file))
		}
	}
	if err != nil {
		unix.Unlinkat(int(dir.Fd()), filepath.Base(part), 0)
	}
	return err
}
