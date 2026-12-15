package manage

import (
	"cmp"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/files"
	"arrayinspect/internal/task"
	"arrayinspect/internal/users"
)

// Going is what would be cut off if the server stopped now, besides what the array and the
// pools themselves are doing. None of it needs a disk to be asked.
type Going struct {
	Open     []Opened `json:"open"`     // who has files open over the network
	Jobs     []string `json:"jobs"`     // kinds of work that can be begun again, such as "docker backup"
	Scripts  []string `json:"scripts"`  // the scripts that run
	Machines []string `json:"machines"` // the virtual machines that run
	Mover    bool     `json:"mover"`
}

// Opened is somebody on another computer.
type Opened struct {
	Who   string `json:"who"`
	From  string `json:"from,omitempty"`
	Count int    `json:"count"`
	// Files are some of the names. Only administrators see them.
	Files []string `json:"files,omitempty"`
}

// shown is how many files of one person are named.
const shown = 5

// going has some seconds. What doesn't answer in this time is left out, because nobody
// should have to wait for it before switching a server off.
func (s *Server) going(_ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	ctx, stop := context.WithTimeout(q.Context(), 4*time.Second)
	defer stop()
	g := Going{Open: []Opened{}, Jobs: []string{}, Scripts: []string{}, Machines: []string{}}
	var mu sync.Mutex
	do := func(f func() func()) chan struct{} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			put := f()
			mu.Lock()
			defer mu.Unlock()
			if put != nil && ctx.Err() == nil {
				put()
			}
		}()
		return done
	}
	all := []chan struct{}{
		do(func() func() { o := s.Host.Opened(ctx); return func() { g.Open = append(g.Open, o...) } }),
		do(func() func() {
			v, err := s.VMs.Look()
			if err != nil {
				return nil
			}
			return func() {
				for _, m := range v.Machines {
					if m.State != "stopped" && m.State != "waiting" && m.State != "saved" {
						g.Machines = append(g.Machines, m.Name)
					}
				}
			}
		}),
		do(func() func() {
			var m api.Mover
			if s.api.Do("GET", "/mover", nil, &m) != nil {
				return nil
			}
			return func() { g.Mover = m.Now != nil }
		}),
		do(func() func() {
			return func() {
				for _, t := range s.Tasks.List() {
					if t.State == task.Running && !slices.Contains(g.Jobs, t.Kind) {
						g.Jobs = append(g.Jobs, t.Kind)
					}
				}
				if s.Files != nil && slices.ContainsFunc(s.Files.Jobs(), func(j files.Job) bool { return j.State == "running" }) {
					g.Jobs = append(g.Jobs, "files")
				}
				for _, x := range s.Scripts.List() {
					if x.Running {
						g.Scripts = append(g.Scripts, x.Name)
					}
				}
			}
		}),
	}
	for _, c := range all {
		select {
		case <-c:
		case <-ctx.Done():
		}
	}
	mu.Lock()
	defer mu.Unlock()
	names := who.Local || who.Role == users.Admin && who.Token == ""
	for i := range g.Open {
		if !names {
			g.Open[i].Files = nil
		}
	}
	slices.SortFunc(g.Open, func(a, b Opened) int { return cmp.Or(cmp.Compare(b.Count, a.Count), strings.Compare(a.Who, b.Who)) })
	return g, nil
}

// smbOpen says who has files open, and some of their names.
func smbOpen(b []byte) []Opened {
	out := smbCounts(b)
	for i := range out {
		out[i].Files = out[i].Files[:min(shown, len(out[i].Files))]
	}
	return out
}

// smbCounts understands what "smbstatus --json" says. A folder that a window shows is open
// too, but nobody loses anything by closing it.
func smbCounts(b []byte) []Opened {
	var x struct {
		Sessions map[string]struct {
			Server struct {
				PID string `json:"pid"`
			} `json:"server_id"`
			Name  string `json:"username"`
			From  string `json:"remote_machine"`
			Where string `json:"hostname"`
		} `json:"sessions"`
		Files map[string]struct {
			Path  string `json:"service_path"`
			File  string `json:"filename"`
			Opens map[string]struct {
				Server struct {
					PID string `json:"pid"`
				} `json:"server_id"`
				Mask struct {
					Hex string `json:"hex"`
				} `json:"access_mask"`
			} `json:"opens"`
		} `json:"open_files"`
	}
	if json.Unmarshal(b, &x) != nil {
		return nil
	}
	by := map[string]*Opened{}
	var order []string
	for _, s := range x.Sessions {
		if by[s.Server.PID] == nil {
			by[s.Server.PID] = &Opened{Who: s.Name, From: cmp.Or(s.From, s.Where)}
			order = append(order, s.Server.PID)
		}
	}
	for _, f := range x.Files {
		if f.File == "" || f.File == "." {
			continue
		}
		seen := map[string]bool{}
		for _, o := range f.Opens {
			p := by[o.Server.PID]
			if p == nil || seen[o.Server.PID] || o.Mask.Hex != "" && !data(o.Mask.Hex) {
				continue
			}
			seen[o.Server.PID] = true
			p.Count++
			p.Files = append(p.Files, filepath.Join(filepath.Base(f.Path), f.File))
		}
	}
	slices.Sort(order)
	var out []Opened
	for _, k := range order {
		if o := *by[k]; o.Count > 0 {
			slices.Sort(o.Files)
			out = append(out, o)
		}
	}
	return out
}

// data reports whether a Windows access mask reads or writes what is in a file. Others only
// look at its name and dates.
func data(hex string) bool {
	var n uint64
	for _, c := range strings.TrimPrefix(strings.ToLower(hex), "0x") {
		switch {
		case c >= '0' && c <= '9':
			n = n<<4 | uint64(c-'0')
		case c >= 'a' && c <= 'f':
			n = n<<4 | uint64(c-'a'+10)
		default:
			return true
		}
	}
	return n&(0x1|0x2|0x4|0x10000000|0x40000000|0x80000000) != 0
}

// nfsOpen reads what the kernel knows about computers that use NFS. The old version 3 has
// nothing like an open file.
func nfsOpen(dir string) (out []Opened) {
	cs, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, c := range cs {
		st, err := os.ReadFile(filepath.Join(c, "states"))
		if err != nil {
			continue
		}
		o := Opened{Who: "NFS"}
		for l := range strings.Lines(string(st)) {
			if !strings.Contains(l, "type: open") {
				continue
			}
			o.Count++
			if _, n, ok := strings.Cut(l, `filename: "`); ok && len(o.Files) < shown {
				n, _, _ = strings.Cut(n, `"`)
				o.Files = append(o.Files, strings.TrimPrefix(n, "/"))
			}
		}
		info, _ := os.ReadFile(filepath.Join(c, "info"))
		for l := range strings.Lines(string(info)) {
			if a, ok := strings.CutPrefix(l, "address: "); ok {
				a = strings.Trim(strings.TrimSpace(a), `"`)
				if h, _, err := net.SplitHostPort(a); err == nil {
					a = h
				}
				o.From = a
			}
		}
		if o.Count > 0 {
			out = append(out, o)
		}
	}
	return out
}
