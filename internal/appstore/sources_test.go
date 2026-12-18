package appstore

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"fmt"
	"image"
	"image/png"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The project's list is in a repository of its own. Its folder is next to this one, or where
// ARKNAS_APPS says.
func listFolder() string {
	if d := os.Getenv("ARKNAS_APPS"); d != "" {
		return d
	}
	return filepath.Join("..", "..", "..", "arknas-apps")
}

// archive makes a .tar.gz of files, in a folder as GitHub has it.
func archive(t testing.TB, files map[string][]byte) []byte {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for n, x := range files {
		if err := w.WriteHeader(&tar.Header{Name: "arknas-apps-HEAD/" + n, Mode: 0o644, Size: int64(len(x)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		w.Write(x)
	}
	w.Close()
	z.Close()
	return b.Bytes()
}

// project is the project's list as an archive.
func project(t testing.TB) []byte {
	files := map[string][]byte{}
	root := listFolder()
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d != nil && d.IsDir() && d.Name() == ".git" {
				return filepath.SkipDir
			}
			return err
		}
		b, err := os.ReadFile(p)
		r, _ := filepath.Rel(root, p)
		files[filepath.ToSlash(r)] = b
		return err
	})
	if err != nil {
		t.Skip("the project's list isn't here:", err)
	}
	return archive(t, files)
}

// useProject makes the project's list the one that is used.
func useProject(t testing.TB) {
	c, err := readB(Ours, "", project(t))
	if err != nil || len(c.skipped) > 0 {
		t.Fatal(err, c.skipped)
	}
	s := &Store{File: filepath.Join(t.TempDir(), "s.toml"), Dir: t.TempDir()}
	s.Load()
	s.state[Ours] = &state{got: c, here: true}
	s.mu.Lock()
	s.build()
	s.mu.Unlock()
}

func picture(t testing.TB) []byte {
	var b bytes.Buffer
	png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4, 4)))
	return b.Bytes()
}

const sample = `title = "Sample"
kind = "Files"
about = "Only for a test."
source = "javascript:alert(1)"
[app]
image = "example/sample:1"
`

func TestRead(t *testing.T) {
	c, err := readB("x", "", archive(t, map[string][]byte{
		"apps/sample.toml":         []byte(sample),
		"apps/icons/sample.png":    picture(t),
		"apps/icons/fake.png":      []byte("<svg>"),
		"apps/Bad Name.toml":       []byte(sample),
		"apps/broken.toml":         []byte("title = "),
		"apps/nokind.toml":         []byte(strings.Replace(sample, "Files", "Toys", 1)),
		"apps/big.toml":            bytes.Repeat([]byte("#"), fileSize+1),
		"README.md":                []byte("hello"),
		"plugins/watch.toml":       []byte("schema = 1\nid = \"watch\"\nname = \"Watch\"\nversion = \"1\"\nauthor = \"A\"\nabout = \"B\"\nimage = \"x/y:1\"\nhome = \"https://example.org\"\n"),
		"plugins/other.toml":       []byte("schema = 1\nid = \"another\"\nname = \"W\"\nversion = \"1\"\nauthor = \"A\"\nabout = \"B\"\nimage = \"x/y:1\"\n"),
		"plugins/icons/watch.png":  picture(t),
		"elsewhere/apps/deep.toml": []byte(sample),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.apps) != 1 || c.apps[0].Name != "sample" || c.apps[0].List != "x" || c.apps[0].Source != "" || c.icons["sample"] == nil || c.icons["fake"] != nil {
		t.Errorf("%+v", c.apps)
	}
	if len(c.plugins) != 1 || c.plugins[0].ID != "x.watch" || !c.plugins[0].Icon {
		t.Errorf("%+v", c.plugins)
	}
	if len(c.skipped) != 6 {
		t.Error(c.skipped)
	}
	for _, b := range [][]byte{[]byte("no"), {0x1f, 0x8b, 0, 0}} {
		if _, err := readB("x", "", b); err == nil {
			t.Error("a broken file was taken")
		}
	}
	// A bomb: much more inside than outside.
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	w := tar.NewWriter(z)
	for i := range openedSize>>20 + 10 {
		w.WriteHeader(&tar.Header{Name: "x/" + strings.Repeat("a", i%50+1), Mode: 0o644, Size: 1 << 20, Typeflag: tar.TypeReg})
		w.Write(make([]byte, 1<<20))
	}
	w.Close()
	z.Close()
	if _, err := readB("x", "", b.Bytes()); err == nil {
		t.Error("it was opened without an end")
	}
}

func TestDownload(t *testing.T) {
	for in, out := range map[string]string{
		"https://github.com/someone/apps":            "https://codeload.github.com/someone/apps/tar.gz/HEAD",
		"https://github.com/someone/apps.git":        "https://codeload.github.com/someone/apps/tar.gz/HEAD",
		"https://github.com/someone/apps/tree/next/": "https://codeload.github.com/someone/apps/tar.gz/next",
		"https://example.org/lists/a.tar.gz":         "https://example.org/lists/a.tar.gz",
		"http://example.org/a.tar.gz":                "",
		"https://github.com/someone":                 "",
		"https://github.com/someone/apps/blob/x":     "",
		"https://github.com/someone/..":              "",
		"https://example.org/a.zip":                  "",
		"https://user:pw" + "@example.org/a.tar.gz":  "",
		"file:///etc/a.tar.gz":                       "",
	} {
		if got, _ := Download(in); got != out {
			t.Error(in, got)
		}
	}
}

func TestStore(t *testing.T) {
	defer current.Store(nil)
	file := archive(t, map[string][]byte{"apps/sample.toml": []byte(sample)})
	asked := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		asked++
		if q.Header.Get("If-None-Match") == `"1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"1"`)
		w.Write(file)
	}))
	defer srv.Close()
	saved := 0
	s := &Store{File: filepath.Join(t.TempDir(), "sources.toml"), Dir: filepath.Join(t.TempDir(), "sources"), HTTP: srv.Client, Persist: func() error { saved++; return nil }}
	s.Load()
	if l := s.Sources(); len(l) != 1 || !l[0].Usual || l[0].Here {
		t.Fatal(l)
	}
	other := Source{ID: "friend", Title: "A friend's", Address: srv.URL + "/x.tar.gz"}
	if err := s.Set([]Source{other}); err == nil {
		t.Error("the project's list was taken away")
	}
	if err := s.Set([]Source{{ID: Ours, Title: "ArkNAS", Address: UsualAddress, Off: true}, other}); err != nil {
		t.Fatal(err)
	}
	s.Refresh(context.Background(), "friend")
	l := s.Sources()
	if l[1].Apps != 1 || !l[1].Here || l[1].Wrong != "" || saved != 1 { // the lists aren't settings

		t.Fatal(l, saved)
	}
	v, _ := List(Around{}, Want{})
	if len(v.Apps) != 1 || v.Apps[0].ID != "friend.sample" || v.Apps[0].From() != "friend/sample" {
		t.Fatal(v.Apps)
	}
	if r, err := Prepare("friend.sample", Around{}); err != nil || r.App.Name != "sample" || r.App.From != "friend/sample" {
		t.Error(r, err)
	}
	if i, ok := Find("friend/sample"); !ok || i.ID != "friend.sample" {
		t.Error(i, ok)
	}
	// Nothing new: nothing is written.
	s.Refresh(context.Background(), "")
	if asked != 2 || saved != 1 {
		t.Error(asked, saved)
	}
	// After a start, it's still there, also without the internet.
	s2 := &Store{File: s.File, Dir: s.Dir}
	s2.Load()
	if l := s2.Sources(); !l[1].Here || l[1].Apps != 1 {
		t.Error(l)
	}
	if err := s2.Upload("friend", strings.NewReader("no")); err == nil {
		t.Error("a broken file was taken")
	}
	if err := s2.Upload("friend", bytes.NewReader(archive(t, map[string][]byte{"README.md": []byte("x")}))); err == nil {
		t.Error("an empty one was taken")
	}
	// A new server can begin with a file from the stick.
	seed := filepath.Join(t.TempDir(), "apps.tar.gz")
	os.WriteFile(seed, file, 0o644)
	s3 := &Store{File: filepath.Join(t.TempDir(), "s.toml"), Dir: filepath.Join(t.TempDir(), "d"), Seed: seed}
	s3.Load()
	if l := s3.Sources(); !l[0].Here || l[0].Apps != 1 {
		t.Error("the file of the stick wasn't taken", l)
	}
	// Up to 0.3.2 they were in the settings. They're moved out, and the settings are saved once.
	old, cache, n := filepath.Join(t.TempDir(), "sources"), filepath.Join(t.TempDir(), "cache"), 0
	os.MkdirAll(old, 0o755)
	os.WriteFile(filepath.Join(old, "friend.tar.gz"), file, 0o644)
	s4 := &Store{File: s.File, Dir: cache, Old: old, Persist: func() error { n++; return nil }}
	s4.Load()
	if _, err := os.Stat(old); err == nil || n != 1 {
		t.Error("the old folder stays in the settings, or they aren't saved", n)
	}
	if l := s4.Sources(); !l[1].Here || l[1].Apps != 1 {
		t.Error("what was in the settings is lost", l)
	}
	if s4.Load(); n != 1 {
		t.Error("saved again without a reason")
	}
	s2.Load()
	// Taken away, its file is gone.
	if err := s2.Set([]Source{Usual}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "friend.tar.gz")); err == nil {
		t.Error("its file stays")
	}
	if v, _ := List(Around{}, Want{}); len(v.Apps) != 0 {
		t.Error(v.Apps)
	}
}

// A list many times as large as ArkNAS's own at the end of 2026 (2,261 programs, a 46 MB file
// before its pictures were made smaller) is taken, from the internet and as a file.
func TestLargeList(t *testing.T) {
	defer current.Store(nil)
	const n = 4*2261 + 200
	files := map[string][]byte{"pad.bin": make([]byte, 40<<20)} // more than the old limit of 32 MB
	rand.Read(files["pad.bin"])
	pic := picture(t)
	for i := range n {
		name := fmt.Sprintf("app-%05d", i)
		files["apps/"+name+".toml"] = []byte(sample)
		files["apps/icons/"+name+".png"] = pic
	}
	file := archive(t, files)
	if len(file) <= 32<<20 || len(file) > sourceSize {
		t.Fatalf("the file has %d MB", len(file)>>20)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { w.Write(file) }))
	defer srv.Close()
	s := &Store{File: filepath.Join(t.TempDir(), "sources.toml"), Dir: filepath.Join(t.TempDir(), "sources"), HTTP: srv.Client, Persist: func() error { return nil }}
	s.Load()
	if err := s.Set([]Source{{ID: Ours, Title: "ArkNAS", Address: UsualAddress, Off: true}, {ID: "big", Title: "Big", Address: srv.URL + "/x.tar.gz"}}); err != nil {
		t.Fatal(err)
	}
	s.Refresh(context.Background(), "big")
	if l := s.Sources(); l[1].Apps != n || l[1].Wrong != "" || len(l[1].Skipped) != 0 {
		t.Fatalf("%d apps, %q, %d skipped", l[1].Apps, l[1].Wrong, len(l[1].Skipped))
	}
	if err := s.Upload("big", bytes.NewReader(file)); err != nil {
		t.Error("as a file:", err)
	}
	if err := s.Upload("big", io.LimitReader(zeros{}, sourceSize+1)); err == nil || !strings.Contains(err.Error(), "128 MB") {
		t.Error("a file that's too large:", err)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestNeedsNewer(t *testing.T) {
	files := map[string][]byte{
		"apps/sample.toml":   []byte(sample),
		"apps/future.toml":   []byte("brandnew = 1\n" + sample),
		"apps/later.toml":    []byte("arknas = \"0.3.10\"\n" + sample),
		"apps/now.toml":      []byte("arknas = \"0.3.4\"\n" + sample),
		"apps/odd.toml":      []byte("arknas = \"soon\"\n" + sample),
		"apps/broken.toml":   []byte("title = "),
		"plugins/watch.toml": []byte("schema = 1\nid = \"watch\"\nname = \"Watch\"\nversion = \"1\"\nauthor = \"A\"\nabout = \"B\"\nimage = \"x/y:1\"\nbrandnew = 2\n"),
	}
	c, err := readB("x", "0.3.4", archive(t, files))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.apps) != 2 || len(c.plugins) != 0 {
		t.Errorf("%d apps, %d plugins", len(c.apps), len(c.plugins))
	}
	slices.Sort(c.newer)
	slices.Sort(c.skipped)
	if len(c.newer) != 3 || !strings.HasPrefix(c.newer[0], "apps/future.toml: needs a newer ArkNAS") || c.newer[1] != "apps/later.toml: needs ArkNAS 0.3.10" || !strings.HasPrefix(c.newer[2], "plugins/watch.toml: needs a newer ArkNAS") {
		t.Errorf("%q", c.newer)
	}
	if len(c.skipped) != 2 || !strings.HasPrefix(c.skipped[0], "apps/broken.toml") || !strings.HasPrefix(c.skipped[1], "apps/odd.toml: arknas is") {
		t.Errorf("%q", c.skipped)
	}
	// A build that isn't a system holds nothing back for its version.
	if c, _ := readB("x", "unknown", archive(t, files)); len(c.apps) != 3 || len(c.newer) != 2 {
		t.Errorf("%d apps, %q", len(c.apps), c.newer)
	}
	for _, v := range []struct {
		have, need string
		below      bool
	}{{"0.3.4", "0.3.5", true}, {"0.3.9", "0.3.10", true}, {"0.3.10", "0.3.9", false}, {"0.3.4", "0.3.4", false}, {"0.3", "0.3.0.1", true}, {"1.0", "0.9.9", false}, {"", "9", false}} {
		if older(v.have, v.need) != v.below {
			t.Errorf("older(%q, %q)", v.have, v.need)
		}
	}
}
