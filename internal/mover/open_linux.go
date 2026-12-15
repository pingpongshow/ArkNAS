package mover

import (
	"os"
	"syscall"
)

// What the backup needs of this package, so that a file's copy is made with the same care.

// Stat is like lstat, and knows everything about a file.
func Stat(path string) (*syscall.Stat_t, error) { return stat(path) }

// Kind is what a file is, such as syscall.S_IFREG.
func Kind(s *syscall.Stat_t) uint32 { return typ(s) }

// Attributes gives a file the owner, rights, access lists and attributes of another one.
func Attributes(from, to string, s *syscall.Stat_t) error { return attributes(from, to, s) }

// Times gives a file these times, also if it's a link.
func Times(path string, s *syscall.Stat_t) error { return times(path, s, 0x100) }

// Flush writes everything of a filesystem to its drive.
func Flush(dir string) error { return flush(dir) }

// Again gives a file another name, also if it's a link.
func Again(from, to string) error { return link(from, to, 0) }

// Single makes what isn't a folder or a usual file: links, pipes and devices.
func Single(from, to string, s *syscall.Stat_t) error {
	return single(from, to, s, nil, func() bool { return false })
}

// Read opens a file without changing when it was read last, if that's allowed.
func Read(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|noAtime|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsPermission(err) {
		return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	}
	return f, err
}
