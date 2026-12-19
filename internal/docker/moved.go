package docker

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// rebind makes containers again whose name server port 53 is at addresses that the server
// doesn't have any more: after it moved to another computer, got another address, or another
// network card. Only the bindings that nameServer chose count; an address that somebody gave
// in the options stays as it is. It looks again only when the addresses change.
func (m *Manager) rebind(ctx context.Context, bs []Box) {
	if m.Home == nil {
		return
	}
	home := m.Home()
	slices.Sort(home)
	key := strings.Join(home, ",")
	m.mu.Lock()
	same, apps := key == m.homeAt, maps.Clone(m.apps)
	m.mu.Unlock()
	if same || len(home) == 0 { // without an address, the network may just be starting
		return
	}
	by := map[string]Box{}
	for _, b := range bs {
		by[b.Name()] = b
	}
	done := true
	for _, n := range slices.Sorted(maps.Keys(apps)) {
		b, ok := by[n]
		if !ok || b.Labels[ours] == "" {
			continue
		}
		s, err := apps[n].spec()
		if err != nil || !slices.ContainsFunc(at53(s.HostConfig.PortBindings), func(ip string) bool { return ip == "" }) {
			continue
		}
		s.nameServer(home)
		i, err := m.Engine.Inspect(ctx, b.ID)
		if err != nil {
			done = false
			continue
		}
		if slices.Equal(at53(i.HostConfig.PortBindings), at53(s.HostConfig.PortBindings)) {
			continue
		}
		if _, busy := m.Tasks.Busy(n); busy {
			done = false
			continue
		}
		if _, err := m.Tasks.Add("docker app", n, "", Job{Name: n, Was: n, Anew: true}); err != nil {
			m.say(err.Error())
			done = false
			continue
		}
		what := fmt.Sprintf("%s: port 53 moved to the new address %s", n, strings.Join(home, ", "))
		m.say(what) // only in the log: nothing is wrong
	}
	if done {
		m.mu.Lock()
		m.homeAt = key
		m.mu.Unlock()
	}
}

// at53 are the addresses at which port 53 of the server leads into a container.
func at53(bs map[string][]Binding) (out []string) {
	for _, l := range bs {
		for _, b := range l {
			if b.HostPort == "53" {
				out = append(out, b.HostIp)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// noCard is what is said about a container that needs an Nvidia card on a server without one.
const noCard = "it needs an Nvidia card, which this server doesn't have. Remove the card from its settings to start it without one"

// needsCard says whether a container asks for an Nvidia card: by Nvidia's runtime, a request for
// a card, or a device of Nvidia's driver.
func needsCard(env []string, runtime string, rs []DeviceRequest, ds []HostDevice) bool {
	if len(wants(env, runtime, rs)) > 0 {
		return true
	}
	return slices.ContainsFunc(ds, func(d HostDevice) bool { return strings.HasPrefix(d.PathOnHost, "/dev/nvidia") })
}

// cardless says whether a container isn't started because it needs a card that isn't there. It
// isn't tried again and again then, only said once; it starts as soon as there is a card again
// or its settings no longer ask for one.
func (m *Manager) cardless(ctx context.Context, name, id string, t *tried) bool {
	if m.NoCard == nil || !m.NoCard() {
		if t != nil && t.err == noCard {
			m.mu.Lock()
			delete(m.tries, name)
			m.mu.Unlock()
		}
		return false
	}
	i, err := m.Engine.Inspect(ctx, id)
	if err != nil || !needsCard(i.Config.Env, i.HostConfig.Runtime, i.HostConfig.DeviceRequests, i.HostConfig.Devices) {
		if t != nil && t.err == noCard {
			m.mu.Lock()
			delete(m.tries, name)
			m.mu.Unlock()
		}
		return false
	}
	m.mu.Lock()
	m.tries[name] = &tried{err: noCard}
	m.mu.Unlock()
	if t == nil || t.err != noCard {
		m.say(name + ": " + noCard)
	}
	return true
}

// NeedsCard says whether a container doesn't run because the card is missing. The
// notices put all of those together.
func NeedsCard(why string) bool { return why == noCard }
