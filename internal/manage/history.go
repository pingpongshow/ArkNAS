package manage

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/history"
	"arrayinspect/internal/rest"
)

// Graphs is where the history of values is kept: in a hidden folder of a pool, which isn't a
// share, and never on the boot stick or on the array, whose disks it would keep awake.
type Graphs struct {
	File    string
	Persist func() error
	Store   *history.Store

	mu      sync.Mutex
	set     GraphsSettings
	place   string    // the folder as it was found last
	why     string    // why there is none
	flushed time.Time // when it was written last
	sampled time.Time
	busy    sync.Mutex
	last    *sample
	drives  driveHist
}

// GraphsSettings say which pool keeps it. Empty is the pool of the share system, or the first one.
type GraphsSettings struct {
	Schema int    `toml:"schema" json:"-"`
	Pool   string `toml:"pool,omitempty" json:"pool"`
}

// GraphsView is for the settings page.
type GraphsView struct {
	GraphsSettings
	Pools  []string      `json:"pools"`  // those that can keep it
	Usual  string        `json:"usual"`  // the one taken when none is chosen
	Folder string        `json:"folder"` // where it is now
	State  history.State `json:"state"`
}

// Lines are some series over one time.
type Lines map[string]history.Line

const (
	sampleEvery = time.Minute
	flushEvery  = 15 * time.Minute
	historyDir  = ".arknas/history" // a share's name can't begin with a dot
)

func (k *Graphs) Load() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.set = GraphsSettings{Schema: 1}
	b, err := os.ReadFile(k.File)
	if os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if _, err := toml.Decode(string(b), &k.set); err != nil {
		k.set = GraphsSettings{Schema: 1}
		return fmt.Errorf("%s can't be read: %w", k.File, err)
	}
	return nil
}

// usual picks the pool for the history: the one that has the share system, else the first
// open one.
func usual(ps []api.Pool, shares *api.Shares) string {
	if shares != nil {
		for _, s := range shares.Shares {
			if p, ok := strings.CutPrefix(s.Place.Primary, "pool:"); ok && s.Name == "system" {
				return p
			}
		}
	}
	for _, p := range ps {
		if p.Known && p.State == "open" {
			return p.Name
		}
	}
	return ""
}

// HistoryPlace finds the folder, if its pool is open.
func (s *Server) HistoryPlace() (string, error) {
	k := s.Graphs
	k.mu.Lock()
	want := k.set.Pool
	k.mu.Unlock()
	if s.api == nil {
		return "", errors.New("the storage service doesn't answer")
	}
	var ps []api.Pool
	if err := s.api.Do("GET", "/pools", nil, &ps); err != nil {
		return "", errors.New("the storage service doesn't answer")
	}
	if want == "" {
		var sh api.Shares
		if s.api.Do("GET", "/shares", nil, &sh) != nil {
			return "", errors.New("the storage service doesn't answer")
		}
		want = usual(ps, &sh)
	}
	if want == "" {
		return "", errors.New("there is no pool for it. It's only kept until the server restarts")
	}
	i := slices.IndexFunc(ps, func(p api.Pool) bool { return p.Name == want })
	if i < 0 {
		return "", fmt.Errorf("the pool %s isn't there", want)
	}
	if ps[i].State != "open" || ps[i].Mounted == "" {
		return "", fmt.Errorf("the pool %s isn't open", want)
	}
	return filepath.Join(ps[i].Mounted, historyDir), nil
}

// asleep says whether a drive of the pool with dir sleeps, so that writing would wake it.
func (s *Server) historyAsleep(dir string) bool {
	var ps []api.Pool
	var ds []api.Drive
	if s.api.Do("GET", "/pools", nil, &ps) != nil || s.api.Do("GET", "/drives", nil, &ds) != nil {
		return false
	}
	for _, p := range ps {
		if p.Mounted == "" || !strings.HasPrefix(dir, p.Mounted+"/") {
			continue
		}
		for _, x := range p.Drives {
			if slices.ContainsFunc(ds, func(d api.Drive) bool { return d.ID == x.ID && d.Power == "asleep" }) {
				return true
			}
		}
	}
	return false
}

// sample is what was counted last, for working out how much each second.
type sample struct {
	at      time.Time
	cpu     Busy
	energy  []Energy
	nets    map[string][2]uint64
	devices map[string][2]uint64
}

var seriesName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,60}$`)

// historyTick measures once a minute and writes every 15 minutes. It doesn't wait.
func (s *Server) historyTick(now time.Time) {
	k := s.Graphs
	if k == nil || k.Store == nil || !k.busy.TryLock() {
		return
	}
	k.mu.Lock()
	due, write := now.Sub(k.sampled) >= sampleEvery-5*time.Second, now.Sub(k.flushed) >= flushEvery
	if due {
		k.sampled = now
	}
	k.mu.Unlock()
	if !due && !write {
		k.busy.Unlock()
		return
	}
	go func() {
		defer k.busy.Unlock()
		if due {
			k.Store.Record(now, s.measure(now))
			s.drivesTick(now)
		}
		if write {
			s.historyFlush(now, false)
		}
	}()
}

// historyFlush writes the history, unless that would wake a sleeping drive. Once a day it's
// written anyway, and at the end.
func (s *Server) historyFlush(now time.Time, end bool) {
	k := s.Graphs
	dir, err := s.HistoryPlace()
	k.mu.Lock()
	k.place, k.why = dir, ""
	if err != nil {
		k.why = err.Error()
	}
	long := now.Sub(k.flushed) > 24*time.Hour && !k.flushed.IsZero()
	k.mu.Unlock()
	if err != nil {
		return
	}
	if !end && !long && s.historyAsleep(dir) {
		return
	}
	if err := k.Store.Flush(); err != nil {
		log.Printf("the history can't be written: %v", err)
	}
	s.drivesFlush(dir)
	k.mu.Lock()
	k.flushed = now
	k.mu.Unlock()
}

// FlushHistory writes it at the end.
func (s *Server) FlushHistory() {
	if s.Graphs != nil && s.Graphs.Store != nil {
		s.historyFlush(time.Now(), true)
	}
}

// measure finds out what the history keeps. Counters become values each second.
func (s *Server) measure(now time.Time) map[string]float64 {
	out := map[string]float64{}
	put := func(k string, v float64) {
		if seriesName.MatchString(k) {
			out[k] = v
		}
	}
	k := s.Graphs
	k.mu.Lock()
	was := k.last
	k.mu.Unlock()
	x := &sample{at: now, nets: map[string][2]uint64{}, devices: map[string][2]uint64{}}
	secs := 0.0
	if was != nil {
		secs = now.Sub(was.at).Seconds()
	}
	if sys, err := s.Host.System(s.Version); err == nil {
		if len(sys.CPU.Load) > 0 {
			x.cpu = sys.CPU.Load[0]
			if was != nil && x.cpu.Total > was.cpu.Total {
				put("cpu.load", float64(x.cpu.Busy-was.cpu.Busy)/float64(x.cpu.Total-was.cpu.Total)*100)
			}
		}
		x.energy = sys.CPU.Energy
		if was != nil && secs > 0 && len(x.energy) > 0 && len(was.energy) == len(x.energy) {
			used := 0.0
			for i, e := range x.energy {
				a := was.energy[i].Used
				if e.Used < a {
					used += float64(e.Used + e.Most - a)
				} else {
					used += float64(e.Used - a)
				}
			}
			put("cpu.watts", used/1e6/secs)
		}
		m := sys.Memory
		put("mem.used", float64(m.Total-m.Available))
		if m.ZFS > 0 {
			put("zfs.arc", float64(m.ZFS))
		}
		for _, n := range sys.Nets {
			x.nets[n.Name] = [2]uint64{n.Received, n.Sent}
			if o, ok := was.netOf(n.Name); ok && secs > 0 && n.Received >= o[0] && n.Sent >= o[1] {
				put("net."+n.Name+".in", float64(n.Received-o[0])/secs)
				put("net."+n.Name+".out", float64(n.Sent-o[1])/secs)
			}
		}
		for i, c := range sys.Graphics {
			g := fmt.Sprintf("gpu.%d.", i)
			if c.Watts > 0 {
				put(g+"watts", float64(c.Watts))
			}
			if c.Percent != nil {
				put(g+"load", float64(*c.Percent))
			}
			if c.Celsius != nil {
				put(g+"temp", float64(*c.Celsius))
			}
		}
	}
	if s.Cooler != nil && s.Cooler.Sys != "" {
		temps, _ := s.Cooler.Sys.Look()
		hot := -1.0
		for _, t := range temps {
			if t.Kind == "processor" && t.Celsius != nil && *t.Celsius > hot {
				hot = *t.Celsius
			}
		}
		if hot >= 0 {
			put("cpu.temp", hot)
		}
	}
	if s.UPS != nil {
		if v := s.UPS.View(); v.State != nil {
			if v.State.Watts != nil {
				put("ups.watts", float64(*v.State.Watts))
			}
			if v.State.Load != nil {
				put("ups.load", float64(*v.State.Load))
			}
		}
	}
	var ps []api.Pool
	if s.api != nil && s.api.Do("GET", "/pools", nil, &ps) == nil {
		devs := map[string][2]uint64{}
		for _, t := range s.Host.Traffic() {
			devs[t.Device] = [2]uint64{t.Read, t.Written}
		}
		x.devices = devs
		for _, p := range ps {
			if !p.Known || p.State != "open" {
				continue
			}
			if p.Bytes > 0 {
				put("pool."+p.Name+".used", float64(p.Used))
			}
			if was == nil || secs <= 0 {
				continue
			}
			var r, w float64
			got := false
			for _, d := range p.Drives {
				n := filepath.Base(d.Device)
				a, ok1 := devs[n]
				b, ok2 := was.devices[n]
				if ok1 && ok2 && a[0] >= b[0] && a[1] >= b[1] {
					r += float64(a[0] - b[0])
					w += float64(a[1] - b[1])
					got = true
				}
			}
			if got {
				put("pool."+p.Name+".read", r/secs)
				put("pool."+p.Name+".write", w/secs)
			}
		}
	}
	k.mu.Lock()
	k.last = x
	k.mu.Unlock()
	return out
}

func (x *sample) netOf(name string) ([2]uint64, bool) {
	if x == nil {
		return [2]uint64{}, false
	}
	v, ok := x.nets[name]
	return v, ok
}

var spans = map[string]time.Duration{"1h": time.Hour, "1d": 24 * time.Hour, "1w": 7 * 24 * time.Hour, "1m": 31 * 24 * time.Hour, "1y": 365 * 24 * time.Hour}

func historyRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	read, change := Right{Group: "system"}, Right{Group: "system", Change: true, Admin: true}
	return []Route{
		r("GET", "/history", "How values went: ?keys=cpu.load,cpu.temp and ?span=1h, 1d, 1w, 1m or 1y. Without keys, the keys there are.", read, nil, Lines{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if s.Graphs == nil || s.Graphs.Store == nil {
				return Lines{}, nil
			}
			st := s.Graphs.Store
			keys := strings.Split(q.URL.Query().Get("keys"), ",")
			if q.URL.Query().Get("keys") == "" {
				keys = st.Keys()
			}
			span, ok := spans[q.URL.Query().Get("span")]
			if !ok {
				span = time.Hour
			}
			out := Lines{}
			for _, key := range keys[:min(len(keys), 40)] {
				if l, ok := st.Get(key, span, time.Now(), 720); ok {
					out[key] = l
				}
			}
			return out, nil
		}),
		r("GET", "/history/settings", "Where the history is kept.", read, nil, GraphsView{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return s.graphsView(), nil
		}),
		r("PUT", "/history/settings", "Chooses the pool for the history. What was kept on another one stays there.", change, GraphsSettings{}, GraphsView{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x GraphsSettings
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			v := s.graphsView()
			if x.Pool != "" && !slices.Contains(v.Pools, x.Pool) {
				return nil, rest.Invalid("the pool %s can't keep it: it has to be open", x.Pool)
			}
			k := s.Graphs
			x.Schema = 1
			var b bytes.Buffer
			if err := toml.NewEncoder(&b).Encode(x); err != nil {
				return nil, err
			}
			if err := os.WriteFile(k.File, b.Bytes(), 0o644); err != nil {
				return nil, err
			}
			if k.Persist != nil {
				if err := k.Persist(); err != nil {
					return nil, err
				}
			}
			k.mu.Lock()
			k.set, k.flushed = x, time.Time{}
			k.mu.Unlock()
			// The new place gets all that is in memory at the next write; the old files stay.
			k.Store.Moved()
			return s.graphsView(), nil
		}),
		r("DELETE", "/history", "Deletes the whole history, also its files.", change, nil, GraphsView{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if err := s.Graphs.Store.Forget(); err != nil {
				return nil, refuse(err)
			}
			return s.graphsView(), nil
		}),
	}
}

func (s *Server) graphsView() GraphsView {
	k := s.Graphs
	k.mu.Lock()
	v := GraphsView{GraphsSettings: k.set, Pools: []string{}}
	k.mu.Unlock()
	var ps []api.Pool
	var sh api.Shares
	if s.api != nil && s.api.Do("GET", "/pools", nil, &ps) == nil {
		for _, p := range ps {
			if p.Known && p.State == "open" && p.Mounted != "" {
				v.Pools = append(v.Pools, p.Name)
			}
		}
		if s.api.Do("GET", "/shares", nil, &sh) == nil {
			v.Usual = usual(ps, &sh)
		}
	}
	if dir, err := s.HistoryPlace(); err == nil {
		v.Folder = dir
	}
	v.State = k.Store.State()
	k.mu.Lock()
	if k.why != "" && v.State.Why == "" {
		v.State.Why = k.why
	}
	k.mu.Unlock()
	return v
}
