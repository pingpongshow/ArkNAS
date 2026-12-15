package share

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Room is how much room a share's files take up. Finding out reads every folder, which wakes
// sleeping disks, so it's only done when somebody asks.
type Room struct {
	Began time.Time `json:"began"`
	Ended time.Time `json:"ended,omitzero"`
	Files int64     `json:"files"`
	Bytes int64     `json:"bytes"`
	On    []Part    `json:"on"`            // on each pool or disk
	Now   string    `json:"now,omitempty"` // "waiting" or "counting"
	Why   string    `json:"why,omitempty"` // it was cut short
}

// Part is what one pool or disk has of it.
type Part struct {
	Name  string `json:"name"`
	Files int64  `json:"files"`
	Bytes int64  `json:"bytes"`
}

// Folders are the pools and disks, by the names that people see.
func (st Storage) Folders() map[string]string {
	out := map[string]string{}
	for _, p := range st.Pools {
		out[p.Name] = p.Dir
	}
	for _, d := range st.Disks {
		out["disk"+strconv.Itoa(d.Slot)] = d.Dir
	}
	return out
}

// Measure begins to count the files of these shares, or of all. One share comes after the
// other, so that the disks aren't kept busy from all sides.
func (m *Manager) Measure(names []string) error {
	all, _, err := m.List()
	if err != nil {
		return err
	}
	for _, n := range names {
		if !slices.ContainsFunc(all, func(s Seen) bool { return s.Name == n }) {
			return no("there is no share %q", n)
		}
	}
	m.sizing.Lock()
	defer m.sizing.Unlock()
	if m.sizes == nil {
		m.sizes = map[string]Room{}
	}
	for _, s := range all {
		if len(names) > 0 && !slices.Contains(names, s.Name) || slices.Contains(m.waiting, s.Name) || m.sizes[s.Name].Now == "counting" {
			continue
		}
		x := m.sizes[s.Name]
		x.Now = "waiting"
		m.sizes[s.Name] = x
		m.waiting = append(m.waiting, s.Name)
	}
	if !m.counting && len(m.waiting) > 0 {
		m.counting = true
		go m.count()
	}
	return nil
}

// EndMeasure gives up what hasn't been counted yet.
func (m *Manager) EndMeasure() {
	m.sizing.Lock()
	defer m.sizing.Unlock()
	m.giveUp = m.counting
	for _, n := range m.waiting {
		m.drop(n)
	}
	m.waiting = nil
}

// drop is called with m.sizing held.
func (m *Manager) drop(n string) {
	if x := m.sizes[n]; x.Ended.IsZero() {
		delete(m.sizes, n)
	} else {
		x.Now = ""
		m.sizes[n] = x
	}
}

func (m *Manager) count() {
	for {
		m.sizing.Lock()
		if len(m.waiting) == 0 {
			m.counting, m.giveUp = false, false
			m.sizing.Unlock()
			return
		}
		n := m.waiting[0]
		m.waiting, m.giveUp = m.waiting[1:], false
		old := m.sizes[n]
		old.Now = "counting"
		m.sizes[n] = old
		m.sizing.Unlock()
		x, done := m.measure(n)
		m.sizing.Lock()
		if done {
			m.sizes[n] = x
		} else {
			m.drop(n)
		}
		m.sizing.Unlock()
	}
}

// leaving reports whether a folder is being unmounted, so nobody may look into it.
func (m *Manager) leaving(dir string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ended || m.gone[dir] > 0
}

func (m *Manager) measure(name string) (x Room, done bool) {
	x = Room{Began: time.Now().UTC().Truncate(time.Second), On: []Part{}}
	ps := m.Storage().Folders()
	for _, n := range slices.Sorted(maps.Keys(ps)) {
		dir := ps[n]
		p, seen, stop := Part{Name: n}, map[[2]uint64]bool{}, false
		i := 0
		err := filepath.WalkDir(filepath.Join(dir, name), func(path string, e fs.DirEntry, err error) error {
			if i++; i%64 == 1 || e != nil && e.IsDir() {
				m.sizing.Lock()
				stop = m.giveUp
				m.sizing.Unlock()
				if stop || m.leaving(dir) {
					stop = true
					return fs.SkipAll
				}
			}
			if err != nil {
				return nil // it's gone, or it can't be read. The rest still counts
			}
			f, err := e.Info()
			if err != nil {
				return nil
			}
			st, ok := f.Sys().(*syscall.Stat_t)
			if !ok {
				return nil
			}
			if st.Nlink > 1 && !e.IsDir() { // several names of one file
				k := [2]uint64{uint64(st.Dev), uint64(st.Ino)}
				if seen[k] {
					return nil
				}
				seen[k] = true
			}
			p.Bytes += int64(st.Blocks) * 512
			if !e.IsDir() {
				p.Files++
			}
			return nil
		})
		if stop {
			m.sizing.Lock()
			given := m.giveUp
			m.sizing.Unlock()
			if given {
				return x, false
			}
			x.Why = strings.TrimSpace(n + " was taken away meanwhile")
			continue
		}
		if err != nil && !os.IsNotExist(err) {
			x.Why = err.Error()
		}
		if p.Files > 0 || p.Bytes > 0 {
			x.On = append(x.On, p)
			x.Files += p.Files
			x.Bytes += p.Bytes
		}
	}
	x.Ended = time.Now().UTC().Truncate(time.Second)
	return x, true
}

// room is how much space new files of a share can use, with all the places it may go to. It
// only asks the kernel, so it wakes nothing.
func (m *Manager) room(s Share, st Storage, care interface{ Has(int) bool }) (free int64) {
	r, err := s.Place.rule()
	if err != nil {
		return 0
	}
	dirs := map[string]bool{}
	for _, w := range []string{s.Place.Primary, s.Place.Secondary} {
		n, is := pool(w)
		for _, p := range st.Pools {
			if is && p.Name == n {
				dirs[p.Dir] = true
			}
		}
		for _, d := range st.Disks {
			if w == "array" && care.Has(d.Slot) && r.Disks.Has(d.Slot) {
				dirs[d.Dir] = true
			}
		}
	}
	for d := range dirs {
		if _, f, err := m.Host.Free(d); err == nil {
			free += f
		}
	}
	return free
}
