package extra

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"

	"arrayinspect/internal/bundle"
	"arrayinspect/internal/stick"
)

// Tailscale is the name of its package.
const Tailscale = "tailscale"

// Stick is the host for a package that has to work while storage is closed, also when nothing
// else does. It's kept on the boot stick, and in memory while the server runs.
type Stick struct {
	Run    string       // "/run/arknas/extra"
	Lock   string       // "/run/arknas/settings.lock"
	Before func() error // ends the programs of the package

	mu   sync.Mutex
	read bool
}

// Kernel is the same for all of them, because such a package has no drivers.
func (*Stick) Kernel() string { return "any" }

func (*Stick) Cards() []string { return nil }

// Place is in memory. What is on the stick is put there once.
func (s *Stick) Place() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := filepath.Join(s.Run, "packages")
	if err := os.MkdirAll(d, 0o700); err != nil || s.read {
		return d, err
	}
	to := filepath.Join(d, Tailscale+"-any.pkg")
	if exists(to) { // this program was started anew
		s.read = true
		return d, nil
	}
	var f *os.File
	err := stick.WithPackage(s.Lock, false, func(p stick.Place) error {
		return stick.GetPackage(p, func() (_ io.Writer, err error) {
			if f != nil {
				f.Close()
			}
			f, err = os.OpenFile(to+".stick", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
			return f, err
		})
	})
	if f != nil {
		err = errors.Join(err, f.Close())
		defer os.Remove(to + ".stick")
	}
	if err != nil && !errors.Is(err, stick.ErrNoPackage) && !errors.Is(err, stick.ErrNoRoom) {
		return "", err
	}
	s.read = true
	if err != nil {
		return d, nil
	}
	return d, os.Rename(to+".stick", to)
}

// Save keeps a package for the next start.
func (s *Stick) Save(file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	return stick.WithPackage(s.Lock, true, func(p stick.Place) error { return stick.PutPackage(p, f, st.Size()) })
}

// Clear forgets it.
func (s *Stick) Clear() error {
	err := stick.WithPackage(s.Lock, true, stick.WipePackage)
	if errors.Is(err, stick.ErrNoRoom) {
		return nil
	}
	return err
}

func (s *Stick) Open(p bundle.Package, file string) error {
	top := filepath.Join(s.Run, p.Name)
	if err := os.MkdirAll(top, 0o755); err != nil {
		return err
	}
	return run("mount", "-t", "squashfs", "-o", "loop,ro,nodev,nosuid", file, top)
}

func (s *Stick) Close(p bundle.Package) error {
	if s.Before != nil {
		if err := s.Before(); err != nil {
			return err
		}
	}
	if err := run("umount", filepath.Join(s.Run, p.Name)); err != nil {
		return err
	}
	return os.Remove(filepath.Join(s.Run, p.Name+".squashfs"))
}
