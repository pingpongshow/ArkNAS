package manage

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/extra"
	"arrayinspect/internal/graphics"
	"arrayinspect/internal/programs"
	"arrayinspect/internal/rest"
)

// MoreCards asks another driver about its cards too.
func MoreCards(f func() []graphics.Card) { cards.More = f }

// cards counts how busy graphics units are. Their names don't change, and are looked up once.
var cards = &graphics.Reader{Sys: "/sys", Name: func() func(string) string {
	known := map[string]string{}
	return func(address string) string {
		n, ok := known[address]
		if !ok {
			b, _ := exec.Command("lspci", "-s", address, "-mm").Output()
			if f := strings.Split(string(b), `"`); len(f) > 5 {
				n = strings.TrimSpace(strings.TrimSuffix(f[3], " Corporation") + " " + f[5])
			}
			known[address] = n
		}
		return n
	}
}()}

// CardSample is how busy a graphics card was at a time.
type CardSample struct {
	Time    time.Time `json:"time"`
	Percent float64   `json:"percent"`
	Celsius *int      `json:"celsius,omitempty"`
	Used    int64     `json:"memory_used,omitempty"`
	Watts   int       `json:"watts,omitempty"`
}

// CardSeen is a card with everything around it.
type CardSeen struct {
	graphics.Card
	Held  bool              `json:"held,omitempty"` // it's kept for machines, so the server sees nothing of it
	By    string            `json:"by,omitempty"`   // the machine that has it
	Users []programs.Holder `json:"users"`          // only for administrators
	Past  []CardSample      `json:"past"`           // of the last hour, newest last
	Cap   int               `json:"cap_watts,omitempty"`
	CapAt int               `json:"cap_mhz,omitempty"`
	Wrong string            `json:"wrong,omitempty"` // why the limit isn't in use
}

// CardLimit is the most power that a card may draw.
type CardLimit struct {
	Watts *int `json:"watts,omitempty"` // 0 is as the maker set it. Without it, it stays as it is
	MHz   *int `json:"mhz,omitempty"`   // the highest clock, the same way
}

// Cards remembers the last hour, and looks after the limits.
type Cards struct {
	Smi  *extra.Smi
	File string

	mu    sync.Mutex
	past  map[string][]CardSample
	at    time.Time
	busy  bool
	wrong map[string]string
}

func (c *Cards) limits() map[string]int {
	out := map[string]int{}
	if b, err := os.ReadFile(c.File); err == nil {
		json.Unmarshal(b, &out)
	}
	return out
}

// cardLoad is how busy a card was between two looks.
func cardLoad(a, b graphics.Card) float64 {
	if b.Percent != nil {
		return float64(*b.Percent)
	}
	most := 0.
	for _, p := range b.Parts {
		if i := slices.IndexFunc(a.Parts, func(x graphics.Part) bool { return x.Name == p.Name }); i >= 0 && p.Total > a.Parts[i].Total && p.Busy >= a.Parts[i].Busy {
			most = max(most, float64(p.Busy-a.Parts[i].Busy)/float64(p.Total-a.Parts[i].Total)*100)
		}
	}
	return float64(int(min(most, 100)*10+.5)) / 10
}

// keep adds what was seen. Only an hour stays.
func (c *Cards) keep(now time.Time, a, b []graphics.Card) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.past == nil {
		c.past = map[string][]CardSample{}
	}
	for _, x := range b {
		old := graphics.Card{}
		if i := slices.IndexFunc(a, func(o graphics.Card) bool { return o.Address == x.Address }); i >= 0 {
			old = a[i]
		}
		l := append(c.past[x.Address], CardSample{now.UTC().Truncate(time.Second), cardLoad(old, x), x.Celsius, x.Used, x.Watts})
		i := 0
		for i < len(l) && now.Sub(l[i].Time) > time.Hour {
			i++
		}
		c.past[x.Address] = append([]CardSample(nil), l[i:]...)
	}
}

// tick looks once a minute, and sets limits that a card doesn't have yet.
func (c *Cards) tick(ctx context.Context) {
	c.mu.Lock()
	if c.busy || time.Since(c.at) < 55*time.Second {
		c.mu.Unlock()
		return
	}
	c.busy, c.at = true, time.Now()
	c.mu.Unlock()
	go func() {
		defer func() { c.mu.Lock(); c.busy = false; c.mu.Unlock() }()
		a := cards.Look()
		if len(a) == 0 && c.Smi == nil {
			return
		}
		// Some only count, so there have to be two looks. Nvidia's program needs a moment too.
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
		b := cards.Look()
		c.keep(time.Now(), a, b)
		c.hold(ctx, b)
	}()
}

// clocked comes after a card's address for the limit of its clock.
const clocked = " clock"

// power sets the limit with the maker's program or with the kernel's files.
func (c *Cards) power(ctx context.Context, x graphics.Card, watts int) error {
	if x.Driver != "nvidia" {
		return graphics.Power("/sys", x.Address, watts)
	}
	if c.Smi == nil {
		return fmt.Errorf("the driver isn't loaded")
	}
	return c.Smi.Limit(ctx, x.Address, watts)
}

func (c *Cards) hold(ctx context.Context, now []graphics.Card) {
	want := c.limits()
	for _, x := range now {
		w, mhz := want[x.Address], want[x.Address+clocked]
		power, clock := w != 0 && x.Limit != 0 && x.Limit != w, mhz != 0 && x.Built != 0 && x.Fastest != mhz
		if !power && !clock {
			continue
		}
		var err error
		if power {
			err = c.power(ctx, x, w)
		}
		if clock {
			err = errors.Join(err, graphics.Clock("/sys", x.Address, mhz))
		}
		c.mu.Lock()
		if c.wrong == nil {
			c.wrong = map[string]string{}
		}
		if err != nil && c.wrong[x.Address] == "" {
			log.Printf("the limit for the graphics card %s: %v", x.Address, err)
		}
		c.wrong[x.Address] = ""
		if err != nil {
			c.wrong[x.Address] = err.Error()
		}
		c.mu.Unlock()
	}
}

var minor = regexp.MustCompile(`Device Minor:\s*(\d+)`)

// cardOf finds the card that a device of the kernel belongs to. root is "" or a test's folder.
func cardOf(root, path string) string {
	n := filepath.Base(path)
	if strings.HasPrefix(path, "/dev/dri/") {
		if at, err := filepath.EvalSymlinks(root + "/sys/class/drm/" + n + "/device"); err == nil {
			return filepath.Base(at)
		}
		return ""
	}
	fs, _ := filepath.Glob(root + "/proc/driver/nvidia/gpus/*/information")
	for _, f := range fs {
		b, _ := os.ReadFile(f)
		if m := minor.FindSubmatch(b); m != nil && n == "nvidia"+string(m[1]) {
			return filepath.Base(filepath.Dir(f))
		}
	}
	return ""
}

func (s *Server) graphics(who access.Who) ([]CardSeen, error) {
	out := []CardSeen{}
	for _, c := range cards.Look() {
		out = append(out, CardSeen{Card: c, Users: []programs.Holder{}, Past: []CardSample{}})
	}
	if c := s.Cards; c != nil {
		want := c.limits()
		c.mu.Lock()
		for i := range out {
			out[i].Past = append(out[i].Past, c.past[out[i].Address]...)
			out[i].Cap, out[i].CapAt, out[i].Wrong = want[out[i].Address], want[out[i].Address+clocked], c.wrong[out[i].Address]
		}
		c.mu.Unlock()
	}
	if who.Role != "admin" {
		return out, nil
	}
	if s.Programs != nil && len(out) > 0 {
		for _, h := range s.Programs.Holders("/dev/dri/", "/dev/nvidia") {
			at := cardOf("", h.Path)
			for i := range out {
				if out[i].Address == at && !slices.ContainsFunc(out[i].Users, func(o programs.Holder) bool { return o.Of == h.Of && o.Owner == h.Owner }) {
					out[i].Users = append(out[i].Users, h)
				}
			}
		}
	}
	ds, _, err := s.gear()
	if err != nil {
		return out, nil // the storage service doesn't answer. What is known is shown anyway
	}
	for _, d := range ds {
		if d.Sort != "graphics" || !strings.Contains(d.Class, "VGA") && !strings.Contains(d.Class, "3D") && !strings.Contains(d.Class, "Display") {
			continue
		}
		i := slices.IndexFunc(out, func(c CardSeen) bool { return c.Address == d.ID })
		if i < 0 {
			i = len(out)
			out = append(out, CardSeen{Card: graphics.Card{Address: d.ID, Name: d.Name, Driver: d.Runs, Parts: []graphics.Part{}}, Users: []programs.Holder{}, Past: []CardSample{}})
		}
		out[i].Held, out[i].By = d.Held, d.By
		if d.Link != nil && out[i].MostWide == 0 {
			gen := func(gt float64) int { return slices.Index([]float64{0, 2.5, 5, 8, 16, 32, 64}, gt) }
			out[i].Gen, out[i].Width, out[i].MostGen, out[i].MostWide = max(gen(d.Link.Speed), 0), d.Link.Width, max(gen(d.Link.Most), 0), d.Link.MostWidth
		}
	}
	return out, nil
}

func (s *Server) limitCard(ctx context.Context, address string, l CardLimit) error {
	if s.Cards == nil {
		return fmt.Errorf("no card here can do that")
	}
	all := cards.Look()
	i := slices.IndexFunc(all, func(c graphics.Card) bool { return c.Address == address })
	if i < 0 || l.Watts != nil && all[i].Most == 0 {
		return rest.Fail(http.StatusNotFound, "unknown", "this card doesn't let anybody choose how much power it draws")
	}
	c, want := all[i], s.Cards.limits()
	if l.MHz != nil && c.Built == 0 {
		return rest.Fail(http.StatusNotFound, "unknown", "this card doesn't let anybody choose its clock")
	}
	note := func(key string, n int) {
		if delete(want, key); n != 0 {
			want[key] = n
		}
	}
	if l.Watts != nil {
		w := *l.Watts
		if w != 0 && (w < c.Least || w > c.Most) {
			return rest.Invalid("this card can be limited to between %d and %d W", c.Least, c.Most)
		}
		if set := cmp.Or(w, c.Usual); set > 0 {
			if err := s.Cards.power(ctx, c, set); err != nil {
				return err
			}
		}
		note(address, w)
	}
	if l.MHz != nil {
		n := *l.MHz
		if n != 0 && (n < c.Slowest || n > c.Built) {
			return rest.Invalid("the clock can be limited to between %d and %d MHz", c.Slowest, c.Built)
		}
		if err := graphics.Clock("/sys", address, cmp.Or(n, c.Built)); err != nil {
			return err
		}
		note(address+clocked, n)
	}
	b, _ := json.Marshal(want)
	if err := put(s.Cards.File, string(b)+"\n", 0o600); err != nil {
		return err
	}
	s.Cards.mu.Lock()
	delete(s.Cards.wrong, address)
	s.Cards.mu.Unlock()
	return s.Persist()
}

func graphicRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	return []Route{
		r("GET", "/system/graphics", "The graphics cards: what each is doing, the last hour, and which containers and machines use it.", Right{Group: "system"}, nil, []CardSeen{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, w access.Who) (any, error) {
			return s.graphics(w)
		}),
		r("PUT", "/system/graphics/{address}", "Sets the most power that a card of Nvidia or AMD may draw, or the highest clock of one from Intel, also after each start. 0 is as the maker set it.", commander, CardLimit{}, []CardSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, w access.Who) (any, error) {
			var x CardLimit
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.limitCard(q.Context(), q.PathValue("address"), x); err != nil {
				return nil, refuse(err)
			}
			return s.graphics(w)
		}),
	}
}
