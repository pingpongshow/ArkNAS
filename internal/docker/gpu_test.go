package docker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// server makes a computer with an NVIDIA, an AMD and an Intel card, the last kept for machines.
func server(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	put := func(p, s string) {
		p = filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pci := "sys/bus/pci/devices/"
	for _, c := range []struct{ at, vendor, class, driver, nodes string }{
		{"0000:00:02.0", "0x8086", "0x030000", "vfio-pci", ""},
		{"0000:01:00.0", "0x10de", "0x030000", "nvidia", "card0 renderD128"},
		{"0000:02:00.0", "0x1002", "0x030000", "amdgpu", "card1 renderD129"},
		{"0000:03:00.0", "0x1002", "0x040300", "snd_hda_intel", ""}, // its sound isn't a card
	} {
		put(pci+c.at+"/vendor", c.vendor+"\n")
		put(pci+c.at+"/class", c.class+"\n")
		if err := os.Symlink("/x/drivers/"+c.driver, filepath.Join(root, pci, c.at, "driver")); err != nil {
			t.Fatal(err)
		}
		for _, n := range strings.Fields(c.nodes) {
			put(pci+c.at+"/drm/"+n+"/dev", "")
			put("dev/dri/"+n, "")
		}
	}
	put("dev/kfd", "")
	old := gear
	gear = host{filepath.Join(root, "sys"), filepath.Join(root, "dev")}
	t.Cleanup(func() { gear = old })
}

func TestCards(t *testing.T) {
	server(t)
	b, _ := json.Marshal(Cards())
	want := `[{"card":"intel","ready":false,"nodes":[]},{"card":"nvidia","ready":true,"nodes":["/dev/dri/card0","/dev/dri/renderD128"]},{"card":"amd","ready":true,"nodes":["/dev/dri/card1","/dev/dri/renderD129"]}]`
	if string(b) != want {
		t.Errorf("got  %s\nwant %s", b, want)
	}
}

func TestGPUOfApp(t *testing.T) {
	server(t)
	a := New("films")
	a.Image, a.Options = "x/y:1", "--init --gpus all --shm-size=2g"
	a.Devices = []Device{{Outside: "/dev/dri"}, {Outside: "/dev/sr0"}}
	a.Vars = []Variable{{Name: "DEVICE", Value: "cuda"}}
	before := a.Version()
	devices := func(a App) (out []string) {
		s, err := a.spec()
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range s.HostConfig.Devices {
			out = append(out, d.PathOnHost)
		}
		return out
	}
	// Without a choice it's as it says itself.
	if d := devices(a); !slices.Equal(d, []string{"/dev/dri", "/dev/sr0"}) {
		t.Errorf("no choice: %v", d)
	}
	a.GPU = &GPU{Card: "amd", GPUPart: GPUPart{Compute: true, Values: map[string]string{"DEVICE": "rocm"}}}
	if a.Version() == before {
		t.Error("another card has to make another container")
	}
	if d := devices(a); !slices.Equal(d, []string{"/dev/sr0", "/dev/dri/card1", "/dev/dri/renderD129", "/dev/kfd"}) {
		t.Errorf("amd: %v", d)
	}
	s, _ := a.spec()
	if len(s.HostConfig.DeviceRequests) != 0 || !slices.Contains(s.Env, "DEVICE=rocm") || slices.Contains(s.Env, "DEVICE=cuda") || s.Labels[content] != a.Version() {
		t.Errorf("amd: %+v", s)
	}
	if os.Getgid() != 0 && len(s.HostConfig.GroupAdd) == 0 {
		t.Error("amd: the group of the device is missing")
	}
	a.GPU = &GPU{Card: "nvidia"}
	s, _ = a.spec()
	if len(s.HostConfig.DeviceRequests) != 1 || !slices.Contains(s.Env, "NVIDIA_DRIVER_CAPABILITIES=all") || !slices.Equal(devices(a), []string{"/dev/sr0"}) {
		t.Errorf("nvidia: %+v", s)
	}
	if l := a.Line(); strings.Count(l, "--gpus") != 1 {
		t.Errorf("the line: %s", l)
	}
	a.GPU = &GPU{Card: NoCard}
	s, _ = a.spec()
	if len(s.HostConfig.DeviceRequests) != 0 || !slices.Equal(devices(a), []string{"/dev/sr0"}) || s.HostConfig.ShmSize == 0 {
		t.Errorf("none: %+v", s)
	}
	// One whose driver doesn't work is left out, and the program goes on without it.
	a.GPU = &GPU{Card: "intel"}
	if d := devices(a); !slices.Equal(d, []string{"/dev/sr0"}) {
		t.Errorf("intel: %v", d)
	}
	b, err := toml.Marshal(a)
	var back App
	if _, e := toml.Decode(string(b), &back); err != nil || e != nil || !back.GPU.Same(a.GPU) {
		t.Errorf("it isn't kept: %v %v %s", err, e, b)
	}
	for _, g := range []GPU{{Card: "voodoo"}, {Card: "nvidia", GPUPart: GPUPart{Compute: true}}, {Card: "amd", GPUPart: GPUPart{Image: "a b"}}, {Card: "amd", Parts: map[string]GPUPart{"../x": {}}}} {
		if g.Valid() == nil {
			t.Errorf("%+v should be refused", g)
		}
	}
}

func TestGPUOfGroup(t *testing.T) {
	server(t)
	x := Stack{Name: "m", Compose: "services:\n  web:\n    image: a/b\n  sound:\n    image: a/c\n", Override: "services: {}\n",
		GPU: &GPU{Card: "amd", Parts: map[string]GPUPart{"web": {}, "sound": {Image: "a/c:rocm", Compute: true, Values: map[string]string{"A": "$x"}}, "gone": {Image: "a/d"}}}}
	dir := t.TempDir()
	read := func() map[string]map[string]any {
		if err := x.save(dir); err != nil {
			t.Fatal(err)
		}
		if err := layer(dir); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dir, third))
		if err != nil {
			return nil
		}
		var v struct{ Services map[string]map[string]any }
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatal(err)
		}
		return v.Services
	}
	s := read()
	if len(s) != 2 || s["sound"]["image"] != "a/c:rocm" || s["web"]["image"] != nil || len(s["web"]["devices"].([]any)) != 2 || len(s["sound"]["devices"].([]any)) != 3 || s["sound"]["environment"].(map[string]any)["A"] != "$$x" {
		t.Errorf("amd: %v", s)
	}
	if f := files(dir); len(f) != 6 || filepath.Base(f[3]) != third || filepath.Base(f[5]) != second {
		t.Errorf("the owner's changes have to come last: %v", f)
	}
	m := &Manager{stacks: map[string]Stack{"m": x}}
	if k := m.Files(group + "m"); !strings.Contains(k[gpuKept], "a/c:rocm") {
		t.Errorf("a backup doesn't have it: %v", k)
	}
	x.GPU = &GPU{Card: "nvidia", Parts: map[string]GPUPart{"web": {}}}
	if s = read(); len(s) != 1 || s["web"]["deploy"] == nil || s["web"]["devices"] != nil {
		t.Errorf("nvidia: %v", s)
	}
	x.GPU = &GPU{Card: NoCard}
	if s = read(); s != nil || len(files(dir)) != 4 {
		t.Errorf("none: %v", s)
	}
}

// What is set up for a card that this server doesn't have is said, whether it runs or not.
func TestLacks(t *testing.T) {
	server(t)
	none := true
	m := &Manager{NoCard: func() bool { return none }}
	app := func(options, device string) *App {
		a := New("x")
		a.Image, a.Options = "x/y:1", options
		if device != "" {
			a.Devices = []Device{{Outside: device}}
		}
		return &a
	}
	only := []Graphics{{Card: "intel", Ready: true}}
	for _, x := range []struct {
		g    *GPU
		a    *App
		want string
	}{
		{&GPU{Card: "nvidia"}, nil, "nvidia"}, {&GPU{Card: "amd"}, app("", ""), "amd"}, {&GPU{Card: "intel"}, nil, ""}, {&GPU{Card: NoCard}, app("--gpus=all", ""), ""},
		{nil, app("--gpus=all", ""), "nvidia"}, {nil, app("--runtime=nvidia", ""), "nvidia"}, {nil, app("--runtime=runc", ""), ""}, {nil, app("", "/dev/nvidia0"), "nvidia"}, {nil, app("", "/dev/dri"), ""}, {nil, nil, ""},
	} {
		if got := m.lacks(x.g, x.a, only); got != x.want {
			t.Errorf("%+v %+v: %q, not %q", x.g, x.a, got, x.want)
		}
	}
	if none = false; m.lacks(nil, app("--gpus=all", ""), only) != "" {
		t.Error("the card is there")
	}
	// A choice takes the place of Nvidia's own devices too.
	a := app("--runtime=nvidia --init", "/dev/nvidia0")
	a.GPU = &GPU{Card: "amd"}
	if p := a.plain(); strings.Contains(p.Options, "nvidia") || !strings.Contains(p.Options, "--init") || slices.ContainsFunc(p.Devices, func(d Device) bool { return strings.Contains(d.Outside, "nvidia") }) {
		t.Errorf("%+v", p)
	}
}
