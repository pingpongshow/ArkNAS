package array

import (
	"sync"
	"testing"
	"time"

	"arrayinspect/internal/health"
)

// Toy is the simulated computer, for tests of other packages.
type Toy struct {
	E *Engine
	w *world
}

func NewToy(t testing.TB) *Toy {
	w := vaults(t, 1)
	w.inline()
	w.spare("N1AB", testKB, "photos")
	return &Toy{w.e, w}
}

func (y *Toy) Advance(n int) bool    { return y.w.sim.Advance(n) }
func (y *Toy) Later(d time.Duration) { y.w.now = y.w.now.Add(d) }

// Watched gives the health monitor, after a look at every drive. The drive N1AB has bad sectors.
func (y *Toy) Watched(t testing.TB) *health.Monitor {
	y.w.ills = map[string]*health.Reading{y.w.find("N1AB"): {Judged: true, Temp: 41, Hours: 7000, Counts: health.Counts{Pending: 3, Cable: 2}}}
	m := y.w.Health()
	var all sync.WaitGroup
	m.Go = func(f func()) {
		all.Add(1)
		go func() { defer all.Done(); f() }()
	}
	must(t, m.Tick(health.Use{}))
	all.Wait()
	must(t, y.E.Watch())
	all.Wait()
	return m
}

func (y *Toy) Stored() string {
	return string(y.w.store.b[:]) + string(y.w.notes) + string(y.w.ledger) + string(y.w.file)
}
