package sysdir

import (
	"os"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/api"
	"arrayinspect/internal/mnt"
)

// Finder looks for the folder on the running server, and makes it.
type Finder struct {
	Storage *api.Client
	// Docker names the pool with Docker's files, or "" if Docker isn't set up.
	Docker func() string
	// Ready says why a folder below /mnt can't be used now, or "".
	Ready func(path string) string

	mu   sync.Mutex
	last string    // the folder, once it was found
	why  error     // why it wasn't found
	at   time.Time // when it was looked for
}

// Folder is the folder "system", made if it's missing, such as /mnt/data/system.
func (f *Finder) Folder() (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.last != "" {
		if why := f.Ready(f.last); why != "" {
			return f.last, errorf(why)
		}
		if st, err := os.Lstat(f.last); err == nil && st.IsDir() {
			return f.last, f.make(f.last)
		}
		f.last = ""
	}
	if f.why != nil && time.Since(f.at) < 30*time.Second { // asking wakes nothing, but costs
		return "", f.why
	}
	f.at = time.Now()
	d, err := f.pick()
	if err == nil {
		if why := f.Ready(d); why != "" {
			err = errorf(why)
		} else if err = f.make(d); err == nil {
			f.last = d
		}
	}
	f.why = err
	return d, err
}

func (f *Finder) pick() (string, error) {
	var spots []Spot
	var ps []api.Pool
	if err := f.Storage.Do("GET", "/pools", nil, &ps); err != nil {
		return "", err
	}
	for _, p := range ps {
		if p.Known {
			s := Spot{Name: p.Name, Pool: true}
			if p.State == "open" {
				s.Dir = "/mnt/" + p.Name
			}
			spots = append(spots, s)
		}
	}
	var a api.Array
	if err := f.Storage.Do("GET", "/array", nil, &a); err != nil {
		return "", err
	}
	for _, s := range a.Slots {
		if !s.Parity {
			spots = append(spots, Spot{Name: strings.ReplaceAll(s.Name, " ", ""), Dir: s.Mounted})
		}
	}
	docker := ""
	if f.Docker != nil {
		docker = f.Docker()
	}
	return Pick(spots, docker, func(p string) bool { _, err := os.Lstat(p); return err == nil })
}

// make makes the folder for root only, and says what it is in it.
func (f *Finder) make(dir string) error {
	h, err := mnt.MakeFolder("/mnt", dir)
	if err != nil {
		return err
	}
	defer h.Close()
	if st, err := h.Stat(); err == nil && st.Mode().Perm() != 0o755 {
		h.Chmod(0o755)
	}
	h.Chown(0, 0)
	return Note(dir)
}

type errorf string

func (e errorf) Error() string { return string(e) }
