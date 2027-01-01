package docker

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/task"
)

// Seen is a container as people see it.
type Seen struct {
	Name    string       `json:"name"`
	App     bool         `json:"app"`               // it was made here, and can be changed here
	Foreign bool         `json:"foreign,omitempty"` // there is a description here, but somebody made this container without it
	Stack   string       `json:"stack,omitempty"`   // the Compose group that it was made by
	Group   string       `json:"group,omitempty"`   // the group that somebody put it in
	State   string       `json:"state"`             // "running", "paused", "stopped", "restarting", "waiting" or "missing"
	Status  string       `json:"status,omitempty"`
	Why     string       `json:"why,omitempty"` // it waits, or doesn't start
	Image   string       `json:"image"`
	Comment string       `json:"comment,omitempty"`
	Icon    bool         `json:"icon"`
	OwnIcon bool         `json:"own_icon,omitempty"` // somebody chose another one for it
	Page    string       `json:"page,omitempty"`
	Guess   bool         `json:"guess,omitempty"`   // the page wasn't said, but its only port answers as one
	Service string       `json:"service,omitempty"` // its name in the Compose file
	Pages   *Pages       `json:"pages,omitempty"`   // about the program
	Network string       `json:"network"`
	Address string       `json:"address,omitempty"`
	Ports   []PortSeen   `json:"ports"`
	Folders []FolderSeen `json:"folders"`
	Start   bool         `json:"start"`
	Order   int          `json:"order"`
	Update  bool         `json:"update"`  // there is a newer image
	Changed bool         `json:"changed"` // the container isn't as its description says
	Task    *task.Task   `json:"task,omitempty"`
	Made    time.Time    `json:"made,omitzero"`
	ID      string       `json:"id,omitempty"` // the beginning of Docker's own number
	MAC     string       `json:"mac,omitempty"`
	Wait    int          `json:"wait_seconds,omitempty"`
	From    string       `json:"from,omitempty"`   // the list and entry that it was made from
	Recipe  string       `json:"recipe,omitempty"` // and the version of that
	Fault   string       `json:"fault,omitempty"`  // why it doesn't run, although it should
	// Lacks is the maker of the graphics card that it's set up for, if this server has none.
	Lacks string `json:"lacks_card,omitempty"`
}

type PortSeen struct {
	Outside  int    `json:"outside"`
	Inside   int    `json:"inside"`
	Protocol string `json:"protocol"`
}

type FolderSeen struct {
	Outside string `json:"outside"`
	Inside  string `json:"inside"`
}

// StackSeen is a group as people see it.
type StackSeen struct {
	Name    string     `json:"name"`
	Comment string     `json:"comment,omitempty"`
	State   string     `json:"state"` // "running", "partly", "stopped" or "waiting"
	Why     string     `json:"why,omitempty"`
	Start   bool       `json:"start"`
	Order   int        `json:"order"`
	Update  bool       `json:"update"`
	Task    *task.Task `json:"task,omitempty"`
	From    string     `json:"from,omitempty"`
	Recipe  string     `json:"recipe,omitempty"`
	Fault   string     `json:"fault,omitempty"`
	Lacks   string     `json:"lacks_card,omitempty"` // as for a container
}

// View is everything about Docker.
type View struct {
	State  string      `json:"state"` // "off", "held" in safe mode, "waiting", "starting", "running" or "failed"
	Why    string      `json:"why,omitempty"`
	Apps   []Seen      `json:"apps"`
	Stacks []StackSeen `json:"stacks"`
	Notes  []string    `json:"notes"` // descriptions that can't be used
	// Checked is when updates were looked for last, and Checking says that it's being done now.
	Checked  time.Time `json:"checked,omitzero"`
	Checking bool      `json:"checking,omitempty"`
	// Failed is when where images come from couldn't be reached the last time, if it was so.
	// What was known before stays.
	Failed time.Time `json:"failed,omitzero"`
}

// Look puts everything together. host is how the server was reached.
func (m *Manager) Look(ctx context.Context, host string) (View, error) {
	v := View{Apps: []Seen{}, Stacks: []StackSeen{}}
	var bs []Box
	digests := map[string]Image{}
	if m.up() == nil {
		var err error
		if bs, err = m.Engine.Boxes(ctx); err != nil {
			return v, err
		}
		if is, err := m.Engine.Images(ctx); err == nil {
			for _, i := range is {
				digests[i.ID] = i
			}
		}
	}
	tasks := map[string]*task.Task{}
	for _, t := range m.Tasks.List() {
		if t.Kind == "docker check" && (t.State == task.Waiting || t.State == task.Running) {
			v.Checking = true
		}
		if t.State == task.Waiting || t.State == task.Running || t.State == task.Failed && time.Since(t.Ended) < time.Hour {
			tasks[t.About] = &t
		} else {
			delete(tasks, t.About)
		}
	}
	m.cleared(ctx, bs, tasks)
	m.mu.Lock()
	defer m.mu.Unlock()
	v.State, v.Why, v.Notes = m.state, m.why, append([]string{}, m.broken...)
	for _, u := range m.updates {
		if u.Checked.After(v.Checked) {
			v.Checked = u.Checked
		}
		if u.Error != "" && u.Tried.After(v.Failed) {
			v.Failed = u.Tried
		}
	}
	newerImage := func(b Box) bool {
		u, ok := m.updates[b.Image]
		i := digests[b.ImageID]
		return ok && u.Digest != "" && len(i.RepoDigests) > 0 && !same(i, u.Digest)
	}
	cards := Cards()
	seen, pictures := map[string]bool{}, map[string]Picture{}
	for _, b := range bs {
		n := b.Name()
		if strings.HasSuffix(n, newer) || strings.HasSuffix(n, older) {
			continue
		}
		a, known := m.apps[n]
		app := known && b.Labels[ours] == n
		seen[n] = known // a name is shown once: as the container that is there
		s := Seen{Name: n, App: app, Foreign: known && !app, Stack: b.Labels[project], Service: b.Labels[service], Status: b.Status, Image: b.Image, Network: b.HostConfig.NetworkMode, Ports: []PortSeen{}, Folders: []FolderSeen{}, Update: newerImage(b), Made: time.Unix(b.Created, 0), ID: b.ID[:min(12, len(b.ID))]}
		s.State = map[string]string{"running": "running", "paused": "paused", "restarting": "restarting"}[b.State]
		s.State = cmp.Or(s.State, "stopped")
		if x, ok := b.NetworkSettings.Networks[s.Network]; ok {
			s.Address, s.MAC = x.IPAddress, x.MacAddress
		}
		for _, p := range b.Ports {
			if x := (PortSeen{p.PublicPort, p.PrivatePort, p.Type}); p.PublicPort != 0 && !slices.Contains(s.Ports, x) {
				s.Ports = append(s.Ports, x)
			}
		}
		for _, f := range b.Mounts {
			if f.Type == "bind" {
				s.Folders = append(s.Folders, FolderSeen{f.Source, f.Destination})
			}
		}
		if app {
			m.about(&s, a, host)
			s.Lacks = m.lacks(a.GPU, &a, cards)
			s.Pages = pages(a.Pages, b.Labels, b.Image)
			s.Changed = b.Labels[content] != a.Version()
		} else { // others say these in labels, also in Compose files: ours, or those of Unraid
			s.Pages = pages(Pages{}, b.Labels, b.Image)
			o := App{Web: cmp.Or(b.Labels[WebLabel], b.Labels["net.unraid.docker.webui"]), Network: s.Network}
			if w := m.stacks[s.Stack].Web[s.Service]; s.Stack != "" && w != "" { // what was said here wins
				o.Web = w
			}
			for _, p := range s.Ports {
				o.Ports = append(o.Ports, Port{Outside: p.Outside, Inside: p.Inside, Protocol: p.Protocol})
			}
			if !webAddr(o.Web) && b.State == "running" && !Base(b.Image) {
				var tcp []int
				ip := ""
				for _, p := range b.Ports {
					if p.PublicPort != 0 && p.Type == "tcp" && !slices.ContainsFunc(tcp, func(i int) bool { return i == p.PublicPort }) {
						tcp, ip = append(tcp, p.PublicPort), p.IP
					}
				}
				if i := slices.IndexFunc(s.Ports, func(p PortSeen) bool { return p.Protocol == "tcp" }); len(tcp) == 1 && i >= 0 {
					if g := m.guess(b.ID, ip, tcp[0]); g != "" {
						o.Web, s.Guess = g+"://[IP]:[PORT:"+strconv.Itoa(s.Ports[i].Inside)+"]/", true
					}
				}
			}
			if webAddr(o.Web) {
				s.Page = o.Page(host, m.own(s.Network, s.Address))
			}
		}
		if !app {
			a = App{}
		}
		pictures[n] = m.pictured(n, a, b.Labels)
		if p := pictures[n]; len(s.Ports) > 0 { // what is published really
			p.Ports = nil
			for _, x := range s.Ports {
				p.Ports = append(p.Ports, x.Outside)
			}
			pictures[n] = p
		}
		s.Icon, s.OwnIcon = pictures[n].there(), m.icons[n]
		s.Task = tasks[n]
		slices.SortFunc(s.Ports, func(a, b PortSeen) int { return cmp.Compare(a.Outside, b.Outside) })
		v.Apps = append(v.Apps, s)
	}
	m.pictures = pictures
	for n, a := range m.apps {
		if seen[n] {
			continue
		}
		s := Seen{Name: n, App: true, State: "missing", Image: a.Image, Network: a.Network, Address: a.Address, Ports: []PortSeen{}, Folders: []FolderSeen{}, Task: tasks[n]}
		if v.State != "running" {
			s.State = "stopped"
		}
		for _, p := range a.Ports {
			s.Ports = append(s.Ports, PortSeen{p.Outside, p.Inside, p.Protocol})
		}
		for _, f := range a.Folders {
			s.Folders = append(s.Folders, FolderSeen{f.Outside, f.Inside})
		}
		m.about(&s, a, host)
		s.Lacks = m.lacks(a.GPU, &a, cards)
		s.Pages, s.Icon, s.OwnIcon = pages(a.Pages, nil, a.Image), m.pictured(n, a, nil).there(), m.icons[n]
		v.Apps = append(v.Apps, s)
	}
	for n, x := range m.stacks {
		s := StackSeen{Name: n, Comment: x.Comment, Start: x.Start, Order: x.Order, State: "stopped", Task: tasks[group+n]}
		s.From, s.Recipe, s.Lacks = x.From, x.Recipe, m.lacks(x.GPU, nil, cards)
		runs, all := 0, 0
		for _, a := range v.Apps {
			if a.Stack == n {
				all++
				if c := ended.FindStringSubmatch(a.Status); a.State == "restarting" {
					s.Fault = a.Name + " ends again and again"
				} else if c != nil && c[1] != "0" && slices.Contains(m.live.Want, group+n) {
					s.Fault = a.Name + " ended with the error " + c[1]
				}
				s.Update = s.Update || a.Update
				if a.State == "running" {
					runs++
				}
			}
		}
		if runs > 0 {
			s.State = "running"
			if runs < all {
				s.State = "partly"
			}
		} else if w := m.waits[group+n]; w != "" {
			s.State, s.Why = "waiting", w
		}
		if t := m.tries[group+n]; t != nil && t.err != "" {
			s.Why, s.Fault = t.err, t.err
		}
		v.Stacks = append(v.Stacks, s)
	}
	slices.SortFunc(v.Apps, func(a, b Seen) int {
		return cmp.Or(cmp.Compare(a.Order, b.Order), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)))
	})
	slices.SortFunc(v.Stacks, func(a, b StackSeen) int { return cmp.Or(cmp.Compare(a.Order, b.Order), cmp.Compare(a.Name, b.Name)) })
	return v, nil
}

// ended is how Docker says that a container isn't running any more.
var ended = regexp.MustCompile(`^Exited \((\d+)\)`)

// about adds what only a description says.
func (m *Manager) about(s *Seen, a App, host string) {
	s.Start, s.Order, s.Comment, s.Wait, s.Group = a.Start, a.Order, a.Comment, a.Wait, a.Group
	s.Page = a.Page(host, m.own(a.Network, cmp.Or(a.Address, s.Address)))
	if w := m.waits[s.Name]; w != "" && (s.State == "stopped" || s.State == "missing") {
		s.State, s.Why = "waiting", w
	}
	s.From, s.Recipe = a.From, a.Recipe
	if t := m.tries[s.Name]; t != nil && t.err != "" && s.State != "running" {
		s.Why, s.Fault = t.err, t.err
	} else if t != nil && t.n > 2 && time.Since(t.ran) < 10*time.Minute {
		s.Fault = fmt.Sprintf("it ended %d times by itself, and is started again each time", t.n-1)
	} else if s.State == "restarting" {
		s.Fault = "it ends again and again"
	} else if c := ended.FindStringSubmatch(s.Status); c != nil && a.Restart == "never" && s.State == "stopped" && !slices.Contains([]string{"0", "137", "143"}, c[1]) {
		s.Fault = "it ended with the error " + c[1] // the two others are how something ends that was asked to
	}
}

// Value is what a container's description says for a variable, also if it's secret. It's for the
// server itself, and never shown.
func (m *Manager) Value(app, name string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, v := range m.apps[app].Vars {
		if v.Name == name {
			return v.Value
		}
	}
	return ""
}

// own is a container's address if it has one of its own in the home network.
func (m *Manager) own(network, address string) string {
	for _, n := range m.set.Networks {
		if n.Name == network && n.Driver != "bridge" {
			return address
		}
	}
	return ""
}

// Loads measures all containers that run. Docker takes a second or two for each, so it's
// done for several at once, and not again for everybody who looks.
func (m *Manager) Loads(ctx context.Context) (map[string]Load, error) {
	m.loading.Lock()
	defer m.loading.Unlock()
	if time.Since(m.loaded) < 4*time.Second {
		return m.loads, nil
	}
	bs, err := m.Engine.Boxes(ctx)
	if err != nil {
		return nil, err
	}
	out, few := map[string]Load{}, make(chan bool, 16)
	var mu sync.Mutex
	var all sync.WaitGroup
	for _, b := range bs {
		if b.State != "running" {
			continue
		}
		all.Add(1)
		go func() {
			defer all.Done()
			few <- true
			defer func() { <-few }()
			if l, err := m.Engine.Use(ctx, b.ID); err == nil {
				mu.Lock()
				out[b.Name()] = l
				mu.Unlock()
			}
		}()
	}
	all.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	m.loads, m.loaded = out, time.Now()
	return out, nil
}

// Arrange says what starts with the server, and in which order.
func (m *Manager) Arrange(name string, start bool, order, wait int) error {
	m.mu.Lock()
	a, ok := m.apps[name]
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("there is no app %s", name)
	}
	a.Start, a.Order, a.Wait = start, order, wait
	return m.describe(a)
}

// describe saves what doesn't change the container itself.
func (m *Manager) describe(a App) error {
	if err := a.Valid(); err != nil {
		return err
	}
	b, err := toml.Marshal(a)
	if err == nil {
		err = m.store(m.appFile(a.Name), b)
	}
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.apps[a.Name] = a
	return nil
}

// Bundle makes a group of exactly these containers. was is its name until now, if it's there
// already. Without containers it's gone. The containers themselves stay as they are.
func (m *Manager) Bundle(was, name string, apps []string) error {
	name = strings.TrimSpace(name)
	if len(apps) > 0 && (name == "" || !groupName(name)) {
		return fmt.Errorf("%q can't be the name of a group", name)
	}
	m.mu.Lock()
	var change []App
	for _, n := range apps {
		if _, ok := m.apps[n]; !ok {
			m.mu.Unlock()
			return fmt.Errorf("there is no app %s", n)
		}
	}
	for n := range m.stacks {
		if len(apps) > 0 && strings.EqualFold(n, name) {
			m.mu.Unlock()
			return fmt.Errorf("there is a Compose group %s already", n)
		}
	}
	for n, a := range m.apps {
		in := slices.Contains(apps, n)
		if !in && len(apps) > 0 && !strings.EqualFold(was, name) && strings.EqualFold(a.Group, name) {
			m.mu.Unlock()
			return fmt.Errorf("there is a group %s already", a.Group)
		}
		switch {
		case in && a.Group != name:
			a.Group = name
		case !in && was != "" && a.Group == was:
			a.Group = ""
		default:
			continue
		}
		change = append(change, a)
	}
	m.mu.Unlock()
	slices.SortFunc(change, func(a, b App) int { return cmp.Compare(a.Name, b.Name) })
	for _, a := range change {
		if err := m.describe(a); err != nil {
			return err
		}
	}
	return nil
}

// cleared forgets a failed task of a container, or of a group, that was started anew after it:
// from the menu, by Docker itself, or with Docker. What it said doesn't matter any more.
func (m *Manager) cleared(ctx context.Context, bs []Box, tasks map[string]*task.Task) {
	later := func(b Box, t *task.Task) bool {
		if b.State != "running" {
			return false
		}
		x, err := m.Engine.Inspect(ctx, b.ID)
		return err == nil && x.State.StartedAt.After(t.Ended)
	}
	groups := map[string]bool{}
	for _, b := range bs {
		if t := tasks[b.Name()]; t != nil && t.State == task.Failed && later(b, t) {
			delete(tasks, b.Name())
		}
		if p := b.Labels[project]; p != "" {
			if t := tasks[group+p]; t != nil && t.State == task.Failed {
				ok, seen := groups[p]
				groups[p] = (ok || !seen) && later(b, t)
			}
		}
	}
	for p, ok := range groups {
		if ok {
			delete(tasks, group+p)
		}
	}
}
