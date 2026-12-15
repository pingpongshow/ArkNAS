package manage

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/extra"
)

// Unit is a graphics unit of Intel or AMD. Their drivers are in the system, and the package has
// the programs that tell more about them.
type Unit struct {
	CardSeen
	Node    string         `json:"node,omitempty"` // what containers get, such as "/dev/dri/renderD128"
	Formats []extra.Format `json:"formats"`        // videos that it can work with
	Library string         `json:"library,omitempty"`
	Why     string         `json:"why,omitempty"` // there are none
	Compute bool           `json:"compute"`       // it's there for computing (ROCm) too
}

// videos keeps what each unit said, because asking takes a moment and it stays the same.
var videos struct {
	sync.Mutex
	at map[string]Unit
}

func (s *Server) units(ctx context.Context, who access.Who, m *extra.Manager, maker string, drivers ...string) ([]Unit, error) {
	all, err := s.graphics(who)
	if err != nil {
		return nil, err
	}
	_, e := os.Stat("/dev/kfd")
	out := []Unit{}
	for _, c := range all {
		if !slices.Contains(drivers, c.Driver) && !strings.EqualFold(readLine("/sys/bus/pci/devices/"+filepath.Base(c.Address)+"/vendor"), "0x"+maker) {
			continue
		}
		u := Unit{CardSeen: c, Formats: []extra.Format{}, Compute: e == nil && c.Driver == "amdgpu"}
		ns, _ := filepath.Glob("/sys/bus/pci/devices/" + filepath.Base(c.Address) + "/drm/renderD*")
		if len(ns) > 0 {
			u.Node = "/dev/dri/" + filepath.Base(ns[0])
		}
		if p := m.View().Package; m.Loaded() && p != nil && u.Node != "" {
			key := u.Node + " " + c.Address + " " + p.Version
			videos.Lock()
			v, known := videos.at[key]
			if !known {
				v.Formats, v.Library, err = extra.Formats(ctx, extra.At(m.Run, m.Name), u.Node)
				if err != nil {
					v.Why, v.Formats = err.Error(), []extra.Format{}
				}
				if ctx.Err() == nil {
					if videos.at == nil {
						videos.at = map[string]Unit{}
					}
					videos.at[key] = v
					if err != nil { // it's asked again later
						time.AfterFunc(time.Minute, func() { videos.Lock(); delete(videos.at, key); videos.Unlock() })
					}
				}
			}
			videos.Unlock()
			u.Formats, u.Library, u.Why = v.Formats, v.Library, v.Why
		}
		out = append(out, u)
	}
	return out, nil
}

func readLine(p string) string { b, _ := os.ReadFile(p); return strings.TrimSpace(string(b)) }
