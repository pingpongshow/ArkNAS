package files

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSize(t *testing.T) {
	m := room(t, "disk1/Films/a/1", "disk1/Films/a/2", "cache/Films/a/3", "cache/Films/b", "user/Films/a/1", "user0/Films/a/1", "disk2/Other/", "disk2/.arknas-x")
	v, err := m.Size(ctx, []string{m.Root + "/user/Films/a"}, time.Minute)
	if err != nil || v.Files != 3 || v.Folders != 1 || len(v.On) != 2 || v.On[0].Name != "cache" || v.On[1].Files != 2 || v.Bytes != v.On[0].Bytes+v.On[1].Bytes {
		t.Errorf("%+v %v", v, err)
	}
	if v, err := m.Size(ctx, []string{m.Root + "/disk1/Films"}, time.Minute); err != nil || v.Files != 2 || v.Folders != 2 || len(v.On) != 0 {
		t.Errorf("%+v %v", v, err)
	}
	if v, err := m.Size(ctx, []string{m.Root + "/disk1/Films"}, -1); err != nil || !v.Part {
		t.Errorf("%+v %v", v, err)
	}
	for _, p := range []string{m.Root, "/etc"} {
		if _, err := m.Size(ctx, []string{p}, time.Minute); err == nil {
			t.Error(p)
		}
	}
	d, err := m.Detail(ctx, m.Root+"/user/Films/a")
	if err != nil || d.Share != "Films" || strings.Join(d.On, " ") != "cache disk1" || d.Entry.Kind != "folder" || d.Gone {
		t.Errorf("%+v %v", d, err)
	}
}

func TestTwices(t *testing.T) {
	m := room(t, "cache/new/a/1", "cache/new/a/b/2", "cache/new/a/only", "disk1/to/a/1", "disk1/to/a/b/2", "disk1/to/a/other")
	v, more, late, err := m.Twices(ctx, []string{m.Root + "/cache/new/a"}, m.Root+"/disk1/to", time.Minute)
	if err != nil || more != 0 || late || len(v) != 2 || v[0].Name != "a/1" || v[1].Name != "a/b/2" || v[0].ThereKind != "file" || v[0].ThereTime.IsZero() {
		t.Errorf("%+v %v", v, err)
	}
	if j := m.does(t, Order{What: "copy", From: []string{"cache/new/a"}, To: "disk1/to", Clash: "skip", Each: map[string]string{"a/1": "both", "a/b/2": "replace"}}); j.Skipped != 0 || j.Bad != 0 {
		t.Errorf("%+v", j)
	}
	if got := m.tree(); !strings.Contains(got, "disk1/to/a/1 (2)=1") {
		t.Error(got)
	}
	if _, err := m.Start(Order{What: "copy", From: []string{m.Root + "/cache/new/a"}, To: m.Root + "/disk1/to", Clash: "skip", Each: map[string]string{"a/1": "x"}}); err == nil {
		t.Error("an unknown way")
	}
}

func TestVersions(t *testing.T) {
	m := room(t, "user/Films/a/1", "vault/Films/a/1", "vault/Films/.zfs/snapshot/old/a/1", "vault/Films/.zfs/snapshot/new/a/1", "vault/.zfs/snapshot/whole/Films/", "fast/Films/a/1", "fast/.snapshots/Films.2026/a/1", "fast/.snapshots/7/snapshot/Films/a/1", "fast/.snapshots/Filmsother/a/1")
	at := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	os.Chtimes(m.Root+"/vault/Films/.zfs/snapshot/old/a/1", at, at)
	v, err := m.Versions(ctx, m.Root+"/user/Films/a/1")
	if err != nil || len(v) != 4 {
		t.Fatalf("%+v %v", v, err)
	}
	got := map[string]Version{}
	for _, x := range v {
		got[x.Snapshot] = x
	}
	if got["old"].Path != m.Root+"/vault/Films/.zfs/snapshot/old/a/1" || got["old"].At != m.Root+"/vault/Films" || v[3].Snapshot != "old" || !got["Films.2026"].Btrfs || got["7"].Path != m.Root+"/fast/.snapshots/7/snapshot/Films/a/1" {
		t.Errorf("%+v", v)
	}
	if v, err := m.Versions(ctx, got["old"].Path); err != nil || len(v) != 0 {
		t.Errorf("%+v %v", v, err)
	}
	// A former state can be copied beside the present one, and isn't a second view of it.
	if j := m.does(t, Order{What: "copy", From: []string{"vault/Films/.zfs/snapshot/old/a/1"}, To: "user/Films/a", Clash: "both"}); j.Bad != 0 || !strings.Contains(m.tree(), "user/Films/a/1 (2)=1") {
		t.Errorf("%+v\n%s", j, m.tree())
	}
	if !former("fast/.snapshots/7") || former("fast/.snapshots") || former("fast/x.snapshots/7") {
		t.Error("former")
	}
}

func TestFind(t *testing.T) {
	m := room(t, "cache/F/Summer film.MKV", "cache/F/a/b/summer.jpg", "cache/F/a/Winter/", "cache/F/l -> /etc", "cache/.arknas-x/summer")
	find := func(q Query) string {
		q.Path = m.Root + "/cache"
		h, err := m.Find(q)
		if err != nil {
			t.Fatal(err)
		}
		for h.Busy {
			time.Sleep(time.Millisecond)
			if h, err = m.Hits(h.ID, 0); err != nil {
				t.Fatal(err)
			}
		}
		out := []string{}
		for _, x := range h.List {
			out = append(out, filepath.Base(x.Path))
		}
		return strings.Join(out, ",")
	}
	for want, q := range map[string]Query{
		"Summer film.MKV,summer.jpg": {Name: "SUMMER"},
		"Summer film.MKV":            {Name: "film summer"},
		"summer.jpg":                 {Kind: "picture"},
		"Winter":                     {Kind: "folder", Name: "w"},
		"":                           {Name: "summer", Until: time.Now().AddDate(-1, 0, 0)},
		"Summer film.MKV,":           {Name: "*.mkv"},
	} {
		if got := find(q); got != strings.TrimSuffix(want, ",") {
			t.Errorf("%+v: %s", q, got)
		}
	}
	if got := find(Query{Least: 18}); got != "summer.jpg" && got != "Summer film.MKV,summer.jpg" {
		t.Error(got)
	}
	for _, q := range []Query{{Path: m.Root, Name: "x"}, {Path: m.Root + "/cache"}, {Path: m.Root + "/cache", Kind: "x"}, {Path: m.Root + "/cache", Name: "[*"}} {
		if _, err := m.Find(q); err == nil {
			t.Errorf("%+v", q)
		}
	}
	if _, err := m.Hits("none", 0); err == nil {
		t.Error("a search that isn't there")
	}
	if h, err := m.Hits("7", 99); err != nil || len(h.List) != 0 {
		t.Error(h, err)
	}
}

func TestRights(t *testing.T) {
	for _, c := range []struct {
		r        Rights
		old, new uint32
		folder   bool
	}{
		{Rights{Own: "write", Ours: "read", Others: "none"}, 0o777, 0o750, true},
		{Rights{Own: "write", Ours: "read", Others: "none"}, 0o666, 0o640, false},
		{Rights{Own: "write", Ours: "read", Others: "none"}, 0o700, 0o750, false},
		{Rights{Others: "read"}, 0o2750, 0o2755, true},
		{Rights{Others: "read"}, 0o4640, 0o644, false},
	} {
		x, err := c.r.read()
		if err != nil {
			t.Fatal(err)
		}
		if got := x.mode(c.old, c.folder); got != c.new {
			t.Errorf("%+v %o: %o", c.r, c.old, got)
		}
	}
	for _, r := range []*Rights{nil, {}, {Own: "x"}, {Owner: "nobody-like-this"}, {Inside: true}} {
		if _, err := r.read(); err == nil {
			t.Errorf("%+v", r)
		}
	}
	m := room(t, "user/Films/a/1", "user/Films/l -> /etc")
	j := m.does(t, Order{What: "rights", From: []string{"user/Films"}, Rights: &Rights{Ours: "write", Others: "none", Inside: true}})
	i, _ := os.Stat(m.Root + "/user/Films/a/1")
	k, _ := os.Stat(m.Root + "/user/Films/a")
	if j.Bad != 0 || j.Files != 4 || j.Changed != 3 || i.Mode().Perm() != 0o660 || k.Mode().Perm() != 0o770 {
		t.Errorf("%+v %v %v", j, i.Mode(), k.Mode())
	}
	if len(m.Names().Groups) == 0 {
		t.Error("no groups")
	}
}

func TestPack(t *testing.T) {
	m := room(t, "cache/F/a/1.txt", "cache/F/a/b/2", "cache/F/a/empty/", "cache/F/l -> /etc/passwd", "cache/out/")
	if j := m.does(t, Order{What: "pack", From: []string{"cache/F"}, To: "cache/out", Name: "F.zip"}); j.Bad != 0 || j.State != "done" || j.Files == 0 {
		t.Fatalf("%+v", j)
	}
	if j := m.does(t, Order{What: "unpack", From: []string{"cache/out/F.zip"}, To: "cache/out", Name: "new", Clash: "skip"}); j.Bad != 0 || j.Files != j.All || j.Bytes != j.AllBytes {
		t.Fatalf("%+v", j)
	}
	for f, want := range map[string]string{"cache/out/new/F/a/1.txt": "cache/F/a/1.txt", "cache/out/new/F/a/b/2": "cache/F/a/b/2"} {
		if b, err := os.ReadFile(m.Root + "/" + f); err != nil || string(b) != want {
			t.Error(f, string(b), err)
		}
	}
	if i, err := os.Stat(m.Root + "/cache/out/new/F/a/empty"); err != nil || !i.IsDir() {
		t.Error("the empty folder", err)
	}
	if j := m.does(t, Order{What: "unpack", From: []string{"cache/out/F.zip"}, To: "cache/out", Name: "new", Clash: "skip"}); j.Skipped != 2 || j.Bad != 0 {
		t.Errorf("%+v", j)
	}
	if j := m.does(t, Order{What: "pack", From: []string{"cache/F"}, To: "cache/out", Name: "F.zip"}); j.Bad != 0 || !strings.Contains(m.tree(), "F (2).zip") {
		t.Errorf("%+v", j)
	}
}

// Nothing in an archive may get out of the folder.
func TestUnpackStaysInside(t *testing.T) {
	m := room(t, "cache/out/way -> ../../disk1", "disk1/safe")
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, n := range []string{"../up", "/root", "a/../../up", "..\\up", "way/in", ".arknas-x/y", "good"} {
		w, _ := z.Create(n)
		w.Write([]byte("x"))
	}
	h := &zip.FileHeader{Name: "link"}
	h.SetMode(os.ModeSymlink | 0o777)
	w, _ := z.CreateHeader(h)
	w.Write([]byte("/etc/passwd"))
	z.Close()
	os.WriteFile(m.Root+"/cache/x.zip", b.Bytes(), 0o644)
	j := m.does(t, Order{What: "unpack", From: []string{"cache/x.zip"}, To: "cache/out", Clash: "replace"})
	if got := m.tree(); got != "cache/out/good=x cache/out/way>../../disk1 cache/x.zip="+filepath.Base(b.String())+" disk1/safe=safe" || j.Bad != 7 {
		t.Errorf("%s\n%+v", got, j)
	}
	os.WriteFile(m.Root+"/cache/bad.zip", []byte("no archive"), 0o644)
	if j := m.does(t, Order{What: "unpack", From: []string{"cache/bad.zip"}, To: "cache/out", Clash: "skip"}); j.State != "stopped" {
		t.Errorf("%+v", j)
	}
	if western("\x84rger") != "ärger" || western("ärger") != "ärger" || len([]rune(dos)) != 128 {
		t.Error("old names", western("\x84rger"), len([]rune(dos)))
	}
}

func TestSmall(t *testing.T) {
	m := room(t, "cache/x", "cache/no.jpg")
	p := image.NewRGBA(image.Rect(0, 0, 1000, 500))
	for y := range 500 {
		for x := range 1000 {
			p.SetRGBA(x, y, color.RGBA{uint8(255 * (x / 500)), 0, 0, 255})
		}
	}
	var j, g bytes.Buffer
	jpeg.Encode(&j, p, nil)
	png.Encode(&g, p)
	// The camera was turned by a quarter.
	exif := "\xff\xe1\x00\x22Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00"
	side := append([]byte("\xff\xd8"+exif), j.Bytes()[2:]...)
	for n, c := range map[string]struct {
		b    []byte
		w, h int
	}{"a.jpg": {j.Bytes(), 320, 160}, "b.png": {g.Bytes(), 320, 160}, "c.jpg": {side, 160, 320}} {
		os.WriteFile(m.Root+"/cache/"+n, c.b, 0o644)
		for range 2 {
			b, err := m.Small(ctx, m.Root+"/cache/"+n, 0)
			if err != nil {
				t.Fatal(n, err)
			}
			if i, err := jpeg.Decode(bytes.NewReader(b)); err != nil || i.Bounds().Dx() != c.w || i.Bounds().Dy() != c.h {
				t.Error(n, err, i.Bounds())
			}
		}
	}
	if len(m.small.order) != 3 {
		t.Error(m.small.order)
	}
	if _, err := m.Small(ctx, m.Root+"/cache/no.jpg", 0); err == nil {
		t.Error("a picture of nothing")
	}
	var s thumbs
	for _, k := range []string{"a", "b", "a", "c"} {
		s.get("a")
		s.put(k, make([]byte, 10<<20))
	}
	if s.get("b") != nil || s.get("a") == nil || s.get("c") == nil || s.bytes != 20<<20 {
		t.Error(s.order, s.bytes)
	}
}
