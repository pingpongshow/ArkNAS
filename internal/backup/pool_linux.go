package backup

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// objects says about how many files a snapshot has, folders included. It's 0 if nobody can
// know, because it's locked or a volume.
func (w *work) objects(ctx context.Context, u copied, snap string) int64 {
	if u.volume || u.locked {
		return 0
	}
	root := filepath.Join(w.m.Temp, fmt.Sprintf("view-%d-%d", os.Getpid(), views.Add(1)))
	dir := filepath.Join(root, "count")
	if os.MkdirAll(dir, 0o700) != nil {
		return 0
	}
	defer clearDirs(root)
	if exec.CommandContext(ctx, "mount", "-t", "zfs", "-o", "ro", u.name+"@"+snap, dir).Run() != nil {
		return 0
	}
	defer away(dir)
	var s syscall.Statfs_t
	if syscall.Statfs(dir, &s) != nil {
		return 0
	}
	return int64(s.Files - s.Ffree)
}
