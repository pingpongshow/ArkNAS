// Package history keeps how values such as the processor's temperature went over time: each
// minute for a day, each 5 minutes for a month, and each hour for a year.
//
// Every series is one file of fixed size, so it never grows. The values are kept in memory
// and written now and then; only the parts that changed are written then, a few bytes for
// each series. Until the folder is there, such as while its pool is closed, nothing is
// written, and the values come in later.
package history

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"sync"
	"time"
)

// Tier is one resolution.
type Tier struct {
	Step  int64 // seconds
	Slots int
}

// Tiers are those of every series.
var Tiers = [3]Tier{{60, 24 * 60}, {300, 31 * 24 * 12}, {3600, 366 * 24}}

const (
	magic  = "ARKH"
	header = 128
	most   = 400 // series; more are refused
)

type tier struct {
	Tier
	vals  []float32
	last  int64 // the newest slot number, or -1
	sum   float64
	count uint32
	dirty map[int]bool
}

type series struct {
	tiers  [3]*tier
	loaded bool  // merged with its file
	first  int64 // the first raw slot recorded since the start
}

func newSeries() *series {
	s := &series{first: -1}
	for i, t := range Tiers {
		v := make([]float32, t.Slots)
		for j := range v {
			v[j] = float32(math.NaN())
		}
		s.tiers[i] = &tier{Tier: t, vals: v, last: -1, dirty: map[int]bool{}}
	}
	return s
}

// add puts a value into the slot of its time, and clears slots that were skipped.
func (t *tier) add(at int64, v float64) {
	n := at / t.Step
	if t.last >= 0 && n < t.last {
		return // the clock went back
	}
	if n != t.last {
		from := max(t.last+1, n-int64(t.Slots)+1)
		if t.last < 0 {
			from = n
		}
		for k := from; k < n; k++ {
			i := int(k % int64(t.Slots))
			t.vals[i], t.dirty[i] = float32(math.NaN()), true
		}
		t.last, t.sum, t.count = n, 0, 0
	}
	t.sum += v
	t.count++
	i := int(n % int64(t.Slots))
	t.vals[i], t.dirty[i] = float32(t.sum/float64(t.count)), true
}

// at is the value of a slot number, NaN if it isn't known.
func (t *tier) at(n int64) float64 {
	if t.last < 0 || n > t.last || n <= t.last-int64(t.Slots) || n < 0 {
		return math.NaN()
	}
	return float64(t.vals[n%int64(t.Slots)])
}

// Store is all series.
type Store struct {
	// Dir is where the files are, or why it can't be used now.
	Dir func() (string, error)

	mu     sync.Mutex
	series map[string]*series
	why    string
	wrote  int64 // bytes written since the start
}

var key = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,99}$`)

// Record adds values that were measured at one time. NaN and infinite ones are left out.
func (s *Store) Record(now time.Time, values map[string]float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.series == nil {
		s.series = map[string]*series{}
	}
	at := now.Unix()
	for k, v := range values {
		if !key.MatchString(k) || math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		x := s.series[k]
		if x == nil {
			if len(s.series) >= most {
				continue
			}
			x = newSeries()
			s.series[k] = x
		}
		if x.first < 0 {
			x.first = at / Tiers[0].Step
		}
		for _, t := range x.tiers {
			t.add(at, v)
		}
	}
}

// Keys are the series there are.
func (s *Store) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := make([]string, 0, len(s.series))
	for k := range s.series {
		l = append(l, k)
	}
	slices.Sort(l)
	return l
}

// Line is part of a series. Values are nil where nothing is known.
type Line struct {
	From   time.Time  `json:"from"`
	Step   int64      `json:"step"` // seconds between two values
	Values []*float64 `json:"values"`
}

// Get gives a series over the time before now, with at most points values.
func (s *Store) Get(k string, span time.Duration, now time.Time, points int) (Line, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x := s.series[k]
	if x == nil {
		return Line{}, false
	}
	sec := int64(span / time.Second)
	t := x.tiers[len(x.tiers)-1]
	for _, c := range x.tiers {
		if c.Step*int64(c.Slots) >= sec {
			t = c
			break
		}
	}
	end := now.Unix() / t.Step
	begin := end - sec/t.Step + 1
	every := max(1, (end-begin+1+int64(points)-1)/int64(max(points, 1)))
	begin = end - ((end-begin+1+every-1)/every)*every + 1 // whole groups that end now
	l := Line{From: time.Unix(begin*t.Step, 0).UTC(), Step: t.Step * every, Values: []*float64{}}
	for g := begin; g <= end; g += every {
		sum, n := 0.0, 0
		for j := g; j < g+every; j++ {
			if v := t.at(j); !math.IsNaN(v) {
				sum += v
				n++
			}
		}
		if n == 0 {
			l.Values = append(l.Values, nil)
		} else {
			v := math.Round(sum/float64(n)*1000) / 1000
			l.Values = append(l.Values, &v)
		}
	}
	return l, true
}

// State says where the history is kept, and why not if it can't be.
type State struct {
	Dir     string `json:"dir,omitempty"`
	Why     string `json:"why,omitempty"`
	Series  int    `json:"series"`
	Written int64  `json:"written_bytes"` // since the start
}

// State is for the pages.
func (s *Store) State() State {
	dir, err := s.dir()
	s.mu.Lock()
	defer s.mu.Unlock()
	st := State{Dir: dir, Series: len(s.series), Written: s.wrote, Why: s.why}
	if err != nil {
		st.Why = err.Error()
	}
	return st
}

func (s *Store) dir() (string, error) {
	if s.Dir == nil {
		return "", errors.New("there is no place for it")
	}
	return s.Dir()
}

// Flush writes what changed. The first time it reads what the files had, and keeps it.
func (s *Store) Flush() error {
	dir, err := s.dir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var errs []error
	for k, x := range s.series {
		n, err := x.flush(filepath.Join(dir, k+".hist"))
		s.wrote += n
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", k, err))
		}
	}
	s.why = ""
	if err := errors.Join(errs...); err != nil {
		s.why = err.Error()
		return err
	}
	return nil
}

// Moved says that the folder changed: each series merges with what is there at the next write.
func (s *Store) Moved() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.series {
		x.loaded = false
	}
}

// Forget removes all series, also their files.
func (s *Store) Forget() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.series = map[string]*series{}
	dir, err := s.dir()
	if err != nil {
		return nil
	}
	l, _ := filepath.Glob(filepath.Join(dir, "*.hist"))
	for _, f := range l {
		if err := os.Remove(f); err != nil {
			return err
		}
	}
	return nil
}

// ---- files

func size() int64 {
	n := int64(header)
	for _, t := range Tiers {
		n += int64(t.Slots) * 4
	}
	return n
}

func (x *series) flush(file string) (int64, error) {
	if !x.loaded {
		old, err := read(file)
		if err == nil {
			x.merge(old)
		} else if !os.IsNotExist(err) {
			os.Remove(file) // of another layout, or broken: it begins anew
		}
		b := x.bytes()
		if err := os.WriteFile(file+".new", b, 0o644); err != nil {
			return 0, err
		}
		if err := os.Rename(file+".new", file); err != nil {
			return 0, err
		}
		x.loaded = true
		for _, t := range x.tiers {
			clear(t.dirty)
		}
		return int64(len(b)), nil
	}
	f, err := os.OpenFile(file, os.O_WRONLY, 0)
	if os.IsNotExist(err) { // somebody removed it
		x.loaded = false
		return x.flush(file)
	} else if err != nil {
		return 0, err
	}
	defer f.Close()
	var wrote int64
	at := int64(header)
	for _, t := range x.tiers {
		idx := make([]int, 0, len(t.dirty))
		for i := range t.dirty {
			idx = append(idx, i)
		}
		sort.Ints(idx)
		for len(idx) > 0 { // runs of slots next to each other
			j := 1
			for j < len(idx) && idx[j] == idx[j-1]+1 {
				j++
			}
			b := make([]byte, 4*j)
			for k := range j {
				binary.LittleEndian.PutUint32(b[4*k:], math.Float32bits(t.vals[idx[k]]))
			}
			if _, err := f.WriteAt(b, at+int64(idx[0])*4); err != nil {
				return wrote, err
			}
			wrote += int64(len(b))
			idx = idx[j:]
		}
		clear(t.dirty)
		at += int64(t.Slots) * 4
	}
	h := x.head()
	if _, err := f.WriteAt(h, 0); err != nil {
		return wrote, err
	}
	return wrote + int64(len(h)), nil
}

func (x *series) head() []byte {
	h := make([]byte, header)
	copy(h, magic)
	binary.LittleEndian.PutUint32(h[4:], 1)
	for i, t := range x.tiers {
		o := 8 + i*24
		binary.LittleEndian.PutUint64(h[o:], uint64(t.last))
		binary.LittleEndian.PutUint64(h[o+8:], math.Float64bits(t.sum))
		binary.LittleEndian.PutUint32(h[o+16:], t.count)
		binary.LittleEndian.PutUint32(h[o+20:], uint32(t.Slots))
	}
	return h
}

func (x *series) bytes() []byte {
	b := x.head()
	for _, t := range x.tiers {
		for _, v := range t.vals {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
		}
	}
	return b
}

func read(file string) (*series, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	if int64(len(b)) != size() || string(b[:4]) != magic || binary.LittleEndian.Uint32(b[4:]) != 1 {
		return nil, errors.New("it has another layout")
	}
	x := newSeries()
	at := header
	for i, t := range x.tiers {
		o := 8 + i*24
		if int(binary.LittleEndian.Uint32(b[o+20:])) != t.Slots {
			return nil, errors.New("it has another layout")
		}
		t.last = int64(binary.LittleEndian.Uint64(b[o:]))
		t.sum = math.Float64frombits(binary.LittleEndian.Uint64(b[o+8:]))
		t.count = binary.LittleEndian.Uint32(b[o+16:])
		for j := range t.vals {
			t.vals[j] = math.Float32frombits(binary.LittleEndian.Uint32(b[at+4*j:]))
		}
		at += 4 * t.Slots
	}
	return x, nil
}

// merge takes what a file had before what was measured since the start.
func (x *series) merge(old *series) {
	for i, t := range x.tiers {
		o := old.tiers[i]
		if o.last < 0 {
			continue
		}
		if t.last < 0 { // nothing new
			*t = *o
			t.dirty = map[int]bool{}
			continue
		}
		mine := int64(-1) // the first slot of this tier measured since the start
		if x.first >= 0 {
			mine = x.first * Tiers[0].Step / t.Step
		}
		for n := max(o.last-int64(t.Slots)+1, t.last-int64(t.Slots)+1, 0); n < mine && n <= o.last; n++ {
			t.vals[n%int64(t.Slots)] = o.vals[n%int64(o.Slots)]
		}
		if mine == o.last && t.last == o.last { // the same slot: both parts count
			n := float64(t.count) + float64(o.count)
			t.sum += o.sum
			t.count += o.count
			t.vals[mine%int64(t.Slots)] = float32(t.sum / max(n, 1))
		}
	}
}
