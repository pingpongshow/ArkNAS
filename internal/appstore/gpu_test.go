package appstore

import (
	"strings"
	"testing"

	"arrayinspect/internal/docker"
)

const someGPUs = `
needs_card = ["voice"]

[[films]]
card = "nvidia"
[[films]]
card = "amd"
image = "x/films:rocm"
compute = true
note = "Large."

[[voice]]
card = "nvidia"

[[pair]]
card = "amd"
[pair.containers.web]
[pair.containers.sound]
image = "x/sound:rocm"

[[wrong]]
card = "voodoo"

[[later]]
card = "amd"
magic = true
`

func TestGPUs(t *testing.T) {
	f, wrong := readGPUs([]byte(someGPUs))
	if len(wrong) != 2 || !strings.Contains(wrong[0], "later.magic") || !strings.Contains(wrong[1], "voodoo") || len(f.options) != 3 {
		t.Fatalf("%q %v", wrong, f.options)
	}
	single := func(n string) entry {
		e := entry{Item: Item{Name: n, List: "arknas"}}
		e.App.App = docker.New("")
		e.App.Image = "x/" + n
		if err := e.take(f); err != nil {
			t.Fatal(err)
		}
		return e
	}
	nv, amd := docker.Graphics{Card: "nvidia", Ready: true}, docker.Graphics{Card: "amd", Ready: true}
	off := docker.Graphics{Card: "nvidia"}
	films, voice := single("films"), single("voice")
	pick := func(e entry, a Around) string {
		g := e.choice(a.Cards).pick(a)
		if g == nil {
			return ""
		}
		return g.Card + " " + g.Image
	}
	for _, x := range []struct {
		e    entry
		a    Around
		want string
	}{
		{films, Around{Cards: []docker.Graphics{amd, nv}}, "nvidia "}, // in the order of the list
		{films, Around{Cards: []docker.Graphics{amd, off}}, "amd x/films:rocm"},
		{films, Around{}, "none "},
		{films, Around{Cards: []docker.Graphics{off}}, "none "},
		{voice, Around{Cards: []docker.Graphics{off}}, "nvidia "},
		{voice, Around{}, "nvidia "},
		{films, Around{Self: "f", Cards: []docker.Graphics{nv}}, ""}, // from before there was a choice
		{films, Around{Self: "f", Cards: []docker.Graphics{nv}, GPU: &docker.GPU{Card: "amd"}}, "amd x/films:rocm"},
		{films, Around{Self: "f", GPU: &docker.GPU{Card: "none"}}, "none "},
		{single("plain"), Around{Cards: []docker.Graphics{nv}}, ""},
	} {
		if got := pick(x.e, x.a); got != x.want {
			t.Errorf("%s with %+v: %q, not %q", x.e.Name, x.a, got, x.want)
		}
	}
	g := entry{Item: Item{Name: "pair", Many: true}, Group: group{Compose: "services:\n  web:\n    image: a\n"}}
	if err := g.take(f); err == nil || !strings.Contains(err.Error(), "sound") {
		t.Errorf("a container that isn't there: %v", err)
	}
	g.Group.Compose += "  sound:\n    image: b\n"
	if err := g.take(f); err != nil || len(g.gpus) != 1 {
		t.Error(err)
	}
	a := docker.App{Image: "x/films:rocm", GPU: &films.gpus[1].GPU}
	now := docker.App{Image: "x/films:rocm2", GPU: &docker.GPU{Card: "amd", GPUPart: docker.GPUPart{Image: "x/films:rocm2"}}}
	if n, says := Newer(a, now); len(says) != 2 || n.GPU.Image != "x/films:rocm2" {
		t.Errorf("%+v %q", n, says)
	}
}
