package docker

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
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
	Runs    bool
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
	m.mu.Lock()
	defer m.mu.Unlock()
	all, of := map[string]*Unit{}, map[string]string{} // unit of a container by its name or ID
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
	out := []Unit{}
	for _, u := range all {
		for _, l := range []*[]string{&u.Folders, &u.Volumes, &u.Through} {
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

// Hold stops some units and keeps them stopped. What ran starts again when release is
// called, or when this service starts anew.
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
	release = func() {
		m.mu.Lock()
		for _, n := range units {
			delete(m.aside, n)
		}
		m.mu.Unlock()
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
	// Those that use the network of others end before them.
	slices.SortStableFunc(bs, func(a, b Box) int {
		through := func(b Box) int {
			if strings.HasPrefix(b.HostConfig.NetworkMode, "container:") {
				return 0
			}
			return 1
		}
		return through(a) - through(b)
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
	}
	return release, nil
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
		return map[string]string{"compose.yaml": x.Compose, second: x.Override, ".env": x.Env}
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

// Again makes a unit from what Files said, if it isn't there any more.
func (m *Manager) Again(ctx context.Context, unit string, files map[string]string, by string) error {
	if len(files) == 0 {
		return nil
	}
	if n, ok := strings.CutPrefix(unit, group); ok {
		if _, there := m.Stack(n); there {
			return nil
		}
		_, err := m.SetStack(ctx, Stack{Name: n, Compose: files["compose.yaml"], Override: files[second], Env: files[".env"], Start: true}, by)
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
