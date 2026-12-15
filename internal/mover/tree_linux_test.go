package mover

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// told describes a folder with everything that has to be kept.
func told(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	must(t, filepath.Walk(dir, func(p string, i os.FileInfo, err error) error {
		must(t, err)
		s, err := stat(p)
		must(t, err)
		x := i.Mode().String() + " " + i.ModTime().UTC().String()
		x += " " + string(rune('a'+s.Uid%20)) + string(rune('a'+s.Gid%20))
		switch {
		case i.Mode().IsRegular():
			b, err := os.ReadFile(p)
			must(t, err)
			x += " " + string(b[:min(40, len(b))]) + string(rune(len(b)%1000+200))
			v := make([]byte, 100)
			if n, err := syscall.Getxattr(p, "user.note", v); err == nil {
				x += " note " + string(v[:n])
			}
			x += " links " + string(rune('0'+s.Nlink))
		case i.Mode()&os.ModeSymlink != 0:
			l, _ := os.Readlink(p)
			x += " to " + l
		}
		out[rel(dir, p)] = x
		return nil
	}))
	return out
}

func equals(t *testing.T, a, b map[string]string) {
	t.Helper()
	for k, v := range a {
		if b[k] != v {
			t.Errorf("%s: %q, the copy %q", k, v, b[k])
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			t.Errorf("%s is only in the copy", k)
		}
	}
}

func TestTree(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("only for root")
	}
	ctx := context.Background()
	top := t.TempDir()
	from, to := filepath.Join(top, "from"), filepath.Join(top, "to")
	long := time.Date(2001, 2, 3, 4, 5, 6, 7000, time.UTC)
	put := func(p, text string) {
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(from, p)), 0o755))
		must(t, os.WriteFile(filepath.Join(from, p), []byte(text), 0o640))
	}
	put("a/one", "1")
	put("a/b/two words", "22")
	put("a/b/.hidden", "")
	must(t, os.Mkdir(from+"/empty", 0o711))
	must(t, os.Link(from+"/a/one", from+"/a/b/again"))
	must(t, os.Symlink("../nowhere", from+"/a/link"))
	must(t, syscall.Mknod(from+"/a/pipe", syscall.S_IFIFO|0o600, 0))
	f, err := os.Create(from + "/holes")
	must(t, err)
	must(t, f.Truncate(50<<20))
	_, err = f.WriteAt([]byte("end"), 40<<20)
	must(t, err)
	f.Close()
	must(t, os.Chown(from+"/a/one", 99, 100))
	must(t, os.Chmod(from+"/a/one", 0o4755|os.ModeSetuid))
	syscall.Setxattr(from+"/a/one", "user.note", []byte("hello"), 0)
	for _, p := range []string{"a/one", "a/b", "a", "empty", "."} {
		must(t, os.Chtimes(filepath.Join(from, p), long, long))
	}
	must(t, os.Mkdir(to, 0o700))

	n, size, err := Weigh(ctx, from)
	if err != nil || n != 7 || size > 5<<20 {
		t.Fatal(n, size, err)
	}
	start := time.Now()
	if n, err := Copy(ctx, from, to, time.Time{}, nil); err != nil || n == 0 {
		t.Fatal(n, err)
	}
	equals(t, told(t, from), told(t, to))
	if s, err := stat(to + "/holes"); err != nil || s.Blocks*512 > 5<<20 {
		t.Error("the holes were filled", s.Blocks)
	}
	time.Sleep(30 * time.Millisecond)
	if n, err := Copy(ctx, from, to, time.Now(), nil); err != nil || n != 0 {
		t.Error("nothing was changed, but", n, err)
	}
	// Everything that people may do meanwhile.
	put("a/new/deep", "x")
	must(t, os.Remove(from+"/a/link"))
	must(t, os.Rename(from+"/a/b/two words", from+"/moved"))
	must(t, os.Remove(from+"/a/pipe"))
	must(t, os.Mkdir(from+"/a/pipe", 0o755))
	put("holes", "small")
	for range 2 { // the second turn finds names of a file that came before others
		if _, err := Copy(ctx, from, to, start, nil); err != nil {
			t.Fatal(err)
		}
	}
	equals(t, told(t, from), told(t, to))

	// The last moment, and an interrupted end.
	time.Sleep(30 * time.Millisecond)
	at := time.Now()
	time.Sleep(30 * time.Millisecond)
	put("a/late/file", "late")
	put("moved", "from the old folder")
	put("holes", "newer")
	placed := time.Now()
	time.Sleep(30 * time.Millisecond)
	must(t, os.WriteFile(to+"/moved", []byte("from the new one"), 0o644))
	must(t, os.Remove(to+"/a/one"))
	over, stop := context.WithCancel(ctx)
	stop()
	if _, err := Settle(over, from, to, at, placed); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	brought, err := Settle(ctx, from, to, at, placed)
	if err != nil || strings.Join(brought, ",") != "a/late/file,holes,moved (other version)" {
		t.Errorf("%q %v", brought, err)
	}
	read := func(p string) string { b, _ := os.ReadFile(filepath.Join(to, p)); return string(b) }
	if read("a/late/file") != "late" || read("holes") != "newer" || read("moved") != "from the new one" || read("moved (other version)") != "from the old folder" || read("a/one") != "" {
		t.Error("something is missing")
	}
	if es, err := os.ReadDir(from); err != nil || len(es) != 0 {
		t.Error("old files are left", es, err)
	}

	put("linked", "x")
	must(t, os.Link(from+"/linked", top+"/outside"))
	if _, _, err := Weigh(ctx, from); err == nil || !strings.Contains(err.Error(), "linked") {
		t.Error("a file with a name elsewhere:", err)
	}
}
