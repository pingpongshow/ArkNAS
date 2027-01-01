package docker

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/BurntSushi/toml"
)

// GPU is the kind of graphics card that a program was set up for. The list says what the program
// needs for it, such as another image, and is noted here, so that it works without the list. Which
// devices and groups that means is up to the server, and is found out each time.
type GPU struct {
	Card string `toml:"card" json:"card"` // one of Makers, or NoCard
	GPUPart
	// Parts are the containers of a group that use it, by their names in the Compose file.
	Parts map[string]GPUPart `toml:"containers,omitempty" json:"containers,omitempty"`
}

// GPUPart is what one container needs for it.
type GPUPart struct {
	Image string `toml:"image,omitempty" json:"image,omitempty"` // instead of the usual one
	// Compute also gives it AMD's device for computing (ROCm).
	Compute bool              `toml:"compute,omitempty" json:"compute,omitempty"`
	Values  map[string]string `toml:"values,omitempty" json:"values,omitempty"`
}

// NoCard is the choice to work with the processor alone.
const NoCard = "none"

// Makers are the kinds of cards, and the numbers of their makers.
var Makers = []string{"nvidia", "amd", "intel"}

var makerOf = map[string]string{"0x10de": "nvidia", "0x1002": "amd", "0x8086": "intel"}

// Valid says what is wrong with it.
func (g *GPU) Valid() error {
	if g == nil {
		return nil
	}
	if g.Card != NoCard && !slices.Contains(Makers, g.Card) {
		return fmt.Errorf("a graphics card is one of %s or %s, not %q", strings.Join(Makers, ", "), NoCard, g.Card)
	}
	all := map[string]GPUPart{"": g.GPUPart}
	maps.Copy(all, g.Parts)
	for n, p := range all {
		if n != "" && !names.MatchString(n) {
			return fmt.Errorf("%q can't be a container", n)
		}
		if p.Image != "" && !images.MatchString(p.Image) {
			return fmt.Errorf("%q isn't the name of an image", p.Image)
		}
		if p.Compute && g.Card != "amd" {
			return fmt.Errorf("compute is only for cards of AMD")
		}
		for k, v := range p.Values {
			if !varName.MatchString(k) || strings.ContainsAny(v, "\x00\n") {
				return fmt.Errorf("%q can't be a variable", k)
			}
		}
	}
	return nil
}

// Same says whether two choices give a program the same.
func (g *GPU) Same(o *GPU) bool {
	if g == nil || o == nil {
		return g == o
	}
	a, _ := json.Marshal(g)
	b, _ := json.Marshal(o)
	return reflect.DeepEqual(a, b)
}

// Graphics is a graphics card of the server, as containers see it.
type Graphics struct {
	Card  string   `json:"card"`  // its maker, one of Makers
	Ready bool     `json:"ready"` // its driver works. One that a virtual machine has isn't
	Nodes []string `json:"nodes"` // such as "/dev/dri/renderD128"
}

// host is where the server's cards are looked for.
type host struct{ sys, dev string }

var gear = host{"/sys", "/dev"}

// Cards are the server's graphics cards from the makers that programs can use.
func Cards() []Graphics { return gear.cards() }

func (h host) cards() []Graphics {
	out := []Graphics{}
	ds, _ := filepath.Glob(filepath.Join(h.sys, "bus/pci/devices/*"))
	line := func(p string) string { b, _ := os.ReadFile(p); return strings.TrimSpace(string(b)) }
	for _, d := range ds {
		maker := makerOf[line(filepath.Join(d, "vendor"))]
		if maker == "" || !strings.HasPrefix(line(filepath.Join(d, "class")), "0x03") {
			continue
		}
		g := Graphics{Card: maker, Nodes: []string{}}
		ns, _ := filepath.Glob(filepath.Join(d, "drm/*"))
		for _, n := range ns {
			if n = filepath.Base(n); strings.HasPrefix(n, "card") || strings.HasPrefix(n, "renderD") {
				g.Nodes = append(g.Nodes, "/dev/dri/"+n)
				g.Ready = g.Ready || strings.HasPrefix(n, "renderD")
			}
		}
		if maker == "nvidia" { // nouveau has such devices too, but isn't of use here
			t, _ := os.Readlink(filepath.Join(d, "driver"))
			g.Ready = filepath.Base(t) == "nvidia"
		}
		out = append(out, g)
	}
	return out
}

// nodes are the devices for a container that uses the cards of a maker, and the groups that may
// open them. Only those of this maker are given, so that a program doesn't take another card.
// Those that aren't there are left out, so that the program can still work without them.
func (h host) nodes(maker string, compute bool) (devices, groups []string) {
	for _, c := range h.cards() {
		if c.Card == maker && c.Ready {
			devices = append(devices, c.Nodes...)
		}
	}
	if compute && len(devices) > 0 {
		devices = append(devices, "/dev/kfd")
	}
	devices = slices.DeleteFunc(devices, func(d string) bool {
		i, err := os.Stat(filepath.Join(h.dev, strings.TrimPrefix(d, "/dev/")))
		if err != nil {
			return true
		}
		if s, ok := i.Sys().(*syscall.Stat_t); ok && s.Gid != 0 {
			if g := strconv.Itoa(int(s.Gid)); !slices.Contains(groups, g) {
				groups = append(groups, g)
			}
		}
		return false
	})
	return devices, groups
}

// values are those of a part, with what NVIDIA's own runtime needs to convert videos too.
func (g *GPU) values(p GPUPart) map[string]string {
	v := map[string]string{}
	if g.Card == "nvidia" {
		v["NVIDIA_DRIVER_CAPABILITIES"] = "all"
	}
	maps.Copy(v, p.Values)
	return v
}

var gpuOption = regexp.MustCompile(`(^|\s)--(gpus|runtime)(=|\s+)("[^"]*"|'[^']*'|\S+)`)

// plain is the same container with the chosen card written out as devices, options and variables.
// What the description says about cards by itself gives way to the choice.
func (a App) plain() App {
	g := a.GPU
	if g == nil {
		return a
	}
	a.GPU = nil
	a.Options = strings.TrimSpace(gpuOption.ReplaceAllString(a.Options, ""))
	a.Devices = slices.DeleteFunc(slices.Clone(a.Devices), func(d Device) bool {
		p := filepath.Clean(d.Outside)
		return within(p, "/dev/dri") || p == "/dev/kfd" || strings.HasPrefix(p, "/dev/nvidia")
	})
	if g.Card == NoCard {
		return a
	}
	if g.Card == "nvidia" {
		a.Options = strings.TrimSpace(a.Options + " --gpus=all")
	} else {
		ds, gs := gear.nodes(g.Card, g.Compute)
		for _, d := range ds {
			a.Devices = append(a.Devices, Device{Outside: d})
		}
		for _, n := range gs {
			a.Options = strings.TrimSpace(a.Options + " --group-add=" + n)
		}
	}
	v := g.values(g.GPUPart)
	a.Vars = slices.DeleteFunc(slices.Clone(a.Vars), func(x Variable) bool { _, ok := v[x.Name]; return ok })
	for _, k := range slices.Sorted(maps.Keys(v)) {
		a.Vars = append(a.Vars, Variable{Name: k, Value: v[k]})
	}
	return a
}

// lacks is the maker of the card that something is set up for, if this server has none of it: by
// its choice, or for a container without one by what it asks of Nvidia's driver.
func (m *Manager) lacks(g *GPU, a *App, cards []Graphics) string {
	if g != nil {
		if g.Card == NoCard || slices.ContainsFunc(cards, func(c Graphics) bool { return c.Card == g.Card }) {
			return ""
		}
		return g.Card
	}
	if a == nil || m.NoCard == nil || !m.NoCard() {
		return ""
	}
	s, err := a.spec()
	if err != nil || !needsCard(s.Env, s.HostConfig.Runtime, s.HostConfig.DeviceRequests, s.HostConfig.Devices) {
		return ""
	}
	return "nvidia"
}

// third is the file with what a group gets for its graphics card. It's made anew each time that
// the group is read, since the devices of a server can change. The owner's own changes come after
// it, so they win.
const third = "compose.gpu.yaml"

// layer writes it, or removes it.
func layer(dir string) error {
	var x struct {
		GPU *GPU `toml:"gpu"`
	}
	if _, err := toml.DecodeFile(filepath.Join(dir, "stack.toml"), &x); err != nil && !os.IsNotExist(err) {
		return err
	}
	var text string
	for _, f := range []string{"compose.yaml", second} {
		b, _ := os.ReadFile(filepath.Join(dir, f))
		text += string(b) + "\n"
	}
	f := filepath.Join(dir, third)
	b := x.GPU.file(text)
	if b == nil {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if old, err := os.ReadFile(f); err == nil && string(old) == string(b) {
		return nil
	}
	return write(f, b)
}

// file is its text for a Compose file, or nil if there is nothing to say. JSON is YAML too.
func (g *GPU) file(compose string) []byte {
	if g == nil || g.Card == NoCard {
		return nil
	}
	all := map[string]any{}
	for n, p := range g.Parts {
		// A container that the owner took out of the file doesn't come back by this.
		if !regexp.MustCompile(`(?m)^\s+["']?` + regexp.QuoteMeta(n) + `["']?\s*:`).MatchString(compose) {
			continue
		}
		s := map[string]any{}
		if p.Image != "" {
			s["image"] = p.Image
		}
		v := g.values(p)
		if len(v) > 0 {
			for k := range v {
				v[k] = strings.ReplaceAll(v[k], "$", "$$")
			}
			s["environment"] = v
		}
		if g.Card == "nvidia" {
			s["deploy"] = map[string]any{"resources": map[string]any{"reservations": map[string]any{"devices": []any{map[string]any{"driver": "nvidia", "count": "all", "capabilities": []string{"gpu"}}}}}}
		} else if ds, gs := gear.nodes(g.Card, p.Compute); len(ds) > 0 {
			for i := range ds {
				ds[i] += ":" + ds[i]
			}
			s["devices"] = ds
			if len(gs) > 0 {
				s["group_add"] = gs
			}
		}
		if len(s) > 0 {
			all[n] = s
		}
	}
	if len(all) == 0 {
		return nil
	}
	b, _ := json.MarshalIndent(map[string]any{"services": all}, "", "  ")
	return append(b, '\n')
}
