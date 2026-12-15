package extra

import (
	"os"
	"path/filepath"

	"arrayinspect/internal/bundle"
)

// Tools is the host for a package with programs only, such as those for Intel's graphics. It
// fits to every kernel. It lies on the storage, so it's there as soon as that is open.
type Tools struct{ Linux }

func (*Tools) Kernel() string { return "any" }

func (*Tools) Cards() []string { return nil }

func (t *Tools) Open(p bundle.Package, file string) error {
	top := filepath.Join(t.Run, p.Name)
	if err := os.MkdirAll(top, 0o755); err != nil {
		return err
	}
	return run("mount", "-t", "squashfs", "-o", "loop,ro,nodev,nosuid", file, top)
}

func (t *Tools) Close(p bundle.Package) error {
	if err := run("umount", filepath.Join(t.Run, p.Name)); err != nil {
		return err
	}
	return os.Remove(filepath.Join(t.Run, p.Name+".squashfs"))
}
