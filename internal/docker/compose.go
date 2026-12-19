package docker

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// StackLook is what a Compose file would make. Nothing is made by looking.
type StackLook struct {
	Name     string      `json:"name"` // what the file calls itself, if it does
	Problems []Mistake   `json:"problems"`
	Boxes    []LookBox   `json:"containers"`
	Networks []LookNet   `json:"networks"`
	Asks     []LookValue `json:"values"` // that the file asks for
	Risks    []string    `json:"risks"`
	// Blank are the values that aren't given to the containers of a group from a list because
	// they are empty, such as "app DOMAIN".
	Blank []string `json:"blank"`
}

// Mistake is something in a file that doesn't work.
type Mistake struct {
	File string `json:"file"`           // "compose", "override" or "env"
	Line int    `json:"line,omitempty"` // from 1. 0 if it isn't known
	Text string `json:"text"`
}

// LookBox is one of its containers.
type LookBox struct {
	Name     string       `json:"name"`
	Image    string       `json:"image"`
	Build    string       `json:"build,omitempty"` // the folder from which it's made here
	Ports    []LookPort   `json:"ports"`
	Folders  []LookFolder `json:"folders"`
	Networks []string     `json:"networks"`
}

type LookPort struct {
	Outside  int    `json:"outside"` // 0 for any
	Inside   int    `json:"inside"`
	Protocol string `json:"protocol"`
	By       string `json:"by,omitempty"`   // who has it already
	Free     int    `json:"free,omitempty"` // one that nobody has
}

type LookFolder struct {
	Outside  string `json:"outside"`
	Inside   string `json:"inside"`
	ReadOnly bool   `json:"read_only,omitempty"`
	Volume   bool   `json:"volume,omitempty"`  // Docker keeps it
	Missing  bool   `json:"missing,omitempty"` // it's made at the start
	Instead  string `json:"instead,omitempty"` // a folder beside the file can't be used, and this one is proposed
	Why      string `json:"why,omitempty"`     // it can't be used
}

type LookNet struct {
	Name    string `json:"name"`
	Outer   bool   `json:"outer"` // others have to make it
	Missing bool   `json:"missing,omitempty"`
}

type LookValue struct {
	Name   string `json:"name"`
	Usual  string `json:"usual,omitempty"` // if none is given
	Given  bool   `json:"given"`
	Must   bool   `json:"must"` // without it, the file can't be used
	Secret bool   `json:"secret"`
}

// Looking is what is looked at.
type Looking struct {
	Stack
	Base string `json:"base,omitempty"` // the folder of the server from which the files come
}

var variable = regexp.MustCompile(`\$\$|\$\{([A-Za-z_][A-Za-z0-9_]*)(?:(:?[-?+])((?:[^{}]|\{[^{}]*\})*))?\}|\$([A-Za-z_][A-Za-z0-9_]*)`)

// asks finds the values that a file wants to have from outside.
func asks(x Stack) []LookValue {
	given := map[string]bool{}
	for l := range strings.Lines(x.Env) {
		n, v, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(l), "export "), "=")
		if n = strings.TrimSpace(n); ok && !strings.HasPrefix(n, "#") && strings.TrimSpace(v) != "" {
			given[n] = true
		}
	}
	out := []LookValue{}
	var read func(s string)
	read = func(s string) {
		for _, m := range variable.FindAllStringSubmatch(s, -1) {
			n := m[1] + m[4]
			if n == "" {
				continue
			}
			v := LookValue{Name: n, Given: given[n], Secret: Secretly(n), Must: strings.HasSuffix(m[2], "?")}
			if strings.HasSuffix(m[2], "-") {
				v.Usual = m[3]
				read(m[3])
			}
			if i := slices.IndexFunc(out, func(o LookValue) bool { return o.Name == n }); i < 0 {
				out = append(out, v)
			} else {
				out[i].Must, out[i].Usual = out[i].Must || v.Must, cmp.Or(out[i].Usual, v.Usual)
			}
		}
	}
	for _, s := range []string{x.Compose, x.Override} {
		for l := range strings.Lines(s) {
			if !strings.HasPrefix(strings.TrimSpace(l), "#") {
				read(l)
			}
		}
	}
	return out
}

// StackLook says what a Compose file would make, and what is wrong with it. taken are the ports
// that somebody has, such as "tcp 80".
func (m *Manager) StackLook(ctx context.Context, x Looking, taken map[string]string) (StackLook, error) {
	v := StackLook{Problems: []Mistake{}, Boxes: []LookBox{}, Networks: []LookNet{}, Asks: asks(x.Stack), Risks: []string{}, Blank: []string{}}
	if len(x.Compose) > longest || len(x.Override) > longest || len(x.Env) > 1<<16 {
		return v, errors.New("the file is too long")
	}
	if m := regexp.MustCompile(`(?m)^name:\s*["']?([A-Za-z0-9][A-Za-z0-9_-]*)`).FindStringSubmatch(x.Compose); m != nil {
		v.Name = strings.ToLower(m[1])
	}
	if strings.TrimSpace(x.Compose) == "" {
		return v, nil
	}
	name := x.Name
	if name != strings.ToLower(name) || !names.MatchString(name) || strings.Contains(name, ".") {
		name = cmp.Or(v.Name, "new")
	}
	tmp, err := os.MkdirTemp(m.Run, "look")
	if err != nil {
		return v, err
	}
	defer os.RemoveAll(tmp)
	// What has to be given and isn't is asked for. Until then, the rest can be looked at.
	y := x.Stack
	for _, a := range v.Asks {
		if a.Must && !a.Given {
			y.Env = strings.TrimRight(y.Env, "\n") + "\n" + a.Name + "=x\n"
		}
	}
	if err := y.save(tmp); err != nil {
		return v, err
	}
	d, _, err := m.understand(ctx, name, tmp)
	if ctx.Err() != nil {
		return v, ctx.Err()
	}
	if err != nil {
		v.Problems = append(v.Problems, mistake(strings.ReplaceAll(err.Error(), tmp+"/", ""), x.Stack))
		return v, nil
	}
	if len(d.Services) == 0 {
		v.Problems = append(v.Problems, Mistake{File: "compose", Text: "There are no services in it"})
		return v, nil
	}
	base := cmp.Or(x.Base, x.Home, path.Join(m.Settings().Data, name))
	var have []Net
	if m.up() == nil {
		have, _ = m.Engine.Nets(ctx)
	}
	mine := map[string]bool{}
	for _, n := range slices.Sorted(maps.Keys(d.Services)) {
		s := d.Services[n]
		b := LookBox{Name: n, Image: s.Image, Ports: []LookPort{}, Folders: []LookFolder{}, Networks: slices.Sorted(maps.Keys(s.Networks))}
		if b.Networks == nil {
			b.Networks = []string{}
		}
		if s.Network != "" {
			b.Networks = []string{s.Network}
		}
		at := func(p string) int { return lineOf(x.Compose, []string{"services", n, p}) }
		if s.Build != nil {
			b.Build = s.Build.Context
			if within(path.Clean(b.Build), tmp) {
				b.Build = path.Join(base, strings.TrimPrefix(path.Clean(b.Build), tmp))
			}
			// One of a project that was taken over is used as it was made.
			if x.Home == "" || m.Settings().Build {
				if err := m.makes(n, name, tmp, s.Build.Context, s.Build.Dockerfile, s.Build.Additional); err != nil {
					v.Problems = append(v.Problems, Mistake{File: "compose", Line: at("build"), Text: strings.TrimPrefix(err.Error(), n+": ")})
				}
			}
		}
		for _, p := range s.Ports {
			from, to, err := ports(p.Published)
			if err != nil {
				b.Ports = append(b.Ports, LookPort{Inside: p.Target, Protocol: p.Protocol})
				continue
			}
			for o := from; o <= min(to, from+50); o++ {
				q := LookPort{Outside: o, Inside: p.Target, Protocol: cmp.Or(p.Protocol, "tcp")}
				k := q.Protocol + " " + strconv.Itoa(o)
				if q.By = taken[k]; q.By == "" && mine[k] {
					q.By = "another container in this file"
				}
				mine[k] = true
				if q.By != "" {
					for f := o + 1; f < 65536 && q.Free == 0; f++ {
						if k := q.Protocol + " " + strconv.Itoa(f); taken[k] == "" && !mine[k] {
							q.Free = f
						}
					}
				}
				b.Ports = append(b.Ports, q)
			}
		}
		for _, f := range s.Volumes {
			if f.Type != "bind" && f.Type != "volume" {
				continue
			}
			l := LookFolder{Outside: f.Source, Inside: f.Target, ReadOnly: f.ReadOnly, Volume: f.Type == "volume"}
			if !l.Volume {
				l.Outside = path.Clean(f.Source)
				if within(l.Outside, tmp) {
					rest := strings.TrimPrefix(l.Outside, tmp)
					l.Outside, l.Instead = "."+cmp.Or(rest, "/"), path.Join(base, rest)
				} else if err := (App{Name: "xx", Image: "x", Network: "none", Restart: "never", Folders: []Folder{{Outside: l.Outside, Inside: "/x"}}}).Valid(); err != nil {
					l.Why = err.Error()
				} else if within(l.Outside, "/mnt") {
					_, err := os.Stat(l.Outside)
					l.Missing = os.IsNotExist(err)
				}
			}
			b.Folders = append(b.Folders, l)
		}
		v.Boxes = append(v.Boxes, b)
	}
	for _, k := range slices.Sorted(maps.Keys(d.Networks)) {
		n := LookNet{Name: k, Outer: d.Networks[k].External}
		if n.Outer {
			n.Name = cmp.Or(d.Networks[k].Name, k)
			n.Missing = !slices.ContainsFunc(have, func(h Net) bool { return h.Name == n.Name }) && !slices.ContainsFunc(m.Settings().Networks, func(h Network) bool { return h.Name == n.Name })
		}
		v.Networks = append(v.Networks, n)
	}
	if u, err := m.judge(ctx, name, tmp); err == nil {
		v.Blank = append(v.Blank, u.blank...)
		v.Risks = append(v.Risks, u.risks...)
		for i, r := range v.Risks {
			v.Risks[i] = strings.ReplaceAll(r, tmp, base)
		}
	}
	return v, nil
}

var (
	atLine = regexp.MustCompile(`(?i)\bline (\d+)(?:[:,]| )`)
	dotted = regexp.MustCompile(`\b((?:services|networks|volumes|configs|secrets)(?:\.[A-Za-z0-9_.-]+)?)`)
	extra  = regexp.MustCompile(`(?:[Aa]dditional propert(?:y|ies)) '?"?([A-Za-z0-9_.-]+)'?"? (?:is|are) not allowed`)
	prefix = regexp.MustCompile(`^(?:validating |parsing |failed to read )?(?:/\S+/)?(compose\.override\.yaml|compose\.yaml|\.env)\s*:?\s*`)
)

// crooked finds the first line that goes back to a place where nothing began. 0 is none.
func crooked(text string) int {
	open, long := []int{0}, -1 // long is where a text of several lines belongs to
	for i, l := range strings.Split(text, "\n") {
		t := strings.TrimLeft(l, " ")
		if t == "" || t[0] == '#' {
			continue
		}
		at := len(l) - len(t)
		if long >= 0 && at > long {
			continue
		}
		long = -1
		back := false
		for len(open) > 1 && open[len(open)-1] > at {
			open, back = open[:len(open)-1], true
		}
		if open[len(open)-1] != at {
			if back {
				return i + 1
			}
			open = append(open, at)
		}
		for strings.HasPrefix(t, "- ") { // what is beside the dash is a place too
			r := strings.TrimLeft(t[2:], " ")
			at += len(t) - len(r)
			t = r
			open = append(open, at)
		}
		if e := strings.TrimRight(t, " "); regexp.MustCompile(`[:-] ?[|>][+-]?\d?$`).MatchString(e) {
			long = at
		}
	}
	return 0
}

// mistake finds the line that Docker's program complains about.
func mistake(text string, x Stack) Mistake {
	out := Mistake{File: "compose", Text: strings.TrimSpace(text)}
	if m := prefix.FindStringSubmatch(out.Text); m != nil {
		out.Text = out.Text[len(m[0]):]
		out.File = map[string]string{second: "override", ".env": "env"}[m[1]]
		out.File = cmp.Or(out.File, "compose")
	} else if strings.Contains(text, second) {
		out.File = "override"
	}
	in := map[string]string{"compose": x.Compose, "override": x.Override, "env": x.Env}[out.File]
	if m := atLine.FindStringSubmatch(out.Text); m != nil {
		n, _ := strconv.Atoi(m[1])
		out.Line = min(n, strings.Count(in, "\n")+1)
		out.Text = strings.TrimSpace(strings.TrimPrefix(strings.Replace(out.Text, m[0], "", 1), "yaml:"))
		if n := crooked(in); n > 0 && strings.Contains(out.Text, "did not find expected") { // Docker names the line where the block begins
			out.Line, out.Text = n, "This line isn't as far to the right as the ones that it belongs to"
		}
		return out
	}
	m := dotted.FindStringSubmatch(out.Text)
	if m == nil {
		return out
	}
	p := strings.Split(strings.Trim(m[1], "."), ".")
	if e := extra.FindStringSubmatch(out.Text); e != nil {
		p = append(p, e[1])
		out.Text = fmt.Sprintf("“%s” isn't known here", e[1])
	}
	for _, f := range []string{out.File, "override"} {
		t := map[string]string{"compose": x.Compose, "override": x.Override, "env": x.Env}[f]
		for k := len(p); k > 0; k-- { // the closest thing that has a line of its own
			if n := lineOf(t, p[:k]); n > 0 {
				if out.Line == 0 {
					out.File, out.Line = f, n
				}
				break
			}
		}
	}
	return out
}

var key = regexp.MustCompile(`^(\s*)(?:- )?["']?([A-Za-z0-9_.-]+)["']?\s*:(?:\s|$)`)

// lineOf finds the line of something in a file by its names from the outside to the inside. A
// number is the place in a list.
func lineOf(text string, p []string) int {
	depth, at, found := -1, 0, 0
	item := -1
	for i, l := range strings.Split(text, "\n") {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		in := len(l) - len(strings.TrimLeft(l, " "))
		list := strings.HasPrefix(t, "- ") || t == "-"
		if at > 0 && (in < depth || in == depth && !list) { // what it's in has ended
			return found
		}
		if at == len(p) {
			return found
		}
		if n, err := strconv.Atoi(p[at]); err == nil && list {
			if item++; item == n {
				return i + 1
			}
			continue
		}
		if m := key.FindStringSubmatch(l); m != nil && m[2] == p[at] && (at > 0 || in == 0) {
			depth, found, item = in, i+1, -1
			if at++; at == len(p) {
				return found
			}
		}
	}
	return found
}

// Version is an earlier one of a Compose file.
type Version struct {
	ID       string    `json:"id"`
	When     time.Time `json:"when"` // it was replaced
	By       string    `json:"by,omitempty"`
	Compose  string    `json:"compose"`
	Override string    `json:"override,omitempty"`
	Env      string    `json:"env,omitempty"`
}

// keepOld puts the present files among the earlier ones, before they're replaced.
func (m *Manager) keepOld(x Stack, by string) error {
	most := m.Settings().Keep
	dir := filepath.Join(m.stackDir(x.Name), "earlier")
	if most > 0 {
		now := time.Now().UTC()
		b, err := json.Marshal(Version{When: now.Truncate(time.Second), By: by, Compose: x.Compose, Override: x.Override, Env: x.Env})
		if err != nil {
			return err
		}
		if err := write(filepath.Join(dir, fmt.Sprintf("%019d.json", now.UnixNano())), b); err != nil {
			return err
		}
	}
	fs, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	slices.Sort(fs)
	slices.Reverse(fs)
	size := int64(0)
	var bad []error
	for i, f := range fs {
		if s, err := os.Stat(f); err == nil {
			size += s.Size()
		}
		if i >= most || i > 0 && size > 1<<20 { // it's on the boot drive
			bad = append(bad, os.Remove(f))
		}
	}
	return errors.Join(bad...)
}

// Versions are the earlier ones of a Compose file, the last one first.
func (m *Manager) Versions(name string) ([]Version, error) {
	if _, ok := m.Stack(name); !ok {
		return nil, fmt.Errorf("there is no Compose file %s", name)
	}
	fs, _ := filepath.Glob(filepath.Join(m.stackDir(name), "earlier", "*.json"))
	slices.Sort(fs)
	slices.Reverse(fs)
	out := []Version{}
	for _, f := range fs {
		var v Version
		if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &v) == nil {
			v.ID = strings.TrimSuffix(filepath.Base(f), ".json")
			out = append(out, v)
		}
	}
	return out, nil
}

// hear keeps what Docker's program says about a group. first forgets what was said before.
func (m *Manager) hear(name, s string, first bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.said == nil {
		m.said = map[string][]string{}
	}
	if first {
		m.said[name] = []string{}
		return
	}
	l := append(m.said[name], s)
	if len(l) > 1000 {
		l = slices.Clone(l[len(l)-1000:])
	}
	m.said[name] = l
}

// Said is that, and whether it goes on.
type Said struct {
	Lines []string `json:"lines"`
	Goes  bool     `json:"goes"`
	Made  []string `json:"made"` // the containers of it that are made on this server
}

// Said returns it.
func (m *Manager) Said(ctx context.Context, name string) (Said, error) {
	if _, ok := m.Stack(name); !ok {
		return Said{}, fmt.Errorf("there is no Compose file %s", name)
	}
	_, busy := m.Tasks.Busy(group + name)
	out := Said{Lines: []string{}, Goes: busy, Made: []string{}}
	if u, err := m.judge(ctx, name, m.stackDir(name)); err == nil {
		out.Made = append(out.Made, u.made...)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out.Lines = append(out.Lines, m.said[name]...)
	return out, nil
}

// sources says which folder with a Dockerfile isn't there. An empty one would be of no use.
func (m *Manager) sources(u used) string {
	if len(u.made) == 0 {
		return ""
	}
	for _, f := range u.folders {
		if ok, why := m.ready(f); !ok {
			return f + " can't be used: " + why
		}
	}
	for _, r := range u.builds {
		if _, err := os.Stat(r); err != nil {
			return "the folder " + r + " with the Dockerfile isn't there"
		}
	}
	return ""
}

// outer says which network is missing that others have to make.
func (m *Manager) outer(ctx context.Context, u used) error {
	if len(u.outer) == 0 {
		return nil
	}
	have, err := m.Engine.Nets(ctx)
	if err != nil {
		return err
	}
	for _, n := range u.outer {
		if !slices.ContainsFunc(have, func(h Net) bool { return h.Name == n }) {
			return fmt.Errorf("the network %s isn't there. Make it in Docker's settings first, or start what makes it", n)
		}
	}
	return nil
}

// StackLog copies what all containers of a group write to w, each line with the name of its
// container in front. With mark, lines of stderr have ErrMark after the name.
func (m *Manager) StackLog(ctx context.Context, name string, lines int, follow, mark bool, w io.Writer) error {
	logs := m.Engine.Logs
	if mark {
		logs = m.Engine.LogsMarked
	}
	bs, err := m.Engine.Boxes(ctx)
	if err != nil {
		return err
	}
	type one struct{ title, id string }
	var all []one
	for _, b := range bs {
		if b.Labels[project] == name {
			all = append(all, one{strings.TrimSuffix(strings.TrimPrefix(b.Name(), name+"-"), "-1"), b.ID})
		}
	}
	if len(all) == 0 {
		return errors.New("it has no containers yet")
	}
	slices.SortFunc(all, func(a, b one) int { return cmp.Compare(a.title, b.title) })
	// First what was written until now, in its order. Each line begins with its time.
	var old []string
	for _, b := range all {
		var s strings.Builder
		if err := logs(ctx, b.id, lines, false, &s); err != nil {
			return err
		}
		for l := range strings.Lines(s.String()) {
			old = append(old, strings.TrimRight(l, "\r\n")+"\x00"+b.title)
		}
	}
	slices.SortStableFunc(old, func(a, b string) int { return cmp.Compare(first(a), first(b)) })
	old = old[max(0, len(old)-lines):]
	var s strings.Builder
	for _, l := range old {
		t, n, _ := strings.Cut(l, "\x00")
		fmt.Fprintf(&s, "%s | %s\n", n, t)
	}
	if _, err := io.WriteString(w, s.String()); err != nil || !follow {
		return err
	}
	var mu sync.Mutex
	var wait sync.WaitGroup
	for _, b := range all {
		wait.Add(1)
		go func() {
			defer wait.Done()
			logs(ctx, b.id, 0, true, &named{to: w, mu: &mu, name: b.title})
		}()
	}
	wait.Wait()
	return nil
}

func first(l string) string { t, _, _ := strings.Cut(strings.TrimPrefix(l, ErrMark), " "); return t }

// named puts a name before each line, and writes only whole ones.
type named struct {
	to   io.Writer
	mu   *sync.Mutex
	name string
	rest []byte
}

func (n *named) Write(b []byte) (int, error) {
	n.rest = append(n.rest, b...)
	i := strings.LastIndexByte(string(n.rest), '\n')
	if i < 0 && len(n.rest) < 1<<16 {
		return len(b), nil
	} else if i < 0 {
		n.rest = append(n.rest, '\n')
		i = len(n.rest) - 1
	}
	var s strings.Builder
	for l := range strings.Lines(string(n.rest[:i+1])) {
		s.WriteString(n.name + " | " + l)
	}
	n.rest = slices.Clone(n.rest[i+1:])
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, err := io.WriteString(n.to, s.String()); err != nil {
		return 0, err
	}
	return len(b), nil
}

// Folder takes the Compose files of a folder on the server.
func (m *Manager) Folder(dir string) (Looking, error) {
	dir = path.Clean(strings.TrimSpace(dir))
	x := Looking{Base: dir, Stack: Stack{Start: true}}
	main := []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"}
	also := []string{"compose.override.yaml", "compose.override.yml", "docker-compose.override.yaml", "docker-compose.override.yml"}
	fs, err := m.Host.Files(dir, append(append(slices.Clone(main), also...), ".env"))
	if err != nil {
		return x, err
	}
	for _, n := range main {
		x.Compose = cmp.Or(x.Compose, fs[n])
	}
	for _, n := range also {
		x.Override = cmp.Or(x.Override, fs[n])
	}
	x.Env = fs[".env"]
	if x.Compose == "" {
		return x, fmt.Errorf("there is no Compose file in %s. It would be called compose.yaml or docker-compose.yml", dir)
	}
	x.Name = Named(path.Base(dir))
	return x, nil
}

// Named makes a name for a group from some other words.
func Named(s string) string {
	s = strings.Trim(regexp.MustCompile(`[^a-z0-9_-]+`).ReplaceAllString(strings.ToLower(s), "-"), "-_")
	return s[:min(len(s), 60)]
}
