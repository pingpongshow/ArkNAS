package docker

import (
	"context"
	"net/url"
	"strings"
)

// CardUse is a running container that has graphics cards of Nvidia.
type CardUse struct {
	Name string
	Want []string // "all", numbers and long names
}

// CardUses lists them.
func (m *Manager) CardUses(ctx context.Context) (out []CardUse, err error) {
	bs, err := m.Engine.Boxes(ctx)
	if err != nil {
		return nil, err
	}
	for _, b := range bs {
		if b.State != "running" && b.State != "paused" {
			continue
		}
		var x struct {
			Config     struct{ Env []string }
			HostConfig struct {
				Runtime        string
				DeviceRequests []DeviceRequest
			}
		}
		if err := m.Engine.do(ctx, "GET", "/containers/"+url.PathEscape(b.ID)+"/json", nil, &x); err != nil {
			continue // it has just ended
		}
		if w := wants(x.Config.Env, x.HostConfig.Runtime, x.HostConfig.DeviceRequests); len(w) > 0 {
			out = append(out, CardUse{b.Name(), w})
		}
	}
	return out, nil
}

func wants(env []string, runtime string, rs []DeviceRequest) (out []string) {
	for _, r := range rs {
		gpu := r.Driver == "nvidia"
		for _, l := range r.Capabilities {
			for _, c := range l {
				gpu = gpu || c == "gpu"
			}
		}
		if gpu && len(r.DeviceIDs) == 0 {
			out = append(out, "all")
		} else if gpu {
			out = append(out, r.DeviceIDs...)
		}
	}
	if runtime != "nvidia" || len(out) > 0 {
		return out
	}
	v := "all"
	for _, e := range env {
		if x, ok := strings.CutPrefix(e, "NVIDIA_VISIBLE_DEVICES="); ok {
			v = x
		}
	}
	if v == "void" || v == "none" || v == "" {
		return nil
	}
	return strings.Split(v, ",")
}
