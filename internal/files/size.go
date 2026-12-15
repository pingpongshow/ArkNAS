package files

import (
	"context"
	"errors"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Size is what some files and folders have together.
type Size struct {
	Files   int64  `json:"files"`
	Folders int64  `json:"folders"` // with the ones that were asked for
	Bytes   int64  `json:"bytes"`
	Part    bool   `json:"part,omitempty"` // it took too long, so there is even more
	On      []Part `json:"on"`             // on which disks and pools, for what is in shares
}

// Part is what one disk or pool has of it.
type Part struct {
	Name  string `json:"name"` // "disk1" or "cache"
	Files int64  `json:"files"`
	Bytes int64  `json:"bytes"`
}

var errLate = errors.New("it takes too long")

// branches are the disks and pools that have a part of something in the view of all shares.
func (m *Manager) branches(in string) []string {
	rest, ok := strings.CutPrefix(in, m.Shares+"/")
	if !ok {
		return nil
	}
	all, _ := os.ReadDir(m.Root)
	out := []string{}
	for _, e := range all {
		n := e.Name()
		if !e.IsDir() || many(n) || n == m.Shares || n == m.Shares+"0" || strings.HasPrefix(n, ".") || !m.mounted(n) {
			continue
		}
		if d, err := m.get(path.Dir(n+"/"+rest), unix.O_RDONLY|unix.O_DIRECTORY); err == nil {
			if _, err := lstat(d, path.Base(rest)); err == nil {
				out = append(out, n)
			}
			d.Close()
		}
	}
	return out
}

func (m *Manager) cleaned(all []string) ([]string, error) {
	if len(all) == 0 || len(all) > 10000 {
		return nil, errors.New("choose what it's about")
	}
	var in []string
	for _, p := range all {
		x, err := m.Clean(p)
		if err != nil {
			return nil, err
		}
		if many(x) {
			return nil, errors.New("choose what it's about")
		}
		in = append(in, x)
	}
	return in, nil
}

// Size counts what files and folders have, for at most some time.
func (m *Manager) Size(ctx context.Context, all []string, most time.Duration) (Size, error) {
	out := Size{On: []Part{}}
	in, err := m.cleaned(all)
	if err != nil {
		return out, err
	}
	ctx, done, err := m.begin(ctx, in...)
	if err != nil {
		return out, err
	}
	defer done()
	r := &run{m: m, ctx: ctx}
	end := time.Now().Add(most)
	var add func(d *os.File, name string, p *Part) error
	add = func(d *os.File, name string, p *Part) error {
		if err := r.over(); err != nil {
			return err
		}
		if time.Now().After(end) {
			return errLate
		}
		s, err := lstat(d, name)
		if err != nil {
			return nil
		}
		if s.kind() != "folder" {
			p.Files++
			if s.kind() == "file" {
				p.Bytes += s.Size
			}
			return nil
		}
		out.Folders++
		f, err := at(int(d.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY)
		if err != nil {
			return nil
		}
		defer f.Close()
		return each(f, func(n string) error { return add(f, n, p) })
	}
	one := func(x string, p *Part) error {
		d, err := r.parent(x)
		if err != nil {
			return err
		}
		defer d.Close()
		return add(d, path.Base(x), p)
	}
	parts := map[string]*Part{}
	sum := &Part{}
	for _, x := range in {
		on := m.branches(x)
		if len(on) == 0 {
			err = one(x, sum)
		}
		for i, b := range on {
			p := parts[b]
			if p == nil {
				p = &Part{Name: b}
				parts[b] = p
			}
			before := out.Folders
			if err = one(b+strings.TrimPrefix(x, m.Shares), p); err != nil {
				break
			}
			if i > 0 { // the same folder on another disk
				out.Folders = max(before, out.Folders-1)
			}
		}
		if err != nil {
			break
		}
	}
	if errors.Is(err, errLate) {
		out.Part, err = true, nil
	}
	for _, p := range parts {
		sum.Files, sum.Bytes = sum.Files+p.Files, sum.Bytes+p.Bytes
		out.On = append(out.On, *p)
	}
	slices.SortFunc(out.On, func(a, b Part) int { return strings.Compare(a.Name, b.Name) })
	out.Files, out.Bytes = sum.Files, sum.Bytes
	return out, err
}

// Twice is something that is there already where something is to go.
type Twice struct {
	Name       string    `json:"name"` // below the folder to which it goes
	Kind       string    `json:"kind"`
	Bytes      int64     `json:"bytes"`
	Time       time.Time `json:"time"`
	ThereKind  string    `json:"there_kind"`
	ThereBytes int64     `json:"there_bytes"`
	ThereTime  time.Time `json:"there_time"`
}

// Twices looks for such things. Folders that are there become one, so what is in them is looked
// at too. The number is of those that aren't in the list. “part” means that it took too long.
func (m *Manager) Twices(ctx context.Context, all []string, to string, most time.Duration) (list []Twice, more int, late bool, err error) {
	list = []Twice{}
	in, err := m.cleaned(all)
	if err != nil {
		return list, 0, false, err
	}
	into, err := m.Clean(to)
	if err != nil {
		return list, 0, false, err
	}
	ctx, done, err := m.begin(ctx, append(slices.Clone(in), into)...)
	if err != nil {
		return list, 0, false, err
	}
	defer done()
	r := &run{m: m, ctx: ctx}
	end := time.Now().Add(most)
	var look func(a, b *os.File, name, rel string) error
	look = func(a, b *os.File, name, rel string) error {
		if err := r.over(); err != nil {
			return err
		}
		if time.Now().After(end) {
			return errLate
		}
		y, err := lstat(b, name)
		if err != nil {
			return nil
		}
		x, err := lstat(a, name)
		if err != nil {
			return nil
		}
		if x.kind() != "folder" || y.kind() != "folder" {
			if len(list) >= 200 {
				more++
				return nil
			}
			list = append(list, Twice{rel, x.kind(), x.Size, x.Time.UTC(), y.kind(), y.Size, y.Time.UTC()})
			return nil
		}
		f, err := at(int(a.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY)
		if err != nil {
			return nil
		}
		defer f.Close()
		g, err := at(int(b.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY)
		if err != nil {
			return nil
		}
		defer g.Close()
		return each(f, func(n string) error { return look(f, g, n, rel+"/"+n) })
	}
	b, err := m.folder(into)
	if err != nil {
		return list, 0, false, err
	}
	defer b.Close()
	for _, x := range in {
		if path.Dir(x) == into {
			continue // a copy next to the original gets another name
		}
		a, err := r.parent(x)
		if err != nil {
			continue // the work itself says it
		}
		err = look(a, b, path.Base(x), path.Base(x))
		a.Close()
		if errors.Is(err, errLate) {
			return list, more, true, nil
		}
		if err != nil {
			return list, more, false, err
		}
	}
	return list, more, false, nil
}

// Detail is one thing, with everything that is known about it.
type Detail struct {
	Path  string   `json:"path"`
	Entry Entry    `json:"entry"`
	On    []string `json:"on"`               // the disks and pools that have a part of it, for what is in shares
	Share string   `json:"share"`            // the share that it's in
	Gone  bool     `json:"former,omitempty"` // it's in a snapshot, so it can't be changed
}

// Detail looks at one thing.
func (m *Manager) Detail(ctx context.Context, p string) (Detail, error) {
	in, err := m.Clean(p)
	if err != nil {
		return Detail{}, err
	}
	if many(in) {
		return Detail{}, errors.New("choose what it's about")
	}
	_, done, err := m.begin(ctx, in)
	if err != nil {
		return Detail{}, err
	}
	defer done()
	d, err := (&run{m: m, ctx: ctx}).parent(in)
	if err != nil {
		return Detail{}, err
	}
	defer d.Close()
	s, err := lstat(d, path.Base(in))
	if err != nil {
		return Detail{}, say(err)
	}
	v := Detail{Path: path.Join(m.Root, in), Entry: entry(d, path.Base(in), s, people("/etc/passwd"), people("/etc/group")), On: m.branches(in), Share: m.share(in), Gone: former(in)}
	if v.On == nil {
		v.On = []string{}
	}
	return v, nil
}

// former says whether something is in a snapshot.
func former(in string) bool {
	in += "/"
	for _, f := range snapFolders {
		if i := strings.Index(in, "/"+f+"/"); i >= 0 && len(in) > i+len(f)+2 {
			return true
		}
	}
	return false
}

// Where snapshots are: of ZFS, and where people usually keep those of Btrfs.
var snapFolders = []string{".zfs/snapshot", ".snapshots", ".btrbk_snapshots"}

// Version is how something was when a snapshot was made.
type Version struct {
	Snapshot string    `json:"snapshot"` // its name
	At       string    `json:"at"`       // the folder of which it is one, such as "/mnt/vault/Films"
	Path     string    `json:"path"`     // of the former state
	Kind     string    `json:"kind"`
	Bytes    int64     `json:"bytes"`
	Time     time.Time `json:"time"`            // when it had been changed last
	Made     time.Time `json:"made,omitzero"`   // the snapshot, if that is known
	Same     bool      `json:"same,omitempty"`  // it's a file like the one that is there now
	Btrfs    bool      `json:"btrfs,omitempty"` // or else of ZFS
}

// Versions looks for something in all snapshots.
func (m *Manager) Versions(ctx context.Context, p string) ([]Version, error) {
	in, err := m.Clean(p)
	if err != nil {
		return nil, err
	}
	out := []Version{}
	if place, rest := parts(in); len(rest) == 0 && (len(place) == 0 || in == m.Shares) || former(in) {
		return out, nil
	}
	_, done, err := m.begin(ctx, in)
	if err != nil {
		return nil, err
	}
	defer done()
	look := []string{in}
	if strings.HasPrefix(in, m.Shares+"/") {
		look = look[:0]
		for _, b := range m.branches(in) {
			look = append(look, b+strings.TrimPrefix(in, m.Shares))
		}
	}
	for _, x := range look {
		now := stat{}
		if d, err := m.get(path.Dir(x), unix.O_RDONLY|unix.O_DIRECTORY); err == nil {
			now, _ = lstat(d, path.Base(x))
			d.Close()
		}
		place, _ := parts(x)
		top := path.Join(place...)
		// The closest folder with snapshots is the one: those of the folders around it don't
		// have what is in a dataset of its own.
		for _, kind := range snapFolders {
			for at := x; ; at = path.Dir(at) {
				d, err := m.get(at+"/"+kind, unix.O_RDONLY|unix.O_DIRECTORY)
				if err != nil {
					if at == top || at == "." {
						break
					}
					continue
				}
				names, _ := d.Readdirnames(-1)
				d.Close()
				rel := strings.TrimPrefix(strings.TrimPrefix(x, at), "/")
				for _, n := range names {
					if ctx.Err() != nil {
						return nil, context.Cause(ctx)
					}
					for _, way := range ways(at+"/"+kind, n, rel, kind != snapFolders[0]) {
						d, err := m.get(path.Dir(way), unix.O_RDONLY|unix.O_DIRECTORY)
						if err != nil {
							continue
						}
						s, err := lstat(d, path.Base(way))
						d.Close()
						if err != nil {
							continue
						}
						out = append(out, Version{Snapshot: n, At: path.Join(m.Root, at), Path: path.Join(m.Root, way), Kind: s.kind(), Bytes: s.Size, Time: s.Time.UTC(), Same: s.kind() == "file" && s.Size == now.Size && s.Time.Equal(now.Time), Btrfs: kind != snapFolders[0]})
						break
					}
				}
				break
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Version) int {
		if c := b.Time.Compare(a.Time); c != 0 {
			return c
		}
		return strings.Compare(b.Snapshot, a.Snapshot)
	})
	return out, nil
}

// ways are the places where something can be in a snapshot. Programs for Btrfs name them in
// different ways: of a whole pool, or of one share.
func ways(in, name, rel string, btrfs bool) []string {
	out := []string{path.Join(in, name, rel)}
	if !btrfs {
		return out
	}
	out = append(out, path.Join(in, name, "snapshot", rel))
	share, below, _ := strings.Cut(rel, "/")
	if rest, ok := strings.CutPrefix(name, share); ok && share != "" && rest != "" && strings.ContainsAny(rest[:1], ".-_@") {
		out = append(out, path.Join(in, name, below))
	}
	return out
}

// Free is the room in a folder, or 0 if that isn't known.
func (m *Manager) Free(ctx context.Context, p string) uint64 {
	in, err := m.Clean(p)
	if err != nil || many(in) {
		return 0
	}
	_, done, err := m.begin(ctx, in)
	if err != nil {
		return 0
	}
	defer done()
	d, err := m.folder(in)
	if err != nil {
		return 0
	}
	defer d.Close()
	var f unix.Statfs_t
	if unix.Fstatfs(int(d.Fd()), &f) != nil {
		return 0
	}
	return uint64(f.Bavail) * uint64(f.Bsize)
}
