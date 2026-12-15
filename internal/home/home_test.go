package home

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"arrayinspect/internal/docker"
)

func names(l []Shown) (s string) {
	for _, x := range l {
		s += x.Title + " "
	}
	return s
}

func TestList(t *testing.T) {
	apps := []docker.Seen{
		{Name: "films", State: "running", Page: "http://nas:8096/"},
		{Name: "database", State: "running"},
		{Name: "old", State: "stopped", Page: "http://nas:1/"},
		{Name: "admin-tool", State: "running", Page: "http://nas:9000/"},
		{Name: "books", State: "running", Network: "bridge", Ports: []docker.PortSeen{{Outside: 8083, Inside: 80, Protocol: "tcp"}}},
	}
	s := Settings{Apps: []Card{{Name: "admin-tool", Hidden: true}, {Name: "books", Title: "Library", Group: "Reading", Page: "http://[IP]:[PORT:80]/web"}}, Groups: []string{"Reading"}}
	l := s.List(apps, "nas", false)
	if names(l) != "Library films " || l[0].Page != "http://nas:8083/web" {
		t.Error(l)
	}
	if l := s.List(apps, "nas", true); names(l) != "Library admin-tool database films " || !l[1].Hidden {
		t.Error(l)
	}
	s = Settings{Groups: []string{"Two", "One"}, Apps: []Card{{Name: "films", Group: "One"}, {Name: "books"}, {Name: "database", Group: "One"}, {Name: "admin-tool", Group: "Two"}}}
	if l := s.List(apps, "nas", true); names(l) != "admin-tool films database books " {
		t.Error("not as it was arranged", l)
	}
}

func TestBook(t *testing.T) {
	var fail error
	b := &Book{File: filepath.Join(t.TempDir(), "home.toml"), Persist: func() error { return fail }}
	if b.Load() != nil || !b.Settings().On {
		t.Error("the usual settings")
	}
	good := Settings{On: true, Port: 8800, Apps: []Card{{Name: "a", Hidden: true}, {Name: "b"}}}
	for _, f := range []func(*Settings){
		func(s *Settings) { s.Port = 80 }, func(s *Settings) { s.Port = 8443 }, func(s *Settings) { s.Title = "a\nb" },
		func(s *Settings) { s.Groups = []string{"a", "a"} }, func(s *Settings) { s.Groups = []string{""} },
		func(s *Settings) { s.Apps = []Card{{Name: "a", Page: "javascript:alert(1)"}} },
		func(s *Settings) { s.Apps = []Card{{Name: "a", Hidden: true}, {Name: "a", Title: "x"}} },
	} {
		x := good
		if f(&x); b.Set(x, 8443, 80) == nil {
			t.Error("accepted", x)
		}
	}
	if err := b.Set(good, 443); err != nil || len(b.Settings().Apps) != 2 {
		t.Error(err, b.Settings())
	}
	fail = errors.New("no stick")
	if b.Set(Settings{Port: 9999}) == nil || b.Settings().Port != 8800 {
		t.Error("it isn't as before")
	}
	c := &Book{File: b.File}
	if c.Load() != nil || !c.Settings().Apps[0].Hidden {
		t.Error(c.Settings())
	}
	os.WriteFile(b.File, []byte("app = 5"), 0o600)
	if c.Load() == nil || c.Settings().On {
		t.Error("what was hidden could show")
	}
}
