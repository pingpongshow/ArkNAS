package manage

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"arrayinspect/internal/api"
	"arrayinspect/internal/history"
	"arrayinspect/internal/share"
)

type countingHost struct {
	Host
	n uint64
}

func (h *countingHost) System(string) (System, error) {
	h.n++
	return System{CPU: CPU{Load: []Busy{{Busy: 30 * h.n, Total: 100 * h.n}}, Energy: []Energy{{Used: 60e6 * h.n, Most: 1 << 40}}},
		Memory: Memory{Total: 8 << 30, Available: 6 << 30, ZFS: 1 << 30},
		Nets:   []Net{{Name: "eth0", Received: 6000 * h.n, Sent: 600 * h.n}, {Name: "bad name!", Received: 1}}}, nil
}
func (h *countingHost) Traffic() []Traffic { return nil }

func TestMeasure(t *testing.T) {
	h := &countingHost{}
	s := &Server{Host: h, Graphs: &Graphs{File: filepath.Join(t.TempDir(), "history.toml"), Store: &history.Store{}}}
	now := time.Unix(1800000000, 0)
	if v := s.measure(now); v["mem.used"] != 2<<30 || v["zfs.arc"] != 1<<30 || len(v) != 2 {
		t.Error("first", v)
	}
	v := s.measure(now.Add(time.Minute))
	if math.Abs(v["cpu.load"]-30) > .01 || v["cpu.watts"] != 1 || v["net.eth0.in"] != 100 || v["net.eth0.out"] != 10 {
		t.Error(v)
	}
	if _, ok := v["net.bad name!.in"]; ok {
		t.Error("a name that can't be a key")
	}
}

func TestUsualPool(t *testing.T) {
	ps := []api.Pool{{Name: "cache", Known: true, State: "open"}, {Name: "fast", Known: true, State: "open"}}
	sh := &api.Shares{Shares: []share.Seen{{Share: share.Share{Name: "system", Place: share.Place{Primary: "pool:fast"}}}}}
	if p := usual(ps, sh); p != "fast" {
		t.Error(p)
	}
	if p := usual(ps, &api.Shares{}); p != "cache" {
		t.Error(p)
	}
	if p := usual(nil, nil); p != "" {
		t.Error(p)
	}
}
