package extra

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// List is what containers get of a package. It's in it as inject.json.
type List struct {
	Libraries []Library `json:"libraries"`
	Programs  []string  `json:"programs"` // such as "usr/bin/nvidia-smi"
	Files     []File    `json:"files,omitempty"`
}

// File tells programs which library to use.
type File struct {
	File  string `json:"file"`
	To    string `json:"to"`              // such as "/etc/OpenCL/vendors/nvidia.icd"
	Draws bool   `json:"draws,omitempty"` // only for containers that ask for graphics
}

// Library is one file that programs look for under several names.
type Library struct {
	File  string   `json:"file"`
	Names []string `json:"names"`
	Draws bool     `json:"draws,omitempty"` // only for containers that ask for graphics
}

// Node is a device in /dev.
type Node struct {
	Path         string
	Major, Minor int64
	Card         string // the card's number. Without one, it's for all of them
	Draws        bool   // only for containers that ask for graphics
}

// Hook is the program by which Docker recognises that graphics cards can be given to
// containers. It's our own, and does nothing itself.
const Hook = "nvidia-container-runtime-hook"

func env(c map[string]any, name string) (string, bool) {
	proc, _ := c["process"].(map[string]any)
	l, _ := proc["env"].([]any)
	for i := len(l) - 1; i >= 0; i-- { // Docker adds its own at the end
		s, _ := l[i].(string)
		if v, ok := strings.CutPrefix(s, name+"="); ok {
			return v, true
		}
	}
	return "", false
}

// draws says whether a container asks for more than computing and videos. The names are those
// that Nvidia's own programs know, so containers that were made for Unraid have them already.
func draws(c map[string]any) bool {
	v, _ := env(c, "NVIDIA_DRIVER_CAPABILITIES")
	return slices.ContainsFunc(strings.Split(v, ","), func(s string) bool {
		s = strings.TrimSpace(s)
		return s == "all" || s == "graphics" || s == "display"
	})
}

// Wanted says which cards a container wants, from its description: "" for none, or such as
// "all" and "0,1". named is whether it was started with Nvidia's runtime. It also takes
// Docker's hook out of the description.
func Wanted(c map[string]any, named bool) string {
	hooks, _ := c["hooks"].(map[string]any)
	asked := named
	for _, k := range []string{"prestart", "createRuntime"} {
		l, _ := hooks[k].([]any)
		l = slices.DeleteFunc(l, func(h any) bool {
			m, _ := h.(map[string]any)
			p, _ := m["path"].(string)
			is := filepath.Base(p) == Hook
			asked = asked || is
			return is
		})
		if len(l) > 0 {
			hooks[k] = l
		} else if hooks != nil {
			delete(hooks, k)
		}
	}
	if !asked {
		return ""
	}
	v, ok := env(c, "NVIDIA_VISIBLE_DEVICES")
	if !ok {
		return "all"
	}
	if v == "void" || v == "none" {
		return ""
	}
	return v
}

// choose picks the devices for what is wanted. Besides the cards themselves, every container
// needs those for all of them. uuids has each card's number by its long name.
func choose(want string, all []Node, uuids map[string]string) ([]Node, error) {
	var out []Node
	found := map[string]bool{}
	wants := strings.Split(want, ",")
	for _, n := range all {
		if n.Card == "" {
			out = append(out, n)
			continue
		}
		for _, w := range wants {
			if w == "all" || w == n.Card || uuids[w] == n.Card {
				found[w] = true
				if !slices.Contains(out, n) {
					out = append(out, n)
				}
			}
		}
	}
	for _, w := range wants {
		if !found[w] && w != "all" {
			return nil, fmt.Errorf("there is no Nvidia card %s", w)
		}
	}
	if len(found) == 0 {
		return nil, errors.New("there is no Nvidia card")
	}
	return out, nil
}

// NotLoaded begins the reason why a container with a card can't start without the driver. Docker
// keeps it with the container.
const NotLoaded = "the Nvidia driver isn't loaded"

// Inject gives a container the devices, libraries and programs. top is where the package is.
func Inject(c map[string]any, bundle, top, want string, all []Node, uuids map[string]string) error {
	b, err := os.ReadFile(filepath.Join(top, "inject.json"))
	if err != nil {
		return errors.New(NotLoaded + ". Install its package on the page Plugins")
	}
	var l List
	if err := json.Unmarshal(b, &l); err != nil {
		return err
	}
	drawing := draws(c)
	if !drawing {
		all = slices.DeleteFunc(slices.Clone(all), func(n Node) bool { return n.Draws })
	}
	nodes, err := choose(want, all, uuids)
	if err != nil {
		return err
	}
	root, _ := c["root"].(map[string]any)
	at, _ := root["path"].(string)
	if !filepath.IsAbs(at) {
		at = filepath.Join(bundle, at)
	}
	// Where programs look for libraries differs between Debian's kind and the others.
	lib := "/usr/lib64"
	if i, err := os.Lstat(filepath.Join(at, "usr/lib/x86_64-linux-gnu")); err == nil && i.IsDir() {
		lib = "/usr/lib/x86_64-linux-gnu"
	}
	mounts, _ := c["mounts"].([]any)
	add := func(from, to string) error {
		p := filepath.Join(top, filepath.Clean("/"+from))
		if i, err := os.Stat(p); err != nil || !i.Mode().IsRegular() {
			return fmt.Errorf("the Nvidia package has no %s", from)
		}
		mounts = append(mounts, map[string]any{"destination": to, "type": "bind", "source": p, "options": []any{"ro", "nosuid", "nodev", "bind"}})
		return nil
	}
	for _, x := range l.Libraries {
		if x.Draws && !drawing {
			continue
		}
		for _, n := range append([]string{filepath.Base(x.File)}, x.Names...) {
			if err := add(x.File, filepath.Join(lib, filepath.Base(n))); err != nil {
				return err
			}
		}
	}
	for _, p := range l.Programs {
		if err := add(p, "/usr/bin/"+filepath.Base(p)); err != nil {
			return err
		}
	}
	for _, f := range l.Files {
		if f.Draws && !drawing {
			continue
		}
		if err := add(f.File, filepath.Clean("/"+f.To)); err != nil {
			return err
		}
	}
	c["mounts"] = mounts
	linux, _ := c["linux"].(map[string]any)
	if linux == nil {
		return errors.New("the container's description has no part for Linux")
	}
	devs, _ := linux["devices"].([]any)
	res, _ := linux["resources"].(map[string]any)
	if res == nil {
		res = map[string]any{}
		linux["resources"] = res
	}
	rules, _ := res["devices"].([]any)
	for _, n := range nodes {
		if !slices.ContainsFunc(devs, func(d any) bool { m, _ := d.(map[string]any); return m["path"] == n.Path }) {
			devs = append(devs, map[string]any{"path": n.Path, "type": "c", "major": n.Major, "minor": n.Minor, "fileMode": 0o666, "uid": 0, "gid": 0})
		}
		rules = append(rules, map[string]any{"allow": true, "type": "c", "major": n.Major, "minor": n.Minor, "access": "rwm"})
	}
	linux["devices"], res["devices"] = devs, rules
	return nil
}

// at has each card's number by where it's plugged in.
func at(proc string) map[string]string {
	out := map[string]string{}
	fs, _ := filepath.Glob(filepath.Join(proc, "driver/nvidia/gpus/*/information"))
	for _, f := range fs {
		b, _ := os.ReadFile(f)
		for _, l := range strings.Split(string(b), "\n") {
			if k, v, _ := strings.Cut(l, ":"); strings.TrimSpace(k) == "Device Minor" {
				out[filepath.Base(filepath.Dir(f))] = strings.TrimSpace(v)
			}
		}
	}
	return out
}

// Cards reads which cards the driver has, from /proc/driver/nvidia/gpus: each one's number by
// its long name, and the numbers.
func Cards(proc string) (uuids map[string]string, numbers []int) {
	uuids = map[string]string{}
	fs, _ := filepath.Glob(filepath.Join(proc, "driver/nvidia/gpus/*/information"))
	for _, f := range fs {
		b, _ := os.ReadFile(f)
		uuid, minor := "", -1
		for _, l := range strings.Split(string(b), "\n") {
			k, v, _ := strings.Cut(l, ":")
			switch v = strings.TrimSpace(v); strings.TrimSpace(k) {
			case "GPU UUID":
				uuid = v
			case "Device Minor":
				if n, err := strconv.Atoi(v); err == nil {
					minor = n
				}
			}
		}
		if minor >= 0 {
			numbers = append(numbers, minor)
			if uuid != "" {
				uuids[uuid] = strconv.Itoa(minor)
			}
		}
	}
	slices.Sort(numbers)
	return uuids, numbers
}
