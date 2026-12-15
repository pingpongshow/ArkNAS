package mover

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// stores mounts a pool and two disks. test/shares.sh runs these tests, as root.
func stores(t *testing.T, top string) []Place {
	if os.Getenv("MERGERFS") == "" {
		t.Skip("MERGERFS isn't set")
	}
	var ps []Place
	for _, n := range []string{"cache", "disk1", "disk2"} {
		d := filepath.Join(top, n)
		must(t, os.MkdirAll(d, 0o755))
		must(t, syscall.Mount("tmpfs-"+n, d, "tmpfs", 0, "size=200m"))
		t.Cleanup(func() { syscall.Unmount(d, syscall.MNT_DETACH) })
		ps = append(ps, Place{n, d})
	}
	return ps
}

func down(ps []Place, share string) Route {
	return Route{share, ps[:1], ps[1:], ps, func(p string, _ int64) (Place, error) { return ps[1+len(p)%2], nil }, false}
}

func up(ps []Place, share string) Route {
	return Route{share, ps[1:], ps[:1], ps, func(string, int64) (Place, error) { return ps[0], nil }, false}
}

// move runs the mover once, and returns what stayed.
func move(t *testing.T, r Route, care Care) map[string]string {
	t.Helper()
	stayed := map[string]string{}
	c := carried{care, func() bool { return false }, func() bool { return true }, func(string) {}, func([]string, int64) {}, func(p, w string) { stayed[p] = w }}
	for _, f := range r.From {
		must(t, carry(c, r, f))
	}
	return stayed
}

func ls(ps ...Place) string {
	var out []string
	for _, p := range ps {
		filepath.WalkDir(p.Dir, func(f string, d fs.DirEntry, err error) error {
			if rel, _ := filepath.Rel(p.Dir, f); rel != "." && err == nil {
				if d.IsDir() {
					rel += "/"
				}
				out = append(out, p.Name+":"+rel)
			}
			return nil
		})
	}
	return strings.Join(out, " ")
}

// Everything about files and folders is kept, and what can't be moved stays and is reported.
func TestKinds(t *testing.T) {
	ps := stores(t, t.TempDir())
	p := func(n string) string { return filepath.Join(ps[0].Dir, n) }
	old := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	must(t, os.MkdirAll(p("s/dir/empty"), 0o755))
	must(t, os.WriteFile(p("s/dir/a"), []byte("hello"), 0o640))
	must(t, os.Chown(p("s/dir/a"), 99, 100))
	must(t, os.Chmod(p("s/dir/a"), 0o2751|os.ModeSetgid))
	must(t, syscall.Setxattr(p("s/dir/a"), "user.note", []byte("x"), 0))
	must(t, syscall.Setxattr(p("s/dir"), "trusted.note", []byte("y"), 0))
	must(t, os.Chtimes(p("s/dir/a"), old, old))
	must(t, os.WriteFile(p("s/none"), nil, 0o600))
	h, err := os.Create(p("s/disk image"))
	must(t, err)
	h.WriteAt([]byte("begin"), 0)
	h.WriteAt([]byte("middle"), 30<<20)
	must(t, h.Truncate(60<<20))
	h.Close()
	must(t, os.WriteFile(p("s/two"), []byte("linked"), 0o644))
	must(t, os.Link(p("s/two"), p("s/dir/names")))
	must(t, os.MkdirAll(p("other"), 0o755))
	must(t, os.WriteFile(p("s/outside"), []byte("o"), 0o644))
	must(t, os.Link(p("s/outside"), p("other/x")))
	must(t, os.Symlink("dir/a", p("s/pointer")))
	must(t, syscall.Mkfifo(p("s/pipe"), 0o644))
	must(t, os.WriteFile(p("s/twice"), []byte("pool"), 0o644))
	must(t, os.MkdirAll(ps[2].at("s"), 0o755))
	must(t, os.WriteFile(ps[2].at("s/twice"), []byte("disk"), 0o644))
	must(t, os.WriteFile(p("s/again"), []byte("same"), 0o644))
	must(t, os.WriteFile(ps[2].at("s/again"), []byte("same"), 0o644))
	must(t, os.Chtimes(p("s/again"), old, old))
	must(t, os.Chtimes(ps[2].at("s/again"), old, old))
	must(t, os.WriteFile(p("s/open"), []byte("open"), 0o644))
	o, err := os.Open(p("s/open"))
	must(t, err)
	for _, d := range []string{"s/dir/empty", "s/dir", "s"} {
		must(t, os.Chtimes(p(d), old, old))
	}
	s := move(t, down(ps, "s"), Care{Compare: true})
	want := map[string]string{"s/outside": "outside", "s/pipe": "program", "s/twice": "another file", "s/open": "open"}
	for k, w := range want {
		if !strings.Contains(s[k], w) {
			t.Errorf("%s: %q", k, s[k])
		}
	}
	if len(s) != len(want) {
		t.Error(s)
	}
	if l := ls(ps[0]); l != "cache:other/ cache:other/x cache:s/ cache:s/open cache:s/outside cache:s/pipe cache:s/twice" {
		t.Error(l)
	}
	o.Close()
	at := func(n string) string {
		for _, q := range ps[1:] {
			if _, err := os.Lstat(q.at(n)); err == nil {
				return q.at(n)
			}
		}
		t.Fatalf("%s is gone: %s", n, ls(ps...))
		return ""
	}
	a, _ := stat(at("s/dir/a"))
	x := make([]byte, 9)
	n, _ := syscall.Getxattr(at("s/dir/a"), "user.note", x)
	if b, _ := os.ReadFile(at("s/dir/a")); string(b) != "hello" || a.Uid != 99 || a.Gid != 100 || a.Mode&0o7777 != 0o2751 || a.Mtim.Sec != old.Unix() || string(x[:n]) != "x" {
		t.Errorf("%s %+v %q", b, a, x[:n])
	}
	d, _ := stat(filepath.Dir(at("s/dir/a")))
	if n, _ = syscall.Getxattr(filepath.Dir(at("s/dir/a")), "trusted.note", x); string(x[:n]) != "y" || d.Mtim.Sec != old.Unix() {
		t.Errorf("%+v %q", d, x[:n])
	}
	i, _ := stat(at("s/disk image"))
	if b, _ := os.ReadFile(at("s/disk image")); i.Size != 60<<20 || i.Blocks > 4096 || string(b[:5]) != "begin" || string(b[30<<20:30<<20+6]) != "middle" {
		t.Errorf("%+v", i)
	}
	one, _ := stat(at("s/two"))
	if two, _ := stat(at("s/dir/names")); !same(one, two) || one.Nlink != 2 {
		t.Error("the two names aren't one file any more")
	}
	if l, _ := os.Readlink(at("s/pointer")); l != "dir/a" {
		t.Error(l)
	}
	if _, err := os.Stat(at("s/dir/empty")); err != nil {
		t.Error(err)
	}

	// Young files stay, and the rest goes back.
	if move(t, up(ps, "s"), Care{OlderThan: 1}); strings.Contains(ls(ps[0]), "s/none") {
		t.Error("a young file was moved")
	}
	move(t, up(ps, "s"), Care{})
	if l := ls(ps[1:]...); l != "disk1:s/ disk2:s/ disk2:s/twice" && l != "disk2:s/ disk2:s/twice" {
		t.Error(l)
	}
}

// Whoever opens a file while it's being copied gets it at once, and it stays.
func TestOpened(t *testing.T) {
	ps := stores(t, t.TempDir())
	must(t, os.MkdirAll(ps[0].at("s"), 0o755))
	big := bytes.Repeat([]byte("0123456789abcdef"), 6<<20)
	must(t, os.WriteFile(ps[0].at("s/big"), big, 0o644))
	for _, write := range []bool{false, true} {
		begun := make(chan bool, 1)
		c := carried{Care{}, func() bool { time.Sleep(5 * time.Millisecond); return false }, func() bool { return true }, func(string) { begun <- true }, func([]string, int64) {}, nil}
		why := ""
		c.stay = func(_, w string) { why = w }
		over := make(chan error)
		go func() { over <- carry(c, down(ps, "s"), ps[0]) }()
		<-begun
		time.Sleep(50 * time.Millisecond)
		flag := os.O_RDONLY
		if write {
			flag = os.O_WRONLY | os.O_APPEND
		}
		at := time.Now()
		f, err := os.OpenFile(ps[0].at("s/big"), flag, 0)
		must(t, err)
		if d := time.Since(at); d > 500*time.Millisecond {
			t.Errorf("waited %v", d)
		}
		f.WriteString("more")
		must(t, <-over)
		f.Close()
		if !strings.Contains(why, "open") || ls(ps[1:]...) != "disk1:s/" && ls(ps[1:]...) != "disk2:s/" {
			t.Errorf("%q %s", why, ls(ps...))
		}
	}
	if b, _ := os.ReadFile(ps[0].at("s/big")); len(b) != len(big)+4 {
		t.Error(len(b))
	}
}

// child is the mover in a process of its own, which can be killed.
func TestChild(t *testing.T) {
	top := os.Getenv("MOVER_CHILD")
	if top == "" {
		t.Skip()
	}
	ps := []Place{{"cache", top + "/cache"}, {"disk1", top + "/disk1"}, {"disk2", top + "/disk2"}}
	if os.Getenv("IDLE") != "" { // to see what goes wrong without the mover
		time.Sleep(time.Hour)
	}
	say := func(f string, a ...any) { fmt.Printf("child: "+f+"\n", a...) }
	trace = func(f string, a ...any) { say(time.Now().Format("05.000")+" "+f, a...) }
	for {
		ok := true
		for _, p := range ps {
			notes, waits, err := Mend(p, func(Place) bool { return true })
			if len(notes) > 0 || err != nil {
				say("MEND %s %v %v", p.Name, notes, err)
			}
			ok = ok && !waits
		}
		if !ok {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		for _, r := range []Route{down(ps, "s"), up(ps, "s")} {
			n := 0
			c := carried{Care{}, func() bool { return false }, func() bool { return true }, func(string) {}, func(k []string, _ int64) { n += len(k) }, func(p, w string) {
				if w != inUse && w != changed && !strings.Contains(w, "no such file") {
					say("STAY %s: %s", p, w)
				}
			}}
			for _, f := range r.From {
				if err := carry(c, r, f); err != nil {
					say("ERROR %v", err)
				}
			}
			say("moved %d", n)
		}
	}
}

// kept reports whether everything that was written to a file is in it or in its other version.
func kept(ps []Place, name string, want []byte) bool {
	var all []byte
	for _, p := range ps {
		fs, _ := filepath.Glob(p.at(name) + " (original*")
		for _, f := range append(fs, p.at(name)) {
			b, _ := os.ReadFile(f)
			all = append(append(all, b...), '\n')
		}
	}
	for _, l := range bytes.Split(want, []byte("\n")) {
		ok := bytes.Contains(all, l)
		for i := 1; i < len(l) && !ok; i++ { // after one that was shortened
			ok = bytes.Contains(all, l[:i]) && bytes.Contains(all, l[i:])
		}
		if !ok {
			return false
		}
	}
	return true
}

// The mover is killed at random moments while programs use the same files through the
// shares. Nothing that they wrote may be missing, old or there twice. OPERATIONS says how
// often it's killed.
func TestInterrupted(t *testing.T) {
	top := t.TempDir()
	ps := stores(t, top)
	kills, _ := strconv.Atoi(os.Getenv("KILLS"))
	if kills == 0 {
		kills = 100
	}
	seed, _ := strconv.ParseInt(os.Getenv("SEED"), 10, 64)
	user := filepath.Join(top, "user")
	must(t, os.Mkdir(user, 0o755))
	must(t, os.Mkdir(ps[0].at("s"), 0o777))
	m := exec.Command(os.Getenv("MERGERFS"), "-f", "-o", "category.create=ff,cache.files=auto-full,passthrough.io=rw,func.readdir=cor:4,cache.statfs=0,moveonenospc=false,minfreespace=0",
		ps[0].Dir+":"+ps[1].Dir+":"+ps[2].Dir, user)
	m.Stdout, m.Stderr = os.Stdout, os.Stderr
	must(t, m.Start())
	defer func() { syscall.Unmount(user, syscall.MNT_DETACH); m.Process.Kill(); m.Wait() }()
	for i := 0; ; i++ {
		if _, err := os.Stat(user + "/s"); err == nil {
			break
		} else if i > 100 {
			t.Fatal("mergerfs doesn't start")
		}
		time.Sleep(20 * time.Millisecond)
	}

	var bad atomic.Int64
	fail := func(f string, a ...any) {
		if bad.Add(1) < 30 {
			t.Errorf(f, a...)
		}
	}
	var late atomic.Int64
	var did [6]atomic.Int64
	var end atomic.Bool
	var wg sync.WaitGroup
	worlds := make([]map[string][]byte, 6)
	for w := range worlds {
		worlds[w] = map[string][]byte{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := rand.New(rand.NewSource(seed*100 + int64(w)))
			mine, n := worlds[w], 0
			past := map[string][]string{}
			fail := func(f string, a ...any) {
				fail(f+"\n%s", append(a, strings.Join(past[a[0].(string)], "\n"))...)
			}
			for !end.Load() {
				name := fmt.Sprintf("s/d%d/f%d-%d", r.Intn(3), w, r.Intn(12))
				p := filepath.Join(user, name)
				os.MkdirAll(filepath.Dir(p), 0o777)
				had, is := mine[name]
				n++
				line := []byte(fmt.Sprintf("%d %d %s\n", w, n, strings.Repeat("x", r.Intn(3000))))
				do := r.Intn(10)
				state := ""
				for _, q := range ps {
					g, _ := filepath.Glob(q.at(name) + "*")
					for _, x := range g {
						if s, err := stat(x); err == nil {
							state += fmt.Sprintf(" %s:%s:%d", q.Name, filepath.Base(x), s.Size)
						}
					}
				}
				past[name] = append(past[name], fmt.Sprintf("    %s do %d, %d bytes expected, +%d:%s", time.Now().Format("05.000"), do, len(had), len(line), state))
				past[name] = past[name][max(0, len(past[name])-14):]
				switch {
				case !is || do < 4: // add something at the end
					f, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
					if err != nil {
						fail("open %s to write: %v", name, err)
						continue
					}
					if r.Intn(4) == 0 {
						time.Sleep(time.Duration(r.Intn(30)) * time.Millisecond)
					}
					_, err = f.Write(line)
					if e := f.Close(); err != nil || e != nil {
						fail("write %s: %v %v", name, err, e)
					}
					mine[name] = append(bytes.Clone(had), line...)
					did[0].Add(1)
				case do < 7:
					b, err := os.ReadFile(p)
					if err == nil && !bytes.Equal(b, had) {
						// The mover crashed just when this file was opened. Its next start ends that.
						for i := 0; i < 1000 && !bytes.Equal(b, had); i++ {
							time.Sleep(10 * time.Millisecond)
							b, err = os.ReadFile(p)
						}
						if late.Add(1); err == nil && !bytes.Equal(b, had) && kept(ps, name, had) {
							mine[name] = b
							continue
						}
					}
					if err != nil || !bytes.Equal(b, had) {
						fail("%s: %v, %d bytes instead of %d", name, err, len(b), len(had))
						if err == nil {
							mine[name] = b
						}
					}
					did[1].Add(1)
				case do == 7: // as editors save
					if err := errors.Join(os.WriteFile(p+".new", line, 0o644), os.Rename(p+".new", p)); err != nil {
						fail("replace %s: %v", name, err)
						continue
					}
					mine[name] = line
					did[2].Add(1)
				case do == 8:
					if err := os.Remove(p); err != nil {
						fail("delete %s: %v", name, err)
						continue
					}
					// The copy may have got its name at that moment, and goes as well.
					var err error
					for i := 0; i < 150; i++ {
						if _, err = os.Stat(p); err != nil {
							break
						}
						time.Sleep(10 * time.Millisecond)
					}
					if err == nil {
						// The mover crashed just after the last write, so what was deleted was the copy
						// without it. The whole file comes back then, rather than getting lost.
						if b, e := os.ReadFile(p); e != nil || !bytes.Equal(b, had) || os.Remove(p) != nil {
							fail("%s is there although it was deleted", name)
						}
						late.Add(1)
					}
					delete(mine, name)
					did[3].Add(1)
				default:
					if err := os.Truncate(p, int64(len(had)/2)); err != nil {
						fail("shorten %s: %v", name, err)
						continue
					}
					mine[name] = had[:len(had)/2]
					did[4].Add(1)
				}
				time.Sleep(time.Duration(r.Intn(3)) * time.Millisecond)
			}
		}()
	}

	span, _ := strconv.Atoi(os.Getenv("SPAN")) // the longest life of the mover, in ms
	if span == 0 {
		span = 900
	}
	r := rand.New(rand.NewSource(seed))
	moved := 0
	var whole []string
	defer func() {
		if t.Failed() {
			fmt.Println("TRACE\n" + strings.Join(whole, "\n"))
		}
	}()
	for k := 0; k < kills && bad.Load() < 30; k++ {
		c := exec.Command(os.Args[0], "-test.run", "^TestChild$", "-test.v")
		c.Env = append(os.Environ(), "MOVER_CHILD="+top)
		var out bytes.Buffer
		c.Stdout, c.Stderr = &out, &out
		must(t, c.Start())
		time.Sleep(time.Duration(20+r.Intn(span)) * time.Millisecond)
		c.Process.Kill()
		c.Wait()
		whole = append(whole, time.Now().Format("05.000")+" killed\n"+out.String())
		for _, l := range strings.Split(out.String(), "\n") {
			if regexp.MustCompile(`child: [0-9.]+ `).MatchString(l) {
				continue
			}
			var n int
			if fmt.Sscanf(l, "child: moved %d", &n); n > 0 {
				moved += n
			} else if strings.Contains(l, "in two places") || strings.Contains(l, "so both files are there") || strings.Contains(l, "(original") || strings.Contains(l, "another file with this name") {
				continue
			} else if l != "" && !strings.Contains(l, "moved 0") && !strings.HasPrefix(l, "=== ") {
				fail("%s", l)
			}
		}
	}
	end.Store(true)
	wg.Wait()
	for _, p := range ps {
		if n, waits, err := Mend(p, func(Place) bool { return true }); len(n) > 0 || waits || err != nil {
			if waits || err != nil || !strings.Contains(fmt.Sprint(n), "in two places") {
				fail("in the end: %v %v %v", n, waits, err)
			}
		}
	}
	// A file that got another name while it was there twice still is. The next run ends that.
	for _, r := range []Route{down(ps, "s"), up(ps, "s")} {
		for p, w := range move(t, r, Care{}) {
			if !strings.Contains(w, "another file with this name") { // two versions, counted below
				fail("%s stayed: %s", p, w)
			}
		}
	}
	all := strings.Fields(strings.ReplaceAll(ls(ps...), " (original ", "|(original_"))
	places := map[string]int{}
	for _, f := range all {
		_, n, _ := strings.Cut(f, ":")
		if strings.Contains(n, secret) {
			fail("left over: %s", f)
		}
		if !strings.HasSuffix(n, "/") {
			n, _, other := strings.Cut(n, "|(original")
			if places[n]++; other && places[n] == 1 {
				places[n] = 0 // unless the file itself comes, it was deleted later
			}
		}
	}
	time.Sleep(1100 * time.Millisecond)
	want := 0
	for _, mine := range worlds {
		for n, b := range mine {
			want++
			if places[n] == 2 && kept(ps, n, b) {
				late.Add(1)
				continue
			}
			if places[n] != 1 {
				fail("%s is there %d times", n, places[n])
			}
			if g, err := os.ReadFile(filepath.Join(user, n)); err != nil || !bytes.Equal(g, b) {
				fail("in the end %s: %v", n, err)
			}
		}
	}
	if late.Load() > int64(kills/10+4) {
		fail("%d files were in two versions, or in an old one for a moment", late.Load())
	}
	for n, k := range places {
		if k == 0 {
			delete(places, n)
		}
	}
	if len(places) != want {
		fail("%d files instead of %d", len(places), want)
	}
	t.Logf("killed %d times, %d files moved; added to %d, read %d, replaced %d, deleted %d, shortened %d, %d mistakes, %d times two versions",
		kills, moved, did[0].Load(), did[1].Load(), did[2].Load(), did[3].Load(), did[4].Load(), bad.Load(), late.Load())
}

// A symbolic link that the power left in both places is in one of them again.
func TestLinkTwice(t *testing.T) {
	ps := stores(t, t.TempDir())
	for _, p := range []Place{ps[0], ps[2]} {
		must(t, os.MkdirAll(p.at("s"), 0o755))
		must(t, os.Symlink("x", p.at("s/same")))
	}
	must(t, os.Symlink("new", ps[0].at("s/other")))
	must(t, os.Symlink("x", ps[2].at("s/other")))
	j := &journal{dir: ps[0]}
	must(t, j.add([]entry{{Link: "s/same", To: ps[2]}, {Link: "s/other", To: ps[2]}, {Link: "s/gone", To: ps[2]}}))
	j.close()
	if _, waits, err := Mend(ps[0], func(Place) bool { return false }); !waits || err != nil {
		t.Error(waits, err) // the disk isn't there
	}
	if _, waits, err := Mend(ps[0], func(Place) bool { return true }); waits || err != nil {
		t.Error(waits, err)
	}
	if a, b := ls(ps[0]), ls(ps[2]); a != "cache:s/ cache:s/other cache:s/same" || strings.Contains(b, "same") || !strings.Contains(b, "s/other") {
		t.Error(a, b)
	}
}

// Links in the place of folders lead nowhere, and neither does somebody else's journal.
func TestAstray(t *testing.T) {
	ps := stores(t, t.TempDir())
	out := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(out, "b"), 0o755))
	must(t, os.WriteFile(filepath.Join(out, "secret"), []byte("secret"), 0o600))
	before := ls(Place{"out", out})
	must(t, os.MkdirAll(ps[0].at("s/a/b"), 0o777))
	must(t, os.WriteFile(ps[0].at("s/a/b/x"), []byte("new"), 0o777))
	for _, p := range ps[1:] {
		must(t, os.MkdirAll(p.at("s"), 0o777))
		must(t, os.Symlink(out, p.at("s/a")))
	}
	if s := move(t, down(ps, "s"), Usual); len(s) == 0 {
		t.Error("nothing stayed")
	}
	if now := ls(Place{"out", out}); now != before || !strings.Contains(ls(ps[0]), "s/a/b/x") {
		t.Error(now, ls(ps...))
	}
	// The mover's own file can be anything, too.
	s, err := stat(filepath.Join(out, "secret"))
	must(t, err)
	up := strings.Repeat("../", 20) + strings.TrimPrefix(out, "/")
	for _, e := range []entry{{Names: []string{up + "/secret"}, Old: []string{secret + "1"}, To: ps[1], Size: s.Size, Time: syscall.TimespecToNsec(s.Mtim)}, {Names: []string{"s/a/secret"}, Old: []string{secret + "1"}, To: ps[1], Size: s.Size, Time: syscall.TimespecToNsec(s.Mtim)}, {Link: up + "/secret", To: ps[1]}} {
		j := &journal{dir: ps[0]}
		must(t, j.add([]entry{e}))
		j.close()
		Mend(ps[0], func(Place) bool { return true })
		if now := ls(Place{"out", out}); now != before {
			t.Error(e, now)
		}
		os.Remove(ps[0].at(journalName))
	}
	must(t, os.Symlink(filepath.Join(out, "secret"), ps[0].at(journalName)))
	if err := (&journal{dir: ps[0]}).add([]entry{{Link: "s/x", To: ps[1]}}); err == nil {
		t.Error("it wrote through a link")
	}
	if b, _ := os.ReadFile(filepath.Join(out, "secret")); string(b) != "secret" {
		t.Error(string(b))
	}
	if len(views) != 0 {
		t.Error(views)
	}
}
