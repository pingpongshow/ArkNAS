package extra

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/graphics"
)

// Smi asks Nvidia's own program about the cards. That takes a moment, so it's done at most
// every few seconds, and never while somebody waits.
type Smi struct {
	Top  string // where the package is
	Used func() bool

	mu   sync.Mutex
	last []graphics.Card
	at   time.Time
	busy bool
	not  map[string]bool // what this version of the program doesn't know. Only ask touches it
}

// Cards are those of the last look.
func (s *Smi) Cards() []graphics.Card {
	if !s.Used() {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.busy && time.Since(s.at) > 3*time.Second {
		s.busy = true
		go func() {
			ctx, end := context.WithTimeout(context.Background(), 15*time.Second)
			defer end()
			l, err := s.ask(ctx)
			s.mu.Lock()
			defer s.mu.Unlock()
			s.busy, s.at = false, time.Now()
			if err != nil {
				s.last = nil
				return
			}
			s.last = l
		}()
	}
	return s.last
}

// asks are the program's words for what is shown. The first ones are known to every version.
var asks = []string{"pci.bus_id", "name", "utilization.gpu", "temperature.gpu", "memory.used", "memory.total", "power.draw",
	"utilization.encoder", "utilization.decoder", "encoder.stats.sessionCount", "clocks.gr", "clocks.mem", "fan.speed", "pstate", "clocks_throttle_reasons.active",
	"pcie.link.gen.current", "pcie.link.width.current", "pcie.link.gen.max", "pcie.link.width.max", "power.limit", "power.min_limit", "power.max_limit", "power.default_limit"}

var unknownField = regexp.MustCompile(`Field "([^"]+)" is not a valid field`)

func (s *Smi) command(ctx context.Context, args ...string) ([]byte, error) {
	c := exec.CommandContext(ctx, filepath.Join(s.Top, "usr/bin/nvidia-smi"), args...)
	c.Env = []string{"LD_LIBRARY_PATH=" + filepath.Join(s.Top, "usr/lib/x86_64-linux-gnu")}
	return c.CombinedOutput()
}

func (s *Smi) ask(ctx context.Context) ([]graphics.Card, error) {
	for {
		fs := slices.DeleteFunc(slices.Clone(asks), func(f string) bool { return s.not[f] })
		b, err := s.command(ctx, "--query-gpu="+strings.Join(fs, ","), "--format=csv,noheader,nounits")
		if m := unknownField.FindSubmatch(b); m != nil && slices.Contains(fs[7:], string(m[1])) {
			if s.not == nil {
				s.not = map[string]bool{}
			}
			s.not[string(m[1])] = true
			continue
		}
		if err != nil {
			return nil, err
		}
		return readSmi(fs, string(b)), nil
	}
}

// Limit sets the most power that a card may draw, until the server is switched off.
func (s *Smi) Limit(ctx context.Context, address string, watts int) error {
	b, err := s.command(ctx, "-i", address, "-pl", strconv.Itoa(watts))
	if err != nil {
		return fmt.Errorf("the card doesn't take it: %s", strings.TrimSpace(string(b)))
	}
	s.mu.Lock()
	s.at = time.Time{}
	s.mu.Unlock()
	return nil
}

func readSmi(fields []string, text string) (out []graphics.Card) {
	for _, l := range strings.Split(text, "\n") {
		f := strings.Split(l, ",")
		if len(f) != len(fields) {
			continue
		}
		v := map[string]string{}
		for i := range f {
			v[fields[i]] = strings.TrimSpace(f[i])
		}
		// It writes 00000000:01:00.0, and the system 0000:01:00.0.
		a := strings.ToLower(v["pci.bus_id"])
		if i := strings.Index(a, ":"); i > 4 {
			a = a[i-4:]
		}
		num := func(k string) *int {
			x, err := strconv.ParseFloat(v[k], 64)
			if err != nil { // "[N/A]"
				return nil
			}
			n := int(x)
			return &n
		}
		is := func(k string) int {
			if n := num(k); n != nil {
				return *n
			}
			return 0
		}
		c := graphics.Card{Address: a, Name: v["name"], Driver: "nvidia", Parts: []graphics.Part{}, Percent: num("utilization.gpu"), Celsius: num("temperature.gpu"),
			Used: int64(is("memory.used")) << 20, Memory: int64(is("memory.total")) << 20, Watts: is("power.draw"),
			Encode: num("utilization.encoder"), Decode: num("utilization.decoder"), Sessions: num("encoder.stats.sessionCount"), Clock: is("clocks.gr"), Clock2: is("clocks.mem"), Fan: num("fan.speed"),
			Gen: is("pcie.link.gen.current"), Width: is("pcie.link.width.current"), MostGen: is("pcie.link.gen.max"), MostWide: is("pcie.link.width.max"),
			Limit: is("power.limit"), Least: is("power.min_limit"), Most: is("power.max_limit"), Usual: is("power.default_limit")}
		if p := v["pstate"]; strings.HasPrefix(p, "P") {
			c.State = p
		}
		why, _ := strconv.ParseUint(v["clocks_throttle_reasons.active"], 0, 64)
		for _, r := range []struct {
			bits uint64
			word string
		}{{0x4, "power"}, {0x20 | 0x40, "heat"}, {0x80, "cable"}, {0x2 | 0x100, "settings"}} {
			if why&r.bits != 0 {
				c.Slow = append(c.Slow, r.word)
			}
		}
		if len(c.Slow) == 0 && why&0x8 != 0 { // only that something of this kind is wrong
			c.Slow = []string{"heat"}
		}
		out = append(out, c)
	}
	return out
}
