package docker

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// spare is how long an image without a name has to be without a container before it goes. It
// leaves whoever makes an image and then runs it by its number the time to do that.
const spare = 5 * time.Minute

// Loose reports whether an image has no name. That's what is left of one when a newer one
// took its name, by an update or because it was made again.
func (i Image) Loose() bool {
	return !slices.ContainsFunc(i.RepoTags, func(t string) bool { return t != "<none>:<none>" })
}

// sweep removes images without a name that no container uses, not even one that is stopped.
// Those with a name stay: somebody may have given it to come back to them.
func (m *Manager) sweep(ctx context.Context, now time.Time) error {
	if m.Settings().Copy != "" || now.Sub(m.swept) < time.Minute { // what came from Unraid's file is left as it is
		return nil
	}
	m.swept = now
	is, err := m.Engine.Images(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(is, Image.Loose) {
		clear(m.loose)
		return nil
	}
	bs, err := m.Engine.Boxes(ctx)
	if err != nil {
		return err
	}
	since, n, size := map[string]time.Time{}, 0, int64(0)
	for _, i := range is {
		if !i.Loose() || slices.ContainsFunc(bs, func(b Box) bool { return b.ImageID == i.ID }) || m.named(i) {
			continue
		}
		t, ok := m.loose[i.ID]
		if !ok {
			t = now
		}
		if now.Sub(t) >= spare {
			if m.Engine.DropImage(ctx, i.ID) == nil {
				n, size = n+1, size+i.Size
				continue
			}
			t = now // others are made from it, so it's tried again later
		}
		since[i.ID] = t
	}
	m.loose = since
	if n > 0 {
		m.Changed()
		if m.Log != nil {
			m.Log(fmt.Sprintf("Docker: removed images without a name that nobody used: %d, up to %.1f GB", n, float64(size)/1e9))
		}
	}
	return nil
}

// named reports whether a container or group from here asks for exactly this image by its
// number, though it has no container just now.
func (m *Manager) named(i Image) bool {
	of := []string{i.ID}
	for _, d := range i.RepoDigests {
		if _, d, ok := strings.Cut(d, "@"); ok {
			of = append(of, d)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.ContainsFunc(of, func(d string) bool {
		for _, a := range m.apps {
			if strings.Contains(a.Image, d) {
				return true
			}
		}
		for _, x := range m.stacks {
			if strings.Contains(x.Compose+x.Override+x.Env, d) {
				return true
			}
		}
		return false
	})
}

// unload removes the images of a container that was removed, if somebody wants that. It only
// takes the name that the container used. What others use stays, and an image with another
// name does too.
func (m *Manager) unload(ctx context.Context, refs []string) {
	slices.Sort(refs)
	for _, ref := range slices.Compact(refs) {
		i, err := m.Engine.Image(ctx, ref)
		if Missing(err) {
			continue
		}
		var bs []Box
		if err == nil {
			bs, err = m.Engine.Boxes(ctx)
		}
		if err == nil {
			number := strings.HasPrefix(strings.TrimPrefix(i.ID, "sha256:"), strings.TrimPrefix(ref, "sha256:")) || strings.Contains(ref, "@")
			if number && !i.Loose() || slices.ContainsFunc(bs, func(b Box) bool { return b.ImageID == i.ID }) || m.asks(ref) {
				continue
			}
			err = m.Engine.DropImage(ctx, ref)
		}
		if err != nil {
			m.say("the image " + ref + " couldn't be removed: " + err.Error())
		}
	}
	m.Changed()
}

// asks reports whether a container from here is made from this image as soon as it can be.
func (m *Manager) asks(ref string) bool {
	r, t := split(ref)
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.apps {
		if x, y := split(a.Image); x == r && y == t {
			return true
		}
	}
	return false
}

// Above says which of the images were made from each one, directly or through steps in
// between. Docker removes none that others are made from.
func (e *Engine) Above(ctx context.Context, listed []Image) (map[string][]string, error) {
	var all []struct {
		ID     string `json:"Id"`
		Parent string `json:"ParentId"`
	}
	if err := e.do(ctx, "GET", "/images/json?all=1", nil, &all); err != nil {
		return nil, err
	}
	from := map[string]string{}
	for _, i := range all {
		from[i.ID] = i.Parent
	}
	out := map[string][]string{}
	for _, i := range listed {
		p := from[i.ID]
		for n := 0; p != "" && n < len(all); n++ {
			if !slices.Contains(out[p], i.ID) {
				out[p] = append(out[p], i.ID)
			}
			p = from[p]
		}
	}
	return out, nil
}
