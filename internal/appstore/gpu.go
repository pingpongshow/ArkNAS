package appstore

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/docker"
)

// A list's gpu.toml, beside apps and plugins, says which of its programs can use a graphics card,
// and what each needs for one: another image, or values. The devices themselves are up to the
// server. Older versions of ArkNAS don't read the file at all, so their programs stay as they are.
//
//	needs_card = ["vllm"]     # those that don't work without one
//
//	[[marquee]]
//	card = "amd"              # "nvidia", "amd" or "intel"
//	note = "…"                # what one should know before choosing it
//	[marquee.containers.soundprint]
//	image = "…:rocm"

// GPUOption is one kind of card that a program can use.
type GPUOption struct {
	docker.GPU
	Note string `toml:"note,omitempty" json:"note,omitempty"`
	// Have says that the server has such a card, and Ready that its driver works.
	Have  bool `toml:"-" json:"have"`
	Ready bool `toml:"-" json:"ready"`
}

// GPUChoice is what a program can be set up for.
type GPUChoice struct {
	Image   string      `json:"image,omitempty"` // the one without a card, of a single container
	Needs   bool        `json:"needs"`           // it doesn't work without a card
	Options []GPUOption `json:"options"`
}

type gpuFile struct {
	needs   []string
	options map[string][]GPUOption
}

// readGPUs reads a list's gpu.toml. What is wrong with single programs is named, and only they
// are left without a choice.
func readGPUs(b []byte) (f gpuFile, wrong []string) {
	f.options = map[string][]GPUOption{}
	var raw map[string]toml.Primitive
	m, err := toml.Decode(string(b), &raw)
	if err != nil {
		return f, []string{err.Error()}
	}
	for id, p := range raw {
		if id == "needs_card" {
			if err := m.PrimitiveDecode(p, &f.needs); err != nil {
				wrong = append(wrong, "needs_card is a list of names")
			}
			continue
		}
		var os []GPUOption
		if err := m.PrimitiveDecode(p, &os); err != nil {
			wrong = append(wrong, id+": "+err.Error())
			continue
		}
		if err := validGPUs(os); err != nil {
			wrong = append(wrong, id+": "+err.Error())
			continue
		}
		f.options[id] = os
	}
	for _, k := range m.Undecoded() {
		// It may matter, so the program isn't set up in half.
		wrong = append(wrong, k.String()+" isn't known")
		delete(f.options, k[0])
	}
	slices.Sort(wrong)
	return f, wrong
}

func validGPUs(os []GPUOption) error {
	seen := map[string]bool{}
	for _, o := range os {
		if !slices.Contains(docker.Makers, o.Card) {
			return fmt.Errorf("card is one of %s, not %q", strings.Join(docker.Makers, ", "), o.Card)
		}
		if seen[o.Card] {
			return fmt.Errorf("%s is in it twice", o.Card)
		}
		seen[o.Card] = true
		if err := o.GPU.Valid(); err != nil {
			return err
		}
	}
	return nil
}

// take puts the choices to a program, or says why they don't fit it.
func (e *entry) take(f gpuFile) error {
	os := f.options[e.Name]
	for _, o := range os {
		if e.Many && (len(o.Parts) == 0 || o.Image != "" || o.Compute || len(o.Values) > 0) {
			return fmt.Errorf("it's a group, so each choice names its containers")
		}
		if !e.Many && len(o.Parts) > 0 {
			return fmt.Errorf("it's a single container, so it has no containers to name")
		}
		for n := range o.Parts {
			if !slices.Contains(services(e.Group.Compose), n) {
				return fmt.Errorf("%s isn't a container of its Compose file", n)
			}
		}
	}
	e.gpus, e.needsCard = os, slices.Contains(f.needs, e.Name) && len(os) > 0
	return nil
}

// choice are those of a program for a server with these cards, or nil if it has none.
func (e entry) choice(cards []docker.Graphics) *GPUChoice { return e.with(e.App.Image, cards) }

// with is the same with another image for none.
func (e entry) with(image string, cards []docker.Graphics) *GPUChoice {
	if len(e.gpus) == 0 {
		return nil
	}
	c := &GPUChoice{Image: image, Needs: e.needsCard, Options: slices.Clone(e.gpus)}
	for i := range c.Options {
		for _, g := range cards {
			if o := &c.Options[i]; g.Card == o.Card {
				o.Have, o.Ready = true, o.Ready || g.Ready
			}
		}
	}
	return c
}

// pick is what a program gets: the card that it was set up for, or for a new one the first that
// works here, in the order of the list. One that was installed before there was a choice, or whose
// card the list doesn't have any more, stays as it is.
func (c *GPUChoice) pick(a Around) *docker.GPU {
	if c == nil {
		return a.GPU
	}
	if a.Self != "" {
		if a.GPU == nil {
			return nil
		}
		for _, o := range c.Options {
			if o.Card == a.GPU.Card {
				return &o.GPU
			}
		}
		return a.GPU
	}
	for _, o := range c.Options {
		if o.Ready {
			return &o.GPU
		}
	}
	if c.Needs { // the server may get one, or its driver, later
		for _, o := range c.Options {
			if o.Have {
				return &o.GPU
			}
		}
		return &c.Options[0].GPU
	}
	return &docker.GPU{Card: docker.NoCard}
}

// GPUs are the choices of the program that something was made from, such as "arknas/immich", or
// nil if the list has none.
func GPUs(from string, cards []docker.Graphics) *GPUChoice {
	es, _ := all()
	i := slices.IndexFunc(es, func(e entry) bool { return e.From() == from })
	if i < 0 {
		return nil
	}
	return es[i].choice(cards)
}

// otherImages are images that aren't of a program of the list, but hold one that can use a card,
// such as those that others make of it. A list's gpu-images.toml, beside gpu.toml, has them:
//
//	[[image]]
//	names = ["ghcr.io/someone/films"]
//	like = "films"            # it has the same choices as this program of the list
//
//	[[image]]
//	names = ["ghcr.io/someone/photos"]
//	image = "ghcr.io/someone/photos:latest"   # the one without a card
//	[[image.gpu]]             # as in gpu.toml
//	card = "nvidia"
//	image = "ghcr.io/someone/photos:cuda"
type otherImages struct {
	Names []string    `toml:"names"`
	Like  string      `toml:"like"`
	Image string      `toml:"image"`
	GPUs  []GPUOption `toml:"gpu"`
}

// readImages reads such a file. What is wrong is named and left out.
func readImages(b []byte, f gpuFile) (out []otherImages, wrong []string) {
	var x struct {
		Image []otherImages `toml:"image"`
	}
	m, err := toml.Decode(string(b), &x)
	if err != nil {
		return nil, []string{err.Error()}
	}
	if u := m.Undecoded(); len(u) > 0 { // it may matter
		return nil, []string{u[0].String() + " isn't known"}
	}
	for _, i := range x.Image {
		name := strings.Join(i.Names, ", ")
		no := func(why string) { wrong = append(wrong, name+": "+why) }
		if len(i.Names) == 0 || slices.ContainsFunc(i.Names, func(n string) bool { return n == "" || bare(n) != n }) {
			no("names are images without a version")
			continue
		}
		if i.Like != "" {
			if len(i.GPUs) > 0 || i.Image != "" {
				no("it's like another one, or has choices of its own, not both")
				continue
			}
			i.GPUs = f.options[i.Like]
			if slices.ContainsFunc(i.GPUs, func(o GPUOption) bool { return o.Image != "" || len(o.Parts) > 0 }) {
				no(i.Like + " needs images of its own, so this one can't be like it")
				continue
			}
		} else if err := validGPUs(i.GPUs); err != nil {
			no(err.Error())
			continue
		} else if slices.ContainsFunc(i.GPUs, func(o GPUOption) bool { return len(o.Parts) > 0 }) {
			no("it's a single container, so it has no containers to name")
			continue
		}
		if len(i.GPUs) == 0 {
			no("it has no choices")
			continue
		}
		out = append(out, i)
	}
	return out, wrong
}

// repository is an image without its version, the same for all places where it's published.
func repository(s string) string {
	s = bare(strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(s), "https://"), "index."))
	for _, p := range []string{"lscr.io/", "ghcr.io/"} {
		if r, ok := strings.CutPrefix(s, p); ok && strings.HasPrefix(r, "linuxserver/") {
			return r
		}
	}
	return s
}

var serviceImage = regexp.MustCompile(`^\s+image:\s*["']?([^"'\s#]+)`)
var composeUsual = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*:?-([^}]*)\}`)

// imagesOf are the images of a Compose file by the names of their containers.
func imagesOf(compose string) map[string]string {
	out, now := map[string]string{}, ""
	for l := range strings.Lines(compose) {
		l = strings.TrimRight(l, "\r\n")
		if m := serviceLine.FindStringSubmatch(l); m != nil {
			now = m[1]
		} else if m := serviceImage.FindStringSubmatch(l); m != nil && now != "" && out[now] == "" {
			out[now] = composeUsual.ReplaceAllString(m[1], "$1")
		}
	}
	return out
}

// GPUsOfImage are the choices for a container that wasn't made from a list, known by its image:
// that of a program of the lists, of one container of a group, or one of the others that a list
// knows. Nil if there is none.
func GPUsOfImage(image string, cards []docker.Graphics) *GPUChoice {
	want := repository(image)
	c := current.Load()
	if want == "" || c == nil {
		return nil
	}
	for _, x := range c.images {
		if slices.ContainsFunc(x.Names, func(n string) bool { return repository(n) == want }) {
			return entry{Item: Item{Name: want}, gpus: x.GPUs}.with(x.Image, cards)
		}
	}
	// Several programs can be made of one image. The one with the most choices says the most.
	var best *GPUChoice
	take := func(e entry, usual string) {
		same := repository(usual) == want
		for _, o := range e.gpus {
			same = same || o.Image != "" && repository(o.Image) == want
		}
		if same && len(e.gpus) > 0 && (best == nil || len(e.gpus) > len(best.Options)) {
			best = e.with(usual, cards)
		}
	}
	for _, e := range c.apps {
		if len(e.gpus) == 0 {
			continue
		}
		if !e.Many {
			take(e, e.App.Image)
			continue
		}
		for n, image := range imagesOf(e.Group.Compose) {
			one := entry{Item: e.Item}
			for _, o := range e.gpus {
				if p, ok := o.Parts[n]; ok {
					one.gpus = append(one.gpus, GPUOption{GPU: docker.GPU{Card: o.Card, GPUPart: p}, Note: o.Note})
				}
			}
			take(one, image)
		}
	}
	return best
}

// GPUChanged says whether the list has something else now for the card that a program was set up
// for.
func GPUChanged(from string, g *docker.GPU) bool {
	if g == nil || g.Card == docker.NoCard {
		return false
	}
	c := GPUs(from, nil)
	if c == nil {
		return false
	}
	return !g.Same(c.pick(Around{Self: "x", GPU: g}))
}
