package docker

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"arrayinspect/internal/mnt"
)

const carrySnap = "arknas-carry"

// from is where Docker's files are on a pool now, or "".
func from(pool string) string {
	for _, d := range []string{OldHome(pool), Home(pool)} {
		if st, err := os.Lstat(d); err == nil && st.IsDir() {
			return d
		}
	}
	return ""
}

// dataset is where Docker keeps its images on a ZFS pool, or "" if the pool isn't ZFS.
func dataset(pool string) string {
	if source := mnt.Table()["/mnt/"+pool]; source != "" && !strings.HasPrefix(source, "/") {
		return source + "/arknas-docker"
	}
	return ""
}

func zfsHas(set string) bool {
	_, err := run("zfs", "list", "-H", "-o", "name", set)
	return err == nil
}

func (l *Linux) Moving(was, to string) bool {
	if _, err := os.Lstat(Home(to)); err == nil {
		return false
	}
	return from(was) != "" || was != to && from(to) != ""
}

// Carry takes Docker's files to the system folder on the pool to. With ZFS, the datasets of
// the images go with a replication stream, which keeps the clones that Docker makes; the rest
// of the folder is copied with everything: owners, rights, links and extended attributes.
// What it copied is only deleted later, by Drop, once Docker runs at the new place.
func (l *Linux) Carry(ctx context.Context, fromPool, to string) (Leftover, error) {
	src, dst := from(fromPool), Home(to)
	if src == "" && fromPool != to {
		src, fromPool = from(to), to
	}
	if src == "" {
		return Leftover{}, nil
	}
	if _, err := os.Lstat(dst); err == nil {
		return Leftover{}, fmt.Errorf("%s is there already", dst)
	}
	for at := range mnt.Table() {
		if within(at, src) {
			return Leftover{}, fmt.Errorf("%s is still in use", at)
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return Leftover{}, err
	}
	var left Leftover
	if a, b := dataset(fromPool), dataset(to); a != "" && a != b && zfsHas(a) {
		if b == "" {
			return Leftover{}, fmt.Errorf("the images are kept with ZFS on %s, and %s isn't a ZFS pool, so they can't be moved there", fromPool, to)
		}
		if zfsHas(b) {
			return Leftover{}, fmt.Errorf("%s is there already", b)
		}
		if err := sendAll(ctx, a, b); err != nil {
			return Leftover{}, err
		}
		left.Set = a
	} else if b := dataset(to); b != "" && a == "" {
		if l, _ := os.ReadDir(filepath.Join(src, "overlay2")); len(l) > 1 {
			return Leftover{}, fmt.Errorf("the images are kept in folders on %s, and Docker keeps them with ZFS on %s, so they can't be moved there", fromPool, to)
		}
	}
	if err := os.Rename(src, dst); err == nil { // the same filesystem
		return left, nil
	}
	part := dst + ".part"
	if err := os.RemoveAll(part); err != nil {
		return left, err
	}
	c := exec.CommandContext(ctx, "cp", "-a", "--", src, part)
	var said bytes.Buffer
	c.Stderr = &said
	err := c.Run()
	if err == nil {
		err = os.Rename(part, dst)
	} else {
		err = fmt.Errorf("the folder can't be copied: %s", cmp.Or(strings.TrimSpace(said.String()), err.Error()))
	}
	if err != nil {
		os.RemoveAll(part)
		if left.Set != "" {
			run("zfs", "destroy", "-r", dataset(to))
		}
		return Leftover{}, err
	}
	left.Home = src
	return left, nil
}

// sendAll copies the datasets below a to b, with their snapshots and clones.
func sendAll(ctx context.Context, a, b string) error {
	defer run("zfs", "destroy", "-r", a+"@"+carrySnap)
	run("zfs", "destroy", "-r", a+"@"+carrySnap) // from an earlier try
	if _, err := run("zfs", "snapshot", "-r", a+"@"+carrySnap); err != nil {
		return err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	send := exec.CommandContext(ctx, "zfs", "send", "-R", "-c", a+"@"+carrySnap)
	recv := exec.CommandContext(ctx, "zfs", "recv", "-u", b)
	var e1, e2 bytes.Buffer
	send.Stdout, send.Stderr, recv.Stdin, recv.Stderr = w, &e1, r, &e2
	if err := recv.Start(); err != nil {
		r.Close()
		w.Close()
		return err
	}
	err1 := send.Run()
	w.Close()
	err2 := recv.Wait()
	r.Close()
	if err := errors.Join(err1, err2); err != nil {
		if zfsHas(b) {
			run("zfs", "destroy", "-r", b)
		}
		return fmt.Errorf("the images can't be copied: %s", cmp.Or(strings.TrimSpace(e1.String()+" "+e2.String()), err.Error()))
	}
	_, err = run("zfs", "destroy", "-r", b+"@"+carrySnap)
	return err
}

// Drop deletes what stayed at the old place.
func (l *Linux) Drop(left Leftover) error {
	if left.Set != "" && zfsHas(left.Set) {
		if _, err := run("zfs", "destroy", "-r", left.Set); err != nil {
			return err
		}
	}
	if left.Home == "" || !strings.HasPrefix(left.Home, "/mnt/") || strings.Count(left.Home, "/") < 3 {
		return nil
	}
	if err := os.RemoveAll(left.Home); err != nil {
		return err
	}
	if up := filepath.Dir(left.Home); filepath.Base(up) == "system" {
		os.Remove(up) // a system folder that was left, if nothing else is in it
	}
	return nil
}
