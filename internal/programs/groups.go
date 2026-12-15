package programs

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func rate(before, now uint64, seconds float64) uint64 {
	if now <= before {
		return 0
	}
	return uint64(float64(now-before) / seconds)
}

var holders = regexp.MustCompile(`^(mergerfs.*|zed|dbus-daemon|dbus-broker.*|systemd.*|\(sd-pam\)|udevd|agetty|cryptsetup|wpa_supplicant|virtlogd|virtlockd|containerd.*|dockerd|libvirtd|virtqemud)$`)

// fixed says why a program can't be ended from the pages. Nobody should lose their storage by
// a click in a list.
func fixed(p Program) string {
	switch {
	case p.Of == "kernel":
		return "it's a part of the kernel"
	case p.PID == 1 || p.Of == "system":
		return "the server can't run without it"
	case p.Of == "service" && strings.HasPrefix(p.Owner, "arknas-"):
		return "it's a part of ArkNAS"
	case p.Of == "service" && strings.HasPrefix(p.Owner, "systemd-") || p.Of != "container" && holders.MatchString(p.Name):
		return "storage, containers or the server itself need it"
	case p.Of == "vm":
		return "it's the whole machine. Stop the machine instead"
	}
	return ""
}

// itself are the services that nobody needs to tell apart.
var itself = []string{"arknas-manager", "arknas-web", "arknas-settings", "arknas-apply", "arknas-health", "arknas-fans", "dbus"}

// groupOf is the name under which a program is counted.
func groupOf(p Program) (id, of, owner string) {
	switch {
	case p.Of == "kernel":
		return "kernel", "kernel", ""
	case p.Of == "system", p.Of == "service" && (slices.Contains(itself, p.Owner) || strings.HasPrefix(p.Owner, "systemd-")):
		return "arknas", "system", ""
	}
	return p.Of + ":" + p.Owner, p.Of, p.Owner
}

func gather(list []Program, before, now map[string][2]uint64, seconds float64) []Group {
	at := map[string]int{}
	out := []Group{}
	most := map[string]uint64{} // of what they share, once
	for _, p := range list {
		id, of, owner := groupOf(p)
		i, ok := at[id]
		if !ok {
			i = len(out)
			at[id] = i
			out = append(out, Group{ID: id, Of: of, Owner: owner})
		}
		g := &out[i]
		g.CPU += p.CPU
		g.Memory += p.own
		g.Read += p.Read
		g.Written += p.Written
		g.Count++
		most[id] = max(most[id], p.shared)
		if n, ok := now[p.net()]; ok && !g.Net {
			g.Net = true
			if o, ok := before[p.net()]; ok {
				g.In, g.Out = rate(o[0], n[0], seconds), rate(o[1], n[1], seconds)
			}
		}
	}
	for i := range out {
		out[i].Memory += most[out[i].ID]
		out[i].CPU = float64(int(out[i].CPU*10+.5)) / 10
	}
	slices.SortFunc(out, func(a, b Group) int {
		return cmp.Or(cmp.Compare(b.CPU, a.CPU), cmp.Compare(b.Memory, a.Memory), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// net is the same for all programs that share a network.
func (p Program) net() string {
	if p.Of == "container" || p.Of == "vm" {
		return p.group
	}
	return ""
}

// networks reads what each container with a network of its own, and each machine, has received
// and sent since it began.
func (v *Viewer) networks(list []Program) map[string][2]uint64 {
	out := map[string][2]uint64{}
	host, _ := os.Readlink(v.Proc + "/1/ns/net")
	for _, p := range list {
		d := filepath.Join(v.Proc, strconv.Itoa(p.PID))
		if _, ok := out[p.net()]; ok {
			continue
		}
		switch p.Of {
		case "container":
			if n, err := os.Readlink(d + "/ns/net"); err != nil || n == host {
				continue
			}
			var x [2]uint64
			for _, l := range strings.Split(text(d+"/net/dev"), "\n") {
				name, rest, ok := strings.Cut(l, ":")
				f := strings.Fields(rest)
				if !ok || len(f) < 9 || strings.TrimSpace(name) == "lo" {
					continue
				}
				in, _ := strconv.ParseUint(f[0], 10, 64)
				to, _ := strconv.ParseUint(f[8], 10, 64)
				x[0], x[1] = x[0]+in, x[1]+to
			}
			out[p.net()] = x
		case "vm":
			// Its cards end in the server's, which see everything the other way round.
			var x [2]uint64
			found := false
			fs, _ := filepath.Glob(d + "/fdinfo/*")
			seen := map[string]bool{}
			for _, f := range fs {
				for _, l := range strings.Split(text(f), "\n") {
					if n, ok := strings.CutPrefix(l, "iff:"); ok && !seen[n] {
						seen[n], found = true, true
						at := filepath.Join(filepath.Dir(v.Proc), "sys/class/net", filepath.Base(strings.TrimSpace(n)), "statistics")
						in, _ := strconv.ParseUint(text(at+"/tx_bytes"), 10, 64)
						to, _ := strconv.ParseUint(text(at+"/rx_bytes"), 10, 64)
						x[0], x[1] = x[0]+in, x[1]+to
					}
				}
			}
			if found {
				out[p.net()] = x
			}
		}
	}
	return out
}

// More is what is only looked up for one program.
type More struct {
	Program
	Files    []string `json:"files"`    // that it has open on storage, as the server sees them
	Disks    []string `json:"disks"`    // which of the array's disks and pools these keep awake
	Children int      `json:"children"` // programs that it has started, and that still run
}

// mount is a place where a filesystem is.
type mount struct{ dev, root, at, kind string }

func mounts(text string) []mount {
	var out []mount
	s := bufio.NewScanner(strings.NewReader(text))
	s.Buffer(nil, 1<<20)
	for s.Scan() {
		a, b, ok := strings.Cut(s.Text(), " - ")
		f, g := strings.Fields(a), strings.Fields(b)
		if ok && len(f) >= 5 && len(g) >= 1 {
			out = append(out, mount{f[2], octal(f[3]), octal(f[4]), g[0]})
		}
	}
	return out
}

// octal undoes how the kernel writes spaces in names.
func octal(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+4 <= len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func inside(dir, path string) (rest string, ok bool) {
	if dir == "/" {
		return path, true
	}
	if path == dir {
		return "", true
	}
	if rest, ok = strings.CutPrefix(path, dir+"/"); ok {
		return "/" + rest, true
	}
	return "", false
}

// outside is where a file is for the server that a program in a container sees as path.
func outside(path string, its, host []mount) string {
	best := -1
	for i, m := range its {
		if _, ok := inside(m.at, path); ok && (best < 0 || len(m.at) >= len(its[best].at)) {
			best = i
		}
	}
	if best < 0 {
		return ""
	}
	rest, _ := inside(its[best].at, path)
	full := strings.TrimSuffix(its[best].root, "/") + rest
	for _, h := range host {
		if h.dev != its[best].dev || !strings.HasPrefix(h.at, "/mnt/") {
			continue
		}
		if r, ok := inside(h.root, full); ok {
			return strings.TrimSuffix(h.at, "/") + r
		}
	}
	return ""
}

func (v *Viewer) opened(pid int) []string {
	fs, _ := os.ReadDir(filepath.Join(v.Proc, strconv.Itoa(pid), "fd"))
	var out []string
	for _, f := range fs {
		if at, err := os.Readlink(filepath.Join(v.Proc, strconv.Itoa(pid), "fd", f.Name())); err == nil && strings.HasPrefix(at, "/") {
			out = append(out, strings.TrimSuffix(at, " (deleted)"))
		}
	}
	return out
}

// One looks closer at a program. It asks no drive: what is open is known to the kernel.
func (v *Viewer) One(pid int) (More, error) {
	v.mu.Lock()
	list, _ := v.read(nil, 1)
	v.mu.Unlock()
	i := slices.IndexFunc(list, func(p Program) bool { return p.PID == pid })
	if i < 0 {
		return More{}, errors.New("this program has ended already")
	}
	x := More{Program: list[i], Files: []string{}, Disks: []string{}}
	if x.Of == "container" && v.Boxes != nil {
		if n := v.Boxes()[x.Owner]; n != "" {
			x.Owner = n
		}
	}
	x.Fixed = fixed(x.Program)
	var unions []int
	for _, p := range list {
		if p.Parent == pid {
			x.Children++
		}
		if strings.HasPrefix(p.Name, "mergerfs") {
			unions = append(unions, p.PID)
		}
	}
	host := mounts(text(v.Proc + "/1/mountinfo"))
	its := mounts(text(filepath.Join(v.Proc, strconv.Itoa(pid), "mountinfo")))
	var parts []string // what the shares' filesystem has open on the disks below
	for _, f := range v.opened(pid) {
		at := outside(f, its, host)
		if at == "" || slices.Contains(x.Files, at) {
			continue
		}
		x.Files = append(x.Files, at)
		var on []string
		if share, ok := strings.CutPrefix(at, "/mnt/user/"); ok {
			if parts == nil {
				parts = []string{}
				for _, u := range unions {
					parts = append(parts, v.opened(u)...)
				}
			}
			for _, p := range parts {
				if rest, ok := strings.CutPrefix(p, "/mnt/"); ok {
					if d, r, _ := strings.Cut(rest, "/"); r == share {
						on = append(on, d)
					}
				}
			}
		} else if rest, ok := strings.CutPrefix(at, "/mnt/"); ok {
			d, _, _ := strings.Cut(rest, "/")
			on = append(on, d)
		}
		for _, d := range on {
			if !slices.Contains(x.Disks, d) {
				x.Disks = append(x.Disks, d)
			}
		}
	}
	slices.Sort(x.Files)
	slices.Sort(x.Disks)
	return x, nil
}

// kill is replaced in tests.
var kill = syscall.Kill

// End asks a program to end, or ends it by force. since makes sure that it's still the same one.
func (v *Viewer) End(pid int, since time.Time, force bool) error {
	x, err := v.One(pid)
	if err != nil {
		return err
	}
	if d := x.Since.Sub(since); d > 2*time.Second || d < -2*time.Second {
		return errors.New("this program has ended already, and another one has its number")
	}
	if x.Fixed != "" {
		return fmt.Errorf("%s can't be ended, because %s", x.Name, x.Fixed)
	}
	s := syscall.SIGTERM
	if force {
		s = syscall.SIGKILL
	}
	if err := kill(pid, s); err == syscall.ESRCH {
		return nil
	} else if err != nil {
		return fmt.Errorf("%s can't be ended: %w", x.Name, err)
	}
	return nil
}

// Holder is whose programs have a device open.
type Holder struct {
	Path  string `json:"path"` // such as "/dev/dri/renderD128"
	Of    string `json:"of"`
	Owner string `json:"owner,omitempty"`
	Name  string `json:"name"` // of a program
}

// Holders finds out who uses devices whose paths begin with one of these.
func (v *Viewer) Holders(begin ...string) []Holder {
	v.mu.Lock()
	list, _ := v.read(nil, 1)
	v.mu.Unlock()
	boxes := map[string]string{}
	if v.Boxes != nil {
		boxes = v.Boxes()
	}
	out := []Holder{}
	for _, p := range list {
		if p.Of == "kernel" {
			continue
		}
		for _, f := range v.opened(p.PID) {
			if !slices.ContainsFunc(begin, func(b string) bool { return strings.HasPrefix(f, b) }) {
				continue
			}
			_, of, owner := groupOf(p)
			if n := boxes[owner]; of == "container" && n != "" {
				owner = n
			}
			if !slices.ContainsFunc(out, func(h Holder) bool { return h.Path == f && h.Of == of && h.Owner == owner }) {
				out = append(out, Holder{f, of, owner, p.Name})
			}
		}
	}
	return out
}
