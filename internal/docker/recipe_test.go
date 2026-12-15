package docker

import (
	"slices"
	"strings"
	"testing"
)

func TestTemplate(t *testing.T) {
	a := New("notes")
	a.Image, a.Category, a.Pages.Registry = "example.org/notes:1", "Office", "https://example.org/notes"
	a.Vars = []Variable{{Name: "PASS", Value: "very secret", Secret: true}, {Name: "MODE", Value: "fast", Choices: []string{"fast", "safe"}}}
	a.Folders = []Folder{{Outside: "/mnt/user/appdata/notes", Inside: "/data", Share: true}}
	a.MAC, a.From = "02:42:ac:11:00:02", "arknas/notes"
	s, err := a.Template()
	if err != nil || strings.Contains(s, "very secret") || strings.Contains(s, "02:42") {
		t.Fatal(err, s)
	}
	b, notes, err := FromTemplate([]byte(s))
	if err != nil || b.Category != "Office" || !b.Folders[0].Share || b.MAC != "" || b.From != "" || !slices.Equal(b.Vars[1].Choices, []string{"fast", "safe"}) || len(notes) != 1 || !strings.Contains(notes[0], "PASS") {
		t.Error(err, notes, b)
	}
	if a.Vars[0].Value != "very secret" || a.Vars[0].Required {
		t.Error("the container itself was changed")
	}
	if v, _ := b.spec(); v.HostConfig.Mounts[0].BindOptions.Propagation != "rshared" {
		t.Error(v.HostConfig.Mounts)
	}
	for _, bad := range []string{"", "   ", "hello", "name = 'x'", "<html></html>", "image = 3"} {
		if _, _, err := FromTemplate([]byte(bad)); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	x, _, err := FromTemplate([]byte(`<Container version="2"><Name>x1</Name><Repository>a/b</Repository><Category>MediaServer:Video Tools:</Category><Registry>https://hub.docker.com/r/a/b</Registry>
<Config Name="Mode" Target="MODE" Default="one|two|three" Type="Variable">two</Config><Config Name="Other" Target="OTHER" Default="one|two" Type="Variable"/><Config Name="D" Target="/d" Default="/mnt/user/d" Mode="ro,shared" Type="Path"/></Container>`))
	if err != nil || x.Category != "Media" || x.Pages.Registry == "" || x.Vars[0].Value != "two" || len(x.Vars[0].Choices) != 3 || x.Vars[0].Usual != "one" || x.Vars[1].Value != "one" || !x.Folders[0].Share || !x.Folders[0].ReadOnly {
		t.Errorf("%v %+v", err, x)
	}
}

func TestTailMore(t *testing.T) {
	a := New("web")
	a.Image, a.Tail, a.TailOpen = "a/b", "web", true
	if a.Valid() == nil {
		t.Error("open without a page")
	}
	v := a.Version()
	a.TailWeb, a.TailExit, a.TailHome = 80, "100.64.0.5", true
	if err := a.Valid(); err != nil || !slices.ContainsFunc(a.Risks(), func(s string) bool { return strings.Contains(s, "internet") }) {
		t.Error(err, a.Risks())
	}
	b := a
	b.TailOpen, b.TailExit, b.TailHome = false, "", false
	if a.Version() != b.Version() || v == a.Version() {
		t.Error("only its port makes it a new container")
	}
	a.TailExit = "--ssh"
	if a.Valid() == nil {
		t.Error("an option was taken for an address")
	}
}
