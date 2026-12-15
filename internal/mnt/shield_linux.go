package mnt

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

// name is how the shield shows up in the list of what is mounted.
const name = "arknas-mnt"

// usual is the second entrance of the daemon.
const usual = "/run/arknas/private/mnt"

var (
	mu    sync.Mutex
	twins = map[string]string{} // the writable entrance to each shielded folder
)

// Shield makes the folder in which disks and pools are mounted impossible to write for
// everyone. A program, such as a container, that expects a pool there while it isn't
// open gets an error, instead of filling the computer's memory with files that nobody
// finds again. What is mounted there can be used as usual. Make and Drop still work,
// through a second entrance below run. It may be called again after a restart.
func Shield(dir, run string) error {
	t := Table()
	private := filepath.Join(run, "private")
	twin := filepath.Join(private, "mnt")
	if t[dir] != name {
		for at := range t {
			if strings.HasPrefix(at, dir+"/") {
				return fmt.Errorf("%s can't be protected, because something is mounted at %s already", dir, at)
			}
		}
		if err := errors.Join(os.MkdirAll(dir, 0o755), os.MkdirAll(private, 0o700)); err != nil {
			return err
		}
		if t[twin] != name {
			if err := os.MkdirAll(twin, 0o755); err != nil {
				return err
			}
			if err := syscall.Mount(name, twin, "tmpfs", syscall.MS_NOSUID|syscall.MS_NODEV, "mode=755,size=1m,nr_inodes=4k"); err != nil {
				return err
			}
		}
		// Private, or whatever is mounted at one place would appear at the other as well.
		if err := syscall.Mount("", twin, "", syscall.MS_PRIVATE, ""); err != nil {
			return err
		}
		if err := syscall.Mount(twin, dir, "", syscall.MS_BIND, ""); err != nil {
			return err
		}
	} else if t[twin] != name {
		return fmt.Errorf("the entrance to %s is gone", dir)
	}
	// Containers that were started earlier see a pool that is opened later.
	if err := syscall.Mount("", dir, "", syscall.MS_SHARED, ""); err != nil {
		return err
	}
	if err := syscall.Mount("", dir, "", syscall.MS_REMOUNT|syscall.MS_BIND|syscall.MS_RDONLY|syscall.MS_NOSUID|syscall.MS_NODEV, ""); err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	twins[dir] = twin
	return nil
}

// entrance is where a folder can be made or removed.
func entrance(dir string) string {
	mu.Lock()
	defer mu.Unlock()
	for d, twin := range twins {
		if filepath.Dir(dir) == d {
			return filepath.Join(twin, filepath.Base(dir))
		}
	}
	// Another program than the daemon, such as a test.
	if tab := Table(); tab[filepath.Dir(dir)] == name && tab[usual] == name {
		return filepath.Join(usual, filepath.Base(dir))
	}
	return dir
}

// Make makes a folder in which something is going to be mounted.
func Make(dir string) error { return os.Mkdir(entrance(dir), 0o755) }

// Drop removes it again, if it's empty and nothing is mounted there. An empty folder
// might be mistaken for the disk.
func Drop(dir string) error { return syscall.Rmdir(entrance(dir)) }
