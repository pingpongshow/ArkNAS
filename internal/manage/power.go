package manage

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/rest"
)

// Speeds are the ways to run the processor. "" leaves it as the system began.
var Speeds = []string{"", "saving", "balanced", "fast"}

// Buttons are what the switch at the computer does.
var Buttons = []string{"shutdown", "restart", "sleep", "nothing"}

// Clocks is how the processor runs now.
type Clocks struct {
	Driver string   `json:"driver,omitempty"`
	Modes  []string `json:"modes"` // those that this processor has
	Now    []int    `json:"mhz"`   // of each core
	Least  int      `json:"least_mhz,omitempty"`
	Most   int      `json:"most_mhz,omitempty"`
	Boost  *bool    `json:"boost,omitempty"` // faster for a short time, if it has that
	// Own is the mode that the system itself has chosen, if it's one of them.
	Own string `json:"own_mode,omitempty"`
}

// was is where the system's own choice is kept until the computer is switched off.
const was = "/run/arknas/manager/power-was"

// choice is what is set for a policy now, in one line.
func (p processor) choice(policy string) string {
	return strings.TrimSpace(p.text(policy+"/scaling_governor") + " " + p.text(policy+"/energy_performance_preference"))
}

// own gives the choice that the system made by itself. file is where it was noted before the
// first change.
func (p processor) own(file string) string {
	ps := p.policies()
	if len(ps) == 0 {
		return ""
	}
	is := p.choice(ps[0])
	if b, err := os.ReadFile(file); err == nil {
		is = strings.TrimSpace(string(b))
	}
	for _, m := range Speeds[1:] {
		if g, e := p.way(ps[0], m); g != "" && is == strings.TrimSpace(g+" "+e) {
			return m
		}
	}
	// Other names that mean the same.
	switch g, e, _ := strings.Cut(is, " "); {
	case e == "balance_power" || e == "default" || e == "" && slices.Contains([]string{"ondemand", "schedutil", "conservative"}, g):
		return "balanced"
	case g == "performance":
		return "fast"
	}
	return ""
}

// choose sets a mode, or puts back the system's own choice if it's empty.
func (p processor) choose(mode string, slow bool, file string) error {
	ps := p.policies()
	if len(ps) == 0 {
		return p.set(mode, slow)
	}
	if b, err := os.ReadFile(file); err != nil && mode != "" {
		if err := put(file, p.choice(ps[0]), 0o600); err != nil {
			return err
		}
	} else if err == nil && mode == "" {
		g, e, _ := strings.Cut(strings.TrimSpace(string(b)), " ")
		for _, x := range ps {
			if err := os.WriteFile(filepath.Join(string(p), x, "scaling_governor"), []byte(g), 0o644); err != nil {
				return err
			}
			if e != "" && g != "performance" {
				if err := os.WriteFile(filepath.Join(string(p), x, "energy_performance_preference"), []byte(e), 0o644); err != nil {
					return err
				}
			}
		}
	}
	return p.set(mode, slow)
}

// processor is the folder with the kernel's switches, usually /sys/devices/system/cpu.
type processor string

func (p processor) text(name string) string {
	b, _ := os.ReadFile(filepath.Join(string(p), name))
	return strings.TrimSpace(string(b))
}

func (p processor) policies() []string {
	all, _ := filepath.Glob(filepath.Join(string(p), "cpufreq/policy*"))
	for i, a := range all {
		all[i] = strings.TrimPrefix(a, string(p)+"/")
	}
	slices.SortFunc(all, func(a, b string) int {
		x, _ := strconv.Atoi(strings.TrimPrefix(a, "cpufreq/policy"))
		y, _ := strconv.Atoi(strings.TrimPrefix(b, "cpufreq/policy"))
		return x - y
	})
	return all
}

// way is what the kernel has to be told for a mode: a governor, and how eager the
// processor itself should be, if it decides alone.
func (p processor) way(policy, mode string) (governor, eager string) {
	has := strings.Fields(p.text(policy + "/scaling_available_governors"))
	pick := func(names ...string) string {
		for _, n := range names {
			if slices.Contains(has, n) {
				return n
			}
		}
		return ""
	}
	if p.text(policy+"/energy_performance_preference") != "" { // it decides alone
		switch mode {
		case "saving":
			return pick("powersave"), "power"
		case "balanced":
			return pick("powersave"), "balance_performance"
		case "fast":
			return pick("performance"), "performance"
		}
	}
	switch mode {
	case "saving":
		return pick("powersave", "conservative"), ""
	case "balanced":
		return pick("schedutil", "ondemand", "conservative"), ""
	case "fast":
		return pick("performance"), ""
	}
	return "", ""
}

func (p processor) look() Clocks {
	c := Clocks{Modes: []string{}, Now: []int{}}
	mhz := func(f string) int { n, _ := strconv.Atoi(p.text(f)); return n / 1000 }
	ps := p.policies()
	for _, x := range ps {
		c.Now = append(c.Now, mhz(x+"/scaling_cur_freq"))
		c.Most = max(c.Most, mhz(x+"/cpuinfo_max_freq"))
		if n := mhz(x + "/cpuinfo_min_freq"); c.Least == 0 || n < c.Least {
			c.Least = n
		}
	}
	if len(ps) == 0 {
		return c
	}
	c.Driver = p.text(ps[0] + "/scaling_driver")
	for _, m := range Speeds[1:] {
		if g, _ := p.way(ps[0], m); g != "" {
			c.Modes = append(c.Modes, m)
		}
	}
	if b := p.text("intel_pstate/no_turbo"); b != "" {
		on := b == "0"
		c.Boost = &on
	} else if b := p.text("cpufreq/boost"); b != "" {
		on := b == "1"
		c.Boost = &on
	}
	return c
}

// set tells the kernel. A processor without such switches, as in most virtual machines, has
// nothing to set, which is no mistake.
func (p processor) set(mode string, slow bool) error {
	write := func(name, v string) error { return os.WriteFile(filepath.Join(string(p), name), []byte(v), 0o644) }
	var bad []error
	if mode != "" {
		for _, x := range p.policies() {
			g, e := p.way(x, mode)
			if g == "" {
				continue
			}
			bad = append(bad, write(x+"/scaling_governor", g))
			if e != "" && e != "performance" { // with that governor it's fixed
				bad = append(bad, write(x+"/energy_performance_preference", e))
			}
		}
	}
	digit := map[bool]string{true: "1", false: "0"}
	if p.text("intel_pstate/no_turbo") != "" {
		bad = append(bad, write("intel_pstate/no_turbo", digit[slow]))
	} else if p.text("cpufreq/boost") != "" {
		bad = append(bad, write("cpufreq/boost", digit[!slow]))
	}
	return errors.Join(bad...)
}

// Extra is text that is added to Samba's own settings.
type Extra struct {
	Text string `json:"text"`
	Own  string `json:"own_password,omitempty"`
}

const extraMost = 64 << 10

// extra is where it is. The storage daemon looks at it every few seconds.
func (s *Server) extra() string { return filepath.Join(s.Config, "smb-extra.conf") }

func (s *Server) seeExtra(http.ResponseWriter, *http.Request, access.Who) (any, error) {
	b, err := os.ReadFile(s.extra())
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return Extra{Text: string(b)}, nil
}

// setExtra checks the text with Samba's own program first. It can name programs that run
// with all rights, so it needs as much as a terminal does.
func (s *Server) setExtra(w http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	var x Extra
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	x.Text = strings.ReplaceAll(x.Text, "\r\n", "\n")
	if len(x.Text) > extraMost || strings.ContainsRune(x.Text, 0) {
		return nil, rest.Invalid("this isn't text that Samba can use")
	}
	if err := s.sudo(q, who, x.Own); err != nil {
		return nil, err
	}
	if strings.TrimSpace(x.Text) == "" {
		if err := os.Remove(s.extra()); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		return Extra{}, s.Persist()
	}
	if !strings.HasSuffix(x.Text, "\n") {
		x.Text += "\n"
	}
	test := s.extra() + ".test"
	defer os.Remove(test)
	if err := put(test, samba+x.Text, 0o600); err != nil {
		return nil, err
	}
	ctx, end := context.WithTimeout(q.Context(), 20*time.Second)
	defer end()
	out, err := exec.CommandContext(ctx, "testparm", "-s", test).CombinedOutput()
	if why := mistake(string(out), err); why != "" {
		return nil, rest.Fail(http.StatusConflict, "refused", "Samba doesn't understand this, so nothing was changed: %s", why)
	}
	if err := put(s.extra(), x.Text, 0o600); err != nil {
		return nil, err
	}
	return Extra{Text: x.Text}, s.Persist()
}

// samba are folders that its own program wants to see when it only looks at a text.
const samba = "[global]\nprivate dir = /run\nlock directory = /run\nstate directory = /run\ncache directory = /run\npid directory = /run\nncalrpc dir = /run\n"

// mistake is what testparm complains about, or "".
func mistake(out string, err error) string {
	for _, l := range strings.Split(out, "\n") {
		if low := strings.ToLower(l); strings.Contains(l, "Unknown parameter") || strings.Contains(l, "Ignoring") || strings.HasPrefix(low, "error") {
			return strings.TrimSpace(l)
		}
	}
	if err != nil {
		return "its test ended with " + err.Error()
	}
	return ""
}
