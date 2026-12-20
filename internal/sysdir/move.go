package sysdir

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

var part = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _.-]{0,59}$`)

// Check says whether dir can be the folder: /mnt/<pool>/<name>, with one of pools, and a name
// of one or more parts. A share is a folder at the top of a pool too, so the folder is one of
// them, kept from the network as the share system is.
func Check(dir string, pools []string) error {
	rest, ok := strings.CutPrefix(dir, "/mnt/")
	if !ok || filepath.Clean(dir) != dir {
		return fmt.Errorf("%q isn't a folder on a pool", dir)
	}
	pool, name, _ := strings.Cut(rest, "/")
	if !slices.Contains(pools, pool) {
		return fmt.Errorf("%s isn't an open pool", pool)
	}
	if name == "" {
		return errors.New("give the folder a name")
	}
	for _, p := range strings.Split(name, "/") {
		if !part.MatchString(p) {
			return fmt.Errorf("%q can't be the name of a folder: use letters, digits, space, _ . and -", p)
		}
	}
	return nil
}

// Move takes what is in from to to, except what is named in leave and the README, which the
// new folder has of its own. On the same pool each is renamed; else it's copied and the old
// one deleted. Nothing is written over: if to has one by the same name, that is an error.
// It returns what was moved.
func Move(from, to string, leave []string) (moved []string, err error) {
	return move(from, to, func(n string) bool { return n != Readme && !slices.Contains(leave, n) })
}

// Back moves only those named, such as what Move moved before it failed.
func Back(from, to string, names []string) error {
	_, err := move(from, to, func(n string) bool { return slices.Contains(names, n) })
	return err
}

// Gather moves what to doesn't have yet, one by one, and leaves the rest in from. It makes to
// if it's missing.
func Gather(from, to string) (moved []string, err error) {
	if err := os.MkdirAll(to, 0o755); err != nil {
		return nil, err
	}
	return move(from, to, func(n string) bool { _, err := os.Lstat(filepath.Join(to, n)); return err != nil })
}

func move(from, to string, take func(name string) bool) (moved []string, err error) {
	es, err := os.ReadDir(from)
	if err != nil {
		return nil, err
	}
	for _, e := range es {
		n := e.Name()
		if !take(n) {
			continue
		}
		src, dst := filepath.Join(from, n), filepath.Join(to, n)
		if _, err := os.Lstat(dst); err == nil {
			return moved, fmt.Errorf("%s is there already", dst)
		}
		if err := os.Rename(src, dst); err != nil {
			if !errors.Is(err, syscall.EXDEV) {
				return moved, err
			}
			if err := copyAll(src, dst); err != nil {
				os.RemoveAll(dst)
				return moved, fmt.Errorf("%s: %w", n, err)
			}
			if err := os.RemoveAll(src); err != nil {
				return moved, err
			}
		}
		moved = append(moved, n)
	}
	return moved, nil
}

// copyAll copies a file, link or folder with its owner, mode and time. Each file is synced
// before the old one goes.
func copyAll(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(dst, rel)
		st, err := os.Lstat(p)
		if err != nil {
			return err
		}
		switch {
		case st.IsDir():
			if err := os.Mkdir(to, st.Mode().Perm()); err != nil {
				return err
			}
		case st.Mode()&fs.ModeSymlink != 0:
			l, err := os.Readlink(p)
			if err != nil {
				return err
			}
			if err := os.Symlink(l, to); err != nil {
				return err
			}
		case st.Mode().IsRegular():
			if err := copyFile(p, to, st.Mode().Perm()); err != nil {
				return err
			}
		default:
			return nil // sockets and such aren't kept
		}
		if x, ok := st.Sys().(*syscall.Stat_t); ok {
			os.Lchown(to, int(x.Uid), int(x.Gid))
		}
		if st.Mode()&fs.ModeSymlink == 0 {
			os.Chmod(to, st.Mode().Perm())
			os.Chtimes(to, st.ModTime(), st.ModTime())
		}
		return nil
	})
}

func copyFile(from, to string, mode fs.FileMode) error {
	r, err := os.Open(from)
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	return errors.Join(err, w.Sync(), w.Close())
}
