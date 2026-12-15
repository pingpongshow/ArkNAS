// Package bootopt is for what the owner changes about how the server starts: options for the
// kernel, and processor cores and devices that are kept for virtual machines.
package bootopt

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/stick"
)

// State is what arknas-system knows about the stick.
type State struct {
	Used   string  `json:"used"`             // with which the server starts
	Next   *string `json:"next,omitempty"`   // to be tried at the next start, or being tried
	Trial  bool    `json:"trial,omitempty"`  // the server runs with the new ones, and they aren't known to work yet
	Failed bool    `json:"failed,omitempty"` // the last try didn't work
	Menu   *Menu   `json:"menu,omitempty"`   // missing if the stick is older than that
}

// Menu is what the server shows before it starts.
type Menu struct {
	Wait   int    `json:"wait_seconds"`     // for somebody who chooses something else
	Usual  string `json:"usual"`            // "" or "safe", which is started without a choice
	Memory bool   `json:"memory,omitempty"` // a test of the memory is in it
}

// Option is one of the usual ones.
type Option struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Says  string `json:"description"`
	Words string `json:"options"`
	Group string `json:"group"`             // "trouble" or "machines"
	Warn  string `json:"warning,omitempty"` // what is worse with it
}

// Unsafe is only offered where the board can't do without it.
const Unsafe = "unsafe-interrupts"

// Options are those that people need most often. The others can be written as text.
var Options = []Option{
	{"no-picture", "Start without a graphics driver", "Helps if the screen stays black, or the server stops while it starts.", "nomodeset", "trouble", "Containers and machines can't use the graphics chip then."},
	{"steady-cpu", "Keep the processor out of deep sleep", "Helps if the server stands still after hours without work, as some older AMD Ryzen do.", "processor.max_cstate=1 rcu_nocbs=0-N", "trouble", "It needs a little more power."},
	{"steady-pcie", "Never switch PCI Express links to low power", "Helps with cards and NVMe drives that disappear, or with many “AER” errors in the log.", "pcie_aspm=off", "trouble", "It needs a little more power."},
	{"steady-nvme", "Keep NVMe drives awake", "Helps if an NVMe drive disappears after a while.", "nvme_core.default_ps_max_latency_us=0", "trouble", ""},
	{"no-queue", "One command at a time for SATA disks", "Helps with a few disks and controllers that report errors with several commands at once (NCQ).", "libata.force=noncq", "trouble", "Disks are slower."},
	{"usb-awake", "Never let USB devices sleep", "Helps with receivers, UPS and USB disks that disappear.", "usbcore.autosuspend=-1", "trouble", ""},
	{"old-sensors", "Allow drivers for sensors that the board reserves", "Some boards show fans and temperatures only with it.", "acpi_enforce_resources=lax", "trouble", "The board and the driver could get in each other's way."},
	{"wide-cards", "Give cards more room for addresses", "Helps if a card isn't found, or its driver says that its memory couldn't be placed (“BAR”). Mostly with large graphics cards.", "pci=realloc", "trouble", ""},
	{"awake-ports", "Keep PCI Express ports awake", "Helps if a card that was given to a machine doesn't come back after the machine was shut down, or if the server freezes when a card is switched off.", "pcie_port_pm=off", "machines", "It needs a little more power."},
	{Unsafe, "Passthrough without interrupt protection", "This board can't protect the server from interrupts of devices that a machine has. Without this option it can't give devices to machines at all.", "vfio_iommu_type1.allow_unsafe_interrupts=1", "machines", "A hostile system in such a machine could attack the server through the device. Only use it for machines that you trust."},
}

// Held is a device that no driver of the server gets.
type Held struct {
	At string `toml:"at" json:"at"` // "0000:01:00.0"
	Is string `toml:"is" json:"is"` // "10de:2882", so that nothing else at that place is taken
}

// Own is an option that isn't one of the usual ones.
type Own struct {
	Words string `toml:"words" json:"options"`
	Note  string `toml:"note" json:"note"` // what it's for
}

// Settings are what the owner wants.
type Settings struct {
	Use     []string `toml:"use" json:"use"`                     // keys of Options
	More    string   `toml:"more" json:"more"`                   // all others as text. It counts if own isn't given
	Own     []Own    `toml:"own,omitempty" json:"own,omitempty"` // the same one by one
	Cores   string   `toml:"cores" json:"cores"`
	Devices []Held   `toml:"devices" json:"devices"`
	Off     []string `toml:"off,omitempty" json:"off,omitempty"`       // drivers that aren't loaded
	Params  []Param  `toml:"params,omitempty" json:"params,omitempty"` // options of drivers
}

// Param is an option of a driver.
type Param struct {
	Driver string `toml:"driver" json:"driver"`
	Name   string `toml:"name" json:"name"`
	Value  string `toml:"value" json:"value"`
}

// Core is one of the processor, with the threads that it has.
type Core struct {
	Threads []int `json:"threads"`
	Slow    bool  `json:"slow,omitempty"` // a small one, for work that isn't urgent
}

var (
	heldAt = regexp.MustCompile(`^[0-9a-f]{4}:[0-9a-f]{2}:[0-9a-f]{2}\.[0-7]$`)
	heldIs = regexp.MustCompile(`^[0-9a-f]{4}:[0-9a-f]{4}$`)
	module = regexp.MustCompile(`^[A-Za-z0-9_]{1,56}$`)
	param  = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	value  = regexp.MustCompile(`^[A-Za-z0-9_.,:;/+@%=\-]{1,200}$`)
)

// Threads reads a list such as "2-5,8".
func Threads(s string) (out []int, err error) {
	for _, p := range strings.Split(strings.ReplaceAll(s, " ", ""), ",") {
		if p == "" && s == "" {
			return nil, nil
		}
		a, b, two := strings.Cut(p, "-")
		x, e1 := strconv.Atoi(a)
		y, e2 := x, error(nil)
		if two {
			y, e2 = strconv.Atoi(b)
		}
		if e1 != nil || e2 != nil || x < 0 || y < x || y > 4095 {
			return nil, fmt.Errorf("%q isn't a list of threads, such as 4-7,12", s)
		}
		for ; x <= y; x++ {
			out = append(out, x)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// List writes it.
func List(ts []int) string {
	var out []string
	for i := 0; i < len(ts); {
		j := i
		for j+1 < len(ts) && ts[j+1] == ts[j]+1 {
			j++
		}
		if i == j {
			out = append(out, strconv.Itoa(ts[i]))
		} else {
			out = append(out, fmt.Sprintf("%d-%d", ts[i], ts[j]))
		}
		i = j + 1
	}
	return strings.Join(out, ",")
}

// even brings the two ways for other options together.
func (s *Settings) even() error {
	if s.Own == nil {
		if s.More = strings.Join(strings.Fields(s.More), " "); s.More != "" {
			s.Own = []Own{{Words: s.More}}
		}
		return nil
	}
	var out []Own
	var all []string
	for _, o := range s.Own {
		o.Words, o.Note = strings.Join(strings.Fields(o.Words), " "), strings.Join(strings.Fields(o.Note), " ")
		if o.Words == "" {
			if o.Note != "" {
				return fmt.Errorf("the option for “%s” is missing", o.Note)
			}
			continue
		}
		if len(o.Note) > 200 {
			return errors.New("a note has up to 200 letters")
		}
		out, all = append(out, o), append(all, o.Words)
	}
	s.Own, s.More = out, strings.Join(all, " ")
	return nil
}

// Line makes the kernel's options from the settings. picture says whether the screen of the
// server itself belongs to one of the devices.
func (s Settings) Line(cores []Core, picture func(at string) bool) (string, error) {
	var out []string
	last := 0
	for _, c := range cores {
		last = max(last, slices.Max(c.Threads))
	}
	for _, k := range s.Use {
		i := slices.IndexFunc(Options, func(o Option) bool { return o.Key == k })
		if i < 0 {
			return "", fmt.Errorf("there is no option %q", k)
		}
		out = append(out, strings.ReplaceAll(Options[i].Words, "0-N", fmt.Sprintf("0-%d", last)))
	}
	ts, err := Threads(s.Cores)
	if err != nil {
		return "", err
	}
	if len(ts) > 0 {
		free := 0
		var halves []int
		for _, c := range cores {
			n := 0
			for _, t := range c.Threads {
				if slices.Contains(ts, t) {
					n++
				}
			}
			if n == 0 {
				free++
			} else if n < len(c.Threads) {
				halves = append(halves, c.Threads[0])
			}
		}
		switch {
		case ts[len(ts)-1] > last:
			return "", fmt.Errorf("this processor has no thread %d", ts[len(ts)-1])
		case slices.Contains(ts, 0):
			return "", errors.New("the server needs the core with thread 0 itself")
		case free == 0:
			return "", errors.New("one whole core has to stay for the server")
		case len(halves) > 0:
			return "", fmt.Errorf("only a half of the core with thread %d is chosen. Its threads slow each other down, so choose all of them", halves[0])
		}
		out = append(out, "isolcpus=managed_irq,domain,"+List(ts))
	}
	if len(s.Devices) > 0 {
		var all []string
		blind := false
		for _, d := range s.Devices {
			if !heldAt.MatchString(d.At) || !heldIs.MatchString(d.Is) {
				return "", fmt.Errorf("%q isn't a device", d.At)
			}
			all = append(all, d.At+"@"+d.Is)
			blind = blind || picture(d.At)
		}
		slices.Sort(all)
		out = append(out, "arknas.hold="+strings.Join(slices.Compact(all), ","))
		if blind {
			out = append(out, "initcall_blacklist=sysfb_init") // or the picture from the start keeps the device's memory
		}
	}
	if len(s.Off) > 0 {
		for _, n := range s.Off {
			if !module.MatchString(n) {
				return "", fmt.Errorf("%q isn't a driver", n)
			}
		}
		out = append(out, "module_blacklist="+strings.Join(slices.Compact(slices.Sorted(slices.Values(s.Off))), ","))
	}
	for _, p := range s.Params {
		if !module.MatchString(p.Driver) || !param.MatchString(p.Name) {
			return "", fmt.Errorf("%q isn't an option of a driver", p.Driver+"."+p.Name)
		}
		if !value.MatchString(p.Value) {
			return "", fmt.Errorf("the value of %s can have letters, digits and . , : ; / + @ %% _ - = in it, and no spaces", p.Name)
		}
		out = append(out, p.Driver+"."+p.Name+"="+p.Value)
	}
	for _, w := range strings.Fields(s.More) {
		if strings.HasPrefix(w, "arknas.") {
			return "", fmt.Errorf("%s belongs to the system", w)
		}
		out = append(out, w)
	}
	line := strings.Join(out, " ")
	return line, stick.GoodOptions(line)
}

// View is everything for the page.
type View struct {
	Options  []Option `json:"all"`
	Settings Settings `json:"settings"`
	Running  string   `json:"running"` // with which the server was started
	State    string   `json:"state"`   // "" if all is in use, "waiting", "trial", "failed" or "other"
	Why      string   `json:"why,omitempty"`
	Cores    []Core   `json:"cores"`
	Coming   string   `json:"coming"` // with which it starts next

	Former *Settings `json:"former,omitempty"` // those before the last change
	Menu   *Menu     `json:"menu,omitempty"`   // missing if the stick is older than that
}

// Manager keeps the settings.
type Manager struct {
	File    string
	Sys     string // "/sys"
	Cmdline string // "/proc/cmdline"
	Persist func() error
	Run     func(ctx context.Context, args ...string) ([]byte, error) // arknas-system

	mu    sync.Mutex
	s     Settings
	old   *Settings
	state *State // as last read. Finding the stick looks at every drive, which would wake them
}

// Load reads them.
func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.s = Settings{}
	if _, err := toml.DecodeFile(m.File, &m.s); err != nil && !os.IsNotExist(err) {
		m.s = Settings{}
		return fmt.Errorf("the settings for starting can't be read: %w", err)
	}
	m.s.even()
	m.old = nil
	var o Settings
	if _, err := toml.DecodeFile(m.former(), &o); err == nil {
		o.even()
		m.old = &o
	}
	return nil
}

func (m *Manager) former() string { return strings.TrimSuffix(m.File, ".toml") + "-former.toml" }

// Unprotected says whether the board can't keep interrupts of a machine's devices from the
// server. Intel says that in bit 3 of what its protection can do. AMD always has it.
func (m *Manager) Unprotected() bool {
	fs, _ := filepath.Glob(filepath.Join(m.Sys, "class/iommu/dmar*/intel-iommu/ecap"))
	for _, f := range fs {
		if n, err := strconv.ParseUint(strings.TrimPrefix(word(f), "0x"), 16, 64); err == nil && n&8 == 0 {
			return true
		}
	}
	return false
}

// offered are the options that make sense here.
func (m *Manager) offered(s Settings) []Option {
	return slices.DeleteFunc(slices.Clone(Options), func(o Option) bool {
		return o.Key == Unsafe && !slices.Contains(s.Use, Unsafe) && !m.Unprotected()
	})
}

// Try says what the kernel would get with these settings. Nothing is changed.
func (m *Manager) Try(s Settings) (string, error) {
	if err := s.even(); err != nil {
		return "", err
	}
	return s.Line(m.Cores(), m.picture)
}

// SetMenu changes the menu at the start. That counts at once.
func (m *Manager) SetMenu(ctx context.Context, x Menu) error {
	if x.Wait < 1 || x.Wait > 600 {
		return errors.New("the menu waits from 1 to 600 seconds")
	}
	if x.Usual != "" && x.Usual != "safe" {
		return errors.New("the usual start is the normal one, or the one in safe mode (safe)")
	}
	if _, err := m.Run(ctx, "options", "menu", strconv.Itoa(x.Wait), cmp.Or(x.Usual, "normal")); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state = nil
	return nil
}

func word(f string) string { b, _ := os.ReadFile(f); return strings.TrimSpace(string(b)) }

// Cores lists the processor's cores that are switched on.
func (m *Manager) Cores() []Core {
	out := []Core{}
	ds, _ := filepath.Glob(filepath.Join(m.Sys, "devices/system/cpu/cpu[0-9]*"))
	fast, speeds := 0, map[int]int{}
	for _, d := range ds {
		n, err := strconv.Atoi(strings.TrimPrefix(filepath.Base(d), "cpu"))
		if err != nil {
			continue
		}
		ts, err := Threads(word(d + "/topology/thread_siblings_list"))
		if err != nil || len(ts) == 0 {
			ts = []int{n}
		}
		if ts[0] != n {
			continue
		}
		k, _ := strconv.Atoi(word(d + "/cpufreq/cpuinfo_max_freq"))
		speeds[n], fast = k, max(fast, k)
		out = append(out, Core{Threads: ts})
	}
	slices.SortFunc(out, func(a, b Core) int { return a.Threads[0] - b.Threads[0] })
	for i := range out {
		if k := speeds[out[i].Threads[0]]; k > 0 {
			out[i].Slow = k*100 < fast*83 // the fast ones of one processor differ a little, too
		}
	}
	return out
}

// Reserved are the threads that the kernel keeps free now.
func (m *Manager) Reserved() string { return word(filepath.Join(m.Sys, "devices/system/cpu/isolated")) }

func (m *Manager) picture(at string) bool {
	return word(filepath.Join(m.Sys, "bus/pci/devices", at, "boot_vga")) == "1"
}

// own cuts the owner's part out of the options with which the server was started.
func own(cmdline string) string {
	_, s, _ := strings.Cut(" "+strings.TrimSpace(cmdline)+" ", " arknas.opts=")
	_, s, _ = strings.Cut(s, " ")
	return strings.TrimSpace(s)
}

// See says what is in use, and what isn't yet.
func (m *Manager) See(ctx context.Context) View {
	m.mu.Lock()
	s, old := m.s, m.old
	m.mu.Unlock()
	s.Use, s.Devices, s.Off, s.Params = append([]string{}, s.Use...), append([]Held{}, s.Devices...), slices.Clone(s.Off), slices.Clone(s.Params)
	v := View{Options: m.offered(s), Settings: s, Running: own(word(m.Cmdline)), Cores: m.Cores(), Former: old}
	st, err := m.look(ctx)
	if err != nil {
		v.State, v.Why = "other", err.Error()
		return v
	}
	v.Coming, v.Menu = st.Used, st.Menu
	if st.Next != nil && !st.Trial {
		v.Coming = *st.Next
	}
	want, err := s.Line(v.Cores, m.picture)
	switch {
	case st.Trial:
		v.State = "trial"
	case st.Next != nil:
		v.State = "waiting"
	case st.Failed:
		v.State = "failed"
	case err != nil:
		v.State, v.Why = "other", err.Error()
	case v.Running != st.Used || want != st.Used: // started without them by hand, or settings from another stick
		v.State = "other"
	}
	return v
}

func (m *Manager) look(ctx context.Context) (State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state != nil && !m.state.Trial {
		return *m.state, nil
	}
	b, err := m.Run(ctx, "options", "status")
	var st State
	if err == nil {
		err = json.Unmarshal(b, &st)
	}
	if err == nil {
		m.state = &st
	}
	return st, err
}

// Set keeps the settings, and lets the next start try them.
func (m *Manager) Set(ctx context.Context, s Settings) error {
	s.Use = slices.Compact(slices.Sorted(slices.Values(s.Use)))
	if err := s.even(); err != nil {
		return err
	}
	if slices.Contains(s.Use, Unsafe) && !slices.Contains(m.s.Use, Unsafe) && !m.Unprotected() {
		return errors.New("this board protects the server from interrupts of devices, so that isn't needed here")
	}
	line, err := s.Line(m.Cores(), m.picture)
	if err != nil {
		return err
	}
	if ts, _ := Threads(s.Cores); len(ts) > 0 {
		s.Cores = List(ts)
	}
	if _, err := m.Run(ctx, append([]string{"options", "try"}, strings.Fields(line)...)...); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state = nil
	if was, _ := m.s.Line(m.Cores(), m.picture); was != line { // a change of a note isn't one
		x := m.s
		if err := write(m.former(), x); err != nil {
			return err
		}
		m.old = &x
	}
	if err := write(m.File, s); err != nil {
		return err
	}
	m.s = s
	return m.Persist()
}

func write(file string, s Settings) error {
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).Encode(s); err != nil {
		return err
	}
	if err := os.WriteFile(file+".new", b.Bytes(), 0o600); err != nil {
		return err
	}
	return os.Rename(file+".new", file)
}
