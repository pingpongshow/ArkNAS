package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Other settings, such as those of a backup, can't take the place of the present ones while
// programs use and save them. They are put next to them, and at the next start Swap
// exchanges them before any program runs. A power cut at any moment leaves the one or the
// other, because everything in the folder is saved at once.
const (
	staged = "restore.tar"
	order  = "restore.json"
)

// Fresh in staged settings says that the older copy on the stick has to go too, because the
// owner has erased everything.
const Fresh = "fresh-start"

type swap struct {
	Keep []string `json:"keep"` // files and folders that stay as they are at that moment
}

// Stage leaves data, made by Pack, for Swap.
func Stage(dir string, data []byte, keep []string) error {
	os.Remove(filepath.Join(dir, order))
	b, err := json.Marshal(swap{keep})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, staged), data, 0o600); err != nil {
		return errors.Join(err, Unstage(dir))
	}
	if err := os.WriteFile(filepath.Join(dir, order), b, 0o600); err != nil { // it counts only from here on
		return errors.Join(err, Unstage(dir))
	}
	return nil
}

// Unstage takes that back.
func Unstage(dir string) error {
	var err error
	for _, n := range []string{order, staged} {
		if e := os.Remove(filepath.Join(dir, n)); !errors.Is(e, fs.ErrNotExist) {
			err = errors.Join(err, e)
		}
	}
	return err
}

// Swap puts staged settings in place. If they can't be used, nothing changes.
func Swap(dir string) (bool, error) {
	b, err := os.ReadFile(filepath.Join(dir, order))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	var o swap
	if err == nil {
		err = json.Unmarshal(b, &o)
	}
	var data []byte
	if err == nil {
		data, err = os.ReadFile(filepath.Join(dir, staged))
	}
	next := strings.TrimSuffix(dir, "/") + ".next"
	if err == nil {
		err = errors.Join(os.RemoveAll(next), os.MkdirAll(next, 0o755))
	}
	if err == nil {
		err = Unpack(data, next)
	}
	if err == nil { // from a newer version, unless it left a copy for this one
		var n int
		if n, err = FormatOf(next); err == nil && n > Current() {
			err = fmt.Errorf("%w (format %d; this version reads %d)", ErrNewer, n, Current())
		}
	}
	if err != nil {
		return false, errors.Join(err, os.RemoveAll(next), Unstage(dir))
	}
	for _, n := range o.Keep {
		if !filepath.IsLocal(n) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(next, n)); err != nil {
			return false, err
		}
		if err := os.Rename(filepath.Join(dir, n), filepath.Join(next, n)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	es, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	for _, e := range es { // the folder itself may be a mount point
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return false, err
		}
	}
	if es, err = os.ReadDir(next); err != nil {
		return false, err
	}
	for _, e := range es {
		if err := os.Rename(filepath.Join(next, e.Name()), filepath.Join(dir, e.Name())); err != nil {
			return false, err
		}
	}
	return true, os.Remove(next)
}
