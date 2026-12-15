package placement

import (
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
)

type file struct {
	slot int
	size int64
}

// FS is a tiny in-memory array for replaying operations. Folders take no space.
type FS struct {
	array  Array
	shares map[string]Share
	files  map[string]file
}

// NewFS copies the array, so the caller's disks aren't changed.
func NewFS(a Array, shares map[string]Share) *FS {
	return &FS{copyArray(a), maps.Clone(shares), map[string]file{}}
}

func copyArray(a Array) Array {
	a.Disks = slices.Clone(a.Disks)
	for i, d := range a.Disks {
		a.Disks[i].Folders = map[string]bool{}
		maps.Copy(a.Disks[i].Folders, d.Folders)
	}
	return a
}

// Array returns a copy of the current state.
func (f *FS) Array() Array { return copyArray(f.array) }

// Where lists the slots holding a path: one for a file, any number for a folder.
func (f *FS) Where(path string) []int {
	if x, ok := f.files[path]; ok {
		return []int{x.slot}
	}
	var out []int
	for _, d := range f.array.Disks {
		if d.Folders[path] {
			out = append(out, d.Slot)
		}
	}
	slices.Sort(out)
	return out
}

func (f *FS) disk(slot int) *Disk {
	for i := range f.array.Disks {
		if f.array.Disks[i].Slot == slot {
			return &f.array.Disks[i]
		}
	}
	return nil
}

// place picks a disk for a new path and creates the missing parents there.
func (f *FS) place(path string, bytes int64) (Choice, error) {
	name, _, _ := strings.Cut(path, "/")
	s, ok := f.shares[name]
	if !ok {
		return Choice{}, fmt.Errorf("%w: no share called %q", ErrInvalid, name)
	}
	if len(f.Where(path)) > 0 {
		return Choice{}, fs.ErrExist
	}
	c, err := Choose(f.array, s, path)
	if err != nil {
		return Choice{}, err
	}
	d := f.disk(c.Slot)
	if bytes > d.Free {
		return c, &NoSpaceError{FileTooBig}
	}
	d.Free -= bytes
	for p := parentOf(path); p != ""; p = parentOf(p) {
		d.Folders[p] = true
	}
	return c, nil
}

// Mkdir creates one folder. Its parent must exist, as on a real server.
func (f *FS) Mkdir(path string) (Choice, error) {
	c, err := f.place(path, 0)
	if err == nil {
		f.disk(c.Slot).Folders[path] = true
	}
	return c, err
}

// MkdirAll creates a folder and any missing parents, one at a time.
func (f *FS) MkdirAll(path string) error {
	for i := 0; i <= len(path); i++ {
		if i < len(path) && path[i] != '/' {
			continue
		}
		p := path[:i]
		if _, isFile := f.files[p]; !isFile && len(f.Where(p)) > 0 {
			continue
		}
		if _, err := f.Mkdir(p); err != nil {
			return err
		}
	}
	return nil
}

// Create adds a file. If it doesn't fit on the chosen disk it fails, as Unraid
// does, and the Choice still says which disk that was. Nothing is left behind,
// where a real server might leave part of the file.
func (f *FS) Create(path string, bytes int64) (Choice, error) {
	if strings.IndexByte(path, '/') < 0 || bytes < 0 {
		return Choice{}, fmt.Errorf("%w: file %q of %d bytes", ErrInvalid, path, bytes)
	}
	c, err := f.place(path, bytes)
	if err == nil {
		f.files[path] = file{c.Slot, bytes}
	}
	return c, err
}

// Resize changes an existing file, which always stays on its disk.
func (f *FS) Resize(path string, bytes int64) error {
	x, ok := f.files[path]
	if !ok {
		return fs.ErrNotExist
	}
	if bytes < 0 {
		return fmt.Errorf("%w: size %d", ErrInvalid, bytes)
	}
	d := f.disk(x.slot)
	if bytes-x.size > d.Free {
		return &NoSpaceError{FileTooBig}
	}
	d.Free -= bytes - x.size
	f.files[path] = file{x.slot, bytes}
	return nil
}

// Remove deletes a file, or a folder that is empty on every disk.
func (f *FS) Remove(path string) error {
	if x, ok := f.files[path]; ok {
		f.disk(x.slot).Free += x.size
		delete(f.files, path)
		return nil
	}
	if len(f.Where(path)) == 0 {
		return fs.ErrNotExist
	}
	inside := func(p string) bool { return strings.HasPrefix(p, path+"/") }
	for p := range f.files {
		if inside(p) {
			return fmt.Errorf("%w: %q isn't empty", ErrInvalid, path)
		}
	}
	for _, d := range f.array.Disks {
		for p := range d.Folders {
			if inside(p) {
				return fmt.Errorf("%w: %q isn't empty", ErrInvalid, path)
			}
		}
	}
	for _, d := range f.array.Disks {
		delete(d.Folders, path)
	}
	return nil
}

// Use takes space on one disk, as files outside these shares would. A negative
// number gives it back.
func (f *FS) Use(slot int, bytes int64) error {
	d := f.disk(slot)
	var held int64
	for _, x := range f.files {
		if x.slot == slot {
			held += x.size
		}
	}
	if d == nil || bytes > d.Free || d.Free-bytes > d.Size-held {
		return fmt.Errorf("%w: using %d bytes on disk%d", ErrInvalid, bytes, slot)
	}
	d.Free -= bytes
	return nil
}
