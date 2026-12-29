package docker

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/task"
)

// Stack is a group of containers that is described in a Compose file.
type Stack struct {
	Name    string `toml:"-" json:"name"`
	Compose string `toml:"-" json:"compose"`
	// Override is a second file that changes or adds to the first.
	Override string `toml:"-" json:"override,omitempty"`
	Env      string `toml:"-" json:"env,omitempty"` // values for both, one NAME=VALUE in each line
	Comment  string `toml:"comment,omitempty" json:"comment,omitempty"`
	Start    bool   `toml:"start" json:"start"` // with the server
	Order    int    `toml:"order,omitempty" json:"order,omitempty"`
	Renew    string `toml:"updates,omitempty" json:"updates,omitempty"` // by itself: "yes", "no", or as the settings say
	From     string `toml:"from,omitempty" json:"from,omitempty"`       // as for an App
	Recipe   string `toml:"recipe,omitempty" json:"recipe,omitempty"`
	// Web are the pages of its containers, by their names in the file, such as
	// "http://[IP]:[PORT:8080]/". They win over labels in the file.
	Web map[string]string `toml:"web,omitempty" json:"web,omitempty"`
	// Home is the folder of a project that was taken over with its file where it was. Paths
	// such as ./data lead there, and what was made from a Dockerfile is used as it is.
	Home string `toml:"home,omitempty" json:"home,omitempty"`
	// GPU is the graphics card that its containers were set up for.
	GPU *GPU `toml:"gpu,omitempty" json:"gpu,omitempty"`
	// Risks is only filled for who asks.
	Risks []string `toml:"-" json:"risks,omitempty"`
	// Go says whether it's started after it was saved. If nothing is said, a new one is, and one
	// that runs already is made like its new file.
	Go *bool `toml:"-" json:"go,omitempty"`
}

// longest is the most that a Compose file can have.
const longest = 1 << 18

// used is what a group gets of the server.
type used struct {
	folders []string // below /mnt
	risks   []string
	made    []string // services that are made on this server
	builds  []string // and the folders from which
	kept    []string // services that were made elsewhere, and are used as they are
	images  []string // that are loaded, not made
	counts  []string // services that say themselves how many processes they may have
	outer   []string // networks that others have to make
	// run is the file that is run instead of its own, without the empty values, for a group
	// from a list, and blank names them.
	run   []byte
	blank []string
}

// StackJob is what a task about a group has to do.
type StackJob struct {
	Name string `json:"name"`
	What string `json:"what"` // "start", "stop", "restart", "update", "build", "remove" or RemoveAll
}

// second is the name of the file with changes, as Compose has it.
const second = "compose.override.yaml"

// files are what Compose reads of a group.
func files(dir string) []string {
	a := []string{"--file", filepath.Join(dir, "compose.yaml")}
	for _, f := range []string{third, second} {
		if _, err := os.Lstat(filepath.Join(dir, f)); err == nil {
			a = append(a, "--file", filepath.Join(dir, f))
		}
	}
	return a
}

func (m *Manager) stackDir(name string) string { return filepath.Join(m.Dir, "stacks", name) }

func (m *Manager) loadStacks(bad func(string, error)) {
	fs, _ := filepath.Glob(filepath.Join(m.Dir, "stacks", "*", "compose.yaml"))
	for _, f := range fs {
		d := filepath.Dir(f)
		x := Stack{Name: filepath.Base(d)}
		b, err := os.ReadFile(f)
		if err == nil {
			x.Compose = string(b)
			// Without one of them, something else would run than was described.
			for _, o := range []struct {
				name string
				to   *string
			}{{second, &x.Override}, {".env", &x.Env}} {
				if b, e := os.ReadFile(filepath.Join(d, o.name)); e == nil {
					*o.to = string(b)
				} else if !os.IsNotExist(e) {
					err = e
				}
			}
			if _, e := toml.DecodeFile(filepath.Join(d, "stack.toml"), &x); e != nil && !os.IsNotExist(e) {
				err = e
			}
		}
		if err != nil {
			bad(x.Name, err)
			continue
		}
		m.stacks[x.Name] = x
	}
}

// Stacks are the names of all groups, and Names those of all single containers.
func (m *Manager) Stacks() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Sorted(maps.Keys(m.stacks))
}

// Boxes are the names of all containers by their IDs.
func (m *Manager) Boxes() map[string]string {
	out := map[string]string{}
	if m.up() != nil {
		return out
	}
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	bs, _ := m.Engine.Boxes(ctx)
	for _, b := range bs {
		if len(b.Names) > 0 {
			out[b.ID] = strings.TrimPrefix(b.Names[0], "/")
		}
	}
	return out
}

// Inside are the containers in each network, also those of groups, and in how many each one is.
func (m *Manager) Inside() (by map[string][]string, of map[string]int) {
	by, of = map[string][]string{}, map[string]int{}
	if m.up() != nil {
		return by, of
	}
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	bs, _ := m.Engine.Boxes(ctx)
	for _, b := range bs {
		for n := range b.NetworkSettings.Networks {
			by[n] = append(by[n], b.Name())
			of[b.Name()]++
		}
	}
	return by, of
}

func (m *Manager) Names() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Sorted(maps.Keys(m.apps))
}

// Stack returns a group.
func (m *Manager) Stack(name string) (Stack, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	x, ok := m.stacks[name]
	return x, ok
}

// compose runs Docker's program for a group: with the file that judge made of it, if there is
// one, so that what runs is what was looked at.
func (m *Manager) compose(ctx context.Context, name, dir string, say func(string), args ...string) (string, error) {
	fs := files(dir)
	if f := m.runFile(name); dir == m.stackDir(name) {
		if _, err := os.Stat(f); err == nil {
			fs = []string{"--file", f}
		}
	}
	return m.composeWith(ctx, name, dir, say, fs, args...)
}

// runFile is where the file of a group that is run is, if it isn't its own. It's in memory.
func (m *Manager) runFile(name string) string { return filepath.Join(m.Run, "groups", name+".json") }

func (m *Manager) composeWith(ctx context.Context, name, dir string, say func(string), fs []string, args ...string) (string, error) {
	a := append([]string{"--project-name", name, "--project-directory", homeOf(dir)}, fs...)
	if _, err := os.Stat(filepath.Join(dir, ".env")); err == nil {
		a = append(a, "--env-file", filepath.Join(dir, ".env"))
	}
	return m.Host.Compose(ctx, dir, say, append(a, args...)...)
}

// folders lists the server's folders that a group uses, and checks its file.
func (m *Manager) folders(ctx context.Context, name, dir string) ([]string, error) {
	u, err := m.judge(ctx, name, dir)
	return u.folders, err
}

// device is one of a Compose file, in its short or its long form.
type device string

func (d *device) UnmarshalJSON(b []byte) error {
	var s string
	var l struct{ Source string }
	if json.Unmarshal(b, &s) == nil {
		s, _, _ = strings.Cut(s, ":")
	} else if err := json.Unmarshal(b, &l); err != nil {
		return err
	} else {
		s = l.Source
	}
	*d = device(s)
	return nil
}

// model is a Compose file as Docker's program understands it.
type model struct {
	Services map[string]struct {
		Image string
		Build *struct {
			Context, Dockerfile string
			Additional          map[string]string `json:"additional_contexts"`
			Network             string
			Privileged          bool
			Entitlements        []string
			SSH                 any
		}
		Volumes []struct {
			Type, Source, Target string
			ReadOnly             bool `json:"read_only"`
		}
		Ports []struct {
			Target    int
			Published string
			Protocol  string
			HostIP    string `json:"host_ip"`
		}
		Networks map[string]any
		Pids     int `json:"pids_limit"`
		Deploy   struct {
			Resources struct{ Limits struct{ Pids int } }
		}
		Privileged bool
		Pid, Ipc   string
		Runtime    string
		Network    string   `json:"network_mode"`
		Caps       []string `json:"cap_add"`
		Security   []string `json:"security_opt"`
		Rules      []string `json:"device_cgroup_rules"`
		Devices    []device
	}
	Configs, Secrets map[string]struct{ File string }
	Volumes          map[string]struct {
		Opts map[string]string `json:"driver_opts"`
	}
	Networks map[string]struct {
		Name     string
		External bool
	}
}

// understand lets Docker's program read the files. It's checked by somebody without rights first.
func (m *Manager) understand(ctx context.Context, name, dir string) (x model, s string, err error) {
	if err := layer(dir); err != nil {
		return x, "", err
	}
	if err := m.Host.Look(ctx, name, dir); err != nil {
		return x, "", err
	}
	s, err = m.composeWith(ctx, name, dir, nil, files(dir), "config", "--format", "json")
	if err != nil {
		return x, "", err
	}
	if err := json.Unmarshal([]byte(s), &x); err != nil {
		return x, "", fmt.Errorf("the file can't be read: %w", err)
	}
	return x, s, nil
}

// homeOf is the folder that a group's paths start from.
func homeOf(dir string) string {
	var x struct{ Home string }
	if _, err := toml.DecodeFile(filepath.Join(dir, "stack.toml"), &x); err == nil && x.Home != "" {
		return x.Home
	}
	return dir
}

// ownHome checks the folder of a project that was taken over.
func ownHome(dir string) error {
	if dir == "" {
		return nil
	}
	if d := path.Clean(dir); d != dir || !within(d, "/mnt") || strings.Count(d, "/") < 3 {
		return fmt.Errorf("the folder of the project has to be on a pool or in a share, not %s", dir)
	}
	return banned(dir)
}

// fromList says whether the group in a folder was installed from a list.
func fromList(dir string) bool {
	var x struct{ From string }
	_, err := toml.DecodeFile(filepath.Join(dir, "stack.toml"), &x)
	return err == nil && x.From != ""
}

// leave makes the file that is run of a group from a list, without its empty values.
func (m *Manager) leave(ctx context.Context, name, dir, resolved string, out *used) error {
	if !fromList(dir) {
		return nil
	}
	env, _ := os.ReadFile(filepath.Join(dir, ".env"))
	if !strings.Contains(resolved, `""`) {
		return nil // nothing is empty
	}
	raw, err := m.composeWith(ctx, name, dir, nil, files(dir), "config", "--format", "json", "--no-interpolate")
	if err != nil {
		return err
	}
	run, blank, err := dropBlank([]byte(resolved), []byte(raw), keptEmpty(string(env)))
	out.run, out.blank = run, blank
	return err
}

// place puts the file that is run of a group where compose finds it, or removes it.
func (m *Manager) place(name, dir string, run []byte) error {
	if dir != m.stackDir(name) {
		return nil
	}
	f := m.runFile(name)
	if run == nil {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if b, err := os.ReadFile(f); err == nil && bytes.Equal(b, run) {
		return nil
	}
	return write(f, run)
}

func (m *Manager) judge(ctx context.Context, name, dir string) (out used, err error) {
	if err := layer(dir); err != nil {
		return out, err
	}
	h := sha256.New()
	fmt.Fprintf(h, "%t:%s:", fromList(dir), homeOf(dir))
	for _, f := range []string{"compose.yaml", third, second, ".env"} {
		b, _ := os.ReadFile(filepath.Join(dir, f))
		fmt.Fprintf(h, "%d:", len(b))
		h.Write(b)
	}
	k := name + strconv.FormatBool(m.Settings().Build) + string(h.Sum(nil))
	m.mu.Lock()
	out, ok := m.binds[k]
	m.mu.Unlock()
	if ok {
		return out, m.place(name, dir, out.run)
	}
	x, resolved, err := m.understand(ctx, name, dir)
	if err != nil {
		return out, err
	}
	if err := m.leave(ctx, name, dir, resolved, &out); err != nil {
		return out, err
	}
	if len(x.Services) == 0 {
		return out, errors.New("there are no services in it")
	}
	add := func(f string) error {
		f = path.Clean(f)
		if within(f, m.Dir) || within(f, dir) {
			return fmt.Errorf("the folder ./%s would be with the server's settings, which are small. Use one below /mnt, such as /mnt/user/appdata/%s", strings.TrimPrefix(strings.TrimPrefix(f, dir), "/"), name)
		}
		a := App{Name: "xx", Image: "x", Network: "none", Restart: "never", Folders: []Folder{{Outside: f, Inside: "/x"}}}
		if err := a.Valid(); err != nil {
			return err
		}
		if within(f, "/mnt") && !slices.Contains(out.folders, f) {
			out.folders = append(out.folders, f)
		}
		return nil
	}
	// What isn't a service can have files of the server as well.
	also := func(f string, ro bool) {
		for _, r := range (powers{Mounts: []Mount{{Type: "bind", Source: path.Clean(f), ReadOnly: ro}}}).risks() {
			if r = "some of them: " + strings.ToLower(r[:1]) + r[1:]; !slices.Contains(out.risks, r) {
				out.risks = append(out.risks, r)
			}
		}
	}
	for n, s := range x.Services {
		if s.Build == nil && s.Image != "" && !slices.Contains(out.images, s.Image) {
			out.images = append(out.images, s.Image)
		}
		if s.Runtime != "" && s.Runtime != "nvidia" {
			return out, fmt.Errorf("%s: the runtime %s can't be used here", n, s.Runtime)
		}
		p := powers{Full: s.Privileged, PID: s.Pid, IPC: s.Ipc, Network: s.Network, Caps: s.Caps, Security: s.Security, Rules: s.Rules}
		for _, d := range s.Devices {
			p.Devices = append(p.Devices, string(d))
		}
		for _, v := range s.Volumes {
			if v.Type == "bind" {
				if err := add(v.Source); err != nil {
					return out, err
				}
				p.Mounts = append(p.Mounts, Mount{Type: "bind", Source: v.Source, ReadOnly: v.ReadOnly})
			}
		}
		if b := s.Build; b != nil && !m.Settings().Build && homeOf(dir) != dir {
			// It was made on Unraid. It runs as it is, and isn't made again here.
			out.kept = append(out.kept, n)
		} else if b != nil {
			if err := m.makes(n, name, dir, b.Context, b.Dockerfile, b.Additional); err != nil {
				return out, err
			}
			if b.SSH != nil {
				return out, fmt.Errorf("%s: the server's own keys aren't given to what is made here", n)
			}
			out.made, out.builds = append(out.made, n), append(out.builds, path.Clean(b.Context))
			if c := path.Clean(b.Context); !slices.Contains(out.folders, c) {
				out.folders = append(out.folders, c)
			}
			out.risks = append(out.risks, n+": it's made on this server from the folder "+path.Clean(b.Context)+", so whoever can change files there decides what runs in it")
			if b.Privileged || b.Network == "host" || len(b.Entitlements) > 0 {
				out.risks = append(out.risks, n+": while it's made, it can do more than usual on this server")
			}
		}
		if s.Pids != 0 || s.Deploy.Resources.Limits.Pids != 0 {
			out.counts = append(out.counts, n)
		}
		for _, r := range p.risks() {
			out.risks = append(out.risks, n+": "+strings.ToLower(r[:1])+r[1:])
		}
	}
	for k, n := range x.Networks {
		if n.External {
			out.outer = append(out.outer, cmp.Or(n.Name, k))
		}
	}
	for _, l := range []map[string]struct{ File string }{x.Configs, x.Secrets} {
		for _, f := range l {
			if f.File != "" {
				if err := add(f.File); err != nil {
					return out, err
				}
				also(f.File, true)
			}
		}
	}
	for _, v := range x.Volumes {
		if d := v.Opts["device"]; path.IsAbs(d) {
			if err := add(d); err != nil {
				return out, err
			}
			also(d, false)
		}
	}
	slices.Sort(out.risks)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.binds[k] = out
	return out, m.place(name, dir, out.run)
}

// makes says why a program can't be made from a folder with a Dockerfile, or nothing.
func (m *Manager) makes(who, name, dir, from, file string, more map[string]string) error {
	if !m.Settings().Build {
		return fmt.Errorf("%s: making programs from a Dockerfile is switched off in Docker's settings", who)
	}
	for _, f := range append([]string{from}, slices.Collect(maps.Values(more))...) {
		switch f = strings.TrimSpace(f); {
		case strings.HasPrefix(f, "docker-image://") || strings.HasPrefix(f, "service:"):
			continue
		case strings.Contains(f, "://") || strings.HasPrefix(f, "git@"):
			return fmt.Errorf("%s: a program can only be made from a folder of this server. Get what is at %s first", who, f)
		case within(path.Clean(f), dir) || !within(path.Clean(f), "/mnt") || strings.Count(path.Clean(f), "/") < 3:
			return fmt.Errorf("%s: the folder with its Dockerfile has to be in a share, such as /mnt/user/appdata/%s, not %s", who, name, strings.Replace(f, dir, ".", 1))
		}
		if err := banned(f); err != nil {
			return err
		}
	}
	if d := path.Clean(file); path.IsAbs(d) && !within(d, "/mnt") || strings.HasPrefix(d, "..") {
		return fmt.Errorf("%s: its Dockerfile has to be in the same folder", who)
	}
	return nil
}

// StackRisks says what the containers of a group could do to the server.
func (m *Manager) StackRisks(ctx context.Context, x Stack) ([]string, error) {
	if !names.MatchString(x.Name) || strings.Contains(x.Name, ".") || len(x.Compose) > longest || len(x.Override) > longest || len(x.Env) > 1<<16 {
		return nil, errors.New("the group needs a name, and its file can't be very long")
	}
	tmp, err := os.MkdirTemp(m.Run, "look")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	if err := x.save(tmp); err != nil {
		return nil, err
	}
	u, err := m.judge(ctx, x.Name, tmp)
	if err != nil {
		return nil, fmt.Errorf("the Compose file can't be used: %s", strings.ReplaceAll(err.Error(), tmp+"/", ""))
	}
	return u.risks, nil
}

// SetStack saves a group, and starts it if it's new or runs.
func (m *Manager) SetStack(ctx context.Context, x Stack, by string) (t task.Task, err error) {
	x.Name = strings.TrimSpace(x.Name)
	if x.Name != strings.ToLower(x.Name) || !names.MatchString(x.Name) || strings.Contains(x.Name, ".") {
		return t, fmt.Errorf("%q can't be a group's name. It may have small letters, digits, _ and -", x.Name)
	}
	if !slices.Contains(renewals, x.Renew) {
		return t, fmt.Errorf("updates can't be %q", x.Renew)
	}
	if len(x.Compose) > longest || len(x.Override) > longest || len(x.Env) > 1<<16 {
		return t, errors.New("the file is too long")
	}
	if err := ownHome(x.Home); err != nil {
		return t, err
	}
	if old, had := m.Stack(x.Name); had && x.GPU == nil { // it wasn't said, so it stays
		x.GPU = old.GPU
	}
	if err := x.GPU.Valid(); err != nil {
		return t, err
	}
	for k, w := range x.Web {
		if w = strings.TrimSpace(w); w == "" {
			delete(x.Web, k)
		} else if !webAddr(w) || len(w) > 500 || strings.ContainsFunc(w, func(r rune) bool { return r <= ' ' }) || !names.MatchString(k) {
			return t, fmt.Errorf("%q can't be the page of %s. It begins with http:// or https://", w, k)
		} else {
			x.Web[k] = w
		}
	}
	// Docker checks it before anything is replaced.
	tmp := filepath.Join(m.Run, "check", x.Name)
	defer os.RemoveAll(tmp)
	if err := x.save(tmp); err != nil {
		return t, err
	}
	if _, err := m.judge(ctx, x.Name, tmp); err != nil {
		return t, fmt.Errorf("the Compose file can't be used: %s", strings.ReplaceAll(err.Error(), tmp+"/", ""))
	}
	dir := m.stackDir(x.Name)
	m.mu.Lock()
	old, had := m.stacks[x.Name]
	runs := slices.Contains(m.live.Want, group+x.Name)
	m.mu.Unlock()
	same := had && old.Compose == x.Compose && old.Override == x.Override && old.Env == x.Env && old.GPU.Same(x.GPU)
	if x.Web == nil && had { // it wasn't said, so it stays
		x.Web = old.Web
	}
	begin := x.Go
	x.Go, x.Risks = nil, nil
	if err = x.save(dir); err == nil {
		if had && !same {
			err = m.keepOld(old, by)
		}
		err = errors.Join(err, m.Persist())
	}
	if err != nil {
		if had {
			return t, errors.Join(err, old.save(dir))
		}
		return t, errors.Join(err, os.RemoveAll(dir))
	}
	m.mu.Lock()
	m.stacks[x.Name] = x
	if !had && (begin == nil || *begin) || begin != nil && *begin {
		m.wants(group+x.Name, true)
		delete(m.tries, group+x.Name)
	}
	m.mu.Unlock()
	if !had {
		if err := m.Forget(x.Name, true); err != nil {
			return t, err
		}
	}
	if m.up() != nil || begin != nil && !*begin || begin == nil && had && (!runs || same) {
		return t, nil
	}
	return m.Tasks.Add("docker stack", group+x.Name, by, StackJob{x.Name, "start"})
}

func (x Stack) save(dir string) error {
	b, err := toml.Marshal(x)
	if err != nil {
		return err
	}
	if err := errors.Join(write(filepath.Join(dir, "compose.yaml"), []byte(x.Compose)), write(filepath.Join(dir, "stack.toml"), b)); err != nil {
		return err
	}
	for n, s := range map[string]string{second: x.Override, ".env": x.Env} {
		f := filepath.Join(dir, n)
		if strings.TrimSpace(s) != "" {
			err = write(f, []byte(s))
		} else if err = os.Remove(f); os.IsNotExist(err) {
			err = nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// DoStack starts, stops, updates or removes a group.
func (m *Manager) DoStack(name, what, by string) (t task.Task, err error) {
	if _, ok := m.Stack(name); !ok {
		return t, fmt.Errorf("there is no group %s", name)
	}
	if !slices.Contains([]string{"start", "stop", "restart", "update", "build", "remove", RemoveAll}, what) {
		return t, fmt.Errorf("%q isn't possible", what)
	}
	if err := m.up(); err != nil {
		return t, err
	}
	m.mu.Lock()
	if what != "update" && what != "build" {
		m.wants(group+name, what == "start" || what == "restart")
		delete(m.tries, group+name)
	}
	m.mu.Unlock()
	return m.Tasks.Add("docker stack", group+name, by, StackJob{name, what})
}

// MakeStack does what a task about a group says.
func (m *Manager) MakeStack(ctx context.Context, j StackJob, step task.Step) (bad error) {
	if err := m.up(); err != nil {
		return err
	}
	if _, ok := m.Stack(j.Name); !ok {
		return nil // it was removed
	}
	leave, err := m.enter(ctx, group+j.Name, step)
	if err != nil {
		return err
	}
	defer leave()
	dir := m.stackDir(j.Name)
	m.hear(j.Name, "", true)
	say := func(s string) { m.hear(j.Name, s, false); step(s, 0, 0) }
	defer func() {
		if bad != nil {
			m.hear(j.Name, "It didn't work: "+bad.Error(), false)
		} else {
			m.hear(j.Name, "Done.", false)
		}
	}()
	switch j.What {
	case "restart":
		if _, err := m.judge(ctx, j.Name, dir); err != nil {
			return err
		}
		_, err := m.compose(ctx, j.Name, dir, say, "restart")
		return err
	case "stop":
		_, err := m.compose(ctx, j.Name, dir, say, "stop")
		return err
	case "remove", RemoveAll:
		var images []string
		if j.What == RemoveAll {
			bs, err := m.Engine.Boxes(ctx)
			if err != nil {
				return err
			}
			for _, b := range bs {
				if b.Labels[project] == j.Name {
					images = append(images, b.Image)
				}
			}
		}
		if _, err := m.compose(ctx, j.Name, dir, say, "down", "--remove-orphans"); err != nil {
			return err
		}
		m.mu.Lock()
		old := m.stacks[j.Name]
		m.mu.Unlock()
		if err := errors.Join(os.RemoveAll(dir), m.place(j.Name, dir, nil)); err != nil {
			return err
		}
		if err := m.Persist(); err != nil {
			return errors.Join(err, old.save(dir))
		}
		m.mu.Lock()
		delete(m.stacks, j.Name)
		delete(m.said, j.Name)
		m.mu.Unlock()
		if len(images) > 0 {
			m.unload(ctx, images)
		}
		return m.bury(Gone{Name: j.Name, Stack: &old})
	case "update", "build":
		u, err := m.judge(ctx, j.Name, dir)
		if err != nil {
			return err
		}
		if j.What == "update" {
			if err := m.homemade(ctx, u.images); err != nil {
				return err
			}
		}
		a := []string{"pull"}
		if j.What == "build" {
			if len(u.made) == 0 {
				return errors.New("nothing in this file is made on this server")
			}
			if why := m.sources(u); why != "" {
				return errors.New(why)
			}
			a = []string{"build", "--pull"}
		} else if len(u.made) > 0 {
			a = append(a, "--ignore-buildable")
		}
		_, err = m.compose(ctx, j.Name, dir, say, a...)
		if err != nil && j.What == "build" && away.MatchString(err.Error()) && ctx.Err() == nil { // then with what is here
			m.say("The image that " + j.Name + " is made from can't be looked up now, so the one that is here is used: " + err.Error())
			_, err = m.compose(ctx, j.Name, dir, say, "build")
		}
		if err != nil {
			return err
		}
		m.mu.Lock()
		runs := slices.Contains(m.live.Want, group+j.Name)
		m.mu.Unlock()
		if !runs {
			return nil
		}
	}
	u, err := m.judge(ctx, j.Name, dir)
	if err != nil {
		return err
	}
	if err := m.outer(ctx, u); err != nil {
		return err
	}
	if why := m.sources(u); why != "" {
		return errors.New(why)
	}
	if why := m.places(u.folders); why != "" {
		return errors.New(why)
	}
	up := []string{"up", "--detach", "--remove-orphans"}
	if len(u.kept) > 0 {
		up = append(up, "--no-build")
	}
	if _, err := m.compose(ctx, j.Name, dir, say, up...); err != nil {
		return err
	}
	m.mu.Lock()
	m.tries[group+j.Name] = &tried{n: 1, ran: time.Now()}
	m.mu.Unlock()
	if err := m.limits(ctx, j.Name); err != nil {
		m.say(err.Error())
	}
	return nil
}

// homemade refuses to load images anew that were made on this server, as they're nowhere else.
func (m *Manager) homemade(ctx context.Context, images []string) error {
	for _, r := range images {
		if i, err := m.Engine.Image(ctx, r); err == nil && len(i.RepoDigests) == 0 {
			return fmt.Errorf("the image %s was made on this server, so it can't be downloaded. Make it anew where it came from", r)
		}
	}
	return nil
}

// away is what is said when a registry doesn't answer.
var away = regexp.MustCompile(`failed to do request|failed to resolve source metadata|no such host|i/o timeout|connection refused`)

// stackUp starts a group if nothing of it runs. It says whether it was started.
func (m *Manager) stackUp(ctx context.Context, name string, bs []Box) (bool, error) {
	m.mu.Lock()
	t, fresh := m.tries[group+name], m.fresh[group+name]
	m.mu.Unlock()
	// When Docker begins, it starts some containers of a group itself, but not all.
	for _, b := range bs {
		if !fresh && b.Labels[project] == name && b.State != "exited" && b.State != "created" && b.State != "dead" {
			return false, nil
		}
	}
	if !fresh && t != nil && t.err == "" { // it ran, and has ended. Its own file says what restarts
		m.mu.Lock()
		defer m.mu.Unlock()
		m.wants(group+name, false)
		return false, nil
	}
	u, err := m.judge(ctx, name, m.stackDir(name))
	if err != nil {
		return false, err
	}
	fs := u.folders
	if why := m.places(fs); why != "" {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.waits[group+name] = why
		return false, nil
	}
	ctx, stop := context.WithTimeout(ctx, time.Hour)
	defer stop()
	m.mu.Lock()
	closing := slices.ContainsFunc(fs, func(f string) bool {
		for h := range m.held {
			if within(f, h) {
				return true
			}
		}
		return false
	})
	m.abort = stop
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.abort = nil
	}()
	if closing {
		return false, nil
	}
	up := []string{"up", "--detach", "--remove-orphans"}
	if len(u.kept) > 0 {
		up = append(up, "--no-build")
	}
	_, err = m.compose(ctx, name, m.stackDir(name), nil, up...)
	if err == nil {
		if err := m.limits(ctx, name); err != nil {
			m.say(err.Error())
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.fresh, group+name)
	}
	return err == nil, err
}

// Box is the container of a service of a group, or of a single one if svc svc is empty. It's ""
// while there is none.
func (m *Manager) Box(ctx context.Context, group, svc string) (name string, running bool, err error) {
	bs, err := m.Engine.Boxes(ctx)
	if err != nil {
		return "", false, err
	}
	for _, b := range bs {
		if svc == "" && b.Name() == group && b.Labels[project] == "" || svc != "" && b.Labels[project] == group && b.Labels[service] == svc {
			return b.Name(), b.State == "running", nil
		}
	}
	return "", false, nil
}
