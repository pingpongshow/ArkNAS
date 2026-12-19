package docker

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Picture says where a container's picture is, the first that is there counts.
type Picture struct {
	Own     string   // the file of one that somebody chose for this container
	Places  []string // the addresses that its description or its image name
	Shipped []byte   // the one that came with the list
	// Ports are those that the container itself publishes on the server. Its own picture
	// may be there, such as at http://server:8080/icon.png.
	Ports []int
}

func (m *Manager) iconFile(name string) string {
	return filepath.Join(m.Dir, "icons", url.QueryEscape(name)+".png")
}

func (m *Manager) loadIcons() {
	m.icons = map[string]bool{}
	fs, _ := filepath.Glob(filepath.Join(m.Dir, "icons", "*.png"))
	for _, f := range fs {
		if n, err := url.QueryUnescape(strings.TrimSuffix(filepath.Base(f), ".png")); err == nil {
			m.icons[n] = true
		}
	}
}

func address(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

// pictured finds out where a picture is. The caller holds mu.
func (m *Manager) pictured(name string, a App, labels map[string]string) (p Picture) {
	if m.icons[name] {
		p.Own = m.iconFile(name)
	}
	for _, at := range []string{a.Icon, labels[IconLabel], labels["net.unraid.docker.icon"]} {
		if address(at) {
			p.Places = append(p.Places, at)
		}
	}
	for _, x := range a.Ports {
		if x.Outside > 0 {
			p.Ports = append(p.Ports, x.Outside)
		}
	}
	from, part := a.From, ""
	if s, ok := m.stacks[labels[project]]; ok {
		from, part = s.From, labels[service]
	}
	if from != "" && m.Shipped != nil {
		p.Shipped = m.Shipped(from, part)
	}
	return p
}

func (p Picture) there() bool { return p.Own != "" || len(p.Places) > 0 || p.Shipped != nil }

// Picture says where the one of a container is.
func (m *Manager) Picture(name string) Picture {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.pictures[name]; ok && p.Own == "" == !m.icons[name] {
		return p
	}
	return m.pictured(name, m.apps[name], nil)
}

// SetPicture keeps one for a container, or goes back to the usual one if b is nil.
func (m *Manager) SetPicture(name string, b []byte) error {
	m.mu.Lock()
	_, app := m.apps[name]
	_, seen := m.pictures[name]
	has := m.icons[name]
	m.mu.Unlock()
	if !app && !seen {
		return fmt.Errorf("there is no container %s", name)
	}
	if b == nil && !has {
		return nil
	}
	if err := m.store(m.iconFile(name), b); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.icons[name] = b != nil; b == nil {
		delete(m.icons, name)
	}
	delete(m.pictures, name)
	return nil
}

// moveIcon takes the picture along to a new name. A container that is new begins without one,
// except if it was removed and comes back.
func (m *Manager) moveIcon(was, name string) error {
	m.mu.Lock()
	had, old, back := m.icons[was], m.icons[name], m.gone[goneKey(name, false)].App != nil
	m.mu.Unlock()
	if was == name || was == "" && (back || !old) || was != "" && !had && !old {
		return nil
	}
	var b []byte
	if was != "" && had {
		var err error
		if b, err = os.ReadFile(m.iconFile(was)); err != nil {
			return err
		}
	}
	if err := m.store(m.iconFile(name), b); err != nil {
		return err
	}
	if had {
		if err := m.store(m.iconFile(was), nil); err != nil {
			return err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.icons, was)
	if m.icons[name] = b != nil; b == nil {
		delete(m.icons, name)
	}
	return nil
}
