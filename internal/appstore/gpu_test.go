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

// A container that wasn't made from a list gets its choices by its image.
func TestGPUsOfImage(t *testing.T) {
	old := current.Load()
	t.Cleanup(func() { current.Store(old) })
	f, wrong := readGPUs([]byte(`
[[films]]
card = "nvidia"
[[films]]
card = "intel"
[[speech]]
card = "nvidia"
image = "x/speech-gpu:latest"
[[model]]
card = "nvidia"
image = "x/model:cuda"
[[model]]
card = "amd"
image = "x/model:rocm"
compute = true
[[model-cuda]]
card = "nvidia"
[[pair]]
card = "nvidia"
[pair.containers.web]
[pair.containers.sound]
[[pair]]
card = "intel"
note = "New."
[pair.containers.sound]
image = "x/sound:intel"
`))
	if len(wrong) > 0 {
		t.Fatal(wrong)
	}
	images, wrong := readImages([]byte(`
[[image]]
names = ["linuxserver/films", "y/films"]
like = "films"
[[image]]
names = ["ghcr.io/y/photos"]
image = "ghcr.io/y/photos:latest"
[[image.gpu]]
card = "intel"
image = "ghcr.io/y/photos:openvino"
[[image]]
names = ["y/model"]
like = "model"
[[image]]
names = ["y/other"]
like = "gone"
[[image]]
names = ["y/other:1"]
like = "films"
[[image]]
names = ["y/other"]
[[image.gpu]]
card = "voodoo"
`), f)
	if len(images) != 2 || len(wrong) != 4 {
		t.Fatalf("%+v %q", images, wrong)
	}
	if _, wrong := readImages([]byte("[[image]]\nnames = [\"a/b\"]\nlike = \"films\"\nmagic = 1\n"), f); len(wrong) != 1 {
		t.Error("a key that isn't known is taken")
	}
	c := &catalog{images: images}
	for n, image := range map[string]string{"films": "x/films:latest", "speech": "x/speech-cpu:latest", "model": "x/model:server", "model-cuda": "x/model:cuda"} {
		e := entry{Item: Item{Name: n, List: "l"}}
		e.App.App = docker.New("")
		e.App.Image = image
		if err := e.take(f); err != nil {
			t.Fatal(err)
		}
		c.apps = append(c.apps, e)
	}
	p := entry{Item: Item{Name: "pair", List: "l", Many: true}, Group: group{Compose: "services:\n  web:\n    image: x/web:1\n  sound:\n    user: a\n    image: \"x/sound:${V:-latest}\"\n  base:\n    image: postgres:17\n"}}
	if err := p.take(f); err != nil {
		t.Fatal(err)
	}
	c.apps = append(c.apps, p)
	current.Store(c)
	cards := []docker.Graphics{{Card: "intel", Ready: true}}
	for image, want := range map[string]string{
		"x/films": "x/films:latest nvidia intel*", "docker.io/x/films:9.1": "x/films:latest nvidia intel*", "index.docker.io/x/films@sha256:00": "x/films:latest nvidia intel*",
		"lscr.io/linuxserver/films:latest": " nvidia intel*", "ghcr.io/linuxserver/films": " nvidia intel*", "y/films": " nvidia intel*",
		"ghcr.io/y/photos:cuda": "ghcr.io/y/photos:latest intel*=ghcr.io/y/photos:openvino", "y/photos": "",
		"x/model:cuda": "x/model:server nvidia=x/model:cuda amd=x/model:rocm", // the one that says more
		"x/speech-gpu": "x/speech-cpu:latest nvidia=x/speech-gpu:latest", "x/speech-cpu:2": "x/speech-cpu:latest nvidia=x/speech-gpu:latest",
		"x/web:3": "x/web:1 nvidia", "x/sound:old": "x/sound:latest nvidia intel*=x/sound:intel", "postgres:17": "", "": "", "z/films": "",
	} {
		got := ""
		if g := GPUsOfImage(image, cards); g != nil {
			got = g.Image
			for _, o := range g.Options {
				got += " " + o.Card
				if o.Ready {
					got += "*"
				}
				if o.Image != "" {
					got += "=" + o.Image
				}
				if len(o.Parts) > 0 {
					got += " with parts"
				}
			}
		}
		if got != want {
			t.Errorf("%s: %q, not %q", image, got, want)
		}
	}
	if g := GPUsOfImage("x/sound", nil); g.Options[1].Note != "New." {
		t.Error("the note is missing")
	}
}
