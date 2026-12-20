package appsave

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"arrayinspect/internal/backup"
	"arrayinspect/internal/mover"
)

// Tree copies folders file by file. A file that is the same as in the backup before is taken
// from there by a second name, so it's neither read nor written again: a backup only costs
// what changed, for time, for room and for the drives.
type Tree struct{}

// Copy brings from, a folder or a single file, into dir/name/<its name>. prev is the same part
// of the backup before, relative to dir, or "".
func (Tree) Copy(ctx context.Context, from, dir, name, prev string, skip func(rel string, isDir bool) bool, moved func(int64)) (Copied, error) {
	s, err := mover.Stat(from)
	if err != nil {
		return Copied{}, err
	}
	if mover.Kind(s) == syscall.S_IFDIR {
		c := &backup.Copying{
			Dir:   dir,
			Units: []backup.Unit{{Name: filepath.Base(from), Of: from, From: from}},
			Avoid: []string{filepath.Dir(dir)},
			Skip:  skip,
			Step:  func(x backup.Step) { moved(x.Bytes) },
		}
		if prev != "" {
			if _, err := os.Stat(filepath.Join(dir, prev, "arknas-version.json")); err == nil {
				c.Prev = prev
			}
		}
		v, err := c.Make(ctx, name, time.Now)
		os.Remove(filepath.Join(dir, "latest")) // a help for people in a backup job, not here
		if err != nil {
			return Copied{}, err
		}
		x := Copied{Bytes: v.Bytes, Written: v.Moved, Files: v.Files, Links: v.Links, Notes: v.Notes}
		if v.More > 0 {
			x.Notes = append(x.Notes, fmt.Sprintf("and %d more", v.More))
		}
		return x, nil
	}
	// A single file, or a link: in a folder of its own, so that both kinds look alike.
	at := filepath.Join(dir, name)
	if err := os.Mkdir(at, 0o700); err != nil {
		return Copied{}, err
	}
	to := filepath.Join(at, filepath.Base(from))
	x := Copied{Files: 1}
	if mover.Kind(s) == syscall.S_IFREG {
		x.Bytes = s.Size
	}
	if prev != "" {
		old := filepath.Join(dir, prev, filepath.Base(from))
		if o, err := mover.Stat(old); err == nil && unchanged(s, o) && (mover.Kind(s) != syscall.S_IFLNK || sameLink(from, old)) {
			if err := mover.Again(old, to); err == nil {
				return x, nil
			}
		}
	}
	if mover.Kind(s) != syscall.S_IFREG {
		return x, mover.Single(from, to, s)
	}
	x.Written = s.Size
	return x, copyFile(from, to, s)
}

func unchanged(a, b *syscall.Stat_t) bool {
	return mover.Kind(a) == mover.Kind(b) && a.Mode == b.Mode && a.Uid == b.Uid && a.Gid == b.Gid && a.Size == b.Size &&
		a.Mtim.Sec == b.Mtim.Sec && (a.Mtim.Nsec == b.Mtim.Nsec || b.Mtim.Nsec == 0)
}

func sameLink(a, b string) bool {
	x, e1 := os.Readlink(a)
	y, e2 := os.Readlink(b)
	return e1 == nil && e2 == nil && x == y
}

func copyFile(from, to string, s *syscall.Stat_t) error {
	in, err := mover.Read(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err = errors.Join(err, out.Sync(), out.Close()); err != nil {
		return err
	}
	return errors.Join(mover.Attributes(from, to, s), mover.Times(to, s))
}

// Bring copies a part of a backup back: a folder, a file or a link.
func (Tree) Bring(ctx context.Context, from, to string, moved func(int64)) error {
	b := &backup.Back{From: from, To: to, Links: true, Step: func(x backup.Step) { moved(x.Bytes) }}
	r, err := b.Bring(ctx)
	if err != nil {
		return err
	}
	if len(r.Notes) > 0 {
		return errors.New(r.Notes[0])
	}
	return nil
}
