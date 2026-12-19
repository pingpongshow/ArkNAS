package history

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func values(l Line) []float64 {
	out := []float64{}
	for _, v := range l.Values {
		if v == nil {
			out = append(out, math.NaN())
		} else {
			out = append(out, *v)
		}
	}
	return out
}

func TestTiers(t *testing.T) {
	s := &Store{}
	start := time.Unix(1800000000, 0).Truncate(time.Hour)
	for i := range 3 * 24 * 60 { // three days, each minute
		s.Record(start.Add(time.Duration(i)*time.Minute), map[string]float64{"cpu.load": float64(i % 60), "bad key!": 1, "nan": math.NaN()})
	}
	if k := s.Keys(); len(k) != 1 || k[0] != "cpu.load" {
		t.Fatal(k)
	}
	now := start.Add(3*24*time.Hour - time.Minute)
	l, _ := s.Get("cpu.load", time.Hour, now, 1000)
	if l.Step != 60 || len(l.Values) != 60 || *l.Values[59] != 59 || *l.Values[0] != 0 {
		t.Errorf("an hour: %d %v", l.Step, values(l)[:3])
	}
	l, _ = s.Get("cpu.load", 7*24*time.Hour, now, 10000)
	v := values(l)
	if l.Step != 300 || len(v) != 7*24*12 || !math.IsNaN(v[0]) || v[len(v)-1] != 57 || v[len(v)-12] != 2 {
		t.Errorf("a week: %d %d %v", l.Step, len(v), v[len(v)-12:])
	}
	l, _ = s.Get("cpu.load", 365*24*time.Hour, now, 500)
	if len(l.Values) > 500 || l.Step%3600 != 0 {
		t.Errorf("a year: %d values, step %d", len(l.Values), l.Step)
	}
	if v := values(l); v[len(v)-1] != 29.5 {
		t.Errorf("the hours are averages: %v", v[len(v)-1])
	}
	// A gap leaves nothing, not the old value.
	s.Record(now.Add(10*time.Minute), map[string]float64{"cpu.load": 100})
	l, _ = s.Get("cpu.load", 15*time.Minute, now.Add(10*time.Minute), 100)
	if v := values(l); !math.IsNaN(v[len(v)-2]) || v[len(v)-1] != 100 || v[len(v)-11] != 59 {
		t.Error("gap", v)
	}
}

func TestFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "history")
	closed := true
	place := func() (string, error) {
		if closed {
			return "", errors.New("the pool is closed")
		}
		return dir, nil
	}
	s := &Store{Dir: place}
	at := time.Unix(1800000000, 0).Truncate(time.Hour)
	for i := range 30 {
		s.Record(at.Add(time.Duration(i)*time.Minute), map[string]float64{"temp": 40})
	}
	if err := s.Flush(); err == nil || s.State().Why == "" {
		t.Error("written while the pool is closed")
	}
	closed = false
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, "temp.hist"))
	if err != nil || fi.Size() != size() {
		t.Fatal(err)
	}
	first := s.State().Written
	for i := 30; i < 45; i++ {
		s.Record(at.Add(time.Duration(i)*time.Minute), map[string]float64{"temp": 50})
	}
	s.Flush()
	if n := s.State().Written - first; n > 300 {
		t.Errorf("15 minutes wrote %d bytes", n)
	}
	// After a restart the old values are there, and the new ones after them.
	s2 := &Store{Dir: place}
	for i := 50; i < 55; i++ {
		s2.Record(at.Add(time.Duration(i)*time.Minute), map[string]float64{"temp": 60})
	}
	if err := s2.Flush(); err != nil {
		t.Fatal(err)
	}
	now := at.Add(54 * time.Minute)
	l, _ := s2.Get("temp", time.Hour, now, 100)
	v := values(l)
	if v[len(v)-55] != 40 || v[len(v)-11] != 50 || !math.IsNaN(v[len(v)-8]) || v[len(v)-1] != 60 {
		t.Errorf("%v", v)
	}
	l, _ = s2.Get("temp", 40*24*time.Hour, now, 1000) // one hour slot from both runs
	if v := values(l); math.Abs(v[len(v)-1]-(30*40+15*50+5*60)/50.0) > .01 {
		t.Errorf("the hour: %v", v[len(v)-1])
	}
	// A file of another layout begins anew.
	os.WriteFile(filepath.Join(dir, "odd.hist"), []byte("x"), 0o644)
	s2.Record(now, map[string]float64{"odd": 1})
	if err := s2.Flush(); err != nil {
		t.Error(err)
	}
	if err := s2.Forget(); err != nil || len(s2.Keys()) != 0 {
		t.Error(err)
	}
	if l, _ := filepath.Glob(filepath.Join(dir, "*.hist")); len(l) != 0 {
		t.Error(l)
	}
}

func BenchmarkRecord(b *testing.B) {
	s := &Store{}
	at := time.Unix(1800000000, 0)
	v := map[string]float64{}
	for _, k := range []string{"cpu.load", "cpu.temp", "cpu.watts", "mem.used", "zfs.arc", "net.eth0.in", "net.eth0.out", "pool.a.used", "pool.a.read", "pool.a.write", "pool.b.used", "pool.b.read", "pool.b.write", "gpu.watts", "ups.watts"} {
		v[k] = 1
	}
	for i := 0; b.Loop(); i++ {
		s.Record(at.Add(time.Duration(i)*time.Minute), v)
	}
}
