package docker

import (
	"os"
	"testing"
)

func TestPictures(t *testing.T) {
	m := &Manager{Dir: t.TempDir(), Persist: func() error { return nil }, apps: map[string]App{}, stacks: map[string]Stack{"photos": {Name: "photos", From: "arknas/immich"}}, gone: map[string]Gone{},
		Shipped: func(from, part string) []byte { return []byte(from + " " + part) }}
	m.loadIcons()
	m.apps["films"] = App{Name: "films", Icon: "https://example.org/a.png", From: "arknas/jellyfin"}
	if p := m.Picture("films"); p.Own != "" || len(p.Places) != 1 || string(p.Shipped) != "arknas/jellyfin " {
		t.Errorf("%+v", p)
	}
	if p := m.pictured("photos-database-1", App{}, map[string]string{project: "photos", service: "database"}); string(p.Shipped) != "arknas/immich database" {
		t.Errorf("%+v", p)
	}
	if p := m.pictured("x", App{Icon: "file:///etc/passwd"}, map[string]string{"net.unraid.docker.icon": "/etc/passwd"}); p.there() {
		t.Errorf("%+v", p)
	}
	if m.SetPicture("nobody", []byte("x")) == nil || m.SetPicture("../films", []byte("x")) == nil {
		t.Error("a picture for nothing")
	}
	if err := m.SetPicture("films", []byte("mine")); err != nil || m.Picture("films").Own == "" {
		t.Fatal(err)
	}
	m.apps["cinema"] = m.apps["films"]
	delete(m.apps, "films")
	if err := m.moveIcon("films", "cinema"); err != nil || m.Picture("films").Own != "" {
		t.Error(err, "the old name keeps it")
	}
	if b, _ := os.ReadFile(m.Picture("cinema").Own); string(b) != "mine" {
		t.Errorf("%q", b)
	}
	m.loadIcons()
	if !m.icons["cinema"] {
		t.Error("it's forgotten")
	}
	m.gone["cinema"] = Gone{App: &App{}}
	if err := m.moveIcon("", "cinema"); err != nil || !m.icons["cinema"] {
		t.Error(err, "what comes back has lost it")
	}
	delete(m.gone, "cinema")
	if err := m.moveIcon("", "cinema"); err != nil || m.icons["cinema"] {
		t.Error(err, "another container gets it")
	}
	if err := m.SetPicture("cinema", nil); err != nil || m.Picture("cinema").Own != "" {
		t.Error(err)
	}
}
