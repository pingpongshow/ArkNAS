package docker

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"github.com/BurntSushi/toml"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"arrayinspect/internal/task"
)

// Unit is what is stopped and started together: one container, or a Compose group.
type Unit struct {
	Name    string   // as for Hold: that of a container, or "stack:" with that of a group
	Title   string   // for people
	Folders []string // the server's folders below /mnt that it uses
	Volumes []string // Docker's own volumes
	Through []string // the units whose network it uses
	// With are the units that it's stopped and started with: those of its group on the Docker
	// page, and the databases that it reaches or that reach it.
	With []string
	Base bool // a database or cache that others use, so it starts first
	Runs bool
}

// bases are images of databases and caches.
var bases = regexp.MustCompile(`^(postgres|postgis|pgvecto-rs|pgvector|timescaledb(-ha)?|mariadb|mysql|percona(-server)?|redis(-stack(-server)?)?|valkey|keydb|dragonfly|mongo(db)?|memcached|couchdb|influxdb|clickhouse-server)$`)

// Base says whether an image is that of a database or cache, such as "postgres:16" or
// "lscr.io/linuxserver/mariadb".
func Base(image string) bool {
	n, _, _ := strings.Cut(image, "@")
	n = n[strings.LastIndex(n, "/")+1:]
	n, _, _ = strings.Cut(n, ":")
	return bases.MatchString(strings.ToLower(n))
}

// reaches says whether a setting points at a container: at its name, or at a port that it
// publishes on the server, such as "db:5432", "postgres://u:p@db/x" or "10.0.0.2:5432".
func reaches(value, name string, ports []int) bool {
	if value == "" {
		return false
	}
	word := func(i, j int) bool {
		in := func(k int) bool {
			c := value[k]
			return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.'
		}
		return (i == 0 || !in(i-1)) && (j == len(value) || !in(j))
	}
	for i := 0; name != ""; {
		k := strings.Index(value[i:], name)
		if k < 0 {
			break
		}
		if word(i+k, i+k+len(name)) {
			return true
		}
		i += k + 1
	}
	for _, p := range ports {
		n := strconv.Itoa(p)
		if value == n {
			return true
		}
		for i := 0; ; {
			k := strings.Index(value[i:], ":"+n)
			if k < 0 {
				break
			}
			if e := i + k + 1 + len(n); e == len(value) || value[e] < '0' || value[e] > '9' {
				return true
			}
			i += k + 1
		}
	}
	return false
}

// Units lists all containers and groups, also those that don't run.
func (m *Manager) Units(ctx context.Context) ([]Unit, error) {
	if err := m.up(); err != nil {
		return nil, err
	}
	bs, err := m.Engine.Boxes(ctx)
	if err != nil {
		return nil, err
	}
	env := map[string][]string{} // of containers that aren't apps of ours, by ID
	for _, b := range bs {
		if b.Labels[ours] == "" {
			if x, err := m.Engine.Inspect(ctx, b.ID); err == nil {
				env[b.ID] = x.Config.Env
			}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	all, of := map[string]*Unit{}, map[string]string{}                                 // unit of a container by its name or ID
	values, ports, base := map[string][]string{}, map[string][]int{}, map[string]int{} // by unit; base: 1 is all, 2 is not
	get := func(k string) *Unit {
		if all[k] == nil {
			all[k] = &Unit{Name: k, Title: strings.TrimPrefix(k, group)}
		}
		return all[k]
	}
	for _, b := range bs {
		n := b.Name()
		if strings.HasSuffix(n, newer) || strings.HasSuffix(n, older) {
			continue
		}
		k := m.unit(b)
		of[n], of[b.ID] = k, k
		u := get(k)
		u.Runs = u.Runs || b.State == "running" || b.State == "paused" || b.State == "restarting"
		for _, e := range env[b.ID] {
			_, v, _ := strings.Cut(e, "=")
			values[k] = append(values[k], v)
		}
		for _, p := range b.Ports {
			if p.PublicPort != 0 {
				ports[k] = append(ports[k], p.PublicPort)
			}
		}
		if Base(b.Image) && !strings.HasPrefix(k, group) {
			base[k] = max(base[k], 1)
		} else {
			base[k] = 2
		}
		for _, x := range b.Mounts {
			if x.Type == "bind" && within(x.Source, "/mnt") {
				u.Folders = append(u.Folders, x.Source)
			} else if x.Type == "volume" {
				u.Volumes = append(u.Volumes, cmp.Or(x.Name, x.Destination))
			}
		}
	}
	for n, a := range m.apps {
		u := get(n)
		u.Folders = append(u.Folders, a.Uses()...)
		of[n] = n
		for _, v := range a.Vars {
			values[n] = append(values[n], v.Value)
		}
		for _, p := range a.Ports {
			ports[n] = append(ports[n], p.Outside)
		}
		if _, seen := base[n]; !seen && Base(a.Image) {
			base[n] = 1
		}
	}
	for n := range m.stacks {
		get(group + n)
	}
	for _, b := range bs {
		if x, ok := strings.CutPrefix(b.HostConfig.NetworkMode, "container:"); ok {
			if u, t := all[of[b.ID]], of[x]; u != nil && t != "" && t != u.Name {
				u.Through = append(u.Through, t)
			}
		}
	}
	for k, u := range all {
		u.Base = base[k] == 1
	}
	pair := func(a, b string) {
		all[a].With = append(all[a].With, b)
		all[b].With = append(all[b].With, a)
	}
	for a, x := range m.apps {
		for b, y := range m.apps {
			if a < b && x.Group != "" && x.Group == y.Group {
				pair(a, b)
			}
		}
	}
	for k := range all {
		for j, v := range all {
			if j != k && v.Base && slices.ContainsFunc(values[k], func(s string) bool { return reaches(s, j, ports[j]) }) {
				pair(k, j)
			}
		}
	}
	out := []Unit{}
	for _, u := range all {
		for _, l := range []*[]string{&u.Folders, &u.Volumes, &u.Through, &u.With} {
			slices.Sort(*l)
			*l = slices.Compact(*l)
		}
		out = append(out, *u)
	}
	slices.SortFunc(out, func(a, b Unit) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)), strings.Compare(a.Name, b.Name))
	})
	return out, nil
}

// unit is the name of what a container is stopped and started with. The caller holds mu.
func (m *Manager) unit(b Box) string {
	if p := b.Labels[project]; p != "" {
		if _, ok := m.stacks[p]; ok {
			return group + p
		}
	}
	return b.Name()
}

var errAside = errors.New("it's being backed up or restored right now. Try again in a moment")

// enter waits until nobody holds a unit, and then keeps others from holding it.
func (m *Manager) enter(ctx context.Context, name string, step task.Step) (leave func(), err error) {
	for {
		m.mu.Lock()
		if !m.aside[name] {
			if m.making == nil {
				m.making = map[string]int{}
			}
			m.making[name]++
			m.mu.Unlock()
			return func() {
				m.mu.Lock()
				defer m.mu.Unlock()
				if m.making[name]--; m.making[name] == 0 {
					delete(m.making, name)
				}
			}, nil
		}
		why := m.asideWhy(name)
		m.mu.Unlock()
		step("Waiting: "+why, 0, 0)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// baseWait is how long the others wait for databases to be ready, when they start again.
var baseWait = 3 * time.Minute

// Hold stops some units and keeps them stopped. What ran starts again when release is
// called, or when this service starts anew: databases and caches first, and the others once
// those run, and are healthy if they say so.
func (m *Manager) Hold(ctx context.Context, units []string) (release func(), err error) {
	for {
		m.mu.Lock()
		if !slices.ContainsFunc(units, func(n string) bool { return m.making[n] > 0 || m.aside[n] }) {
			break
		}
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	if m.aside == nil {
		m.aside = map[string]bool{}
	}
	for _, n := range units {
		m.aside[n] = true
	}
	m.mu.Unlock()
	free := func(l []string) {
		m.mu.Lock()
		for _, n := range l {
			delete(m.aside, n)
		}
		m.mu.Unlock()
	}
	var dropped []Box
	release = func() {
		var first, wait []string
		for _, n := range units {
			mine := slices.DeleteFunc(slices.Clone(dropped), func(b Box) bool { return m.unitOf(b) != n })
			if len(mine) > 0 && !slices.ContainsFunc(mine, func(b Box) bool { return !Base(b.Image) }) {
				first = append(first, n)
				for _, b := range mine {
					wait = append(wait, b.Name())
				}
			}
		}
		if len(first) > 0 && len(first) < len(units) {
			free(first)
			m.Tick(context.Background())
			c, end := context.WithTimeout(context.Background(), baseWait)
			m.ready1(c, wait)
			end()
		}
		free(units)
		m.Nudge()
	}
	m.act.Lock()
	defer m.act.Unlock()
	if up, _ := m.Host.Running(); !up {
		return release, nil
	}
	bs, err := m.Engine.Boxes(ctx)
	if err != nil {
		release()
		return nil, err
	}
	// Those that use the network of others end before them, and databases last.
	slices.SortStableFunc(bs, func(a, b Box) int {
		late := func(b Box) int {
			switch {
			case strings.HasPrefix(b.HostConfig.NetworkMode, "container:"):
				return 0
			case Base(b.Image):
				return 2
			}
			return 1
		}
		return late(a) - late(b)
	})
	for _, b := range bs {
		m.mu.Lock()
		mine := slices.Contains(units, m.unit(b))
		m.mu.Unlock()
		if !mine || b.State != "running" && b.State != "paused" && b.State != "restarting" {
			continue
		}
		if err := m.drop(ctx, b); err != nil {
			release()
			return nil, err
		}
		dropped = append(dropped, b)
	}
	return release, nil
}

// unitOf is unit without holding mu.
func (m *Manager) unitOf(b Box) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.unit(b)
}

// ready1 waits until these containers run, and are healthy if they have a check, or until
// they ended again.
func (m *Manager) ready1(ctx context.Context, names []string) {
	for _, n := range names {
		for {
			x, err := m.Engine.Inspect(ctx, n)
			if err != nil || !x.State.Running && x.State.Status != "created" && x.State.Status != "restarting" || x.State.Running && (x.State.Health == nil || x.State.Health.Status != "starting") {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}
}

// Files is what a backup says about a unit, so that it can be made again: the names of files
// and their content.
func (m *Manager) Files(unit string) map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n, ok := strings.CutPrefix(unit, group); ok {
		x, ok := m.stacks[n]
		if !ok {
			return nil
		}
		out := map[string]string{"compose.yaml": x.Compose, second: x.Override, ".env": x.Env}
		if x.GPU != nil {
			if b, err := toml.Marshal(x.GPU); err == nil {
				out[gpuKept] = string(b)
			}
		}
		return out
	}
	a, ok := m.apps[unit]
	if !ok {
		return nil
	}
	b, err := tomlOf(a)
	if err != nil {
		return nil
	}
	return map[string]string{"app.toml": b}
}

// gpuKept is the name under which a backup has the graphics card that a group was set up for.
const gpuKept = "gpu.toml"

// Again makes a unit from what Files said, if it isn't there any more.
func (m *Manager) Again(ctx context.Context, unit string, files map[string]string, by string) error {
	if len(files) == 0 {
		return nil
	}
	if n, ok := strings.CutPrefix(unit, group); ok {
		if _, there := m.Stack(n); there {
			return nil
		}
		x := Stack{Name: n, Compose: files["compose.yaml"], Override: files[second], Env: files[".env"], Start: true}
		if t := files[gpuKept]; t != "" {
			x.GPU = &GPU{}
			if _, err := toml.Decode(t, x.GPU); err != nil {
				return err
			}
		}
		_, err := m.SetStack(ctx, x, by)
		return err
	}
	if _, there := m.App(unit); there {
		return nil
	}
	a, err := appFrom(files["app.toml"])
	if err != nil {
		return fmt.Errorf("the description of %s can't be read: %w", unit, err)
	}
	if a.Name != unit {
		return fmt.Errorf("the description of %s is about something else", unit)
	}
	_, err = m.SetApp("", a, by)
	return err
}

// Ready says whether a folder below /mnt can be used now.
func (m *Manager) Ready(path string) error {
	if ok, why := m.ready(filepath.Clean(path)); !ok {
		return fmt.Errorf("%s can't be used: %s", path, why)
	}
	return nil
}

// Described lists the containers that are described here, also while Docker doesn't run.
func (m *Manager) Described() (out []Unit) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for n, a := range m.apps {
		out = append(out, Unit{Name: n, Title: n, Folders: a.Uses()})
	}
	return out
}
