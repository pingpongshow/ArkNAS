package takeover

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Stick is a boot stick of an Unraid system.
type Stick struct {
	Part string `json:"part"` // the kernel's name of its partition
	Name string `json:"name"` // of its maker
}

// Box is a container that Unraid had.
type Box struct {
	Name  string
	Image string
	Group string // the Compose project that it belongs to
	// Files, Home and EnvFiles are where Compose had the project's files. They're empty for
	// one that was made without them.
	Files    []string
	Home     string
	EnvFiles []string
	Always   bool // Docker starts it again by itself
	Local    bool // its image was made there, and can't be loaded from anywhere
	Ours     bool // made from a template
	Start    bool // with the server
	Order    int
	Wait     int // seconds before the next one
	Joined   map[string]Net
	Keeps    []string // named volumes, in which it keeps files
	Hidden   []string // folders of the container whose files are in a volume without a name
}

var (
	nameless = regexp.MustCompile(`^[0-9a-f]{64}$`)
	named    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,200}$`)
)

// Volume is the folder with a volume's files, below Docker's own.
func Volume(dir, name string) (string, error) {
	at := filepath.Join(dir, "volumes", name, "_data")
	if s, err := os.Lstat(at); !named.MatchString(name) || err != nil || !s.IsDir() {
		return "", fmt.Errorf("Unraid's Docker has no files of the volume %s", name)
	}
	return at, nil
}

// Net is how a container was in a network.
type Net struct {
	Address, Gateway string
	Bits             int
}

// Boxes reads the containers from the folder in which Docker keeps everything.
func Boxes(dir string) ([]Box, error) {
	if _, err := os.Stat(filepath.Join(dir, "containers")); err != nil {
		return nil, fmt.Errorf("there are no containers in it: %w", err)
	}
	starts, waits := map[string]int{}, map[string]int{}
	if b, err := read(filepath.Join(dir, "unraid-autostart"), 1<<20); err == nil {
		for i, l := range strings.Split(string(b), "\n") {
			if f := strings.Fields(l); len(f) > 0 {
				starts[f[0]] = i + 1
				if len(f) > 1 {
					waits[f[0]], _ = strconv.Atoi(f[1])
				}
			}
		}
	}
	pulled, known := loaded(dir)
	fs, _ := filepath.Glob(filepath.Join(dir, "containers", "*", "config.v2.json"))
	out := []Box{}
	for _, f := range fs {
		b, err := read(f, 8<<20)
		if err != nil {
			continue
		}
		var c struct {
			Name   string
			Image  string // its ID
			Config struct {
				Image  string
				Labels map[string]string
			}
			MountPoints     map[string]struct{ Type, Name, Destination string }
			NetworkSettings struct {
				Networks map[string]*struct {
					IPAddress, Gateway string
					IPPrefixLen        int
					IPAMConfig         *struct{ IPv4Address string }
				}
			}
		}
		if json.Unmarshal(b, &c) != nil || c.Name == "" {
			continue
		}
		l := c.Config.Labels
		x := Box{Name: strings.TrimPrefix(c.Name, "/"), Image: c.Config.Image, Group: l["com.docker.compose.project"], Ours: l["net.unraid.docker.managed"] == "dockerman", Joined: map[string]Net{}}
		if x.Group != "" {
			x.Files, x.Home, x.EnvFiles = list(l["com.docker.compose.project.config_files"]), l["com.docker.compose.project.working_dir"], list(l["com.docker.compose.project.environment_file"])
		}
		var h struct{ RestartPolicy struct{ Name string } }
		if b, err := read(filepath.Join(filepath.Dir(f), "hostconfig.json"), 1<<20); err == nil && json.Unmarshal(b, &h) == nil {
			x.Always = h.RestartPolicy.Name == "always" || h.RestartPolicy.Name == "unless-stopped"
		}
		x.Local = known && c.Image != "" && !pulled[c.Image]
		x.Order = starts[x.Name]
		x.Start, x.Wait = x.Order > 0, waits[x.Name]
		for n, v := range c.NetworkSettings.Networks {
			if v != nil {
				y := Net{v.IPAddress, v.Gateway, v.IPPrefixLen}
				if y.Address == "" && v.IPAMConfig != nil {
					y.Address = v.IPAMConfig.IPv4Address
				}
				x.Joined[n] = y
			}
		}
		for _, v := range c.MountPoints {
			if v.Type == "volume" && nameless.MatchString(v.Name) {
				x.Hidden = append(x.Hidden, v.Destination)
			} else if v.Type == "volume" {
				x.Keeps = append(x.Keeps, v.Name)
			}
		}
		slices.Sort(x.Keeps)
		slices.Sort(x.Hidden)
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b Box) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// loaded are the IDs of images that were loaded from somewhere: Docker knows their digest
// there. Those made on the server have only a name.
func loaded(dir string) (map[string]bool, bool) {
	fs, _ := filepath.Glob(filepath.Join(dir, "image", "*", "repositories.json"))
	out, known := map[string]bool{}, false
	for _, f := range fs {
		b, err := read(f, 8<<20)
		var x struct{ Repositories map[string]map[string]string }
		if err != nil || json.Unmarshal(b, &x) != nil {
			continue
		}
		known = true
		for _, refs := range x.Repositories {
			for ref, id := range refs {
				if strings.Contains(ref, "@") {
					out[id] = true
				}
			}
		}
	}
	return out, known
}

// list reads a label with paths, which Compose separates with commas.
func list(s string) (out []string) {
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Subnet is the range of addresses of a network, as far as a container's place in it says.
func (n Net) Subnet() string {
	a, err := netip.ParseAddr(n.Address)
	if err != nil || n.Bits < 8 || n.Bits > 30 || !a.Is4() {
		return ""
	}
	return netip.PrefixFrom(a, n.Bits).Masked().String()
}

// VM is a virtual machine that Unraid had.
type VM struct {
	Text  string
	Start bool
	Vars  string // the file in which its firmware keeps its settings
	TPM   string // the file of its security chip
}

// Machines reads them from the folder of libvirt's settings. The files are copied to a place
// where they stay.
func Machines(dir, keep string) ([]VM, error) {
	fs, _ := filepath.Glob(filepath.Join(dir, "qemu", "*.xml"))
	out := []VM{}
	for _, f := range fs {
		b, err := read(f, 1<<20)
		if err != nil {
			return nil, err
		}
		x := VM{Text: string(b)}
		_, err = os.Lstat(filepath.Join(dir, "qemu", "autostart", filepath.Base(f)))
		x.Start = err == nil
		id := strings.ToLower(between(x.Text, "<uuid>", "</uuid>"))
		if len(id) == 36 && !strings.ContainsAny(id, "/.") {
			if vs, _ := filepath.Glob(filepath.Join(dir, "qemu", "nvram", id+"*.fd")); len(vs) > 0 {
				// The description says which one, if there are several.
				at := slices.IndexFunc(vs, func(v string) bool { return strings.Contains(x.Text, "/"+filepath.Base(v)) })
				x.Vars = filepath.Join(keep, id+".vars")
				if err := take(vs[max(at, 0)], x.Vars, 64<<20); err != nil {
					return nil, err
				}
			}
			t := filepath.Join(dir, "qemu", "swtpm", "tpm-states", id, "tpm2", "tpm2-00.permall")
			if _, err := os.Stat(t); err == nil {
				x.TPM = filepath.Join(keep, id+".tpm")
				if err := take(t, x.TPM, 4<<20); err != nil {
					return nil, err
				}
			}
		}
		out = append(out, x)
	}
	return out, nil
}

func between(s, a, b string) string {
	_, s, ok := strings.Cut(s, a)
	s, _, ok2 := strings.Cut(s, b)
	if !ok || !ok2 {
		return ""
	}
	return strings.TrimSpace(s)
}
