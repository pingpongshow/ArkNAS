// Package graphics tells which graphics units the computer has, and how busy they are.
package graphics

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Card is one graphics unit.
type Card struct {
	Address string `json:"address"` // where it is plugged in, such as "0000:00:02.0"
	Name    string `json:"name"`
	Driver  string `json:"driver"`
	Parts   []Part `json:"parts"`             // Intel's tell about each of their parts
	Percent *int   `json:"percent,omitempty"` // AMD's and Nvidia's only tell this
	Celsius *int   `json:"celsius,omitempty"`
	Used    int64  `json:"memory_used,omitempty"` // of its own memory, in bytes
	Memory  int64  `json:"memory,omitempty"`
	Watts   int    `json:"watts,omitempty"`

	Encode   *int     `json:"encode_percent,omitempty"` // making videos smaller
	Decode   *int     `json:"decode_percent,omitempty"` // reading them
	Sessions *int     `json:"sessions,omitempty"`       // videos that are being made
	Clock    int      `json:"clock_mhz,omitempty"`
	Clock2   int      `json:"memory_clock_mhz,omitempty"`
	Fan      *int     `json:"fan_percent,omitempty"`
	RPM      *int     `json:"fan_rpm,omitempty"`
	State    string   `json:"state,omitempty"`   // Nvidia's: from "P0", which is awake, to "P12"
	Slow     []string `json:"slow_by,omitempty"` // what holds it back now: "power", "heat", "cable" or "settings"
	Gen      int      `json:"pcie,omitempty"`    // of PCI Express, now and at most
	Width    int      `json:"lanes,omitempty"`
	MostGen  int      `json:"most_pcie,omitempty"`
	MostWide int      `json:"most_lanes,omitempty"`
	Limit    int      `json:"limit_watts,omitempty"` // the most power that it may draw, and what can be chosen
	Least    int      `json:"least_watts,omitempty"`
	Most     int      `json:"most_watts,omitempty"`
	Usual    int      `json:"usual_watts,omitempty"`
	Fastest  int      `json:"top_clock_mhz,omitempty"` // the highest clock that it may use. Only Intel's let one choose it
	Slowest  int      `json:"least_clock_mhz,omitempty"`
	Built    int      `json:"most_clock_mhz,omitempty"`
}

// Part counts time in nanoseconds, so that the load between two looks can be worked out.
type Part struct {
	Name  string `json:"name"` // "3d", "video", "enhance", "copy" or "compute"
	Busy  uint64 `json:"busy"`
	Total uint64 `json:"total"`
}

// Reader reads them. Counting costs a little, so it ends when nobody has asked for a while.
type Reader struct {
	Sys  string                                              // usually /sys
	Open func(kind, cpu int, config uint64) (Counter, error) // asks the kernel to count something
	Name func(address string) string
	More func() []Card // of drivers that tell about their cards in a way of their own. It may be nil

	mu    sync.Mutex
	open  map[string][]count
	asked time.Time
}

// Counter is something that the kernel counts.
type Counter interface {
	Read() (uint64, error)
	Close() error
}

type count struct {
	part string
	Counter
}

const idle = 30 * time.Second

var (
	card  = regexp.MustCompile(`^card[0-9]+$`)
	event = regexp.MustCompile(`^(rcs|ccs|bcs|vcs|vecs)[0-9]+-busy$`)
	parts = map[string]string{"rcs": "3d", "ccs": "compute", "bcs": "copy", "vcs": "video", "vecs": "enhance"}
	order = []string{"3d", "video", "enhance", "compute", "copy"}
)

func text(p string) string { b, _ := os.ReadFile(p); return strings.TrimSpace(string(b)) }

// Look returns all units, in the order of their addresses.
func (r *Reader) Look() []Card {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []Card{}
	ds, _ := os.ReadDir(filepath.Join(r.Sys, "class/drm"))
	for _, d := range ds {
		if !card.MatchString(d.Name()) {
			continue
		}
		dev, err := filepath.EvalSymlinks(filepath.Join(r.Sys, "class/drm", d.Name(), "device"))
		if err != nil {
			continue
		}
		drv, _ := os.Readlink(filepath.Join(dev, "driver"))
		c := Card{Address: filepath.Base(dev), Driver: filepath.Base(drv), Parts: []Part{}}
		if c.Driver == "simple-framebuffer" || c.Driver == "." {
			continue
		}
		if r.Name != nil {
			c.Name = r.Name(c.Address)
		}
		if n, err := strconv.Atoi(text(filepath.Join(dev, "gpu_busy_percent"))); err == nil {
			c.Percent = &n
		}
		if c.Driver == "i915" {
			c.Parts = r.intel(c.Address)
		}
		c.sysfs(dev, filepath.Join(r.Sys, "class/drm", d.Name()))
		out = append(out, c)
	}
	if r.More != nil {
		for _, c := range r.More() {
			if i := slices.IndexFunc(out, func(o Card) bool { return o.Address == c.Address }); i >= 0 {
				out[i] = c
			} else {
				out = append(out, c)
			}
		}
	}
	slices.SortFunc(out, func(a, b Card) int { return cmp.Compare(a.Address, b.Address) })
	if r.asked = time.Now(); len(r.open) > 0 {
		time.AfterFunc(idle+time.Second, r.rest)
	}
	return out
}

// sysfs reads what AMD's and Intel's drivers write in files. dev is the device, and drm what the
// kernel made of it.
func (c *Card) sysfs(dev, drm string) {
	num := func(f string) (int, bool) { n, err := strconv.Atoi(text(f)); return n, err == nil }
	if n, err := strconv.ParseInt(text(dev+"/mem_info_vram_total"), 10, 64); err == nil && n > 0 {
		c.Memory = n
		c.Used, _ = strconv.ParseInt(text(dev+"/mem_info_vram_used"), 10, 64)
	}
	hs, _ := filepath.Glob(dev + "/hwmon/hwmon*")
	for _, h := range hs {
		if n, ok := num(h + "/temp1_input"); ok {
			n /= 1000
			c.Celsius = &n
		}
		for _, f := range []string{"/power1_average", "/power1_input"} {
			if n, ok := num(h + f); ok && n > 0 {
				c.Watts = (n + 500000) / 1000000
				break
			}
		}
		if n, ok := num(h + "/fan1_input"); ok {
			c.RPM = &n
			if p, ok := num(h + "/pwm1"); ok {
				p = p * 100 / 255
				c.Fan = &p
			}
		}
	}
	for _, h := range hs {
		watts := func(f string) int { n, _ := num(h + "/power1_cap" + f); return (n + 500000) / 1000000 }
		if most := watts("_max"); most > 0 && watts("_min") < most {
			c.Limit, c.Least, c.Most, c.Usual = watts(""), max(watts("_min"), 1), most, watts("_default")
		}
	}
	for _, g := range clocks(dev, drm) {
		if most, ok := num(g[2]); ok && most > 0 {
			c.Built = most
			c.Fastest, _ = num(g[0])
			c.Slowest, _ = num(g[1])
			break
		}
	}
	for f, to := range map[string]*int{"/pp_dpm_sclk": &c.Clock, "/pp_dpm_mclk": &c.Clock2} {
		for _, l := range strings.Split(text(dev+f), "\n") { // "1: 1500Mhz *" is the one in use
			if w := strings.Fields(l); len(w) == 3 && w[2] == "*" {
				*to, _ = strconv.Atoi(strings.TrimSuffix(strings.ToLower(w[1]), "mhz"))
			}
		}
	}
	if n, ok := num(dev + "/vcn_busy_percent"); ok { // newer ones have one unit for both
		c.Encode = &n
	}
	for _, f := range []string{"/gt_act_freq_mhz", "/gt/gt0/rps_act_freq_mhz"} {
		if n, ok := num(drm + f); ok {
			c.Clock = n
			break
		}
	}
}

// clocks are the files for the highest clock now, the lowest and the highest that there are. The
// older driver of Intel has others than the newer one, which has some for each part of the unit.
func clocks(dev, drm string) (out [][3]string) {
	out = append(out, [3]string{drm + "/gt_max_freq_mhz", drm + "/gt_RPn_freq_mhz", drm + "/gt_RP0_freq_mhz"})
	ts, _ := filepath.Glob(dev + "/tile*/gt*/freq0")
	for _, t := range ts {
		out = append(out, [3]string{t + "/max_freq", t + "/rpn_freq", t + "/rp0_freq"})
	}
	return out
}

var place = regexp.MustCompile(`^[0-9a-f]{4}:[0-9a-f]{2}:[0-9a-f]{2}\.[0-7]$`)

// Power sets the most power in watts that an AMD card may draw, until the server is switched off.
func Power(sys, address string, watts int) error {
	if !place.MatchString(address) {
		return errors.New("there is no such card")
	}
	fs, _ := filepath.Glob(filepath.Join(sys, "bus/pci/devices", address, "hwmon/hwmon*/power1_cap"))
	if len(fs) == 0 {
		return errors.New("this card doesn't let anybody choose how much power it draws")
	}
	for _, f := range fs {
		if err := os.WriteFile(f, []byte(strconv.Itoa(watts*1000000)), 0); err != nil {
			return fmt.Errorf("the card doesn't take it: %w", err)
		}
	}
	return nil
}

// Clock sets the highest clock in MHz that an Intel unit may use, until the server is switched off.
func Clock(sys, address string, mhz int) error {
	if !place.MatchString(address) {
		return errors.New("there is no such card")
	}
	dev := filepath.Join(sys, "bus/pci/devices", address)
	drms, _ := filepath.Glob(dev + "/drm/card*")
	done := false
	for _, drm := range append(drms, "") {
		for i, g := range clocks(dev, drm) {
			if _, err := os.Stat(g[0]); err != nil || drm != "" && i > 0 {
				continue
			}
			if i > 0 { // a part for videos may have a lower limit of its own
				if n, err := strconv.Atoi(text(g[2])); err == nil && n < mhz {
					mhz = n
				}
			}
			if err := os.WriteFile(g[0], []byte(strconv.Itoa(mhz)), 0); err != nil {
				return fmt.Errorf("the graphics unit doesn't take it: %w", err)
			}
			done = true
		}
	}
	if !done {
		return errors.New("this graphics unit doesn't let anybody choose its clock")
	}
	return nil
}

// rest ends counting if nobody has asked for a while.
func (r *Reader) rest() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Since(r.asked) < idle {
		return
	}
	for _, cs := range r.open {
		for _, c := range cs {
			c.Close()
		}
	}
	r.open = nil
}

func (r *Reader) intel(address string) []Part {
	out := []Part{}
	cs, ok := r.open[address]
	if !ok {
		cs = r.begin(address)
		if r.open == nil {
			r.open = map[string][]count{}
		}
		r.open[address] = cs // also if there is nothing, so that it isn't tried each time
	}
	now := uint64(time.Since(start))
	for _, name := range order {
		p := Part{Name: name}
		for _, c := range cs {
			if c.part == name {
				if n, err := c.Read(); err == nil {
					p.Busy, p.Total = p.Busy+n, p.Total+now
				}
			}
		}
		if p.Total > 0 {
			out = append(out, p)
		}
	}
	return out
}

var start = time.Now()

// begin asks the kernel to count. A card that is plugged in has its address in the name.
func (r *Reader) begin(address string) (out []count) {
	if r.Open == nil {
		return nil
	}
	dir := filepath.Join(r.Sys, "bus/event_source/devices/i915_"+strings.ReplaceAll(address, ":", "_"))
	if _, err := os.Stat(dir); err != nil {
		if address != "0000:00:02.0" { // the unit inside the processor is always there
			return nil
		}
		dir = filepath.Join(r.Sys, "bus/event_source/devices/i915")
	}
	kind, err := strconv.Atoi(text(filepath.Join(dir, "type")))
	if err != nil {
		return nil
	}
	first, _, _ := strings.Cut(text(filepath.Join(dir, "cpumask")), ",")
	first, _, _ = strings.Cut(first, "-")
	cpu, _ := strconv.Atoi(first)
	es, _ := os.ReadDir(filepath.Join(dir, "events"))
	for _, e := range es {
		m := event.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		n, err := strconv.ParseUint(strings.TrimPrefix(text(filepath.Join(dir, "events", e.Name())), "config="), 0, 64)
		if err != nil {
			continue
		}
		if c, err := r.Open(kind, cpu, n); err == nil {
			out = append(out, count{parts[m[1]], c})
		}
	}
	return out
}
