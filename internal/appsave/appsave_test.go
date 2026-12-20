package appsave

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/docker"
)

// toys are containers that write to their folders while they run.
type toys struct {
	us   []docker.Unit
	held []string
	log  []string
	made []string
	away string
}

func (d *toys) Units(context.Context) ([]docker.Unit, error) { return d.us, nil }
func (d *toys) Hold(_ context.Context, l []string) (func(), error) {
	d.held = append(d.held, l...)
	d.log = append(d.log, "stop "+strings.Join(l, " "))
	return func() { d.held = nil; d.log = append(d.log, "start") }, nil
}
func (d *toys) Files(u string) map[string]string { return map[string]string{"app.toml": u} }
func (d *toys) Again(_ context.Context, u string, _ map[string]string, _ string) error {
	d.made = append(d.made, u)
	return nil
}
func (d *toys) Ready(p string) error {
	if d.away != "" && strings.HasPrefix(p, d.away) {
		return errors.New("it's away")
	}
	return nil
}

// paper only notes what is packed.
type paper struct {
	d     *toys
	got   []string
	fails string
	slow  chan bool
	prev  []string // what each copy could take from the backup before
}

func (p *paper) Pack(ctx context.Context, from, to string, _ []string, _ func(int64)) (int64, string, string, error) {
	p.got = append(p.got, from)
	p.d.log = append(p.d.log, "pack "+from)
	if p.slow != nil {
		p.slow <- true
		<-ctx.Done()
		return 0, "", "", ctx.Err()
	}
	if from == p.fails {
		return 0, "", "", errors.New("no")
	}
	return 3, "sum", "", os.WriteFile(to, []byte("abc"), 0o600)
}
func (p *paper) Copy(ctx context.Context, from, dir, name, prev string, _ func(string, bool) bool, _ func(int64)) (Copied, error) {
	_, _, _, err := p.Pack(ctx, from, filepath.Join(dir, name), nil, nil)
	p.prev = append(p.prev, prev)
	return Copied{Bytes: 3, Written: 3, Files: 1}, err
}
func (p *paper) Bring(context.Context, string, string, func(int64)) error {
	return errors.New("not here")
}
func (p *paper) Check(context.Context, string, string) error { return nil }
func (p *paper) Unpack(context.Context, string, string, string, func(int64)) error {
	return errors.New("not here")
}

func TestBunches(t *testing.T) {
	u := func(n string, through string, fs ...string) docker.Unit {
		x := docker.Unit{Name: n, Title: n, Folders: fs, Runs: true}
		if through != "" {
			x.Through = []string{through}
		}
		return x
	}
	us := []docker.Unit{
		u("one", "", "/mnt/user/appdata/one", "/mnt/user/Films"),
		u("data", "", "/mnt/user/appdata/both/db"),
		u("page", "", "/mnt/cache/appdata/both", "/mnt/user/Films"),
		u("vpn", "", "/mnt/user/appdata/vpn"),
		u("peer", "vpn", "/mnt/user/appdata/peer"),
		u("browser", "", "/mnt/user/appdata", "/mnt/user"),
		u("left", "", "/mnt/user/appdata/left"),
		u("books", "", "/mnt/user/appdata/books"),
		u("books-db", "", "/mnt/user/appdata/books-db"),
	}
	us[len(us)-2].With, us[len(us)-1].With = []string{"books-db"}, []string{"books"} // an app and its database
	s := Usual
	s.Leave = []string{"left"}
	var l []string
	for _, b := range bunches(s, us) {
		n := []string{}
		for _, u := range b.units {
			n = append(n, u.Name)
		}
		slices.Sort(n)
		l = append(l, fmt.Sprint(n)+fmt.Sprint(b.parts))
	}
	want := []string{"[one][/mnt/user/appdata/one]", "[data page][/mnt/cache/appdata/both]", "[peer vpn][/mnt/user/appdata/peer /mnt/user/appdata/vpn]", "[browser][]", "[books books-db][/mnt/user/appdata/books /mnt/user/appdata/books-db]"}
	if strings.Join(l, " ") != strings.Join(want, " ") {
		t.Errorf("\n%q\n%q", l, want)
	}
}

func TestMake(t *testing.T) {
	for _, bad := range []string{"", "/mnt/user", "/mnt/user/appdata/x", "/mnt/cache/appdata", "/etc/x/y/z", "/mnt/user/../x/y"} {
		s := Usual
		s.On, s.To = true, bad
		if s.Valid() == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	root, _ := filepath.EvalSymlinks(t.TempDir())
	top = root
	defer func() { top = "/mnt/" }()
	for _, n := range []string{"a", "b"} {
		os.MkdirAll(filepath.Join(root, n), 0o755)
	}
	d := &toys{us: []docker.Unit{{Name: "a", Title: "a", Runs: true, Folders: []string{root + "/a"}}, {Name: "b", Title: "b", Runs: true, Folders: []string{root + "/b"}}}}
	p := &paper{d: d}
	now := time.Date(2026, 3, 1, 3, 0, 0, 0, time.Local)
	var told []Last
	m := &Manager{File: filepath.Join(root, "set"), Persist: func() error { return nil }, Boxes: d, Tar: p, Files: p, Now: func() time.Time { return now }, Told: func(r Last) { told = append(told, r) }, Server: func() (string, []byte, error) { return "x.arknas", []byte("all"), nil }}
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	// The folders of the test aren't below /mnt, which the pages wouldn't take.
	m.set = Settings{On: true, When: "0 3 * * *", To: root + "/to/x", Keep: 2, Share: "appdata", Also: []string{root + "/a", root + "/b"}, Server: true}
	step := func(string, int64, int64) {}
	ids := func() (out []string) {
		ds, _ := os.ReadDir(m.set.To)
		for _, d := range ds {
			out = append(out, d.Name()[8:10])
		}
		return out
	}
	os.MkdirAll(m.set.To+"/2026-02-01_030000.part", 0o700) // of a power cut
	os.MkdirAll(m.set.To+"/holiday pictures", 0o700)       // of somebody else
	for i := range 4 {
		now = now.AddDate(0, 0, 1)
		if err := m.Make(t.Context(), true, step); err != nil {
			t.Fatal(i, err)
		}
	}
	if x := strings.Join(ids(), " "); x != "04 05 pi" {
		t.Error("kept:", x)
	}
	a, _ := os.Stat(m.set.To + "/2026-03-04_030000/x.arknas")
	b, _ := os.Stat(m.set.To + "/2026-03-05_030000/x.arknas")
	if a == nil || b == nil || !os.SameFile(a, b) {
		t.Error("the same settings were written again")
	}
	// The first copy has nothing before it; each later one takes what didn't change from the one before.
	if p.prev[0] != "" || p.prev[2] != "../2026-03-02_030000/001-a" || p.prev[3] != "../2026-03-02_030000/002-b" {
		t.Error(p.prev)
	}
	if x := strings.Join(d.log[:6], ", "); x != "stop a, pack "+root+"/a, start, stop b, pack "+root+"/b, start" {
		t.Error(x)
	}
	p.fails = root + "/b"
	now = now.AddDate(0, 0, 1)
	if err := m.Make(t.Context(), true, step); err == nil || len(d.held) > 0 {
		t.Error(err, d.held)
	}
	if x := strings.Join(ids(), " "); x != "04 05 pi" {
		t.Error("a failed one has changed what is there:", x)
	}
	if len(told) != 5 || told[3].Error != "" || told[4].Error == "" {
		t.Error(told)
	}
	// Storage is closed while it works.
	p.fails, p.slow = "", make(chan bool)
	end := make(chan error)
	go func() { end <- m.Make(context.Background(), true, step) }()
	<-p.slow
	var back func()
	var err error
	go func() { back, err = m.Leave(); end <- err }()
	for range 2 {
		if e := <-end; e != nil && !errors.Is(e, errLeft) {
			t.Error(e)
		}
	}
	if len(d.held) > 0 || m.Make(t.Context(), false, step) == nil {
		t.Error("it goes on while storage is closed")
	}
	back()
	if err := m.Remove("../a"); err == nil {
		t.Error("something else was deleted")
	}
	if err := m.Remove("2026-03-04_030000"); err != nil || strings.Join(ids(), " ") != "05 pi" {
		t.Error(err, ids())
	}
}

func TestSkipping(t *testing.T) {
	f := skipping([]string{"cache", "*.log", "/mnt/docker/plex/Library/Transcode"}, "/mnt/docker/plex")
	for rel, want := range map[string]bool{"cache": true, "a/b/cache": true, "a/x.log": true, "x.log": true, "Library/Transcode": true,
		"Library/Transcode/x": false, "Library/Transcoder": false, "cached": false, "Library": false} {
		if f(rel, true) != want {
			t.Error(rel, !want)
		}
	}
	if skipping(nil, "/mnt/docker/plex") != nil {
		t.Error("a test for nothing")
	}
}

func TestDue(t *testing.T) {
	now := time.Date(2026, 3, 1, 2, 59, 0, 0, time.Local)
	m := &Manager{Now: func() time.Time { return now }, set: Settings{On: true, When: "0 3 * * *"}}
	n := 0
	for range 24 * 60 * 2 * 3 {
		if m.Due() {
			n++
		}
		now = now.Add(30 * time.Second)
	}
	if n != 3 {
		t.Error(n, "times in three days")
	}
	now = now.AddDate(0, 0, 4)
	if m.Due() {
		t.Error("it's made up for after the clock was set")
	}
}

func TestDamaged(t *testing.T) {
	to := t.TempDir()
	id := "2026-03-04_030000"
	os.MkdirAll(filepath.Join(to, id), 0o700)
	for _, x := range []string{``, `{}`, `{"id":"2026-03-04_030000","version":3}`,
		`{"id":"2026-03-04_030000","version":2,"parts":[{"path":"/mnt/user/a/x","file":"001-x.tar.zst"}]}`,
		`{"id":"2026-03-04_030000","version":2,"parts":[{"path":"/mnt/user/a/x","file":".."}]}`,
		`{"id":"2026-03-04_030000","version":1,"parts":[{"path":"/mnt/user/a/x","file":"001-x"}]}`,
		`{"id":"2026-03-04_030000","version":1,"parts":[{"path":"/etc/x/y","file":"001-x.tar.zst"}]}`,
		`{"id":"2026-03-04_030000","version":1,"parts":[{"path":"/mnt/user/../../etc/x","file":"001-x.tar.zst"}]}`,
		`{"id":"2026-03-04_030000","version":1,"parts":[{"path":"/mnt/user/a/x","file":"../x.tar.zst"}]}`,
		`{"id":"2026-03-04_030000","version":1,"units":[{"name":"a","parts":[3]}]}`} {
		os.WriteFile(filepath.Join(to, id, index), []byte(x), 0o600)
		if b, err := read(to, id); err == nil {
			t.Error("taken:", x, b)
		}
	}
}

// The containers' own folders are where Docker keeps App files, also on a pool's top folder,
// unless a share was chosen on purpose.
func TestFrom(t *testing.T) {
	u := docker.Unit{Name: "comfy", Folders: []string{"/mnt/docker/comfy", "/mnt/docker/comfy/models", "/mnt/data/Video", "/mnt/docker", "/mnt/user/appdata/comfy"}}
	in := func(s Settings) (out []bool) {
		for _, f := range s.takes(u).Folders {
			out = append(out, f.In && f.Own)
		}
		return out
	}
	s := Settings{Share: "appdata"} // as every server had it
	s.From = s.from("/mnt/docker")
	if s.From != "/mnt/docker" || !slices.Equal(in(s), []bool{true, true, false, false, false}) {
		t.Error(s.From, in(s))
	}
	s = Usual
	s.From = s.from("")
	if s.From != "/mnt/user/appdata" || !slices.Equal(in(s), []bool{false, false, false, false, true}) {
		t.Error(s.From, in(s))
	}
	s = Settings{Share: "apps"} // chosen
	s.From = s.from("/mnt/docker")
	if s.From != "/mnt/user/apps" || slices.Contains(in(s), true) {
		t.Error(s.From, in(s))
	}
	s = Settings{Share: "", Skip: []string{"/mnt/docker/comfy/models"}}
	s.From = s.from("/mnt/docker")
	if f := s.takes(u).Folders[1]; f.In || !f.Own {
		t.Errorf("left out: %+v", f)
	}
	// The backups can't be in what is backed up.
	s = Settings{When: "0 3 * * *", Keep: 1, To: "/mnt/docker/backups"}
	s.From = s.from("/mnt/docker")
	if s.Valid() == nil {
		t.Error("backups in the App files")
	}
}

func TestSized(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "a"), make([]byte, 1000), 0o600)
	os.MkdirAll(filepath.Join(d, "b"), 0o700)
	os.WriteFile(filepath.Join(d, "b", "c"), make([]byte, 24), 0o600)
	now := time.Now()
	m := &Manager{Now: func() time.Time { return now }}
	if got := m.sized([]string{d}); len(got) != 0 {
		t.Error("counted on the page's time", got)
	}
	for range 500 {
		if got := m.sized([]string{d}); got[d] == 1024 {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Error("not counted")
}
