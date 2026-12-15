// Package programs says what runs on the server, to whom it belongs, and which drivers the
// kernel has loaded.
package programs

import (
	"bytes"
	"cmp"
	"context"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Program is one that runs.
type Program struct {
	PID     int       `json:"pid"`
	Name    string    `json:"name"`
	Command string    `json:"command"`
	User    string    `json:"user"`
	CPU     float64   `json:"cpu_percent"` // of one core
	Memory  uint64    `json:"memory_bytes"`
	Threads int       `json:"threads"`
	State   string    `json:"state"` // "running", "sleeping", "waiting" (for a drive), "stopped" or "ended"
	Since   time.Time `json:"since"`
	Of      string    `json:"of"` // "system", "service", "container", "vm", "person" or "kernel"
	Owner   string    `json:"owner,omitempty"`
	Parent  int       `json:"parent,omitempty"`
	Read    uint64    `json:"read"`            // bytes from drives each second
	Written uint64    `json:"written"`         // and to them
	Fixed   string    `json:"fixed,omitempty"` // why it can't be ended

	own, shared uint64 // memory that is only its own, and that it shares with others of its kind
	group       string // its control group
}

// Group is everything that belongs to one container, machine, service or person.
type Group struct {
	ID      string  `json:"id"` // as "container:NAME". Everything of ArkNAS itself is "arknas"
	Of      string  `json:"of"`
	Owner   string  `json:"owner,omitempty"`
	CPU     float64 `json:"cpu_percent"` // of one core
	Memory  uint64  `json:"memory_bytes"`
	Read    uint64  `json:"read"`
	Written uint64  `json:"written"`
	Net     bool    `json:"net"` // whether it has a network of its own, so that the next two are known
	In      uint64  `json:"in"`  // bytes each second
	Out     uint64  `json:"out"`
	Count   int     `json:"count"`

	nets map[string][2]uint64
}

// View is all of them.
type View struct {
	Cores    int       `json:"cores"`
	Memory   uint64    `json:"memory_bytes"`
	Programs []Program `json:"programs"`
	Groups   []Group   `json:"groups"`
}

// Viewer remembers how much each one had worked the last time.
type Viewer struct {
	Proc  string
	Boxes func() map[string]string // the names of containers by their IDs
	Cores int

	mu   sync.Mutex
	was  map[int]spent
	nets map[string][2]uint64 // what each network of a container or machine had received and sent
	when time.Time
}

type spent struct{ began, ticks, read, written uint64 }

const tick = 100 // the kernel counts hundredths of seconds for programs

// Look lists all programs. The first time it waits a moment to see how much they work.
func (v *Viewer) Look(ctx context.Context) View {
	v.mu.Lock()
	defer v.mu.Unlock()
	if time.Since(v.when) > time.Minute {
		first, was := v.read(nil, 1)
		v.was, v.nets, v.when = was, v.networks(first), time.Now()
		select {
		case <-ctx.Done():
		case <-time.After(700 * time.Millisecond):
		}
	}
	past := time.Since(v.when).Seconds()
	list, now := v.read(v.was, max(past, .05))
	nets, before := v.networks(list), v.nets
	if past > 1 { // two pages at once mustn't make the time between too short
		v.was, v.nets, v.when = now, nets, time.Now()
	}
	boxes := map[string]string{}
	if v.Boxes != nil {
		boxes = v.Boxes()
	}
	for i := range list {
		if p := &list[i]; p.Of == "container" {
			if n := boxes[p.Owner]; n != "" {
				p.Owner = n
			} else {
				p.Owner = p.Owner[:min(12, len(p.Owner))]
			}
		}
	}
	for i := range list {
		list[i].Fixed = fixed(list[i])
	}
	slices.SortFunc(list, func(a, b Program) int {
		return cmp.Or(cmp.Compare(b.CPU, a.CPU), cmp.Compare(b.Memory, a.Memory), cmp.Compare(a.PID, b.PID))
	})
	return View{v.Cores, pages(v.Proc), list, gather(list, before, nets, max(past, .05))}
}

func pages(proc string) uint64 {
	for _, l := range strings.Split(text(proc+"/meminfo"), "\n") {
		if f := strings.Fields(l); len(f) > 1 && f[0] == "MemTotal:" {
			n, _ := strconv.ParseUint(f[1], 10, 64)
			return n << 10
		}
	}
	return 0
}

func text(f string) string { b, _ := os.ReadFile(f); return strings.TrimSpace(string(b)) }

var states = map[string]string{"R": "running", "S": "sleeping", "I": "sleeping", "D": "waiting", "T": "stopped", "t": "stopped", "Z": "ended", "X": "ended"}

func (v *Viewer) read(was map[int]spent, seconds float64) ([]Program, map[int]spent) {
	now := map[int]spent{}
	list := []Program{}
	users := accounts(filepath.Join(filepath.Dir(v.Proc), "etc/passwd"))
	var booted int64
	for _, l := range strings.Split(text(v.Proc+"/stat"), "\n") {
		if s, ok := strings.CutPrefix(l, "btime "); ok {
			booted, _ = strconv.ParseInt(s, 10, 64)
		}
	}
	all, _ := os.ReadDir(v.Proc)
	for _, e := range all {
		id, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		d := filepath.Join(v.Proc, e.Name())
		s := text(d + "/stat")
		a, b := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')') // a name can have anything in it
		if a < 0 || b < a {
			continue // it ended meanwhile
		}
		f := strings.Fields(s[b+1:])
		if len(f) < 22 {
			continue
		}
		n := func(i int) uint64 { x, _ := strconv.ParseUint(f[i-3], 10, 64); return x } // numbered as in proc(5)
		p := Program{PID: id, Name: s[a+1 : b], State: states[f[0]], Threads: int(n(20)), Memory: n(24) * uint64(os.Getpagesize()), Since: time.Unix(booted+int64(n(22)/tick), 0).UTC(), Parent: int(n(4))}
		now[id] = spent{n(22), n(14) + n(15), 0, 0}
		io := now[id]
		for _, l := range strings.Split(text(d+"/io"), "\n") {
			if s, ok := strings.CutPrefix(l, "read_bytes: "); ok {
				io.read, _ = strconv.ParseUint(s, 10, 64)
			} else if s, ok := strings.CutPrefix(l, "write_bytes: "); ok {
				io.written, _ = strconv.ParseUint(s, 10, 64)
			}
		}
		now[id] = io
		if o, ok := was[id]; ok && o.began == n(22) && now[id].ticks >= o.ticks {
			p.CPU = float64(int(float64(now[id].ticks-o.ticks)/tick/seconds*1000+.5)) / 10
			p.Read, p.Written = rate(o.read, io.read, seconds), rate(o.written, io.written, seconds)
		}
		c, _ := os.ReadFile(d + "/cmdline")
		p.Command = strings.TrimSpace(strings.ToValidUTF8(string(bytes.ReplaceAll(bytes.TrimRight(c, "\x00"), []byte{0}, []byte{' '})), "?"))
		p.Command = cut(p.Command, 2000)
		for _, l := range strings.Split(text(d+"/status"), "\n") {
			u := strings.Fields(l)
			if len(u) < 2 {
				continue
			}
			kb, _ := strconv.ParseUint(u[1], 10, 64)
			switch u[0] {
			case "Uid:":
				if len(u) > 2 {
					if p.User = users[u[2]]; p.User == "" {
						p.User = u[2]
					}
				}
			case "RssAnon:", "HugetlbPages:":
				p.own += kb << 10
			case "RssShmem:":
				p.shared = kb << 10
			}
		}
		if n(4) == 2 || id == 2 {
			p.Of = "kernel"
		} else {
			p.group = text(d + "/cgroup")
			p.Of, p.Owner = owner(p.group)
			if p.Of == "person" {
				p.Owner = p.User
			}
		}
		list = append(list, p)
	}
	return list, now
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + " …"
}

func accounts(file string) map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(text(file), "\n") {
		if f := strings.Split(l, ":"); len(f) > 3 && m[f[2]] == "" {
			m[f[2]] = f[0]
		}
	}
	return m
}

var (
	box     = regexp.MustCompile(`(?:^|/)(?:docker-)?([0-9a-f]{64})(?:\.scope)?(?:/|$)`)
	machine = regexp.MustCompile(`/machine-qemu(?:-|\\x2d)\d+(?:-|\\x2d)([^/]+)\.scope(?:/|$)`)
	session = regexp.MustCompile(`/session-[^/]+\.scope(?:/|$)`)
)

// owner reads from a program's control group what started it.
func owner(group string) (of, name string) {
	at := ""
	for _, l := range strings.Split(group, "\n") {
		if p := strings.SplitN(l, ":", 3); len(p) == 3 && (p[0] == "0" || at == "") {
			at = p[2]
		}
	}
	if m := box.FindStringSubmatch(at); m != nil {
		return "container", m[1]
	}
	if m := machine.FindStringSubmatch(at); m != nil {
		return "vm", plain(m[1])
	}
	if session.MatchString(at) {
		return "person", ""
	}
	parts := strings.Split(at, "/")
	for _, p := range slices.Backward(parts) {
		if n, ok := strings.CutSuffix(p, ".service"); ok {
			return "service", plain(n)
		}
	}
	return "system", ""
}

// plain undoes how systemd writes letters that it doesn't want in a name.
func plain(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if strings.HasPrefix(s[i:], `\x`) && i+4 <= len(s) {
			if c, err := hex.DecodeString(s[i+2 : i+4]); err == nil {
				b.Write(c)
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return strings.ToValidUTF8(b.String(), "?")
}

// Driver is a part of the kernel that was loaded when it was needed.
type Driver struct {
	Name    string   `json:"name"`
	Says    string   `json:"description,omitempty"`
	Version string   `json:"version,omitempty"`
	Size    uint64   `json:"size_bytes"`
	Uses    int      `json:"uses"`
	By      []string `json:"by"`      // other drivers that need it
	Devices []string `json:"devices"` // addresses of what it runs
	Foreign bool     `json:"foreign"` // it isn't from the kernel itself
}

// Drivers lists them. info runs modinfo.
func Drivers(proc, sys string, info func(names []string) string) []Driver {
	list, at := []Driver{}, map[string]int{}
	var names []string
	for _, l := range strings.Split(text(proc+"/modules"), "\n") {
		f := strings.Fields(l)
		if len(f) < 4 {
			continue
		}
		d := Driver{Name: f[0], By: []string{}, Devices: []string{}}
		d.Size, _ = strconv.ParseUint(f[1], 10, 64)
		d.Uses, _ = strconv.Atoi(f[2])
		for _, b := range strings.Split(f[3], ",") {
			if b != "" && b != "-" && !strings.HasPrefix(b, "[") {
				d.By = append(d.By, b)
			}
		}
		at[d.Name] = len(list)
		names = append(names, d.Name)
		list = append(list, d)
	}
	for _, bus := range []string{"pci", "usb", "scsi", "i2c", "virtio"} {
		ds, _ := filepath.Glob(filepath.Join(sys, "bus", bus, "devices/*"))
		for _, d := range ds {
			m, err := filepath.EvalSymlinks(d + "/driver/module")
			if i, ok := at[filepath.Base(m)]; err == nil && ok {
				list[i].Devices = append(list[i].Devices, filepath.Base(d))
			}
		}
	}
	i := -1
	for _, l := range strings.Split(info(names), "\n") { // each begins with its file
		k, v, _ := strings.Cut(l, ":")
		v = strings.TrimSpace(v)
		switch k {
		case "filename":
			n := strings.ReplaceAll(filepath.Base(v), "-", "_")
			n, _, _ = strings.Cut(n, ".ko")
			i = -1
			if j, ok := at[n]; ok {
				i = j
			}
		case "description":
			if i >= 0 && list[i].Says == "" {
				list[i].Says = v
			}
		case "version":
			if i >= 0 {
				list[i].Version = v
			}
		}
	}
	for i := range list {
		list[i].Foreign = strings.Contains(text(filepath.Join(sys, "module", list[i].Name, "taint")), "O")
	}
	slices.SortFunc(list, func(a, b Driver) int { return cmp.Compare(a.Name, b.Name) })
	return list
}

// Info runs modinfo.
func Info(names []string) string {
	if len(names) == 0 {
		return ""
	}
	out, _ := exec.Command("modinfo", append([]string{"--"}, names...)...).Output()
	return string(out)
}
