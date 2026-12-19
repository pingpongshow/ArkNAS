package manage

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/rest"
)

// The health history of each drive: one line a day while it's awake, and one after each of its
// own tests, in a text file of its own beside the other history. A year is about 25 KB.

// HealthPoint is what a drive said about itself at one time. -1 is unknown.
type HealthPoint struct {
	Time     time.Time `json:"time"`
	Celsius  int       `json:"celsius"`
	Hours    int       `json:"hours"`
	Replaced int64     `json:"replaced"` // reallocated sectors, or the grown defect list of SAS drives
	Pending  int64     `json:"pending"`
	Lost     int64     `json:"uncorrectable"` // also NVMe media errors
	Cable    int64     `json:"crc"`
	Wear     int       `json:"wear"`             // percent of its life used, SSDs
	Spare    int       `json:"spare"`            // NVMe: spare blocks left, percent
	Unsafe   int64     `json:"unsafe_shutdowns"` // NVMe
	Test     string    `json:"test,omitempty"`   // "extended passed", if a test ended then
}

// HealthView is a drive's history and what it says.
type HealthView struct {
	Points  []HealthPoint `json:"points"`
	Verdict string        `json:"verdict"` // "good", "watch" or "bad"
	Notes   []string      `json:"notes"`
	Why     string        `json:"why,omitempty"` // why older points can't be read
}

const healthHead = "time,celsius,hours,replaced,pending,uncorrectable,crc,wear,spare,unsafe_shutdowns,test"

type driveHist struct {
	mu      sync.Mutex
	polled  time.Time
	seen    map[string]string        // what was recorded last of each drive: its day and last test
	pending map[string][]HealthPoint // not written yet
	spare   map[string]int           // NVMe: the threshold the drive gives
	latest  map[string]HealthPoint   // the newest of each drive since the start
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func healthFile(dir, id string) string {
	return filepath.Join(filepath.Dir(dir), "drives", unsafeName.ReplaceAllString(id, "_")+".csv")
}

// drivesTick looks at the drives every 5 minutes. Their numbers were read by the storage
// service while they were awake; nothing here wakes one.
func (s *Server) drivesTick(now time.Time) {
	h := &s.Graphs.drives
	h.mu.Lock()
	if now.Sub(h.polled) < 5*time.Minute || s.api == nil {
		h.mu.Unlock()
		return
	}
	h.polled = now
	if h.seen == nil {
		h.seen, h.pending, h.spare, h.latest = map[string]string{}, map[string][]HealthPoint{}, map[string]int{}, map[string]HealthPoint{}
	}
	h.mu.Unlock()
	var ds []api.Drive
	if s.api.Do("GET", "/drives", nil, &ds) != nil {
		return
	}
	for _, d := range ds {
		if d.Read.IsZero() || d.Silent {
			continue
		}
		test := "" // the last test that ended, and when
		for _, t := range slices.Backward(d.Tests) {
			if !t.Ended.IsZero() {
				test = t.Kind + " " + t.Outcome + "@" + t.Ended.UTC().Format(time.RFC3339)
				break
			}
		}
		today := d.Read.Local().Format(time.DateOnly)
		h.mu.Lock()
		was, known := h.seen[d.ID]
		h.mu.Unlock()
		day, oldTest, _ := strings.Cut(was, "|")
		if known && day == today && test == oldTest {
			continue
		}
		mark := today + "|" + test
		p := HealthPoint{Time: d.Read.UTC().Truncate(time.Second), Celsius: d.Celsius, Hours: d.Hours, Replaced: int64(d.Replaced), Pending: int64(d.Pending), Lost: int64(d.Lost), Cable: int64(d.Cable), Wear: -1, Spare: -1, Unsafe: -1}
		if d.Celsius == 0 {
			p.Celsius = -1
		}
		if d.Wear != nil {
			p.Wear = *d.Wear
		}
		if known && test != "" && test != oldTest {
			p.Test, _, _ = strings.Cut(test, "@")
		}
		if d.Kind == "nvme" {
			var r struct {
				Values []struct {
					Name string `json:"name"`
					Raw  string `json:"raw"`
				} `json:"values"`
			}
			if s.api.Do("GET", "/drives/"+url.PathEscape(d.ID)+"/readings", nil, &r) == nil {
				for _, v := range r.Values {
					n, err := strconv.ParseInt(strings.TrimSpace(v.Raw), 10, 64)
					if err != nil {
						continue
					}
					switch v.Name {
					case "available spare":
						p.Spare = int(n)
					case "available spare threshold":
						h.mu.Lock()
						h.spare[d.ID] = int(n)
						h.mu.Unlock()
					case "unsafe shutdowns":
						p.Unsafe = n
					}
				}
			}
		}
		h.mu.Lock()
		h.seen[d.ID], h.latest[d.ID] = mark, p
		h.pending[d.ID] = append(h.pending[d.ID], p)
		if len(h.pending[d.ID]) > 400 {
			h.pending[d.ID] = h.pending[d.ID][1:]
		}
		h.mu.Unlock()
	}
}

// drivesFlush appends what wasn't written yet. It's called when the history is written.
func (s *Server) drivesFlush(dir string) {
	h := &s.Graphs.drives
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, l := range h.pending {
		if len(l) == 0 {
			continue
		}
		if err := appendHealth(healthFile(dir, id), l); err != nil {
			log.Printf("the health history of %s can't be written: %v", id, err)
			continue
		}
		delete(h.pending, id)
	}
}

func appendHealth(file string, l []HealthPoint) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	var b strings.Builder
	if fi, err := f.Stat(); err == nil && fi.Size() == 0 {
		b.WriteString(healthHead + "\n")
	}
	for _, p := range l {
		fmt.Fprintf(&b, "%s,%d,%d,%d,%d,%d,%d,%d,%d,%d,%s\n", p.Time.Format(time.RFC3339), p.Celsius, p.Hours, p.Replaced, p.Pending, p.Lost, p.Cable, p.Wear, p.Spare, p.Unsafe, p.Test)
	}
	_, err = f.WriteString(b.String())
	return errors.Join(err, f.Close())
}

func readHealth(file string) ([]HealthPoint, error) {
	f, err := os.Open(file)
	if os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []HealthPoint
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		c := strings.Split(sc.Text(), ",")
		if len(c) != 11 || c[0] == "time" {
			continue
		}
		t, err := time.Parse(time.RFC3339, c[0])
		if err != nil {
			continue
		}
		n := func(i int) int64 {
			v, err := strconv.ParseInt(c[i], 10, 64)
			if err != nil {
				return -1
			}
			return v
		}
		out = append(out, HealthPoint{Time: t, Celsius: int(n(1)), Hours: int(n(2)), Replaced: n(3), Pending: n(4), Lost: n(5), Cable: n(6), Wear: int(n(7)), Spare: int(n(8)), Unsafe: n(9), Test: c[10]})
	}
	return out, sc.Err()
}

// driveHealth gives a drive's whole history, with the verdict.
func (s *Server) driveHealth(id string) HealthView {
	v := HealthView{Points: []HealthPoint{}, Notes: []string{}}
	if dir, err := s.HistoryPlace(); err == nil {
		l, err := readHealth(healthFile(dir, id))
		if err != nil {
			v.Why = err.Error()
		}
		v.Points = append(v.Points, l...)
	} else {
		v.Why = err.Error()
	}
	h := &s.Graphs.drives
	h.mu.Lock()
	v.Points = append(v.Points, h.pending[id]...)
	least, known := h.spare[id]
	h.mu.Unlock()
	if !known {
		least = 10
	}
	v.Verdict, v.Notes = judgeHealth(v.Points, least)
	return v
}

// judgeHealth looks at how the numbers went. Backblaze found that drives with any reallocated,
// pending or uncorrectable sectors fail far more often, and more so when the numbers grow.
func judgeHealth(ps []HealthPoint, least int) (string, []string) {
	notes := []string{}
	if len(ps) == 0 {
		return "", notes
	}
	level := 0
	say := func(l int, f string, a ...any) { level = max(level, l); notes = append(notes, fmt.Sprintf(f, a...)) }
	first, last := ps[0], ps[len(ps)-1]
	since := first.Time.Local().Format(time.DateOnly)
	grew := func(a, b int64) bool { return a >= 0 && b > a }
	if grew(first.Replaced, last.Replaced) {
		say(2, "Replaced sectors grew from %d to %d since %s", first.Replaced, last.Replaced, since)
	} else if last.Replaced > 0 {
		say(1, "%d sectors were replaced, the same number since %s", last.Replaced, since)
	}
	if last.Pending > 0 {
		say(2, "%d sectors can't be read now", last.Pending)
	}
	if grew(first.Lost, last.Lost) {
		say(2, "Uncorrectable errors grew from %d to %d since %s", first.Lost, last.Lost, since)
	} else if last.Lost > 0 {
		say(1, "%d uncorrectable errors, the same number since %s", last.Lost, since)
	}
	if grew(first.Cable, last.Cable) {
		say(1, "Transfer errors grew from %d to %d: usually the cable", first.Cable, last.Cable)
	}
	switch {
	case last.Wear >= 100:
		say(2, "%d%% of its planned writes are used up", last.Wear)
	case last.Wear >= 90:
		say(1, "%d%% of its planned writes are used up", last.Wear)
	}
	if last.Spare >= 0 && last.Spare <= max(least, 10) {
		say(2, "Only %d%% of its spare blocks are left", last.Spare)
	} else if last.Spare >= 0 && last.Spare < 50 {
		say(1, "%d%% of its spare blocks are left", last.Spare)
	}
	if t := trend(ps, last.Time); t >= 5 {
		say(1, "It runs %.0f °C warmer this week than the month before", t)
	}
	if strings.HasSuffix(last.Test, "failed") {
		say(2, "Its last test failed")
	}
	if last.Hours > 6*365*24 {
		say(0, "It has run for %d years. Drives of that age fail more often", last.Hours/(365*24))
	}
	return []string{"good", "watch", "bad"}[level], notes
}

// trend is how much warmer the last week was than the 30 days before.
func trend(ps []HealthPoint, now time.Time) float64 {
	var a, b []float64
	for _, p := range ps {
		if p.Celsius <= 0 {
			continue
		}
		switch age := now.Sub(p.Time); {
		case age <= 7*24*time.Hour:
			a = append(a, float64(p.Celsius))
		case age <= 37*24*time.Hour:
			b = append(b, float64(p.Celsius))
		}
	}
	if len(a) < 2 || len(b) < 5 {
		return 0
	}
	avg := func(l []float64) float64 {
		n := 0.0
		for _, x := range l {
			n += x
		}
		return n / float64(len(l))
	}
	return avg(a) - avg(b)
}

// healthFacts warns about wear and spare blocks, which the drives' own alerts leave out.
func (s *Server) healthFacts(add func(key string, l notify.Level, title, text, do, page string)) {
	if s.Graphs == nil {
		return
	}
	h := &s.Graphs.drives
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, last := range h.latest {
		if last.Wear >= 90 {
			add("drive:wear "+id, notify.Warning, fmt.Sprintf("The SSD %s is %d%% worn", id, last.Wear), "", "Plan to replace it. Look at its health history on the page Main", "/main")
		}
		if last.Spare >= 0 && last.Spare <= max(h.spare[id], 10) {
			add("drive:spare "+id, notify.Warning, fmt.Sprintf("The SSD %s has few spare blocks left", id), "", "Replace it soon. Look at its health history on the page Main", "/main")
		}
	}
}

func driveHistRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	return []Route{
		r("GET", "/drives/{id}/history", "How a drive's health went: a reading a day while it was awake, and one after each of its tests, with a verdict.", Right{Group: "storage"}, nil, HealthView{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if s.Graphs == nil {
				return HealthView{Points: []HealthPoint{}, Notes: []string{}}, nil
			}
			return s.driveHealth(q.PathValue("id")), nil
		}),
	}
}
