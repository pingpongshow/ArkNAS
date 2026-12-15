package manage

import (
	"context"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/access"

	"arrayinspect/internal/logview"
)

func TestLogView(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	var got []string
	old, was := lately, asked
	defer func() { lately, asked = old, was }()
	lately = func(_ context.Context, args ...string) ([]Line, error) {
		got = args
		return []Line{{Time: now.Add(-time.Minute), Level: 6, From: "kernel", Text: "a"}, {Time: now.Add(-time.Second), Level: 6, From: "kernel", Text: "a"}}, nil
	}
	boot := strings.Repeat("ab", 16)
	asked = func(_ context.Context, args ...string) []byte {
		if args[0] == "--list-boots" {
			return []byte(`[{"index":-1,"boot_id":"` + boot + `","first_entry":1700000000000000,"last_entry":1700000100000000},{"index":0,"boot_id":"` + strings.Repeat("cd", 16) + `","first_entry":1700000200000000,"last_entry":1700000300000000},{"index":1,"boot_id":"-x"}]`)
		}
		return []byte("arknas-manager.service\nwsdd2.service\n")
	}
	s := &Server{}
	s.SignIns.Add(SignIn{Time: now.Add(-30 * time.Second), User: "anna", From: "192.0.2.7"})
	s.SignIns.Add(SignIn{Time: now.Add(-20 * time.Second), From: "192.0.2.9", Problem: "the name or password is wrong"})
	ask := func(q string) (LogView, error) {
		x, err := s.logView(nil, httptest.NewRequest("GET", "/x?"+q, nil), access.Who{})
		v, _ := x.(LogView)
		return v, err
	}
	v, err := ask("")
	if err != nil || len(v.Entries) != 3 || v.More || !v.Entries[0].Sign.Good || v.Entries[1].Sign.Good || !v.Entries[1].Sign.Page || v.Entries[2].Count != 2 {
		t.Fatalf("%+v %v", v, err)
	}
	if v, err = ask("of=storage&level=3&find=a.b&boot=" + boot + "&lines=2&at=" + now.Format(time.RFC3339)); err != nil || !v.More || len(v.Entries) != 1 {
		t.Errorf("%+v %v", v, err)
	}
	for _, w := range []string{"arknas-storage", boot, `--grep=a\.b`} {
		if !slices.Contains(got, w) {
			t.Errorf("%v has no %s", got, w)
		}
	}
	for _, q := range []string{"of=x", "of=x:y", "boot=-1", "level=9", "at=now", "of=plugin:x"} {
		if _, err := ask(q); err == nil {
			t.Errorf("%s is taken", q)
		}
	}
	x, err := s.logParts(nil, httptest.NewRequest("GET", "/x", nil), access.Who{})
	p := x.(LogParts)
	if err != nil || len(p.Boots) != 2 || !p.Boots[0].Again || p.Boots[1].ID != boot {
		t.Errorf("%+v %v", p, err)
	}
	for _, y := range p.Parts {
		if want := !slices.Contains([]string{"all", "kernel", "pages", "sharing"}, y.ID); y.None != want {
			t.Errorf("%+v", y)
		}
	}
}

func TestEnd(t *testing.T) {
	f := t.TempDir() + "/x"
	os.WriteFile(f, []byte("first\nsecond\nthird\n"), 0o600)
	if b, more, err := end(f, 10); string(b) != "third\n" || !more || err != nil {
		t.Errorf("%q %v %v", b, more, err)
	}
	if b, more, _ := end(f, 100); len(b) != 19 || more {
		t.Errorf("%q", b)
	}
}

func TestTerms(t *testing.T) {
	s := &Server{Config: t.TempDir(), Persist: func() error { return nil }}
	if s.Terms().Read != 0 {
		t.Error("nobody has read them")
	}
	if s.agree(TermsNow+1, "anna") == nil {
		t.Error("an unknown text is confirmed")
	}
	if err := s.agree(TermsNow, "anna"); err != nil {
		t.Fatal(err)
	}
	if x := s.Terms(); x.Read != TermsNow || x.By != "anna" || x.At.IsZero() {
		t.Errorf("%+v", x)
	}
	dirs := licenceDirs
	defer func() { licenceDirs = dirs }()
	a, d := t.TempDir(), t.TempDir()
	licenceDirs = map[string]string{"arknas": a, "debian": d}
	os.WriteFile(a+"/preact-MIT.txt", []byte("x"), 0o644)
	os.Mkdir(d+"/samba", 0o755)
	os.WriteFile(d+"/samba/copyright", []byte("y\xff"), 0o644)
	if l := licences(); len(l) != 2 || l[0].Name != "preact-MIT.txt" || l[1].Of != "debian" {
		t.Errorf("%+v", l)
	}
	if b, err := licence("debian", "samba"); string(b) != "y?" || err != nil {
		t.Errorf("%q %v", b, err)
	}
	for _, n := range []string{"..", "../x", ".x", "a/b", "none"} {
		if _, err := licence("debian", n); err == nil {
			t.Errorf("%q is a licence", n)
		}
	}
}

func TestAway(t *testing.T) {
	at := func(m int) time.Time { return time.Unix(1e9, 0).Add(time.Duration(m) * time.Minute) }
	if n := away([]logview.Boot{{From: at(1000), To: at(1100)}, {From: at(500), To: at(700)}, {From: at(100), To: at(498)}}); n != 180 {
		t.Error(n)
	}
	if n := away(nil); n != 0 {
		t.Error(n)
	}
}
