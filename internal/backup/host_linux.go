package backup

import (
	"context"
	"syscall"

	"arrayinspect/internal/mover"
)

func weigh(ctx context.Context, dir string) (files, bytes int64, err error) {
	return mover.Weigh(ctx, dir)
}

func room(dir string) (free, size int64) {
	var s syscall.Statfs_t
	if syscall.Statfs(dir, &s) != nil {
		return 0, 0
	}
	return int64(s.Bavail) * int64(s.Bsize), int64(s.Blocks) * int64(s.Bsize)
}
