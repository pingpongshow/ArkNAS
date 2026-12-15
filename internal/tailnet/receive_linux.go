//go:build linux && go1.25

package tailnet

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"arrayinspect/internal/mnt"
)

// incoming is a folder next to the files that came. What is on its way is in there.
const incoming = ".tailscale"

// Receive gives Tailscale a place for files on the share, and puts those that are complete
// into the folder. By itself, it would fill the server's memory. Without a folder, or while
// storage is closed, its place leads nowhere, so whoever sends something is told.
func (l *Linux) Receive(folder string) error {
	to, why := filepath.Join(l.Run, "nowhere", "closed"), ""
	var in *os.Root // nothing outside of the folder can be meant, whatever links are in it
	if folder != "" {
		why = l.Ready(folder)
		if x, ok := strings.CutPrefix(filepath.Clean(folder), "/mnt/user/"); ok && why == "" {
			share, _, _ := strings.Cut(x, "/")
			if _, err := os.Stat(filepath.Join("/mnt/user", share)); os.IsNotExist(err) {
				why = "there is no share called " + share + ". Make it first, or choose another folder"
			}
		}
		if why == "" {
			f, err := mnt.MakeFolder("/mnt", folder)
			if err != nil {
				return err
			}
			defer f.Close()
			if in, err = os.OpenRoot(fmt.Sprintf("/proc/self/fd/%d", f.Fd())); err != nil {
				return err
			}
			defer in.Close()
			if err := in.Mkdir(incoming, 0o700); err != nil && !os.IsExist(err) {
				return err
			}
			if st, err := in.Lstat(incoming); err != nil || !st.IsDir() {
				return errors.New(filepath.Join(folder, incoming) + " is no folder")
			}
			if err := errors.Join(in.Chown(incoming, 0, 0), in.Chmod(incoming, 0o700)); err != nil {
				return err
			}
			to = filepath.Join(folder, incoming)
		}
	}
	fs, _ := filepath.Glob(filepath.Join(l.Run, "files", "*"))
	for _, f := range fs {
		if at, _ := os.Readlink(f); at == to {
			continue
		}
		if err := os.RemoveAll(f); err != nil { // a link, or a folder in memory
			return err
		}
		if err := os.Symlink(to, f); err != nil {
			return err
		}
	}
	if why != "" {
		return errors.New(why)
	}
	if in == nil {
		return nil
	}
	return collect(in)
}

// collect takes what is complete, and never replaces a file that is there.
func collect(in *os.Root) error {
	d, err := in.Open(incoming)
	if err != nil {
		return err
	}
	es, err := d.ReadDir(-1)
	d.Close()
	for _, e := range es {
		n := e.Name()
		if !e.Type().IsRegular() || strings.HasSuffix(n, ".partial") || strings.HasSuffix(n, ".deleted") {
			continue
		}
		from := filepath.Join(incoming, n)
		if err := errors.Join(in.Chown(from, 99, 100), in.Chmod(from, 0o666)); err != nil {
			return err
		}
		ext := filepath.Ext(n)
		for i, to := 1, n; ; i++ {
			if _, err := in.Lstat(to); os.IsNotExist(err) {
				if err := in.Rename(from, to); err != nil {
					return err
				}
				break
			} else if err != nil || i > 10000 {
				return fmt.Errorf("%s can't be put into the folder", n)
			}
			to = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(n, ext), i, ext)
		}
	}
	return err
}
