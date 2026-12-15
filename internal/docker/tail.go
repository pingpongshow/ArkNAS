package docker

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

var tailName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// Tail is a running container that should be a device of its own in the owner's Tailscale
// network.
type Tail struct {
	App, Name string
	Web       int
	Space     string // its network, as a file of the kernel
	Names     string // the file that says how names are found there
	Open      bool   // everybody on the internet reaches its page
	Exit      string // the device through which it goes out
	Home      bool   // but not to networks nearby
	Takes     bool   // it uses the networks that other devices offer
}

// Tails lists them. All are also those that don't run.
func (m *Manager) Tails(ctx context.Context) (running []Tail, all []string, err error) {
	m.mu.Lock()
	for n, a := range m.apps {
		if a.Tail != "" {
			running, all = append(running, Tail{App: n, Name: a.Tail, Web: a.TailWeb, Open: a.TailOpen, Exit: a.TailExit, Home: a.TailHome, Takes: a.TailTakes}), append(all, n)
		}
	}
	on := m.state == "running"
	m.mu.Unlock()
	if len(all) == 0 {
		return nil, nil, nil
	}
	slices.Sort(all)
	slices.SortFunc(running, func(a, b Tail) int { return strings.Compare(a.App, b.App) })
	if !on {
		return nil, all, nil
	}
	out := running[:0]
	for _, t := range running {
		var x struct {
			State struct {
				Running bool
				Pid     int
			}
			ResolvConfPath string
		}
		if err := m.Engine.do(ctx, "GET", "/containers/"+url.PathEscape(t.App)+"/json", nil, &x); err != nil || !x.State.Running || x.State.Pid < 2 || x.ResolvConfPath == "" {
			continue // it doesn't run
		}
		t.Space, t.Names = fmt.Sprintf("/proc/%d/ns/net", x.State.Pid), x.ResolvConfPath
		out = append(out, t)
	}
	return out, all, nil
}
