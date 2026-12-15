package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"arrayinspect/internal/keep"
	"arrayinspect/test/s3"
)

// These tests need the program rclone and may change /mnt, so they run only in a container:
// CLOUDS=1. Nothing leaves it: the clouds are servers of their own. Go leads what is for
// 127.0.0.1 past any proxy, so they have a name.
const farName = "cloud.test"

const photos = "/mnt/src/Photos"

// far is a cloud of the test.
type farTest struct {
	t      *testing.T
	kind   string
	place  Place
	access map[string]string
	job    Job
	rules  Rules
	dir    string
	s3     *s3.Server
	many   int // small files
	stop   func()
	root   string // where the files of a WebDAV or SFTP server are
}

func sh(t *testing.T, text string) string {
	t.Helper()
	b, err := exec.Command("bash", "-c", text).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v: %s", text, err, b)
	}
	return strings.TrimSpace(string(b))
}

func tree(t *testing.T, dir string) string {
	t.Helper()
	return sh(t, "set -o pipefail; tar --xattrs --xattrs-include='*' --acls --numeric-owner --format=posix --pax-option=exthdr.name=%d/%f,delete=atime,delete=ctime --sort=name -C '"+dir+"' -cf - . | sha256sum | cut -c1-64")
}

func freePort(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	defer l.Close()
	_, p, _ := net.SplitHostPort(l.Addr().String())
	return p
}

func begin(t *testing.T, kind string, encrypt bool) *farTest {
	if os.Getenv("CLOUDS") == "" {
		t.Skip("only in a container")
	}
	hosts, _ := os.ReadFile("/etc/hosts")
	if !strings.Contains(string(hosts), farName) {
		must(t, os.WriteFile("/etc/hosts", append(hosts, "127.0.0.1 "+farName+"\n"...), 0o644))
	}
	f := &farTest{t: t, kind: kind, dir: t.TempDir(), rules: Usual.Rules}
	f.rules.Brake = 90
	f.place = Place{ID: "place", Name: "Far", Kind: "cloud", Cloud: kind, Path: "stuff/Bäckups", Encrypt: encrypt, Saved: true}
	f.job = Job{ID: "ab12", Name: "Photos", At: "Photos-ab12", Set: "set", Place: "place", Keep: keep.Rule{Last: 5}}
	port := freePort(t)
	f.root = f.dir + "/far"
	must(t, os.MkdirAll(f.dir+"/state", 0o700))
	switch kind {
	case "s3":
		f.s3 = &s3.Server{Key: "someone"}
		l, err := net.Listen("tcp", "127.0.0.1:"+port)
		must(t, err)
		h := &http.Server{Handler: f.s3}
		go h.Serve(l)
		f.stop = func() { h.Close() }
		f.access = map[string]string{"provider": "Other", "endpoint": "http://" + farName + ":" + port, "access_key_id": "someone", "secret_access_key": "S3CRET-word/+"}
	case "webdav", "sftp":
		must(t, os.MkdirAll(f.root, 0o700))
		c := exec.Command("rclone", "serve", kind, f.root, "--addr=127.0.0.1:"+port, "--user=someone", "--pass=S3CRET-word/+", "--cache-dir="+f.dir+"/cache", "--config=/dev/null")
		c.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
		must(t, c.Start())
		f.stop = func() { c.Process.Kill(); c.Wait() }
		for range 100 {
			if x, err := net.Dial("tcp", "127.0.0.1:"+port); err == nil {
				x.Close()
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		f.access = map[string]string{"url": "http://" + farName + ":" + port, "vendor": "other", "user": "someone", "pass": "S3CRET-word/+"}
		if kind == "sftp" {
			f.access = map[string]string{"host": farName, "port": port, "user": "someone", "pass": "S3CRET-word/+"}
		}
	}
	t.Cleanup(func() { f.stop() })
	f.many = 3000
	if kind != "s3" {
		f.many = 400 // these servers are slow, because they look at the password with each file
	}
	sh(t, `rm -rf /mnt/*; mkdir -p `+photos+`; cd `+photos+`; mkdir -p deep/er empty many large; chmod 2775 empty
for n in 'a b' 'ü-ñ' $'new\nline' 'back\\slash' $'\xff\xfe' ./-rf '$(touch x);`+"`id`"+`' ' lead' 'trail ' '*?[x]' '[a' 'a:b' '#x;y' '%41' 'a.' '{{x}}' '/same'; do printf '%s' "$n" > "./${n#/}"; done; mkdir $'\xfe dir'; echo odd > $'\xfe dir/x'
echo r > rights; chown 1234:4321 rights; chmod 4751 rights; ln rights 'deep/second name'; ln rights zz-third; ln -s ../nowhere deep/link; ln -s $'\xff' deep/oddlink; mkfifo -m 640 pipe; : > none; echo r > same-contents
setfattr -n user.note -v hello deep/er; setfattr -n user.bin -v 0x00ff10 rights; setfacl -m u:1234:rwx deep/er 2>/dev/null || true
touch -d '2001-02-03 04:05:06.123456789' 'a b'; touch -d '1965-02-03 04:05:06.5' 'ü-ñ'; touch -h -d '2002-02-03' deep/link
for i in $(seq `+fmt.Sprint(f.many/100)+`); do mkdir many/d$i; for j in $(seq 100); do echo $i $j > many/d$i/f$j; done; done
head -c 150000000 /dev/urandom > large/three; truncate -s 400M large/holes; printf middle | dd of=large/holes bs=1 seek=200000000 conv=notrunc 2>/dev/null; touch -d '2003-01-01' large deep`)
	return f
}

// open makes the manager anew, as after a start.
func (f *farTest) open() *Manager {
	f.t.Helper()
	s := Usual
	s.Rules = f.rules
	s.Sets = []Set{{ID: "set", Name: "Set", Items: []string{photos}}}
	s.Places, s.Jobs = []Place{f.place}, []Job{f.job}
	m := open(f.t, f.dir+"/state", &s)
	f.t.Helper()
	if m.secret("place", accessFile) == "" {
		if f.kind == "sftp" {
			c, err := m.TestCloud(context.Background(), CloudTry{Place: f.place, Values: f.access})
			if err == nil && c.Known == "" || err != nil {
				f.t.Fatal(c, err)
			}
			f.access["known"] = c.Known
		}
		must(f.t, m.PutCloudAccess("place", f.access))
	}
	return m
}

func (f *farTest) run(want string) Run {
	f.t.Helper()
	r := f.open().through(f.t, "ab12")
	if r.State != want {
		f.t.Fatalf("the run ended with %s instead of %s: %s %v", r.State, want, r.Error, r.Notes)
	}
	return r
}

// child does the same in a program of its own, which is killed at a point.
func (f *farTest) child(kill string) {
	f.t.Helper()
	b, err := json.Marshal(map[string]any{"place": f.place, "job": f.job, "rules": f.rules, "dir": f.dir, "kind": f.kind})
	must(f.t, err)
	c := exec.Command("/proc/self/exe", "-test.run", "TestCloudChild$", "-test.v")
	c.Env = append(os.Environ(), "CHILD="+string(b), "KILL="+kill)
	out, err := c.CombinedOutput()
	if c.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		f.t.Fatalf("it wasn't killed at “%s”: %v: %s", kill, err, out)
	}
	time.Sleep(300 * time.Millisecond)
}

func TestCloudChild(t *testing.T) {
	text := os.Getenv("CHILD")
	if text == "" {
		t.Skip("only for the test around it")
	}
	var x struct {
		Place Place  `json:"place"`
		Job   Job    `json:"job"`
		Rules Rules  `json:"rules"`
		Dir   string `json:"dir"`
		Kind  string `json:"kind"`
	}
	must(t, json.Unmarshal([]byte(text), &x))
	at, n, _ := strings.Cut(os.Getenv("KILL"), " ")
	left := 1
	fmt.Sscan(n, &left)
	die := func() { syscall.Kill(os.Getpid(), syscall.SIGKILL); select {} }
	cloudTrace = func(p string) {
		if p == at {
			if left--; left <= 0 {
				die()
			}
		}
	}
	f := &farTest{t: t, kind: x.Kind, place: x.Place, job: x.Job, rules: x.Rules, dir: x.Dir}
	m := f.open()
	if at == "middle" { // while pieces are on their way
		go func() {
			for {
				time.Sleep(5 * time.Millisecond)
				m.mu.Lock()
				g := m.runs["ab12"]
				m.mu.Unlock()
				if g != nil && m.View().Jobs[0].Now != nil && m.View().Jobs[0].Now.Moved > int64(left)<<20 {
					die()
				}
			}
		}()
	}
	fmt.Println(m.through(t, "ab12"))
}

func (f *farTest) versions() []string {
	f.t.Helper()
	v, err := f.open().Versions(context.Background(), "ab12")
	must(f.t, err)
	var out []string
	for _, x := range v.List {
		out = append(out, x.Name)
	}
	slices.Sort(out)
	return out
}

// back brings a version back and compares it.
func (f *farTest) back(version, want string) Run {
	f.t.Helper()
	sh(f.t, "rm -rf /mnt/back; mkdir -p /mnt/back")
	r := f.bring(Wish{Version: version, To: "/mnt/back"})
	if got := tree(f.t, "/mnt/back/"+UnitName(photos)); got != want {
		f.t.Fatalf("the version %s isn't the same when it's brought back: %v\n%s", version, r, sh(f.t, `l() { cd "$1"; find . -printf '%p %m %U:%G %T@ %s %n %l\n' | sort; find . -type f -exec sha256sum {} + | sort; getfattr -dR -m- . ; }; l `+photos+` > /tmp/a 2>&1; l /mnt/back/`+UnitName(photos)+` > /tmp/b 2>&1; diff /tmp/a /tmp/b | head -30`))
	}
	if x := sh(f.t, "find /mnt/back /mnt/src -name '.arknas*'"); x != "" {
		f.t.Fatal("left over: " + x)
	}
	return r
}

func (f *farTest) bring(x Wish) Run {
	f.t.Helper()
	m := f.open()
	must(f.t, m.Restore(context.Background(), "ab12", x))
	m.mu.Lock()
	g := m.runs["ab12"]
	m.mu.Unlock()
	if g != nil {
		<-g.over
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.st.Runs[len(m.st.Runs)-1]
	if r.State != "done" {
		f.t.Fatal(r.State, r.Error, r.Notes)
	}
	return r
}

func (f *farTest) prove() Proven {
	f.t.Helper()
	m := f.open()
	must(f.t, m.Prove("ab12"))
	for m.Settings(); ; time.Sleep(20 * time.Millisecond) {
		m.Tick(context.Background())
		m.mu.Lock()
		k, g := *m.kept("ab12"), m.runs["ab12"]
		m.mu.Unlock()
		if g != nil {
			<-g.over
			m.mu.Lock()
			defer m.mu.Unlock()
			return *m.kept("ab12").Proof
		}
		if !k.Wants {
			return *k.Proof
		}
	}
}

// exact says what is wrong if there is a piece that nothing needs, or one is missing.
func (f *farTest) exact() {
	f.t.Helper()
	m := f.open()
	w, err := m.around("ab12")
	must(f.t, err)
	c, err := w.lookCloud(context.Background())
	must(f.t, err)
	defer c.Close()
	need, have := map[string]bool{}, map[string]bool{}
	for _, v := range c.versions {
		l, err := c.loaded(context.Background(), v)
		must(f.t, err)
		must(f.t, each(context.Background(), l, func(l *leaf) error {
			for _, s := range l.Parts {
				need[s.at()] = true
			}
			return nil
		}))
	}
	l, err := c.list(context.Background(), "data:files", "-R", "--files-only")
	must(f.t, err)
	for _, x := range l {
		have[x] = true
		if !need[x] {
			f.t.Errorf("%s isn't needed", x)
		}
	}
	for x := range need {
		if !have[x] {
			f.t.Errorf("%s is missing", x)
		}
	}
	if len(c.unfinished) > 0 || len(c.pairs) != len(c.versions)-1 || len(c.lists) != len(c.versions) {
		f.t.Errorf("left over: %v %v %v", c.unfinished, c.pairs, c.lists)
	}
}

func TestCloudAll(t *testing.T) {
	for _, x := range []struct {
		kind    string
		encrypt bool
	}{{"s3", true}, {"s3", false}, {"webdav", true}, {"sftp", false}} {
		t.Run(fmt.Sprintf("%s-%v", x.kind, x.encrypt), func(t *testing.T) {
			f := begin(t, x.kind, x.encrypt)
			m := f.open()
			try := CloudTry{Place: f.place}
			c, err := m.TestCloud(context.Background(), try)
			must(t, err)
			if c.OK || !c.Missing && x.kind != "s3" {
				t.Fatalf("it isn't there yet: %+v", c)
			}
			bucket := try
			if x.kind == "s3" {
				bucket.Place.Path = "stuff"
			}
			must(t, m.MakeCloudFolder(context.Background(), bucket))
			if c, err = m.TestCloud(context.Background(), try); err != nil || !c.OK {
				t.Fatalf("%+v %v", c, err)
			}
			bucket.Place.Path = ""
			if l, err := m.CloudFolders(context.Background(), bucket); err != nil || !slices.Equal(l, []string{"stuff"}) {
				t.Fatal(l, err)
			}
			before := tree(t, photos)
			r := f.run("done")
			t.Logf("first: %d files, %d bytes, sent %d", r.Files, r.Bytes, r.Sent)
			if r.Files != int64(f.many)+28 || len(r.Notes) > 0 || r.Sent < 300e6 || r.Sent > 315e6 {
				t.Fatalf("%+v", r)
			}
			if tree(t, photos) != before {
				t.Fatal("the source was changed")
			}
			f.back(f.versions()[0], before)
			r = f.run("done")
			if r.Copied != 0 || r.Moved != 0 || r.Sent > 3e6 {
				t.Fatalf("nothing was changed: %+v", r)
			}
			t.Logf("nothing new: sent %d", r.Sent)
			sh(t, "cd "+photos+"; mv large/three deep/moved; echo new > rights; rm 'a b'; rm -r many/d4; chmod 600 none; echo more >> many/d1/f1; truncate -s 0 same-contents")
			now := tree(t, photos)
			r = f.run("done")
			if r.Copied < 4 || r.Moved > 100 || r.Sent > 4e6 {
				t.Fatalf("a file that moved is sent again: %+v", r)
			}
			all := f.versions()
			f.back(all[2], now)
			f.back(all[0], before)
			f.exact()

			// Looking into it.
			m = f.open()
			ctx := context.Background()
			w, err := m.around("ab12")
			must(t, err)
			l, err := m.Browse(ctx, "ab12", all[0], "", "")
			if err != nil || len(l.List) != 1 || l.List[0].Name != "src" {
				t.Fatal(l, err)
			}
			l, err = m.Browse(ctx, "ab12", all[0], "", "src/Photos")
			if err != nil || !slices.ContainsFunc(l.List, func(i Item) bool { return i.Name == "a b" && i.Bytes == 3 }) || l.List[0].Kind != "folder" {
				t.Fatal(l, err)
			}
			if _, err := m.Browse(ctx, "ab12", all[2], "", "src/Photos/a b"); err == nil {
				t.Fatal("it isn't there any more")
			}
			if _, err := m.Browse(ctx, "ab12", "../../x", "", ""); err == nil {
				t.Fatal("that's no version")
			}
			found, _, err := w.cloudFind(ctx, "second")
			if err != nil || len(found) != 1 || len(found[0].In) != 3 || found[0].Path != "src/Photos/deep/second name" {
				t.Fatal(found, err)
			}
			for p, want := range map[string]string{"src/Photos/\xff\xfe": "\xff\xfe", "src/Photos/none": "", "src/Photos/rights": "r\n"} {
				var b []byte
				err := w.cloudFetch(ctx, all[0], p, func(_ string, _ time.Time, r io.ReadSeeker) (err error) { b, err = io.ReadAll(r); return err })
				if err != nil || string(b) != want {
					t.Fatalf("%q: %q %v", p, b, err)
				}
			}
			// Only a part, to its old place. What is different there stays, or is replaced.
			sh(t, "rm -rf /mnt/back; cd "+photos+"; rm deep/link; echo mine > rights")
			r = f.bring(Wish{Version: all[0], Paths: []string{"src/Photos/deep", "src/Photos/rights"}})
			if sh(t, "cd "+photos+"; readlink deep/link; cat rights; ls deep") != "../nowhere\nmine\ner\nlink\nmoved\noddlink\nsecond name" {
				t.Fatal(sh(t, "ls -la "+photos+"/deep"), r)
			}
			f.bring(Wish{Version: all[0], Paths: []string{"src/Photos/rights"}, Replace: true})
			if sh(t, "cat "+photos+"/rights") != "r" {
				t.Fatal("it isn't replaced")
			}
			m = f.open()
			must(t, m.Restore(ctx, "ab12", Wish{Version: all[0], Paths: []string{"src/Photos/nothing"}, To: "/mnt/back"}))
			for m.View().Jobs[0].Now != nil {
				time.Sleep(50 * time.Millisecond)
			}
			if l := m.st.Runs[len(m.st.Runs)-1]; l.State != "failed" || !strings.Contains(l.Error, "isn't in the version") {
				t.Fatal(l)
			}

			p := f.prove()
			if len(p.Damaged) > 0 || p.Error != "" || p.Files < int64(f.many)-100 {
				t.Fatalf("%+v", p)
			}
			// Without ArkNAS.
			f.alone(all[0], before)
		})
	}
}

// alone gets a version back with the script that is next to the backup.
func (f *farTest) alone(version, want string) {
	f.t.Helper()
	conf := f.dir + "/own.conf"
	v := map[string]string{"type": f.kind}
	for k, x := range f.access {
		if k != "known" {
			v[k] = x
		}
	}
	if p := v["pass"]; p != "" {
		v["pass"] = sh(f.t, "echo -n '"+p+"' | rclone obscure -")
	}
	text := "[mine]\n"
	for k, x := range v {
		text += k + " = " + x + "\n"
	}
	must(f.t, os.WriteFile(conf, []byte(text), 0o600))
	at := "mine:" + f.place.Path + "/" + f.job.Dir()
	env := "export RCLONE_CONFIG=" + conf + " ARKNAS_KEY=" + f.open().secret("place", "key") + "; "
	sh(f.t, env+"rm -rf /mnt/alone; rclone copy '"+at+"' /tmp/script --include '*.py' --include README.txt")
	guide := sh(f.t, "cat /tmp/script/README.txt")
	if strings.Contains(guide, "{{") || strings.Contains(guide, "S3CRET") || !strings.Contains(guide, f.place.Path) {
		f.t.Fatal(guide)
	}
	if l := sh(f.t, env+"python3 -B /tmp/script/get-back.py '"+at+"'"); !strings.Contains(l, version) {
		f.t.Fatal(l)
	}
	f.t.Log(sh(f.t, env+"python3 -B /tmp/script/get-back.py '"+at+"' /mnt/alone --version "+version+" 2>&1"))
	if tree(f.t, "/mnt/alone/src/Photos") != want {
		f.t.Fatal("the script brings back something different: " + sh(f.t, `l() { cd "$1"; find . -printf '%p %m %U:%G %T@ %s %n %l\n' | sort; find . -type f -exec sha256sum {} + | sort; getfattr -dR -m- . ; }; l `+photos+` > /tmp/a 2>&1; l /mnt/alone/src/Photos > /tmp/b 2>&1; diff /tmp/a /tmp/b | head -30`))
	}
	if f.place.Encrypt {
		b, err := exec.Command("bash", "-c", "export RCLONE_CONFIG="+conf+" ARKNAS_KEY=wrong; python3 -B /tmp/script/get-back.py '"+at+"'").CombinedOutput()
		if err == nil || !strings.Contains(string(b), "isn't the key") {
			f.t.Fatal(string(b))
		}
	}
	sh(f.t, "rm -rf /mnt/alone /tmp/script")
}

// Killed at each point, it goes on, and nothing is lost or left.
func TestCloudKilled(t *testing.T) {
	for _, kind := range []string{"s3", "webdav"} {
		t.Run(kind, func(t *testing.T) {
			f := begin(t, kind, true)
			f.job.Keep = keep.Rule{Last: 2}
			if kind == "s3" {
				b := CloudTry{Place: f.place}
				b.Place.Path = "stuff"
				must(t, f.open().MakeCloudFolder(context.Background(), b))
			}
			f.run("done")
			change := func(i int) {
				sh(t, fmt.Sprintf("cd %s; head -c 30000000 /dev/urandom > large/new%d; rm -f large/new%d; for i in $(seq %d); do echo %d $i > many/d1/g$i; done", photos, i%3, (i+1)%3, f.many*3/4, i))
			}
			change(0)
			f.run("done")
			for i, at := range []string{"middle 1", "middle 12", "sent", "noted", "described", "complete", "pairs", "unlisted", "notes", "pieces"} {
				change(i + 1)
				if at == "noted" { // a small rest isn't noted
					sh(t, "head -c 80000000 /dev/urandom > "+photos+"/large/rest")
				}
				n := f.versions()
				f.child(at)
				half := f.versions()
				if want := len(n) + map[bool]int{true: 1}[slices.Contains([]string{"complete", "pairs"}, at)]; len(half) != want {
					t.Fatalf("killed at “%s”: %v became %v", at, n, half)
				}
				if i%3 == 1 { // something else comes in between
					sh(t, "cd "+photos+"; rm many/d1/g1*; echo between > between")
				}
				now := tree(t, photos)
				r := f.run("done")
				t.Logf("killed at “%s”: then sent %d MB", at, r.Sent>>20)
				if at == "noted" && kind == "s3" && r.Moved > 5e6 {
					t.Errorf("what was sent is sent again: %d", r.Moved)
				}
				all := f.versions()
				if len(all) != 2 {
					t.Fatal(all)
				}
				if i%4 == 0 || i == 10 {
					f.back(all[1], now)
				}
				if x := f.prove(); len(x.Damaged) > 0 || x.Error != "" {
					t.Fatalf("after “%s”: %+v", at, x)
				}
				f.exact()
			}
		})
	}
}

// What goes wrong.
func TestCloudTrouble(t *testing.T) {
	f := begin(t, "s3", true)
	b := CloudTry{Place: f.place}
	b.Place.Path = "stuff"
	must(t, f.open().MakeCloudFolder(context.Background(), b))
	f.run("done")
	first := f.versions()[0]
	key := f.open().secret("place", "key")

	t.Run("wrong key", func(t *testing.T) {
		f.t = t
		n := f.s3.Keys("stuff")
		must(t, f.open().setSecret("place", "key", "aaaa-bbbb-cccc-dddd-eeee-ffff-gggg-hhhh"))
		if r := f.run("failed"); !strings.Contains(r.Error, "isn't the key") {
			t.Fatal(r.Error)
		}
		if _, err := f.open().Versions(context.Background(), "ab12"); err == nil || !strings.Contains(err.Error(), "isn't the key") {
			t.Fatal(err)
		}
		must(t, f.open().setSecret("place", "key", key))
		if !slices.Equal(n, f.s3.Keys("stuff")) {
			t.Fatal("something was written")
		}
	})
	t.Run("wrong password", func(t *testing.T) {
		f.t = t
		m := f.open()
		must(t, m.setSecret("place", accessFile, strings.Replace(m.secret("place", accessFile), "someone", "stranger", 1)))
		if r := f.run("failed"); !strings.Contains(r.Error, "refused") || strings.Contains(r.Error, "S3CRET") {
			t.Fatal(r.Error)
		}
		must(t, m.setSecret("place", accessFile, strings.Replace(m.secret("place", accessFile), "stranger", "someone", 1)))
	})
	t.Run("another job", func(t *testing.T) {
		f.t = t
		j := f.job
		f.job.ID = "ab13"
		m := f.open()
		w, err := m.around("ab13")
		must(t, err)
		if _, err := w.cloud(context.Background()); err == nil || !strings.Contains(err.Error(), "another backup") {
			t.Fatal(err)
		}
		f.job = j
		f.job.At = "Mine"
		f.s3.Change("stuff", "Bäckups/Mine/x", func([]byte) []byte { return nil })
		sh(t, "true")
		f.job = j
	})
	t.Run("full", func(t *testing.T) {
		f.t = t
		sh(t, "cd "+photos+"; head -c 90000000 /dev/urandom > large/more")
		f.s3.Most(f.s3.Size() + 70e6)
		r := f.run("failed")
		if !strings.Contains(r.Error, "no room") {
			t.Fatal(r.Error)
		}
		if !slices.Equal(f.versions(), []string{first}) {
			t.Fatal("the version before is gone")
		}
		f.s3.Most(0)
		now := tree(t, photos)
		f.run("done")
		f.back(f.versions()[1], now)
	})
	t.Run("away", func(t *testing.T) {
		f.t = t
		was := f.place
		f.s3.Fail(func(m, k string) int { return 503 })
		if r := f.run("waits"); !strings.Contains(r.Error, "can't be reached") {
			t.Fatal(r.Error)
		}
		// Some faults now and then don't matter.
		n := 0
		f.s3.Fail(func(m, k string) int {
			if n++; n%7 == 0 {
				return 500
			}
			return 0
		})
		sh(t, "cd "+photos+"; for i in $(seq 300); do echo x$i > many/d2/h$i; done")
		now := tree(t, photos)
		f.run("done")
		f.s3.Fail(nil)
		f.place = was
		all := f.versions()
		f.back(all[len(all)-1], now)
		v := f.access["endpoint"]
		m := f.open()
		must(t, m.setSecret("place", accessFile, strings.Replace(m.secret("place", accessFile), v, "http://"+farName+":1", 1)))
		if r := f.run("waits"); !strings.Contains(r.Error, "refused") || !strings.Contains(r.Error, "can't be reached") {
			t.Fatal(r.Error)
		}
		must(t, m.setSecret("place", accessFile, strings.Replace(m.secret("place", accessFile), "http://"+farName+":1", v, 1)))
	})
	t.Run("damaged", func(t *testing.T) {
		f.t = t
		now := tree(t, photos)
		f.run("done")
		k := slices.DeleteFunc(f.s3.Keys("stuff"), func(s string) bool { return !strings.Contains(s, "/data/") })
		// One is changed, one is shorter, and one is gone. Which ones these are can't be seen.
		i := slices.IndexFunc(k, func(s string) bool {
			n := 0
			f.s3.Change("stuff", s, func(b []byte) []byte { n = len(b); return b })
			return n > 60e6
		})
		f.s3.Change("stuff", k[i], func(b []byte) []byte { b[len(b)/2] ^= 1; return b })
		small := func(i int) int {
			return slices.IndexFunc(k[i:], func(s string) bool {
				n := 0
				f.s3.Change("stuff", s, func(b []byte) []byte { n = len(b); return b })
				return n < 60 && strings.Count(s, "/") == 5
			}) + i
		}
		a := small(0)
		z := small(a + 1)
		f.s3.Change("stuff", k[a], func([]byte) []byte { return nil })
		f.s3.Change("stuff", k[z], func(b []byte) []byte { return b[:len(b)-1] })
		f.s3.Change("stuff", k[small(z+1)], func(b []byte) []byte { return b[:40] })
		p := f.prove()
		if len(p.Damaged) < 4 || p.Error != "" {
			t.Fatalf("%+v", p)
		}
		t.Log(p.Damaged)
		all := f.versions()
		sh(t, "rm -rf /mnt/back; mkdir /mnt/back")
		r := f.bring(Wish{Version: all[len(all)-1], To: "/mnt/back"})
		if n := strings.Count(strings.Join(r.Notes, "\n"), "damaged in the backup"); n < 4 {
			t.Fatal(r.Notes)
		}
		r = f.run("done")
		if r.Moved < 30e6 {
			t.Fatal("it isn't sent again", r)
		}
		if p := f.prove(); len(p.Damaged) > 0 || p.Error != "" {
			t.Fatalf("%+v", p)
		}
		all = f.versions()
		f.back(all[len(all)-1], now)
		f.exact()
	})
	// The list of the newest version is damaged or gone: the next run goes on by itself, sends
	// little, and what nothing needs goes as always.
	t.Run("list", func(t *testing.T) {
		f.t = t
		was := f.job.Keep
		f.job.Keep = keep.Rule{Last: 3}
		for i, how := range []string{"short", "changed", "gone"} {
			sh(t, fmt.Sprintf("cd %s; echo %d > many/d3/l%d; rm -f many/d3/l%d", photos, i, i, i-1))
			old := f.s3.Keys("stuff")
			f.run("done")
			all := f.versions()
			sh(t, "rm -rf "+f.open().Temp+"/lists")
			// The largest new one is the list.
			k, most := "", 0
			for _, s := range f.s3.Keys("stuff") {
				if !slices.Contains(old, s) {
					f.s3.Change("stuff", s, func(b []byte) []byte {
						if len(b) > most {
							k, most = s, len(b)
						}
						return b
					})
				}
			}
			switch how {
			case "short":
				f.s3.Change("stuff", k, func(b []byte) []byte { return b[:len(b)-1] })
			case "changed":
				f.s3.Change("stuff", k, func(b []byte) []byte { b[len(b)/2] ^= 1; return b })
			case "gone":
				f.s3.Change("stuff", k, func([]byte) []byte { return nil })
			}
			if _, err := f.open().Browse(context.Background(), "ab12", all[len(all)-1], "", ""); err == nil || !strings.Contains(err.Error(), "can't be read any more") {
				t.Fatal(how, err)
			}
			if p := f.prove(); len(p.Damaged) != min(i+1, 2) || p.Error != "" { // the ones before stay damaged, until they are the fourth last
				t.Fatalf("%s: %+v", how, p)
			}
			sh(t, fmt.Sprintf("cd %s; echo new%d > many/d3/new", photos, i))
			now := tree(t, photos)
			r := f.run("done")
			if r.Moved > 1e6 || !strings.Contains(strings.Join(r.Notes, "\n"), "can't be read any more") {
				t.Fatal(how, r.Moved, r.Notes)
			}
			all = f.versions()
			f.back(all[len(all)-1], now)
		}
		for i := range 3 {
			sh(t, fmt.Sprintf("echo after%d > %s/many/d3/new", i, photos))
			f.run("done")
		}
		if p := f.prove(); len(p.Damaged) > 0 || p.Error != "" {
			t.Fatalf("%+v", p)
		}
		f.exact()
		f.job.Keep = was
	})
	t.Run("brake", func(t *testing.T) {
		f.t = t
		f.rules.Brake = 40
		f.job.Keep = keep.Rule{Last: 1}
		n := f.versions()
		sh(t, "mv "+photos+"/many /mnt/many")
		r := f.run("asks")
		if !strings.Contains(r.Error, "are gone") {
			t.Fatal(r.Error)
		}
		if v := f.versions(); len(v) != len(n)+1 {
			t.Fatal(v)
		}
		m := f.open()
		must(t, m.Answer("ab12", true))
		f.run("done")
		if len(f.versions()) != 1 {
			t.Fatal(f.versions())
		}
		f.exact()
		sh(t, "mv /mnt/many "+photos+"; mv "+photos+" /mnt/aside; mkdir "+photos)
		if r := f.run("asks"); !strings.Contains(r.Error, "is empty now") || len(f.versions()) != 1 {
			t.Fatal(r.Error)
		}
		must(t, f.open().Answer("ab12", false))
		sh(t, "rmdir "+photos+"; mv /mnt/aside "+photos)
		f.rules.Brake = 90
	})
	t.Run("changed all the time", func(t *testing.T) {
		f.t = t
		stop := make(chan struct{})
		over := make(chan struct{})
		go func() {
			defer close(over)
			x, _ := os.OpenFile(photos+"/large/more", os.O_RDWR, 0)
			defer x.Close()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				case <-time.After(time.Millisecond):
					x.WriteAt([]byte(fmt.Sprint(i)), int64(i)*7919%90000000)
				}
			}
		}()
		r := f.run("done")
		close(stop)
		<-over
		if !slices.ContainsFunc(r.Notes, func(s string) bool { return strings.Contains(s, "being changed") }) {
			t.Fatal(r.Notes)
		}
		if p := f.prove(); len(p.Damaged) > 0 || p.Error != "" {
			t.Fatalf("%+v", p)
		}
		f.exact()
	})
	t.Run("limits", func(t *testing.T) {
		f.t = t
		f.run("done")
		sh(t, "cd "+photos+"; rm large/more; for i in 1 2 3 4 5 6 7 8; do head -c 60000000 /dev/urandom > large/l$i; done")
		f.place.Metered = true
		f.rules.Internet = Internet{On: true, Budget: 560 << 20 / 2, Day: 1}
		r := f.run("waits")
		if !strings.Contains(r.Error, "limit") {
			t.Fatal(r.Error)
		}
		m := f.open()
		if s := m.View().Meter.Sent; s < 280<<20 || s > 330<<20 {
			t.Fatal(s)
		}
		f.rules.Internet = Internet{On: true, Speed: 40 << 20, Day: 1}
		at := time.Now()
		r = f.run("done")
		took := time.Since(at)
		t.Logf("%d MB in %v", r.Sent>>20, took)
		if took < time.Duration(r.Sent)*time.Second/(45<<20) {
			t.Fatal("it's faster than it may be")
		}
		f.rules.Internet = Internet{}
		all := f.versions()
		f.back(all[len(all)-1], tree(t, photos))
	})
	t.Run("secrets", func(t *testing.T) {
		f.t = t
		sh(t, "cd "+photos+"; head -c 100000000 /dev/urandom > large/l1")
		stop, said := make(chan struct{}), make(chan string, 1)
		go func() {
			out := ""
			for {
				select {
				case <-stop:
					said <- out
					return
				case <-time.After(3 * time.Millisecond):
				}
				ps, _ := filepath.Glob("/proc/[0-9]*/cmdline")
				for _, p := range ps {
					b, _ := os.ReadFile(p)
					if bytes.Contains(b, []byte("rclone")) && !bytes.Contains(b, []byte("serve")) {
						out += string(b) + "\n"
					}
				}
				filepath.Walk(filepath.Join(os.TempDir(), "arknas-backup-test"), func(p string, i os.FileInfo, err error) error {
					if err == nil && strings.Contains(p, "cloud-") && strings.Count(p[strings.Index(p, "cloud-"):], "/") == 0 && i.Mode().Perm() != 0o700 {
						out += "OPEN " + p + "\n"
					}
					return nil
				})
			}
		}()
		f.run("done")
		close(stop)
		out := <-said
		if len(out) < 100 || strings.Contains(out, "S3CRET") || strings.Contains(out, key) || strings.Contains(out, "OPEN") {
			t.Fatal(len(out), out[:min(len(out), 2000)])
		}
		b, _ := os.ReadFile(f.dir + "/state/history.json")
		c, _ := os.ReadFile(f.dir + "/state/backup.toml")
		if strings.Contains(string(b)+string(c), "S3CRET") || strings.Contains(string(b)+string(c), key) {
			t.Fatal("a secret is in the settings")
		}
		if x := sh(t, "find "+os.TempDir()+"/arknas-backup-test -name 'cloud-*'"); x != "" {
			t.Fatal("left over: " + x)
		}
	})
}

// The sign-in of Google Drive, with a server of our own in the place of Google.
func TestCloudSignIn(t *testing.T) {
	if os.Getenv("CLOUDS") == "" {
		t.Skip("only in a container")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	asked := ""
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		q.ParseForm()
		asked = q.Form.Encode()
		if q.Form.Get("code") != "good" {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":"invalid_grant"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"access_token":"ACCESS","refresh_token":"REFRESH","token_type":"Bearer","expires_in":3600}`)
	})}
	go s.Serve(l)
	defer s.Close()
	at := "http://" + l.Addr().String()
	cloudTestEnv = []string{"RCLONE_CONFIG_FAR_AUTH_URL=" + at + "/auth", "RCLONE_CONFIG_FAR_TOKEN_URL=" + at + "/token"}
	defer func() { cloudTestEnv = nil }()
	m := open(t, t.TempDir(), nil)
	ctx := context.Background()
	for _, kind := range []string{"drive", "dropbox"} {
		p := Place{Name: "Mine " + kind, Kind: "cloud", Cloud: kind, Path: "ArkNAS", Encrypt: true}
		for _, code := range []string{"bad", "good"} {
			in, err := m.SignInCloud(ctx, CloudTry{Place: p, Values: map[string]string{"client_id": "own-id", "client_secret": "own-secret"}})
			must(t, err)
			u, err := url.Parse(in.URL)
			must(t, err)
			q := u.Query()
			if q.Get("client_id") != "own-id" || kind == "drive" && !strings.HasSuffix(q.Get("scope"), "drive.file") || strings.Contains(in.URL, "own-secret") {
				t.Fatal(in.URL)
			}
			if err := m.SignedInCloud(ctx, in.ID, "https://example.com/"); err == nil || !strings.Contains(err.Error(), "Copy the whole address") {
				t.Fatal(err)
			}
			err = m.SignedInCloud(ctx, in.ID, q.Get("redirect_uri")+"?state="+url.QueryEscape(q.Get("state"))+"&code="+code)
			if code == "bad" {
				if err == nil || strings.Contains(err.Error(), "own-secret") {
					t.Fatal(err)
				}
				t.Log(err)
				continue
			}
			must(t, err)
			if !strings.Contains(asked, "own-secret") && !strings.Contains(asked, "good") {
				t.Fatal(asked)
			}
			id, err := m.PutPlace(p)
			must(t, err)
			must(t, m.PutCloudAccess(id, map[string]string{"client_id": "own-id", "client_secret": "own-secret", "sign_in": in.ID}))
			a, err := m.CloudAccess(id)
			if err != nil || !a.SignedIn || strings.Contains(fmt.Sprint(*a), "ACCESS") || !strings.Contains(m.access(id)["token"], "REFRESH") {
				t.Fatal(a, err)
			}
		}
	}
}
