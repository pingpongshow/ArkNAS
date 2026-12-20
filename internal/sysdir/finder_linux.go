package sysdir

import (
	"os"
	"slices"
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
	// Chosen is the folder the administrator chose, or "" to find it as the package says.
	Chosen func() string

	mu    sync.Mutex
	last  string    // the folder, once it was found
	why   error     // why it wasn't found
	at    time.Time // when it was looked for
	held  string    // why it can't be used while it's moved
	pools []string  // the pools, as they were when it was looked for
	peek  string    // what OnPool found itself
	seen  time.Time
}

func (f *Finder) chosen() string {
	if f.Chosen == nil {
		return ""
	}
	return f.Chosen()
}

// Hold makes the folder unusable while it's moved, saying why. "" ends that, and it's looked
// for again.
func (f *Finder) Hold(why string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.held, f.last, f.why = why, "", nil
}

// Found is the folder as it was found last, without looking or making it.
func (f *Finder) Found() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last
}

// OnPool is the folder if it's on a pool, without making anything: where Docker's files and
// the machines' firmware go. It's "" while it's moved, isn't known yet or is on a disk of the
// array, so that asking never puts the folder somewhere before the pools are there.
func (f *Finder) OnPool() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.held != "" {
		return ""
	}
	if c := f.chosen(); c != "" { // only ever a pool
		return c
	}
	d := f.last
	if d == "" {
		if time.Since(f.seen) >= 30*time.Second {
			f.seen = time.Now()
			f.peek, f.pools, _ = f.pick()
		}
		d = f.peek
	}
	if name, _, _ := strings.Cut(strings.TrimPrefix(d, "/mnt/"), "/"); strings.HasPrefix(d, "/mnt/") && slices.Contains(f.pools, name) {
		return d
	}
	return ""
}

// Folder is the folder "system", made if it's missing, such as /mnt/data/system.
func (f *Finder) Folder() (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.held != "" {
		return "", errorf(f.held)
	}
	if c := f.chosen(); c != "" { // never another one, even while it can't be used
		if c != f.last {
			f.last, f.why = "", nil
		}
		if why := f.Ready(c); why != "" {
			return c, errorf(why)
		}
		if err := f.make(c); err != nil {
			return c, err
		}
		f.last = c
		return c, nil
	}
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
	d, pools, err := f.pick()
	f.pools = pools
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

// pick finds the folder, and says which pools there are.
func (f *Finder) pick() (string, []string, error) {
	var spots []Spot
	var ps []api.Pool
	var pools []string
	if err := f.Storage.Do("GET", "/pools", nil, &ps); err != nil {
		return "", nil, err
	}
	for _, p := range ps {
		if p.Known {
			pools = append(pools, p.Name)
			s := Spot{Name: p.Name, Pool: true}
			if p.State == "open" {
				s.Dir = "/mnt/" + p.Name
			}
			spots = append(spots, s)
		}
	}
	var a api.Array
	if err := f.Storage.Do("GET", "/array", nil, &a); err != nil {
		return "", pools, err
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
	d, err := Pick(spots, docker, func(p string) bool { _, err := os.Lstat(p); return err == nil })
	return d, pools, err
}

// Make makes a folder for it, for root only, with the README.
func (f *Finder) Make(dir string) error { return f.make(dir) }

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
