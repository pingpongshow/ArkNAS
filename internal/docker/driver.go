package docker

import (
	"context"
	"fmt"
	"slices"
	"strings"

	nvidia "arrayinspect/internal/extra"
)

// late starts containers that aren't ours, such as those of somebody's own Compose file, if they
// only failed because Nvidia's driver wasn't loaded yet. Docker tries them once when it starts
// itself, and a driver for a new kernel comes minutes later. Ours are tried again anyway.
// Those that shouldn't start by themselves, or that ended in any other way, stay as they are.
func (m *Manager) late(ctx context.Context, bs []Box) {
	if m.Loaded == nil || m.Safe {
		return
	}
	if !m.Loaded() {
		clear(m.seen)
		return
	}
	if m.seen == nil {
		m.seen = map[string]bool{}
	}
	for _, b := range slices.Backward(bs) { // the oldest first: Compose makes them in the order in which they need each other
		if m.seen[b.ID] || b.State != "exited" || !strings.HasPrefix(b.Status, "Exited (128)") || b.Labels[ours] != "" {
			continue
		}
		m.mu.Lock()
		_, group := m.stacks[b.Labels[project]]
		held := m.aside[m.unit(b)]
		m.mu.Unlock()
		if group {
			continue
		}
		if held || slices.ContainsFunc(sources(b), func(f string) bool { ok, _ := m.ready(f); return !ok }) {
			continue // the next time
		}
		i, err := m.Engine.Inspect(ctx, b.ID)
		if err != nil {
			continue
		}
		m.seen[b.ID] = true // once is enough, whatever comes of it
		if p := i.HostConfig.RestartPolicy.Name; p == "" || p == "no" || !strings.Contains(i.State.Error, nvidia.NotLoaded) {
			continue
		}
		if err := m.Engine.Start(ctx, b.ID); err != nil {
			m.say(fmt.Sprintf("%s can't be started after the driver of the graphics card came: %v", b.Name(), err))
			continue
		}
		m.say(b.Name() + " is started, now that the driver of the graphics card is there")
	}
}
