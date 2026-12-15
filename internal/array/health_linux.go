package array

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/guard"
	"arrayinspect/internal/health"
)

// HealthOf makes the monitor for this computer's drives. Its notes are kept beside the
// array's, and the result goes into y.Drives.
func (y *System) HealthOf(s health.Sender, set health.Settings) *health.Monitor {
	m := health.New(&health.Linux{File: filepath.Join(y.Config, "array", "health.json"), Persist: func() error { return y.Persist() }}, s, set)
	m.NoTests = guard.Left()
	return m
}

func (y *System) Health() *health.Monitor { return y.Drives }

func (y *System) DriveOf(device string) string {
	d, err := drive(device)
	if err != nil {
		return ""
	}
	return d
}

func (y *System) DriveNamed(serial string) string {
	ds, _ := disk.Scan("/sys")
	found := ""
	for _, d := range ds {
		if d.Serial != "" && (strings.EqualFold(d.Serial, serial) || slotID(d) == serial) {
			if found != "" {
				return "" // it isn't certain which one is meant
			}
			found = d.Name
		}
	}
	return found
}

func (y *System) Connected() string {
	ds, err := disk.Scan("/sys")
	if err != nil {
		return ""
	}
	var b strings.Builder
	for _, d := range ds {
		fmt.Fprintf(&b, "%s %s %d\n", d.Name, d.Serial, d.Bytes)
	}
	return b.String()
}

const (
	sampleFiles = 200
	sampleBytes = 64 << 20 // of one file
)

func (y *System) SampleFiles(slot int) (read, bad int, err error) {
	dir := y.folder(slot)
	if !y.mounted(slot) {
		return 0, 0, nil // without a filesystem there's nothing to try
	}
	// Any file has the same chance, whichever way the folders are arranged. Listing
	// millions of files would take too long, so it ends after a while.
	var names []string
	seen, end := 0, time.Now().Add(30*time.Second)
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		switch {
		case errors.Is(err, fs.ErrNotExist): // deleted just now
			return nil
		case err != nil:
			return err
		case time.Now().After(end):
			return fs.SkipAll
		case !d.Type().IsRegular():
			return nil
		}
		if seen++; len(names) < sampleFiles {
			names = append(names, p)
		} else if i := rand.Intn(seen); i < sampleFiles {
			names[i] = p
		}
		return nil
	})
	rand.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
	b := aligned(1 << 20)
	end = time.Now().Add(2 * time.Minute)
	for _, p := range names {
		if err != nil || time.Now().After(end) {
			break
		}
		f, e := os.OpenFile(p, os.O_RDONLY|syscall.O_DIRECT, 0)
		if os.IsNotExist(e) {
			continue
		}
		read++
		if e == nil {
			n := len(b)
			for at := int64(0); at < sampleBytes && e == nil && n == len(b); at += int64(n) {
				n, e = syscall.Pread(int(f.Fd()), b, at) // not ReadAt, which would go on at an odd place
			}
			f.Close()
		}
		if e != nil {
			bad++
		}
	}
	return read, bad, err
}
