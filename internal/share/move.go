package share

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"arrayinspect/internal/mover"
	"arrayinspect/internal/placement"
)

// ErrFull means that the place where a file should go has no room for it.
var ErrFull = errors.New("there is no room for it")

// Places are the pools and disks that have shares.
func (st Storage) Places() (out []mover.Place) {
	for _, p := range st.Pools {
		out = append(out, mover.Place{Name: p.Name, Dir: p.Dir})
	}
	for _, d := range st.Disks {
		out = append(out, mover.Place{Name: fmt.Sprintf("disk%d", d.Slot), Dir: d.Dir})
	}
	return out
}

// tier lists the pool, or the disks of the array.
func (st Storage) tier(where string) (out []mover.Place) {
	n, is := pool(where)
	for _, p := range (Storage{Pools: st.Pools}).Places() {
		if is && p.Name == n {
			out = append(out, p)
		}
	}
	if where == "array" {
		out = (Storage{Disks: st.Disks}).Places()
	}
	return out
}

// Routes says where files have to be moved. Without names it's every share that has a
// direction.
func (m *Manager) Routes(only []string) (out []mover.Route, not []mover.Stayed) {
	st := m.Storage()
	m.mu.Lock()
	shares, care := maps.Clone(m.shares), m.care
	m.mu.Unlock()
	names := slices.Sorted(maps.Keys(shares))
	if len(only) > 0 {
		names = only
	}
	for _, n := range names {
		s, ok := shares[n]
		no := func(why string) { not = append(not, mover.Stayed{Path: n, Why: why}) }
		if !ok || s.Place.Mover == "off" {
			if len(only) > 0 {
				no("the mover is off for this share")
			}
			continue
		}
		if n == System { // the server's own files, such as Docker's, stay where the system folder is
			if len(only) > 0 {
				no("the server keeps its own files there, and moves them itself")
			}
			continue
		}
		if why := lacks(s, st); why != "" {
			no(why)
			continue
		}
		from, to := s.Place.Primary, s.Place.Secondary
		if s.Place.Mover == "to-primary" {
			from, to = to, from
		}
		rule, err := s.Place.rule()
		if err != nil {
			no(err.Error())
			continue
		}
		r := mover.Route{Share: n, From: st.tier(from), Into: st.tier(to), Others: st.Places()}
		if to == "array" {
			r.To = func(path string, size int64) (mover.Place, error) { return m.onArray(st, care, rule, path, size) }
		} else {
			into := r.Into[0]
			i := slices.IndexFunc(st.Pools, func(p Pool) bool { return p.Dir == into.Dir })
			least := max(st.Pools[i].MinFree, rule.MinFree)
			r.To = func(_ string, size int64) (mover.Place, error) {
				if _, free, err := m.Host.Free(into.Dir); err != nil {
					return into, err
				} else if free-size < least {
					return into, ErrFull
				}
				return into, nil
			}
		}
		out = append(out, r)
	}
	return out, not
}

// spare is left on a disk, because a filesystem without any room works badly.
const spare = 100e6

// onArray picks a disk by the same rules as for new files. But here the file's size is
// known, so a disk that it doesn't fit on isn't chosen.
func (m *Manager) onArray(st Storage, care placement.DiskSet, rule placement.Share, path string, size int64) (mover.Place, error) {
	a := placement.Array{Global: care}
	dirs := map[int]string{}
	parents := map[string]bool{}
	for p := filepath.Dir(path); p != "."; p = filepath.Dir(p) {
		parents[p] = true
	}
	for _, d := range st.Disks {
		total, free, err := m.Host.Free(d.Dir)
		if err != nil {
			return mover.Place{}, err
		}
		x := placement.Disk{Slot: d.Slot, Size: total, Free: free, Folders: map[string]bool{}}
		for _, p := range slices.Sorted(maps.Keys(parents)) { // the upper ones first
			if i, err := os.Lstat(filepath.Join(d.Dir, p)); err != nil || !i.IsDir() {
				break
			}
			x.Folders[p] = true
		}
		a.Disks = append(a.Disks, x)
		dirs[d.Slot] = d.Dir
	}
	rule.First, rule.Then = "", placement.Nowhere
	// The folder exists at least where the file comes from.
	source := []placement.Pool{{Name: placement.Nowhere, Folders: parents}}
	for {
		c, err := placement.Place(a, source, rule, path)
		if err != nil {
			return mover.Place{}, errors.New(strings.TrimPrefix(err.Error(), "no space: "))
		}
		i := slices.IndexFunc(a.Disks, func(d placement.Disk) bool { return d.Slot == c.Slot })
		if a.Disks[i].Free-size >= min(spare, a.Disks[i].Size/50) || size == 0 {
			return mover.Place{Name: fmt.Sprintf("disk%d", c.Slot), Dir: dirs[c.Slot]}, nil
		}
		a.Disks[i].Free = 0
	}
}
