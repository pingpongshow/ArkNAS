package journal

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"arrayinspect/internal/stick"
)

// Stick keeps the logs on the stick from which the server was started. run is the kernel's
// number of this run.
func Stick(run string) *Runs {
	id := ""
	b, _ := os.ReadFile("/proc/cmdline")
	for _, f := range strings.Fields(string(b)) {
		if x, ok := strings.CutPrefix(f, "arknas.id="); ok {
			id = x
		}
	}
	s := &Runs{State: "/run/arknas/log-place", Run: run, Booted: time.Now(), Lines: Now}
	if b, err := os.ReadFile("/proc/stat"); err == nil { // it stays the same, while the clock may be set
		for l := range strings.Lines(string(b)) {
			if v, ok := strings.CutPrefix(l, "btime "); ok {
				if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
					s.Booted = time.Unix(n, 0)
				}
			}
		}
	}
	s.Open = func(write bool) (Region, func(), error) {
		d, err := stick.Find(id)
		if err != nil {
			return nil, nil, err
		}
		r, err := stick.OpenRegion(d, RunsPath, write)
		if errors.Is(err, os.ErrNotExist) {
			err = ErrNoRoom
		}
		if err != nil {
			return nil, nil, err
		}
		return r, func() { r.Close() }, nil
	}
	return s
}

// SystemFile is where the log of the last runs is kept in the system folder.
const SystemFile = "logs/runs.bin"

// SystemPlace names the system folder for programs other than the manager, which writes it.
const SystemPlace = "/run/arknas/system-folder"

// InSystem keeps the logs in the system folder, so that the stick isn't written. The runs that
// were kept on the stick before are taken along once. While the folder can't be used, nothing
// is written; what was kept on the stick can still be read.
func InSystem(run string, place func() (string, error)) *Runs {
	s := Stick(run)
	old := s.Open
	s.Open = func(write bool) (Region, func(), error) {
		dir, err := place()
		if err != nil {
			return nil, nil, err
		}
		f := filepath.Join(dir, SystemFile)
		if _, err := os.Stat(f); os.IsNotExist(err) && !write {
			return old(false)
		}
		return openFile(f, write, old)
	}
	return s
}

type fileRegion struct{ *os.File }

func (f fileRegion) Size() int64 { return runs * part }

func openFile(name string, write bool, old func(bool) (Region, func(), error)) (Region, func(), error) {
	if !write {
		f, err := os.Open(name)
		if err != nil {
			return nil, nil, err
		}
		return fileRegion{f}, func() { f.Close() }, nil
	}
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return nil, nil, err
	}
	f, err := os.OpenFile(name, os.O_RDWR, 0)
	if os.IsNotExist(err) {
		if f, err = newFile(name, old); err != nil {
			return nil, nil, err
		}
	} else if err != nil {
		return nil, nil, err
	}
	if st, err := f.Stat(); err != nil || st.Size() < runs*part {
		if err == nil {
			err = f.Truncate(runs * part)
		}
		if err != nil {
			f.Close()
			return nil, nil, err
		}
	}
	return fileRegion{f}, func() { f.Close() }, nil
}

// newFile makes the file, with the runs that the stick kept.
func newFile(name string, old func(bool) (Region, func(), error)) (*os.File, error) {
	tmp := name + ".new"
	f, err := os.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	if r, done, err := old(false); err == nil {
		io.Copy(f, io.NewSectionReader(r, 0, min(r.Size(), runs*part)))
		done()
	}
	err = f.Truncate(runs * part)
	if err == nil {
		err = f.Sync()
	}
	if err == nil {
		err = os.Rename(tmp, name)
	}
	if err != nil {
		f.Close()
		os.Remove(tmp)
		return nil, err
	}
	return f, nil
}
