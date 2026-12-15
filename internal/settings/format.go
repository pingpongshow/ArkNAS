package settings

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// Versions of ArkNAS can be installed in either order, and the boot stick holds two of them. The
// settings therefore carry the number of their format, in FormatFile. It goes up only for a change
// that an older version would misread: a key or file that is renamed, moved or means something
// else. A new key or file doesn't count, because older versions ignore what they don't know.
// Such a key has to work when it is missing, since an older version that saves its file leaves it out.
//
// Each change of the format is a Step, both ways. A newer version converts older settings when it
// starts. While the other copy on the stick is older, the newer version saves the settings in the
// older format, so that the other copy can start with them at any time, and keeps its own in
// NewerFile beside them. When it starts again, it takes those, plus what the older version
// changed. An older version that finds settings it can't read starts without them, and nothing is
// written over them.

// FormatFile holds the number.
const FormatFile = "format.toml"

// NewerFile is the newer version's own copy of the settings, while they are kept for an older one.
const NewerFile = "newer-settings.tar.gz"

// Step is a change of the format. Up turns format n into n+1 within a folder, and Down back.
type Step struct {
	Up, Down func(dir string) error
}

// Steps are all changes, oldest first: Steps[0] turns format 1 into 2.
var Steps []Step

// Current is the format that this version reads and writes.
func Current() int { return len(Steps) + 1 }

// ErrNewer says that settings are from a newer version, which this one can't read.
var ErrNewer = errors.New("the settings are from a newer version of ArkNAS")

// FormatOf reads the number. Settings from before it was counted are format 1.
func FormatOf(dir string) (int, error) {
	b, err := os.ReadFile(filepath.Join(dir, FormatFile))
	if errors.Is(err, fs.ErrNotExist) {
		return 1, nil
	}
	if err != nil {
		return 0, err
	}
	var f struct {
		Format int `toml:"format"`
	}
	if _, err := toml.Decode(string(b), &f); err != nil || f.Format < 1 {
		return 0, fmt.Errorf("%s can't be read", FormatFile)
	}
	return f.Format, nil
}

func setFormat(dir string, n int) error {
	return os.WriteFile(filepath.Join(dir, FormatFile), fmt.Appendf(nil, "# The format of these settings. Older versions of ArkNAS read only those they know.\nformat = %d\n", n), 0o644)
}

// convert takes a folder from one format to another.
func convert(dir string, from, to int) error {
	if from < 1 || to < 1 || from > Current() || to > Current() {
		return fmt.Errorf("there is no way from format %d to %d", from, to)
	}
	for n := from; n < to; n++ {
		if err := Steps[n-1].Up(dir); err != nil {
			return fmt.Errorf("the settings can't be converted to format %d: %w", n+1, err)
		}
	}
	for n := from; n > to; n-- {
		if err := Steps[n-2].Down(dir); err != nil {
			return fmt.Errorf("the settings can't be converted to format %d: %w", n-1, err)
		}
	}
	return setFormat(dir, to)
}

// Open makes the settings in dir fit this version. It runs before any program reads them; work
// is a folder for what it needs meanwhile. If it fails, dir mustn't be used.
func Open(dir, work string) (string, error) {
	have, err := FormatOf(dir)
	if err != nil {
		return "", err
	}
	now := Current()
	side, err := os.ReadFile(filepath.Join(dir, NewerFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	sideFormat := 0
	if side != nil {
		if sideFormat, err = formatOfPacked(side, work); err != nil {
			sideFormat = 0 // it's only a copy; the settings themselves are fine
		}
	}
	switch {
	case have > now:
		return "", fmt.Errorf("%w (format %d; this version reads %d)", ErrNewer, have, now)
	case have == now:
		if side != nil && sideFormat <= now { // from a version that isn't newer, or damaged
			if err := os.Remove(filepath.Join(dir, NewerFile)); err != nil {
				return "", err
			}
		}
		// A newer version's copy stays, for when it runs again.
		return "", setFormat(dir, now)
	}
	if sideFormat == now {
		if err := merge(dir, side, have, work); err != nil {
			return "", err
		}
		return fmt.Sprintf("Settings of format %d were taken, with what the older version changed", now), nil
	}
	if err := os.RemoveAll(filepath.Join(dir, NewerFile)); err != nil {
		return "", err
	}
	if err := convert(dir, have, now); err != nil {
		return "", err
	}
	return fmt.Sprintf("Settings converted from format %d to %d", have, now), nil
}

// ForStick packs the settings for the boot stick. other is the format that the other copy on the
// stick reads. If that is older, the settings are packed in its format, with the present ones beside
// them in NewerFile.
func ForStick(dir string, other int, work string) ([]byte, error) {
	have, err := FormatOf(dir)
	if err != nil {
		return nil, err
	}
	if other = max(other, 1); other >= have {
		return Pack(dir)
	}
	all, err := Pack(dir)
	if err != nil {
		return nil, err
	}
	t, err := os.MkdirTemp(work, "older-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(t)
	if err := Unpack(all, t); err != nil {
		return nil, err
	}
	if err := convert(t, have, other); err != nil {
		return nil, err
	}
	var z bytes.Buffer
	w := gzip.NewWriter(&z)
	w.Write(all)
	if err := errors.Join(w.Close(), os.WriteFile(filepath.Join(t, NewerFile), z.Bytes(), 0o600)); err != nil {
		return nil, err
	}
	return Pack(t)
}

func unzip(b []byte) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(r, Size))
}

func formatOfPacked(side []byte, work string) (int, error) {
	t, err := unpackTemp(side, work)
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(t)
	return FormatOf(t)
}

func unpackTemp(side []byte, work string) (string, error) {
	b, err := unzip(side)
	if err != nil {
		return "", err
	}
	t, err := os.MkdirTemp(work, "settings-")
	if err == nil {
		if err = Unpack(b, t); err != nil {
			os.RemoveAll(t)
		}
	}
	return t, err
}

// merge takes the newer version's own copy, and in it every file that the older version changed.
// To see what it changed, both the copy and what the older version left are converted the same way.
func merge(dir string, side []byte, have int, work string) error {
	newer, err := unpackTemp(side, work)
	if err != nil {
		return err
	}
	defer os.RemoveAll(newer)
	base, err := unpackTemp(side, work) // what the older version got
	if err != nil {
		return err
	}
	defer os.RemoveAll(base)
	now := Current()
	if err := errors.Join(convert(base, now, have), convert(base, have, now)); err != nil {
		return err
	}
	left, err := Pack(dir) // what it left
	if err != nil {
		return err
	}
	got, err := os.MkdirTemp(work, "settings-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(got)
	if err := Unpack(left, got); err != nil {
		return err
	}
	if err := errors.Join(os.RemoveAll(filepath.Join(got, NewerFile)), convert(got, have, now)); err != nil {
		return err
	}
	a, err := files(base)
	if err != nil {
		return err
	}
	b, err := files(got)
	if err != nil {
		return err
	}
	for n := range b {
		a[n] = struct{}{}
	}
	for n := range a {
		if n == FormatFile || n == NewerFile {
			continue
		}
		x, errA := os.ReadFile(filepath.Join(base, n))
		y, errB := os.ReadFile(filepath.Join(got, n))
		if (errA == nil) == (errB == nil) && bytes.Equal(x, y) {
			continue // the older version didn't change it
		}
		to := filepath.Join(newer, n)
		if errB != nil {
			if err := os.Remove(to); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			continue
		}
		st, err := os.Stat(filepath.Join(got, n))
		if err != nil {
			return err
		}
		if err := errors.Join(os.MkdirAll(filepath.Dir(to), 0o700), os.WriteFile(to, y, st.Mode().Perm()), os.Chmod(to, st.Mode().Perm())); err != nil {
			return err
		}
	}
	if err := setFormat(newer, now); err != nil {
		return err
	}
	all, err := Pack(newer)
	if err != nil {
		return err
	}
	es, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range es { // the folder itself may be a mount point
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return Unpack(all, dir)
}

// files lists the plain files in a folder, by their names within it.
func files(dir string) (map[string]struct{}, error) {
	out := map[string]struct{}{}
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() {
			n, _ := filepath.Rel(dir, p)
			out[n] = struct{}{}
		}
		return err
	})
	return out, err
}
