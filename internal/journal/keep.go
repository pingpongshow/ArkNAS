package journal

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"
)

func same(a, b fs.FileInfo) bool {
	x, ok1 := a.Sys().(*syscall.Stat_t)
	y, ok2 := b.Sys().(*syscall.Stat_t)
	return ok1 && ok2 && x.Dev == y.Dev
}

// nobody and users are who files in shares belong to.
const nobody, users = 99, 100

// write adds lines to the files of a day. Files are only open for this moment, so that
// storage can be stopped at any time. People can write to shares, so nothing here follows a
// link that they may have put in the way.
func write(mnt, share, name string, day time.Time, lines []string) (err error) {
	r, err := os.OpenRoot(mnt + "/" + share)
	if err != nil {
		return err
	}
	defer r.Close()
	at := ""
	for _, d := range []string{Folder, name} {
		at = path.Join(at, d)
		if err := r.Mkdir(at, 0o755); err == nil {
			own(r, at)
		} else if x, e := r.Lstat(at); e != nil || !x.IsDir() {
			return fmt.Errorf("%s in the share %s isn't a folder", at, share)
		}
	}
	file := path.Join(at, day.Format("2006-01-02")+".log")
	x, err := r.Lstat(file)
	if err == nil && !x.Mode().IsRegular() {
		return fmt.Errorf("%s in the share %s isn't a file", file, share)
	}
	fresh := err != nil
	f, err := r.OpenFile(file, os.O_WRONLY|os.O_APPEND|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		if e := f.Close(); err == nil {
			err = e
		}
	}()
	if fresh {
		f.Chown(nobody, users)
	}
	_, err = f.WriteString(strings.Join(lines, ""))
	return err
}

func own(r *os.Root, at string) {
	if d, err := r.Open(at); err == nil {
		d.Chown(nobody, users)
		d.Close()
	}
}

type file struct {
	path string
	size int64
	at   time.Time
}

// files are the ones that this service made, by device, the oldest first.
func files(r *os.Root) map[string][]file {
	out := map[string][]file{}
	f := r.FS()
	all, _ := fs.ReadDir(f, Folder)
	for _, d := range all {
		if !d.IsDir() {
			continue
		}
		in, _ := fs.ReadDir(f, path.Join(Folder, d.Name()))
		for _, x := range in {
			if _, err := time.Parse("2006-01-02.log", x.Name()); err != nil || !x.Type().IsRegular() {
				continue
			}
			if i, err := x.Info(); err == nil {
				out[d.Name()] = append(out[d.Name()], file{path.Join(Folder, d.Name(), x.Name()), i.Size(), i.ModTime()})
			}
		}
		slices.SortFunc(out[d.Name()], func(a, b file) int { return strings.Compare(a.path, b.path) })
	}
	return out
}

// tidy removes files that are too old, or that are more than a device may have. The file of
// today stays, because it can't be larger than that itself.
func tidy(mnt string, s Settings, now time.Time) error {
	r, err := os.OpenRoot(mnt + "/" + s.Share)
	if err != nil {
		return err
	}
	defer r.Close()
	first := now.AddDate(0, 0, 1-s.Days).Format("2006-01-02") + ".log"
	today := now.Format("2006-01-02") + ".log"
	for name, all := range files(r) {
		var sum int64
		for i := len(all) - 1; i >= 0; i-- {
			sum += all[i].size
			if b := path.Base(all[i].path); b != today && (b < first || sum > int64(s.MB)<<20) {
				if err := r.Remove(all[i].path); err != nil {
					return err
				}
			}
		}
		if len(all) > 0 {
			r.Remove(path.Join(Folder, name)) // only works if it's empty
		}
	}
	return nil
}
