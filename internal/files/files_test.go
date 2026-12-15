package files

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func init() { testingOn() }

var ctx = context.Background()

// room makes files: a name that ends with "/" is a folder, and "a -> b" a link.
func room(t *testing.T, names ...string) *Manager {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		n, to, link := strings.Cut(n, " -> ")
		p := filepath.Join(d, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		switch {
		case link:
			err = os.Symlink(to, p)
		case strings.HasSuffix(n, "/"):
			err = os.MkdirAll(p, 0o755)
		default:
			err = os.WriteFile(p, []byte(n), 0o640)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return &Manager{Root: d, Shares: "user", Log: func(s string) { t.Log(s) }}
}

func (m *Manager) tree() string {
	var out []string
	filepath.Walk(m.Root, func(p string, i os.FileInfo, err error) error {
		if i.Mode().IsRegular() {
			b, _ := os.ReadFile(p)
			out = append(out, strings.TrimPrefix(p, m.Root+"/")+"="+filepath.Base(string(b)))
		} else if i.Mode()&os.ModeSymlink != 0 {
			to, _ := os.Readlink(p)
			out = append(out, strings.TrimPrefix(p, m.Root+"/")+">"+to)
		} else if in, _ := os.ReadDir(p); len(in) == 0 {
			out = append(out, strings.TrimPrefix(p, m.Root+"/")+"/")
		}
		return nil
	})
	return strings.Join(out, " ")
}

func (m *Manager) does(t *testing.T, o Order) Job {
	t.Helper()
	for i := range o.From {
		o.From[i] = m.Root + "/" + o.From[i]
	}
	if o.To != "" {
		o.To = m.Root + "/" + o.To
	}
	j, err := m.Start(o)
	if err != nil {
		t.Fatal(err)
	}
	for range 500 {
		for _, x := range m.Jobs() {
			if x.ID == j.ID && !x.Ended.IsZero() {
				return x
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("it doesn't end")
	return *j
}

func TestList(t *testing.T) {
	m := room(t, "user/Films/b", "user/Films/A/", "user/Films/l -> /etc", "cache/.arknas-docker/x", "cache/y", ".hidden/")
	v, err := m.List(ctx, m.Root+"/user/Films/")
	if err != nil || len(v.Entries) != 3 || v.Entries[0].Kind != "folder" || v.Entries[1].Bytes != 12 || v.Entries[1].Mode != "rw-r-----" || v.Entries[2].To != "/etc" || v.Free == 0 {
		t.Errorf("%+v %v", v, err)
	}
	if v, err := m.List(ctx, m.Root); err != nil || len(v.Entries) != 2 || !v.Entries[0].Share {
		t.Errorf("%+v %v", v, err)
	}
	if v, err := m.List(ctx, m.Root+"/cache"); err != nil || len(v.Entries) != 1 {
		t.Errorf("%+v %v", v, err)
	}
	for _, p := range []string{"/etc", m.Root + "/../etc", m.Root + "/user/Films/l", m.Root + "/cache/.arknas-docker", m.Root + "/no", m.Root + "/cache/y"} {
		if _, err := m.List(ctx, p); err == nil {
			t.Error(p, "was shown")
		}
	}
}

func TestCarry(t *testing.T) {
	files := []string{"cache/Media/a/1.txt", "cache/Media/a/b/2", "cache/Media/a/l -> /etc/passwd", "cache/Media/a/empty/", "disk1/Media/a/1.txt"}
	for _, c := range []struct{ what, clash, want string }{
		{"copy", "skip", "cache/Media/a/1.txt=1.txt cache/Media/a/b/2=2 cache/Media/a/empty/ cache/Media/a/l>/etc/passwd disk1/Media/a/1.txt=OLD disk1/Media/a/b/2=2 disk1/Media/a/empty/ disk1/Media/a/l>/etc/passwd"},
		{"copy", "replace", "cache/Media/a/1.txt=1.txt cache/Media/a/b/2=2 cache/Media/a/empty/ cache/Media/a/l>/etc/passwd disk1/Media/a/1.txt=1.txt disk1/Media/a/b/2=2 disk1/Media/a/empty/ disk1/Media/a/l>/etc/passwd"},
		{"copy", "both", "cache/Media/a/1.txt=1.txt cache/Media/a/b/2=2 cache/Media/a/empty/ cache/Media/a/l>/etc/passwd disk1/Media/a/1 (2).txt=1.txt disk1/Media/a/1.txt=OLD disk1/Media/a/b/2=2 disk1/Media/a/empty/ disk1/Media/a/l>/etc/passwd"},
		{"move", "skip", "cache/Media/a/1.txt=1.txt disk1/Media/a/1.txt=OLD disk1/Media/a/b/2=2 disk1/Media/a/empty/ disk1/Media/a/l>/etc/passwd"},
		{"move", "replace", "cache/Media/ disk1/Media/a/1.txt=1.txt disk1/Media/a/b/2=2 disk1/Media/a/empty/ disk1/Media/a/l>/etc/passwd"},
	} {
		m := room(t, files...)
		os.WriteFile(m.Root+"/disk1/Media/a/1.txt", []byte("OLD"), 0o600)
		j := m.does(t, Order{What: c.what, From: []string{"cache/Media/a"}, To: "disk1/Media", Clash: c.clash})
		if got := m.tree(); got != c.want || j.State != "done" || j.Bad != 0 || j.Files != j.All || j.Bytes != j.AllBytes {
			t.Errorf("%s %s:\n%s\n%s\n%+v", c.what, c.clash, got, c.want, j)
		}
	}
}

func TestKeepsDetails(t *testing.T) {
	m := room(t, "cache/x/f", "disk1/y/")
	at := time.Date(2001, 2, 3, 4, 5, 6, 789000000, time.UTC)
	f := m.Root + "/cache/x/f"
	os.Chmod(f, 0o751)
	os.Truncate(f, 30<<20) // mostly a hole
	h, _ := os.OpenFile(f, os.O_WRONLY, 0)
	h.WriteAt([]byte("end"), 30<<20-3)
	h.Close()
	os.Chtimes(f, at, at)
	os.Chtimes(m.Root+"/cache/x", at, at)
	if j := m.does(t, Order{What: "copy", From: []string{"cache/x"}, To: "disk1/y", Clash: "skip"}); j.Bytes != 30<<20 || j.Bad != 0 {
		t.Errorf("%+v", j)
	}
	a, _ := os.ReadFile(f)
	b, _ := os.ReadFile(m.Root + "/disk1/y/x/f")
	i, err := os.Stat(m.Root + "/disk1/y/x/f")
	if err != nil || string(a) != string(b) || i.Mode().Perm() != 0o751 || !i.ModTime().Equal(at) {
		t.Error(err, i.Mode(), i.ModTime(), len(b))
	}
	if i, _ := os.Stat(m.Root + "/disk1/y/x"); !i.ModTime().Equal(at) {
		t.Error("the folder's time", i.ModTime())
	}
}

func TestRefused(t *testing.T) {
	m := room(t, "user/Films/a/b/c", "disk1/Films/a/b/c", "cache/Other/z", "cache/Other/l -> /tmp", "user/appdata/x", "disks/Stick/q")
	for _, o := range []Order{
		{What: "copy", From: []string{"user/Films/a"}, To: "user/Films/a/b", Clash: "skip"},
		{What: "copy", From: []string{"user/Films/a"}, To: "disk1/Films", Clash: "replace"},
		{What: "move", From: []string{"disk1/Films/a"}, To: "user/Films/a", Clash: "replace"},
		{What: "move", From: []string{"user/Films"}, To: "cache/Other", Clash: "skip"},
		{What: "remove", From: []string{"user/Films"}, To: "", Clash: ""},
		{What: "remove", From: []string{"disk1"}, To: "", Clash: ""},
		{What: "remove", From: []string{"disks/Stick"}, To: "", Clash: ""},
		{What: "copy", From: []string{"disk1"}, To: "cache/Other", Clash: "skip"},
		{What: "copy", From: []string{"cache/Other/z"}, To: "user", Clash: "skip"},
		{What: "copy", From: []string{"cache/Other/z"}, To: "disks", Clash: "skip"},
		{What: "copy", From: []string{"user/Films/a"}, To: "cache/Other/l", Clash: "skip"},
		{What: "copy", From: []string{"user/Films/a"}, To: "cache/Other", Clash: "maybe"},
		{What: "move", From: []string{"user/Films/a"}, To: "user/Films", Clash: "skip"},
		{What: "repair", From: []string{"user/appdata"}, To: "", Clash: ""},
		{What: "repair", From: []string{"disks/Stick/q"}, To: "", Clash: ""},
		{What: "dance", From: []string{"user/Films/a"}, To: "", Clash: ""},
	} {
		was := fmt.Sprint(o)
		for i := range o.From {
			o.From[i] = m.Root + "/" + o.From[i]
		}
		if o.To != "" {
			o.To = m.Root + "/" + o.To
		}
		if _, err := m.Start(o); err == nil {
			t.Error("not refused:", was)
		}
	}
	// A copy next to the original gets another name.
	if j := m.does(t, Order{What: "copy", From: []string{"user/Films/a"}, To: "user/Films", Clash: "skip"}); j.Bad != 0 || !strings.Contains(m.tree(), "user/Films/a (2)/b/c=c") {
		t.Errorf("%+v %s", j, m.tree())
	}
}

func TestRemoveAndRepair(t *testing.T) {
	m := room(t, "user/Films/a/b", "user/Films/a/l -> ../../../disk1", "disk1/keep", "user/Films/c/run")
	if j := m.does(t, Order{What: "remove", From: []string{"user/Films/a"}}); j.Bad != 0 || m.tree() != "disk1/keep=keep user/Films/c/run=run" {
		t.Errorf("%+v %s", j, m.tree())
	}
	os.Chmod(m.Root+"/user/Films/c/run", 0o700)
	j := m.does(t, Order{What: "look", From: []string{"user/Films"}})
	if i, _ := os.Stat(m.Root + "/user/Films/c/run"); j.Changed != 3 || i.Mode().Perm() != 0o700 {
		t.Errorf("%+v", j)
	}
	if os.Getuid() == 0 {
		j := m.does(t, Order{What: "repair", From: []string{"user/Films"}})
		v, _ := m.List(ctx, m.Root+"/user/Films/c")
		if e := v.Entries[0]; j.Bad != 0 || e.Mode != "rwxrwxrwx" || (e.Owner != "99" && e.Owner != "nobody") {
			t.Errorf("%+v %+v", j, e)
		}
		if j := m.does(t, Order{What: "look", From: []string{"user/Films"}}); j.Changed != 0 {
			t.Errorf("%+v", j)
		}
	}
}

type slow struct {
	n     int
	wait  chan bool
	begun chan bool
}

func (s *slow) Read(b []byte) (int, error) {
	if s.n == 0 {
		close(s.begun)
		<-s.wait
		return 0, io.EOF
	}
	s.n--
	return copy(b, "data"), nil
}

func TestPut(t *testing.T) {
	m := room(t, "user/Films/a.txt")
	at := m.Root + "/user/Films/a.txt"
	if _, err := m.Put(ctx, at, "", strings.NewReader("x")); err != ErrThere {
		t.Error(err)
	}
	if n, err := m.Put(ctx, at, "both", strings.NewReader("new")); n != "a (2).txt" || err != nil {
		t.Error(n, err)
	}
	if _, err := m.Put(ctx, at, "replace", strings.NewReader("other")); err != nil {
		t.Error(err)
	}
	if i, _ := os.Stat(at); i.Mode().Perm() != 0o640 {
		t.Error("the rights changed", i.Mode())
	}
	if _, err := m.Put(ctx, at, "replace", io.MultiReader(strings.NewReader("half"), broken{})); err == nil {
		t.Error("it was cut off")
	}
	if got := m.tree(); got != "user/Films/a (2).txt=new user/Films/a.txt=other" {
		t.Error(got)
	}
	for _, p := range []string{"/user/new", "/new", "/user/Films/no/x", "/user/Films/.."} {
		if _, err := m.Put(ctx, m.Root+p, "", strings.NewReader("x")); err == nil {
			t.Error(p)
		}
	}
	// Storage is stopped while something arrives.
	s := &slow{3, make(chan bool), make(chan bool)}
	bad := make(chan error)
	go func() { _, err := m.Put(ctx, m.Root+"/user/Films/late", "", s); bad <- err }()
	<-s.begun
	left := make(chan func())
	go func() { back, _ := m.Leave([]string{m.Root + "/disk1"}); left <- back }()
	time.Sleep(20 * time.Millisecond)
	if _, err := m.List(ctx, m.Root+"/user/Films"); err != errLeft {
		t.Error(err)
	}
	close(s.wait)
	if err := <-bad; err != errLeft {
		t.Error(err)
	}
	(<-left)()
	if v, err := m.List(ctx, m.Root+"/user/Films"); err != nil || len(v.Entries) != 2 {
		t.Error(v, err)
	}
}

type broken struct{}

func (broken) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestNames(t *testing.T) {
	m := room(t, "user/Films/a", "user/Films/b", "user/Films/l -> a")
	if err := m.Rename(ctx, m.Root+"/user/Films/a", "b"); err != ErrThere {
		t.Error(err)
	}
	for _, n := range []string{"", "..", "x/y", "a\x00"} {
		if m.Rename(ctx, m.Root+"/user/Films/a", n) == nil || m.MakeFolder(ctx, m.Root+"/user/Films", n) == nil {
			t.Errorf("%q", n)
		}
	}
	if m.Rename(ctx, m.Root+"/user/Films", "x") == nil || m.MakeFolder(ctx, m.Root+"/user", "x") == nil {
		t.Error("shares have a page of their own")
	}
	if err := m.Rename(ctx, m.Root+"/user/Films/a", "c d"); err != nil {
		t.Error(err)
	}
	if _, err := m.Open(ctx, m.Root+"/user/Films/l"); err == nil {
		t.Error("it followed a link")
	}
	f, err := m.Open(ctx, m.Root+"/user/Films/c d")
	if err != nil || f.Size != 12 {
		t.Fatal(err)
	}
	f.Close()
	if len(m.open) != 0 {
		t.Error("something is still in use")
	}
}

func TestStop(t *testing.T) {
	var names []string
	for i := range 3000 {
		names = append(names, fmt.Sprintf("user/Films/a/%d/f", i))
	}
	m := room(t, append(names, "cache/x/")...)
	j, err := m.Start(Order{What: "copy", From: []string{m.Root + "/user/Films/a"}, To: m.Root + "/cache/x", Clash: "skip"})
	k, _ := m.Start(Order{What: "count", From: []string{m.Root + "/user/Films/a"}})
	if err != nil {
		t.Fatal(err)
	}
	m.Stop(k.ID)
	time.Sleep(30 * time.Millisecond)
	back, err := m.Leave([]string{m.Root + "/cache"})
	if err != nil {
		t.Fatal(err)
	}
	back()
	all := m.Jobs()
	i := slices.IndexFunc(all, func(x Job) bool { return x.ID == j.ID })
	if all[i].State != "stopped" || all[0].State != "stopped" || strings.Contains(m.tree(), "arknas-part") {
		t.Errorf("%+v", all)
	}
}

func TestSparse(t *testing.T) {
	d := t.TempDir()
	in, out := filepath.Join(d, "in"), filepath.Join(d, "out")
	want := make([]byte, 5<<20+77)
	copy(want[1<<20+5:], "here")
	copy(want[len(want)-3:], "end")
	os.WriteFile(in, want, 0o600)
	a, _ := os.Open(in)
	b, _ := os.Create(out)
	n, err := sparse(b, a, int64(len(want)))
	if err != nil || n != int64(len(want)) {
		t.Fatal(n, err)
	}
	b.Truncate(n)
	if got, _ := os.ReadFile(out); !bytes.Equal(got, want) {
		t.Error("it isn't the same")
	}
	var u unix.Stat_t
	if unix.Stat(out, &u); u.Blocks*512 > 2<<20 {
		t.Errorf("%d bytes for a file that is mostly empty", u.Blocks*512)
	}
	a.Seek(0, 0)
	if n, err := sparse(b, a, int64(len(want))+9); err != io.EOF || n != int64(len(want)) {
		t.Error(n, err)
	}
}
