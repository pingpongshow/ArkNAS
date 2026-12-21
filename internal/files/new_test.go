package files

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func needTar(t *testing.T) {
	if bsdtar() == "" {
		t.Skip("bsdtar isn't there")
	}
}

// Archives of other kinds are made and read through bsdtar.
func TestOtherArchives(t *testing.T) {
	needTar(t)
	m := room(t, "cache/F/a/1.txt", "cache/F/a/b/2", "cache/F/a/empty/", "cache/F/l -> /etc/passwd", "cache/out/")
	for _, end := range []string{".7z", ".tar", ".tar.gz", ".tar.xz", ".tar.zst"} {
		name := "F" + end
		if j := m.does(t, Order{What: "pack", From: []string{"cache/F"}, To: "cache/out", Name: name}); j.Bad != 0 || j.State != "done" {
			if end == ".tar.zst" && strings.Contains(j.Why, "couldn't be made") {
				continue // the bsdtar of a Mac may not have zstd
			}
			t.Fatalf("%s: %+v", end, j)
		}
		v, err := m.Look(ctx, m.Root+"/cache/out/"+name)
		if err != nil {
			t.Fatal(end, err)
		}
		var got []string
		for _, e := range v.Entries {
			got = append(got, e.Name+":"+e.Kind)
		}
		slices.Sort(got)
		if want := "F/a/1.txt:file F/a/b/2:file F/a/b:folder F/a/empty:folder F/a:folder F:folder"; strings.Join(got, " ") != want {
			t.Errorf("%s: %s", end, strings.Join(got, " "))
		}
		dir := "new" + strings.ReplaceAll(end, ".", "-")
		if j := m.does(t, Order{What: "unpack", From: []string{"cache/out/" + name}, To: "cache/out", Name: dir, Clash: "skip"}); j.Bad != 0 || j.State != "done" || j.Files != 6 {
			t.Fatalf("%s: %+v", end, j)
		}
		for f, want := range map[string]string{"/F/a/1.txt": "cache/F/a/1.txt", "/F/a/b/2": "cache/F/a/b/2"} {
			if b, err := os.ReadFile(m.Root + "/cache/out/" + dir + f); err != nil || string(b) != want {
				t.Error(end, f, string(b), err)
			}
		}
		if i, err := os.Stat(m.Root + "/cache/out/" + dir + "/F/a/empty"); err != nil || !i.IsDir() {
			t.Error(end, "the empty folder", err)
		}
		// Only what was chosen, without the folders around it.
		if j := m.does(t, Order{What: "unpack", From: []string{"cache/out/" + name}, To: "cache/out", Only: []string{"F/a/b"}, Inside: "F/a", Clash: "skip"}); j.Bad != 0 || j.State != "done" {
			t.Fatalf("%s: %+v", end, j)
		}
		if b, err := os.ReadFile(m.Root + "/cache/out/b/2"); err != nil || string(b) != "cache/F/a/b/2" {
			t.Error(end, "only", string(b), err)
		}
		os.RemoveAll(m.Root + "/cache/out/b")
	}
	if _, err := m.Start(Order{What: "pack", From: []string{m.Root + "/cache/F"}, To: m.Root + "/cache/out", Name: "F.exe"}); err == nil {
		t.Error("an archive of an unknown kind")
	}
	if _, err := m.Start(Order{What: "unpack", From: []string{m.Root + "/cache/F/a/1.txt"}, To: m.Root + "/cache/out", Clash: "skip"}); err == nil {
		t.Error("unpacking what isn't an archive")
	}
	os.WriteFile(m.Root+"/cache/bad.7z", []byte("no archive at all, but long enough to be looked at"), 0o644)
	if j := m.does(t, Order{What: "unpack", From: []string{"cache/bad.7z"}, To: "cache/out", Clash: "skip"}); j.State != "stopped" {
		t.Errorf("%+v", j)
	}
	if _, err := m.Look(ctx, m.Root+"/cache/bad.7z"); err == nil {
		t.Error("looking into what isn't an archive")
	}
}

// Nothing in a tar archive may get out of the folder either.
func TestOtherStaysInside(t *testing.T) {
	needTar(t)
	m := room(t, "cache/out/", "disk1/safe", "src/good", "src/sub/x")
	os.Symlink("/etc/passwd", m.Root+"/src/link")
	os.Symlink("../../disk1", m.Root+"/src/way")
	// bsdtar keeps what it's told, also names that lead out.
	c := exec.Command(bsdtar(), "-cf", m.Root+"/cache/x.tar", "-P", "-C", m.Root+"/src", "good", "link", "way", "sub/x", "../disk1/safe")
	c.Env = append(os.Environ(), "COPYFILE_DISABLE=1")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	j := m.does(t, Order{What: "unpack", From: []string{"cache/x.tar"}, To: "cache/out", Clash: "replace"})
	got := m.tree()
	if !strings.Contains(got, "cache/out/good=good") || !strings.Contains(got, "cache/out/sub/x=x") || strings.Contains(got, "cache/out/link") || strings.Contains(got, "cache/out/way") || j.Bad != 3 {
		t.Errorf("%s\n%+v", got, j)
	}
	if b, _ := os.ReadFile(m.Root + "/disk1/safe"); string(b) != "disk1/safe" {
		t.Error("it got out")
	}
}

func TestMtree(t *testing.T) {
	e, ok := mtree(`./a/x\040y\134z.txt nlink=1 time=1797819416.838170000 mode=644 type=file size=12`)
	if !ok || e.Name != `./a/x y\z.txt` || e.Kind != "file" || e.Bytes != 12 || e.Time.Unix() != 1797819416 || e.Time.Nanosecond() != 838170000 {
		t.Errorf("%+v", e)
	}
	if _, ok := mtree("#mtree"); ok {
		t.Error("a remark")
	}
	take := chooser([]string{"a/b"}, "a")
	for in, want := range map[string]string{"a/b/c": "b/c", "a/b/": "b/", "a/bc": "", "x/a/b": "", "./a/b/d": "b/d"} {
		if got, ok := take(in); got != want || ok != (want != "") {
			t.Error(in, got, ok)
		}
	}
	if ArchiveBase("Films.tar.gz") != "Films" || !IsArchive("a.RAR") || IsArchive(".zip") || IsArchive("a.txt") || packEnd("x.TAR.GZ") != ".tar.gz" {
		t.Error("names of archives")
	}
}

func TestTwins(t *testing.T) {
	m := room(t, "cache/A/", "cache/B/", "disk1/C/")
	big := bytes.Repeat([]byte("abcdefgh"), 20000) // longer than the beginning that is compared first
	other := slices.Clone(big)
	other[len(other)-1] = 'x'
	for n, b := range map[string][]byte{"A/1": big, "A/sub/2": big, "B/3": big, "B/4": other, "A/5": []byte("small"), "B/6": []byte("small"), "B/7": []byte("smalL"), "A/empty": {}, "B/empty": {}} {
		os.MkdirAll(filepath.Dir(m.Root+"/cache/"+n), 0o755)
		os.WriteFile(m.Root+"/cache/"+n, b, 0o644)
	}
	os.Link(m.Root+"/cache/A/1", m.Root+"/cache/A/hard") // the same file, with another name
	j := m.does(t, Order{What: "twins", From: []string{"cache/A", "cache/B"}})
	if j.State != "done" || len(j.Twins) != 2 || j.Twins[0].Bytes != int64(len(big)) || len(j.Twins[0].Paths) != 3 || len(j.Twins[1].Paths) != 2 || j.Bad != 0 {
		t.Fatalf("%+v", j)
	}
	if !strings.HasSuffix(j.Twins[1].Paths[0], "/cache/A/5") || !strings.HasSuffix(j.Twins[1].Paths[1], "/cache/B/6") || j.Twins[0].Times[0].IsZero() {
		t.Errorf("%+v", j.Twins)
	}
	if j := m.does(t, Order{What: "twins", From: []string{"cache/A", "cache/B"}, Least: 1000}); len(j.Twins) != 1 {
		t.Errorf("%+v", j.Twins)
	}
	if _, err := m.Start(Order{What: "twins", From: []string{m.Root + "/user/A", m.Root + "/cache/B"}}); err == nil {
		t.Error("two views at once")
	}
}

// What was moved can be put back, until something else changes.
func TestBack(t *testing.T) {
	m := room(t, "cache/a/1", "cache/a/2/x", "cache/b/1", "cache/c/3", "cache/to/1")
	j := m.does(t, Order{What: "move", From: []string{"cache/a/1", "cache/a/2", "cache/c/3"}, To: "cache/to", Clash: "both"})
	if !j.Undo || j.Bad != 0 {
		t.Fatalf("%+v", j)
	}
	if got := m.tree(); got != "cache/a/ cache/b/1=1 cache/c/ cache/to/1=1 cache/to/1 (2)=1 cache/to/2/x=x cache/to/3=3" {
		t.Fatal(got)
	}
	l, err := m.Back(j.ID)
	if err != nil || len(l) != 2 {
		t.Fatal(l, err)
	}
	for _, b := range l {
		for range 500 {
			if x := m.job(b.ID); !x.Ended.IsZero() {
				if x.Bad != 0 || x.Undoes != j.ID || x.Undo {
					t.Errorf("%+v", x)
				}
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	if got := m.tree(); got != "cache/a/1=1 cache/a/2/x=x cache/b/1=1 cache/c/3=3 cache/to/1=1" {
		t.Error(got)
	}
	if _, err := m.Back(j.ID); err == nil {
		t.Error("twice")
	}
	j = m.does(t, Order{What: "move", From: []string{"cache/b/1"}, To: "cache/to", Clash: "replace"})
	if j.Undo {
		t.Error("what took the place of another file can't be put back")
	}
	j = m.does(t, Order{What: "move", From: []string{"cache/c/3"}, To: "cache/to", Clash: "skip"})
	m.does(t, Order{What: "count", From: []string{"cache/to"}})
	if !m.job(j.ID).Undo {
		t.Error("counting changes nothing")
	}
	m.does(t, Order{What: "copy", From: []string{"cache/a/1"}, To: "cache/to", Clash: "both"})
	if _, err := m.Back(j.ID); err == nil || m.job(j.ID).Undo {
		t.Error("something else was done since")
	}
}

func (m *Manager) job(id string) Job {
	for _, x := range m.Jobs() {
		if x.ID == id {
			return x
		}
	}
	return Job{}
}

func TestFindText(t *testing.T) {
	m := room(t, "cache/F/a.txt", "cache/F/b.conf", "cache/F/c.jpg", "cache/F/d")
	os.WriteFile(m.Root+"/cache/F/a.txt", []byte("first\nthe Needle is here\nlast"), 0o644)
	os.WriteFile(m.Root+"/cache/F/b.conf", []byte(strings.Repeat("x", 300)+"needle"+strings.Repeat("y", 300)), 0o644)
	os.WriteFile(m.Root+"/cache/F/c.jpg", []byte("needle"), 0o644)
	os.WriteFile(m.Root+"/cache/F/d", []byte("needle\x00binary"), 0o644)
	h, err := m.Find(Query{Path: m.Root + "/cache", Text: "NEEDLE"})
	for err == nil && h.Busy {
		time.Sleep(time.Millisecond)
		h, err = m.Hits(h.ID, 0)
	}
	if err != nil || len(h.List) != 2 {
		t.Fatalf("%+v %v", h, err)
	}
	slices.SortFunc(h.List, func(a, b Hit) int { return strings.Compare(a.Path, b.Path) })
	if a, b := h.List[0], h.List[1]; a.At != 2 || a.Line != "the Needle is here" || b.At != 1 || !strings.HasPrefix(b.Line, "… ") || !strings.Contains(b.Line, "needle") || len(b.Line) > 220 {
		t.Errorf("%+v", h.List)
	}
	if _, err := m.Find(Query{Path: m.Root + "/cache", Text: "x", Kind: "folder"}); err == nil {
		t.Error("text in folders")
	}
}

func TestRawPreview(t *testing.T) {
	m := room(t, "cache/x")
	p := image.NewRGBA(image.Rect(0, 0, 600, 400))
	for y := range 400 {
		for x := range 600 {
			p.SetRGBA(x, y, color.RGBA{uint8(x), uint8(y), 0, 255})
		}
	}
	var j bytes.Buffer
	jpeg.Encode(&j, p, nil)
	// A TIFF file as cameras make them: the first folder says the camera was held upright, and
	// points to a JPEG picture.
	var b bytes.Buffer
	b.WriteString("II*\x00")
	binary.Write(&b, binary.LittleEndian, uint32(8))
	binary.Write(&b, binary.LittleEndian, uint16(3))
	for _, e := range [][3]uint32{{0x112, 3<<16 | 1, 6}, {0x201, 4<<16 | 1, 0}, {0x202, 4<<16 | 1, uint32(j.Len())}} {
		binary.Write(&b, binary.LittleEndian, uint16(e[0]))
		binary.Write(&b, binary.LittleEndian, uint16(e[1]>>16))
		binary.Write(&b, binary.LittleEndian, uint32(e[1]&0xffff))
		binary.Write(&b, binary.LittleEndian, e[2])
	}
	binary.Write(&b, binary.LittleEndian, uint32(0))
	at := b.Len()
	raw := append(b.Bytes(), j.Bytes()...)
	binary.LittleEndian.PutUint32(raw[8+2+12+8:], uint32(at))
	os.WriteFile(m.Root+"/cache/x.NEF", raw, 0o644)
	out, err := m.Small(ctx, m.Root+"/cache/x.NEF", 0)
	if err != nil {
		t.Fatal(err)
	}
	// It's turned: higher than wide.
	if i, err := jpeg.Decode(bytes.NewReader(out)); err != nil || i.Bounds().Dx() != 213 || i.Bounds().Dy() != 320 {
		t.Error(err, i.Bounds())
	}
	if out, err := m.Small(ctx, m.Root+"/cache/x.NEF", 1600); err != nil {
		t.Error(err)
	} else if i, _ := jpeg.Decode(bytes.NewReader(out)); i.Bounds().Dy() != 600 {
		t.Error("a larger one isn't made larger than it is", i.Bounds())
	}
	os.WriteFile(m.Root+"/cache/y.cr2", []byte("II*\x00\x08\x00\x00\x00\x00\x00"), 0o644)
	if _, err := m.Small(ctx, m.Root+"/cache/y.cr2", 0); err == nil {
		t.Error("a photo without a picture in it")
	}
}
