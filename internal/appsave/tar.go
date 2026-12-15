package appsave

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"
	"syscall"
	"time"
)

// GNU uses the system's tar, which keeps owners, rights, links, holes and all attributes.
type GNU struct{}

// low gives everybody else the processor and the drives first.
func low(ctx context.Context, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, "nice", append([]string{"-n", "15", "ionice", "-c", "3"}, args...)...)
	c.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C.UTF-8", "ZSTD_CLEVEL=3"}
	c.Cancel = func() error { return c.Process.Signal(syscall.SIGTERM) }
	c.WaitDelay = 10 * time.Second
	return c
}

type counter struct {
	w     io.Writer
	n     int64
	moved func(int64)
}

func (c *counter) Write(b []byte) (int, error) {
	n, err := c.w.Write(b)
	if c.n += int64(n); c.moved != nil {
		c.moved(c.n)
	}
	return n, err
}

func (GNU) Pack(ctx context.Context, from, to string, skip []string, moved func(int64)) (int64, string, string, error) {
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, "", "", err
	}
	defer out.Close()
	dir, base := path.Split(from)
	args := []string{"tar", "--create", "--zstd", "--file=-", "--numeric-owner", "--acls", "--xattrs", "--xattrs-include=*", "--sparse", "--warning=no-file-ignored", "--anchored", "--wildcards", "--wildcards-match-slash"}
	for _, s := range skip {
		if strings.HasPrefix(s, "/") { // a folder by its whole path
			if rest, ok := strings.CutPrefix(everywhere(s), everywhere(path.Clean(dir))+"/"); ok {
				args = append(args, "--exclude=./"+quote(rest))
			}
			continue
		}
		args = append(args, "--exclude="+s, "--exclude=*/"+s)
	}
	args = append(args, "--directory="+dir, "--", "./"+base)
	h := sha256.New()
	n := &counter{w: io.MultiWriter(out, h), moved: moved}
	var bad bytes.Buffer
	c := low(ctx, args...)
	c.Stdout, c.Stderr = n, &bad
	err = c.Run()
	note := ""
	var x *exec.ExitError
	if errors.As(err, &x) && x.ExitCode() == 1 && ctx.Err() == nil { // "some files differ"
		err, note = nil, "some files changed while they were read"
	}
	if ctx.Err() != nil {
		return 0, "", "", ctx.Err()
	}
	if err != nil {
		return 0, "", "", said(err, bad.String())
	}
	return n.n, hex.EncodeToString(h.Sum(nil)), note, errors.Join(out.Sync(), out.Close())
}

// quote makes a path out of a pattern, in which nothing has a meaning.
func quote(s string) string {
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`).Replace(s)
}

func said(err error, bad string) error {
	l := strings.Split(strings.TrimSpace(bad), "\n")
	if strings.Contains(bad, "No space left") {
		return errors.New("there isn't enough space")
	}
	if l[0] == "" {
		return err
	}
	return errors.New(strings.TrimPrefix(l[0], "tar: "))
}

func (GNU) Check(ctx context.Context, file, sum string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	drop(f) // from the drive, and not from memory
	h := sha256.New()
	if _, err := io.Copy(h, &reader{ctx, f, 0, nil}); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != sum {
		return errors.New("its content is different")
	}
	return nil
}

type reader struct {
	ctx   context.Context
	r     io.Reader
	n     int64
	moved func(int64)
}

func (r *reader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.r.Read(b)
	if r.n += int64(n); r.moved != nil {
		r.moved(r.n)
	}
	return n, err
}

func (GNU) Unpack(ctx context.Context, file, sum, into string, moved func(int64)) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	var bad bytes.Buffer
	c := low(ctx, "tar", "--extract", "--zstd", "--file=-", "--numeric-owner", "--same-owner", "--preserve-permissions", "--acls", "--xattrs", "--xattrs-include=*", "--directory="+into)
	r := io.TeeReader(&reader{ctx, f, 0, moved}, h)
	c.Stdin, c.Stderr = r, &bad
	err = c.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return said(err, bad.String())
	}
	if _, err := io.Copy(io.Discard, r); err != nil { // what comes after the end also counts
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != sum {
		return fmt.Errorf("the file was damaged or changed since the backup")
	}
	return nil
}
