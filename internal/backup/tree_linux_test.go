package backup

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"arrayinspect/internal/mover"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// awkward makes a tree with everything that is easily lost.
func awkward(t *testing.T, at string) {
	at += "/"
	must(t, os.MkdirAll(at+"deep/er", 0o755))
	must(t, os.MkdirAll(at+"empty", 0o2775))
	for i := range 300 {
		must(t, os.WriteFile(fmt.Sprintf("%sdeep/er/f%03d", at, i), []byte(strings.Repeat("x", i*37)), 0o644))
	}
	for _, n := range []string{"a b", "ü-ñ", "new\nline", "back\\slash", "\xff\xfe", "-rf", "$(touch x);`id`'\"", " lead", "trail ", "*?[x]"} {
		must(t, os.WriteFile(at+n, []byte(n), 0o600))
	}
	must(t, os.WriteFile(at+"rights", []byte("r"), 0o600))
	must(t, os.Chown(at+"rights", 1234, 4321))
	must(t, os.Chmod(at+"rights", os.ModeSetuid|0o751))
	must(t, syscall.Setxattr(at+"rights", "user.note", []byte("hello\x00there"), 0))
	must(t, syscall.Setxattr(at+"rights", "user.DOSATTRIB", []byte{0, 1, 2}, 0))
	must(t, os.Link(at+"rights", at+"deep/second name"))
	must(t, os.Symlink("../nowhere", at+"deep/link"))
	must(t, os.Lchown(at+"deep/link", 77, 88))
	must(t, syscall.Mkfifo(at+"pipe", 0o640))
	f, err := os.Create(at + "holes")
	must(t, err)
	f.WriteAt([]byte("middle"), 40<<20)
	must(t, f.Truncate(90<<20))
	f.Close()
	must(t, os.Chtimes(at+"a b", time.Unix(1e9, 123456789), time.Unix(1e9, 987654321)))
	must(t, mover.Times(at+"deep", &syscall.Stat_t{Atim: syscall.Timespec{Sec: 5e8}, Mtim: syscall.Timespec{Sec: 6e8, Nsec: 7}}))
}

// alike compares two trees in everything.
func alike(t *testing.T, a, b string) {
	t.Helper()
	look := func(root string) map[string]string {
		out, inos := map[string]string{}, map[uint64]string{}
		must(t, filepath.WalkDir(root, func(p string, _ os.DirEntry, err error) error {
			must(t, err)
			r, _ := filepath.Rel(root, p)
			s, err := mover.Stat(p)
			must(t, err)
			x := fmt.Sprintf("%o %d:%d %d.%09d", s.Mode, s.Uid, s.Gid, s.Mtim.Sec, s.Mtim.Nsec)
			switch mover.Kind(s) {
			case syscall.S_IFREG:
				f, err := os.Open(p)
				must(t, err)
				h := sha256.New()
				io.Copy(h, f)
				f.Close()
				x += fmt.Sprintf(" %d %x", s.Size, h.Sum(nil))
				if first := inos[s.Ino]; first != "" {
					x += " = " + first
				}
				inos[s.Ino] = r
			case syscall.S_IFLNK:
				l, _ := os.Readlink(p)
				x += " -> " + l
			}
			if mover.Kind(s) != syscall.S_IFLNK {
				e, err := extra(p)
				must(t, err)
				x += fmt.Sprint(e)
			}
			out[r] = x
			return nil
		}))
		return out
	}
	x, y := look(a), look(b)
	for k, v := range x {
		if y[k] != v {
			t.Errorf("%q: %s, not %s", k, y[k], v)
		}
	}
	for k := range y {
		if x[k] == "" {
			t.Errorf("%q is too much", k)
		}
	}
}

func TestVersions(t *testing.T) {
	root := t.TempDir()
	src, job, ctx := filepath.Join(root, "src"), filepath.Join(root, "job"), context.Background()
	must(t, os.Mkdir(job, 0o700))
	awkward(t, src)
	must(t, os.WriteFile(src+"/skip.tmp", nil, 0o644))
	must(t, os.MkdirAll(src+"/cache/x", 0o755))
	at := time.Now()
	now := func() time.Time { return at }
	make := func(name, prev string) (*Version, error) {
		at = time.Now()
		c := &Copying{Dir: job, Prev: prev, Units: []Unit{{Name: "Things", From: src, Of: src}}, Leave: []string{"*.tmp", "cache/"}}
		return c.Make(ctx, name, now)
	}
	v, err := make("1", "")
	must(t, err)
	if v.Copied != v.Files-1 || len(v.Notes) > 0 || !v.Links {
		t.Errorf("%+v", v)
	}
	os.Remove(src + "/skip.tmp")
	os.RemoveAll(src + "/cache")
	a, _ := mover.Stat(src)
	mover.Times(job+"/1/Things", a)
	alike(t, src, job+"/1/Things")
	if s, _ := mover.Stat(job + "/1/Things/holes"); s.Blocks > 1000 {
		t.Error("the holes were filled")
	}
	// Nothing changed: nothing is copied, and the same files are used.
	time.Sleep(20 * time.Millisecond)
	v, err = make("2", "1")
	must(t, err)
	if v.Copied != 0 || v.Files != 315 {
		t.Errorf("%+v", v)
	}
	alike(t, src, job+"/2/Things")
	x, _ := mover.Stat(job + "/1/Things/a b")
	y, _ := mover.Stat(job + "/2/Things/a b")
	if x.Ino != y.Ino {
		t.Error("it isn't the same file")
	}
	// Changes of every kind.
	must(t, os.WriteFile(src+"/a b", []byte("changed"), 0o600))
	must(t, os.Chmod(src+"/ü-ñ", 0o604))
	must(t, syscall.Setxattr(src+"/ lead", "user.new", []byte("1"), 0))
	must(t, os.Remove(src+"/deep/second name"))
	b, _ := os.ReadFile(src + "/rights")
	s, _ := mover.Stat(src + "/rights")
	must(t, os.WriteFile(src+"/deep/second name", b, 0o600)) // the same, but a file of its own
	must(t, mover.Attributes(src+"/rights", src+"/deep/second name", s))
	must(t, mover.Times(src+"/deep/second name", s))
	must(t, os.RemoveAll(src+"/deep/link"))
	must(t, os.Mkdir(src+"/deep/link", 0o755))
	must(t, os.Remove(src+"/-rf"))
	v, err = make("3", "2")
	must(t, err)
	if v.Copied != 4 {
		t.Errorf("%+v", v)
	}
	alike(t, src, job+"/3/Things")
	if b, _ := os.ReadFile(job + "/1/Things/a b"); string(b) != "a b" {
		t.Errorf("the older version has %q", b)
	}
	// The list is one that sha256sum understands.
	f, err := os.Open(job + "/3/" + listFile)
	must(t, err)
	z, err := gzip.NewReader(f)
	must(t, err)
	l, _ := io.ReadAll(z)
	if n := bytes.Count(l, []byte("\n")); int64(n) != v.Files-1 || !bytes.Contains(l, []byte(`\n`)) { // the pipe has none
		t.Error(n, "lines")
	}
	// A fault on the drive is found, and the next version gets a good copy.
	bad := job + "/3/Things/deep/er/f100"
	s, _ = mover.Stat(bad)
	g, _ := os.OpenFile(bad, os.O_WRONLY, 0)
	g.WriteAt([]byte("?"), 5)
	g.Close()
	must(t, mover.Times(bad, s))
	p, err := Prove(ctx, job+"/3", 0, 1, 0, nil)
	must(t, err)
	if len(p.Damaged) != 1 || p.Damaged[0] != "Things/deep/er/f100" || p.Files != v.Files-1 {
		t.Errorf("%+v", p)
	}
	v.Damaged = p.Damaged
	must(t, writeInfo(job+"/3", v))
	v, err = make("4", "3")
	must(t, err)
	if v.Copied != 1 {
		t.Errorf("%+v", v)
	}
	alike(t, src, job+"/4/Things")
	// Bringing it back.
	r, err := (&Back{From: job + "/4/Things", To: root + "/back", Links: v.Links}).Bring(ctx)
	must(t, err)
	if r.Files != v.Files || len(r.Notes) > 0 {
		t.Errorf("%+v", r)
	}
	alike(t, src, root+"/back")
	if n := sumOf(root + "/back/a b"); n != "" {
		t.Error("our own attribute was brought along")
	}
	must(t, os.WriteFile(root+"/back/a b", []byte("mine"), 0o600))
	must(t, os.Remove(root+"/back/rights"))
	r, err = (&Back{From: job + "/4/Things", To: root + "/back"}).Bring(ctx)
	must(t, err)
	if r.Files != 1 || r.Left != 1 {
		t.Errorf("%+v", r)
	}
	r, err = (&Back{From: job + "/4/Things", To: root + "/back", Replace: true}).Bring(ctx)
	must(t, err)
	if r.Files != 1 || r.Left != 0 {
		t.Errorf("%+v", r)
	}
	a, _ = mover.Stat(src)
	mover.Times(root+"/back", a) // it was there already, so its own time is the present one
	alike(t, src, root+"/back")
	// What is damaged isn't brought back.
	r, err = (&Back{From: job + "/3/Things/deep/er/f100", To: root + "/one"}).Bring(ctx)
	must(t, err)
	if _, err := os.Stat(root + "/one"); err == nil || len(r.Notes) != 1 {
		t.Errorf("%+v", r)
	}
	must(t, Fits(job))
}

// A run that is ended anywhere goes on, and what it can't be sure of is copied again.
func TestGoesOn(t *testing.T) {
	root := t.TempDir()
	src, job := filepath.Join(root, "src"), filepath.Join(root, "job")
	must(t, os.Mkdir(job, 0o700))
	awkward(t, src)
	for n := 1; n < 320; n += 29 {
		ctx, stop := context.WithCancelCause(context.Background())
		c := &Copying{Dir: job, Units: []Unit{{Name: "Things", From: src, Of: src}}, Step: func(s Step) {
			if s.Files >= int64(n) {
				stop(errors.New("stopped"))
			}
		}}
		c.told = time.Time{}
		_, err := c.Make(ctx, "1", func() time.Time { return time.Now().Add(-time.Hour) })
		if err != nil && err.Error() != "stopped" {
			t.Fatal(err)
		}
		if err == nil {
			break
		}
	}
	// As after a power cut: complete, but without its time.
	victim := filepath.Join(job, working, "Things/deep/er/f050")
	if os.WriteFile(victim, make([]byte, 50*37), 0o644) == nil {
		must(t, os.Chtimes(victim, time.Now(), time.Now()))
	}
	must(t, os.MkdirAll(filepath.Join(job, working, "Old/x"), 0o755))
	must(t, os.Remove(src+"/deep/er/f007"))
	os.RemoveAll(job + "/1")
	v, err := (&Copying{Dir: job, Units: []Unit{{Name: "Things", From: src, Of: src}}}).Make(context.Background(), "1", time.Now)
	must(t, err)
	alike(t, src, job+"/1/Things")
	if _, err := os.Stat(job + "/1/Old"); err == nil {
		t.Error("what doesn't belong there stayed")
	}
	if p, err := Prove(context.Background(), job+"/1", 0, 1, 0, nil); err != nil || len(p.Damaged)+int(p.Without) > 0 {
		t.Errorf("%+v %v", p, err)
	}
	if v.Files != 314 {
		t.Errorf("%+v", v)
	}
}

// Folders that are units of their own, next to the files of the folder around them.
func TestSpread(t *testing.T) {
	root := t.TempDir()
	src, job := filepath.Join(root, "src"), filepath.Join(root, "job")
	must(t, os.Mkdir(job, 0o700))
	awkward(t, src)
	must(t, os.MkdirAll(src+"/other/y", 0o755))
	us := []Unit{{Name: "S", From: src, Of: src, Flat: true}, {Name: "S/deep", From: src + "/deep", Of: src + "/deep"}}
	for _, n := range []string{"1", "2"} {
		_, err := (&Copying{Dir: job, Units: us}).Make(context.Background(), n, time.Now)
		must(t, err)
	}
	alike(t, src+"/deep", job+"/2/S/deep")
	if _, err := os.Stat(job + "/2/S/other"); err == nil {
		t.Error("a folder that isn't part of it")
	}
	if _, err := os.Stat(job + "/2/S/holes"); err != nil {
		t.Error(err)
	}
}

// A file from a share, which doesn't say where its holes are.
func TestZerosStayHoles(t *testing.T) {
	b := make([]byte, 5<<20+77)
	copy(b[1<<20+5:], "here")
	copy(b[3<<20:], "and here")
	b[len(b)-1] = 1
	f, err := os.Create(t.TempDir() + "/x")
	if err != nil {
		t.Fatal(err)
	}
	for at := 0; at < len(b); at += 1000003 { // pieces that don't fit to the blocks
		if err := sparse(f, b[at:min(len(b), at+1000003)], int64(at)); err != nil {
			t.Fatal(err)
		}
	}
	f.Close()
	got, err := os.ReadFile(f.Name())
	var s syscall.Stat_t
	if syscall.Stat(f.Name(), &s); err != nil || !bytes.Equal(got, b) || s.Blocks*512 > 600<<10 {
		t.Fatal(err, len(got), s.Blocks*512)
	}
}
