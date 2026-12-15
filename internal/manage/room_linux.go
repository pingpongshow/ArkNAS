package manage

import "syscall"

// fullness is how much of a filesystem is used, in percent.
func fullness(dir string) int {
	var f syscall.Statfs_t
	if syscall.Statfs(dir, &f) != nil || f.Blocks == 0 {
		return 0
	}
	return int((f.Blocks - f.Bavail) * 100 / f.Blocks)
}
