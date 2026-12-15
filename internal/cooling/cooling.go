// Package cooling reads the computer's temperatures and fans, and sets how fast fans turn.
// Whenever it isn't sure, fans run at full speed.
package cooling

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Sensor is one temperature.
type Sensor struct {
	Key     string   `json:"key"`
	Kind    string   `json:"kind"` // "processor", "board", "graphics", "network", "memory" or "other"
	Name    string   `json:"name"`
	Celsius *float64 `json:"celsius,omitempty"`
	High    float64  `json:"high,omitempty"` // what its maker calls too warm
}

// Fan is one connection for a fan.
type Fan struct {
	Key     string  `json:"key"`
	Name    string  `json:"name"`
	RPM     *int    `json:"rpm,omitempty"`
	Can     bool    `json:"can"`               // its speed can be set
	Percent float64 `json:"percent,omitempty"` // how much power it gets now
}

// Drives is the key for the warmest of all drives that are awake.
const Drives = "drives"

// Rule says how fast a fan turns.
type Rule struct {
	Fan   string   `toml:"fan" json:"fan"`
	Name  string   `toml:"name,omitempty" json:"name,omitempty"`
	By    []string `toml:"by" json:"by"`       // keys of sensors. The warmest decides
	Cool  int      `toml:"cool" json:"cool"`   // up to this it runs with Least
	Warm  int      `toml:"warm" json:"warm"`   // from here on with full power
	Least int      `toml:"least" json:"least"` // percent
}

// Settings are kept on the stick.
type Settings struct {
	Chips []string `toml:"chips,omitempty" json:"chips"` // drivers that somebody has looked for and found
	Rules []Rule   `toml:"fan,omitempty" json:"fans"`
}

// Drivers are for chips on motherboards. They can't be recognised by their connection, so
// they are only tried when somebody asks for it.
var Drivers = []string{"nct6775", "nct6683", "it87", "f71882fg", "f71805f", "w83627ehf", "w83627hf", "smsc47m1", "sch5627", "sch5636", "asus_ec_sensors", "asus_wmi_sensors", "gigabyte_wmi", "dell_smm_hwmon", "hp_wmi_sensors"}

var keyName = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,80}/(temp|pwm)\d{1,3}$`)

// Valid says what is wrong.
func (s Settings) Valid() error {
	seen := map[string]bool{}
	for _, c := range s.Chips {
		if !slices.Contains(Drivers, c) {
			return fmt.Errorf("%q isn't a driver for sensors", c)
		}
	}
	for _, r := range s.Rules {
		if !keyName.MatchString(r.Fan) || !strings.Contains(r.Fan, "/pwm") || seen[r.Fan] {
			return fmt.Errorf("%q isn't a fan that can be set, or it's there twice", r.Fan)
		}
		seen[r.Fan] = true
		if len(r.By) == 0 {
			return errors.New("choose at least one temperature for each fan")
		}
		for _, b := range r.By {
			if b != Drives && (!keyName.MatchString(b) || !strings.Contains(b, "/temp")) {
				return fmt.Errorf("%q isn't a temperature", b)
			}
		}
		if r.Cool < 10 || r.Warm > 95 || r.Warm < r.Cool+5 {
			return errors.New("a fan needs a lower temperature from 10 °C on, and an upper one that is at least 5 degrees higher and at most 95 °C")
		}
		if r.Least < 0 || r.Least > 100 {
			return errors.New("the least power is 0 to 100 percent")
		}
		if len(r.Name) > 60 || strings.ContainsAny(r.Name, "\n\x00") {
			return errors.New("a fan's name is too long")
		}
	}
	return nil
}

// Load reads the settings.
func Load(file string) (s Settings, err error) {
	b, err := os.ReadFile(file)
	if err == nil {
		if _, err = toml.Decode(string(b), &s); err == nil {
			err = s.Valid()
		}
	} else if os.IsNotExist(err) {
		err = nil
	}
	if err != nil {
		return Settings{}, fmt.Errorf("the settings for fans can't be used: %w", err)
	}
	return s, nil
}

// Sys is the kernel's folder, usually /sys.
type Sys string

func (s Sys) text(p ...string) string {
	b, _ := os.ReadFile(filepath.Join(p...))
	return strings.TrimSpace(string(b))
}

// chip is one of the kernel's folders with readings.
type chip struct{ dir, name, key string }

// chips lists them. Their numbers change from start to start, so each gets a name from where
// it's connected.
func (s Sys) chips() (out []chip) {
	ds, _ := filepath.Glob(filepath.Join(string(s), "class/hwmon/hwmon*"))
	n := map[string]int{}
	slices.SortFunc(ds, func(a, b string) int { return cmp.Or(len(a)-len(b), strings.Compare(a, b)) })
	for _, d := range ds {
		c := chip{dir: d, name: s.text(d, "name")}
		if c.name == "" || strings.HasPrefix(c.name, "nvme") || c.name == "drivetemp" || c.name == "BAT0" { // drives have their own page
			continue
		}
		where := ""
		if l, err := filepath.EvalSymlinks(filepath.Join(d, "device")); err == nil {
			where = "-" + filepath.Base(l)
		}
		c.key = regexp.MustCompile(`[^A-Za-z0-9_.:-]`).ReplaceAllString(c.name+where, "_")
		if n[c.key]++; n[c.key] > 1 {
			c.key += "." + strconv.Itoa(n[c.key])
		}
		out = append(out, c)
	}
	return out
}

func kind(name string) string {
	switch {
	case slices.Contains([]string{"coretemp", "k10temp", "zenpower", "cpu_thermal", "fam15h_power", "via_cputemp"}, name):
		return "processor"
	case slices.Contains([]string{"amdgpu", "radeon", "nouveau", "i915", "xe"}, name):
		return "graphics"
	case slices.Contains([]string{"jc42", "spd5118"}, name):
		return "memory"
	case strings.HasPrefix(name, "r8169") || strings.HasPrefix(name, "mlx") || strings.HasPrefix(name, "bnx") || strings.HasPrefix(name, "enp") || strings.HasPrefix(name, "eth") || strings.HasPrefix(name, "iwlwifi") || strings.HasPrefix(name, "mt7") || strings.HasPrefix(name, "ath"):
		return "network"
	case name == "acpitz" || slices.ContainsFunc([]string{"nct", "it8", "f71", "w83", "sch", "smsc", "asus", "gigabyte", "dell", "hp"}, func(p string) bool { return strings.HasPrefix(name, p) }):
		return "board"
	}
	return "other"
}

func numbers(dir, pattern, before, after string) (out []int) {
	fs, _ := filepath.Glob(filepath.Join(dir, pattern))
	for _, f := range fs {
		if n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), before), after)); err == nil {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// Look reads everything.
func (s Sys) Look() (temps []Sensor, fans []Fan) {
	temps, fans = []Sensor{}, []Fan{}
	for _, c := range s.chips() {
		for _, i := range numbers(c.dir, "temp*_input", "temp", "_input") {
			p := fmt.Sprintf("temp%d_", i)
			x := Sensor{Key: fmt.Sprintf("%s/temp%d", c.key, i), Kind: kind(c.name), Name: cmp.Or(s.text(c.dir, p+"label"), fmt.Sprintf("%s %d", c.name, i))}
			if v, ok := s.celsius(c.dir, i); ok {
				x.Celsius = &v
			} else if kind(c.name) == "board" {
				continue // nothing is connected there, as on most boards
			}
			if h, err := strconv.Atoi(s.text(c.dir, p+"crit")); err == nil && h > 30000 && h < 150000 {
				x.High = float64(h) / 1000
			}
			temps = append(temps, x)
		}
		pwms := numbers(c.dir, "pwm[0-9]*", "pwm", "")
		for _, i := range numbers(c.dir, "fan*_input", "fan", "_input") {
			x := Fan{Key: fmt.Sprintf("%s/fan%d", c.key, i), Name: cmp.Or(s.text(c.dir, fmt.Sprintf("fan%d_label", i)), fmt.Sprintf("%s %d", c.name, i))}
			if n, err := strconv.Atoi(s.text(c.dir, fmt.Sprintf("fan%d_input", i))); err == nil {
				x.RPM = &n
			}
			if j := slices.Index(pwms, i); j >= 0 { // the same number is the same connection
				pwms = slices.Delete(pwms, j, j+1)
				s.power(&x, c, i)
			}
			fans = append(fans, x)
		}
		for _, i := range pwms {
			x := Fan{Name: fmt.Sprintf("%s %d", c.name, i)}
			s.power(&x, c, i)
			fans = append(fans, x)
		}
	}
	return temps, fans
}

func (s Sys) power(x *Fan, c chip, i int) {
	n, err := strconv.Atoi(s.text(c.dir, fmt.Sprintf("pwm%d", i)))
	if err != nil {
		return
	}
	x.Percent = math.Round(float64(n) / 2.55)
	// Some drivers only read a chip: then the motherboard keeps the fan, and it's only shown.
	if f, err := os.Stat(filepath.Join(c.dir, fmt.Sprintf("pwm%d", i))); err == nil && f.Mode().Perm()&0o222 != 0 {
		x.Key, x.Can = fmt.Sprintf("%s/pwm%d", c.key, i), true
	} else if x.Key == "" {
		x.Key = fmt.Sprintf("%s/pwm%d", c.key, i)
	}
}

// celsius leaves out what chips say about a connection without a sensor.
func (s Sys) celsius(dir string, i int) (float64, bool) {
	if s.text(dir, fmt.Sprintf("temp%d_fault", i)) == "1" {
		return 0, false
	}
	n, err := strconv.Atoi(s.text(dir, fmt.Sprintf("temp%d_input", i)))
	v := float64(n) / 1000
	return v, err == nil && v > 0 && v < 125
}

// find is the folder and number of a key.
func (s Sys) find(key, what string) (dir string, n int, ok bool) {
	name, in, _ := strings.Cut(key, "/")
	for _, c := range s.chips() {
		if c.key == name {
			n, err := strconv.Atoi(strings.TrimPrefix(in, what))
			return c.dir, n, err == nil
		}
	}
	return "", 0, false
}

// Percent is how much power a rule gives for a temperature.
func (r Rule) Percent(c float64) float64 {
	switch least := float64(r.Least); {
	case c <= float64(r.Cool):
		return least
	case c >= float64(r.Warm):
		return 100
	default:
		return least + (100-least)*(c-float64(r.Cool))/float64(r.Warm-r.Cool)
	}
}

// Keeper sets the fans by their rules, again and again.
type Keeper struct {
	Sys    Sys
	Before string // a folder in memory, which remembers how fans were set before
	// Drives is the warmest drive that is awake, or nothing if all sleep.
	Drives func() (celsius float64, some bool, err error)
	Log    func(string)

	last map[string]float64 // temperature by which a fan was set
	said map[string]string
}

const slack = 2 // degrees that it has to get cooler before a fan slows down

// Step sets all fans once. Whatever can't be read makes a fan run at full speed.
func (k *Keeper) Step(rules []Rule) {
	if k.last == nil {
		k.last, k.said = map[string]float64{}, map[string]string{}
	}
	for _, r := range rules {
		warm, why := k.warmest(r.By)
		if why == "" {
			if old, ok := k.last[r.Fan]; ok && warm < old && old-warm < slack {
				warm = old
			}
			k.last[r.Fan] = warm
		}
		p := 100.0
		if why == "" {
			p = r.Percent(warm)
		}
		if err := k.set(r.Fan, p); err != nil {
			why = err.Error()
		}
		if why != k.said[r.Fan] && k.Log != nil {
			if why != "" {
				k.Log(fmt.Sprintf("%s runs at full speed if possible: %s", cmp.Or(r.Name, r.Fan), why))
			} else {
				k.Log(cmp.Or(r.Name, r.Fan) + " follows its temperatures again")
			}
		}
		k.said[r.Fan] = why
	}
}

func (k *Keeper) warmest(by []string) (warm float64, why string) {
	for _, b := range by {
		if b == Drives {
			c, some, err := k.Drives()
			if err != nil {
				return 0, "the drives' temperatures can't be read: " + err.Error()
			}
			if some {
				warm = max(warm, c)
			}
			continue
		}
		dir, n, ok := k.Sys.find(b, "temp")
		if !ok {
			return 0, "the sensor " + b + " isn't there"
		}
		c, ok := k.Sys.celsius(dir, n)
		if !ok {
			return 0, "the sensor " + b + " says nothing"
		}
		warm = max(warm, c)
	}
	return warm, ""
}

func (k *Keeper) mark(key string) string {
	return filepath.Join(k.Before, strings.ReplaceAll(key, "/", "+"))
}

func (k *Keeper) set(key string, percent float64) error {
	dir, n, ok := k.Sys.find(key, "pwm")
	if !ok {
		return errors.New("the fan's connection isn't there")
	}
	pwm := filepath.Join(dir, fmt.Sprintf("pwm%d", n))
	mode := pwm + "_enable"
	if now := k.Sys.text(mode); now != "1" && now != "" {
		if _, err := os.Stat(k.mark(key)); os.IsNotExist(err) {
			if err := errors.Join(os.MkdirAll(k.Before, 0o700), os.WriteFile(k.mark(key), []byte(now), 0o600)); err != nil {
				return err
			}
		}
		if err := os.WriteFile(mode, []byte("1"), 0o644); err != nil {
			return fmt.Errorf("the board doesn't let go of it: %w", err)
		}
	}
	return os.WriteFile(pwm, []byte(strconv.Itoa(int(math.Round(percent*2.55)))), 0o644)
}

// Free gives all fans back to the board. Those that nobody looked after before run at full
// speed. It's also called when the service has crashed.
func (k *Keeper) Free(rules []Rule) error {
	var bad []error
	for _, r := range rules {
		dir, n, ok := k.Sys.find(r.Fan, "pwm")
		if !ok {
			continue
		}
		pwm := filepath.Join(dir, fmt.Sprintf("pwm%d", n))
		was, _ := os.ReadFile(k.mark(r.Fan))
		if err := os.WriteFile(pwm, []byte("255"), 0o644); err != nil { // first, in case the rest doesn't work
			bad = append(bad, err)
		}
		if len(was) > 0 {
			if err := os.WriteFile(pwm+"_enable", was, 0o644); err != nil {
				bad = append(bad, err)
				continue
			}
			os.Remove(k.mark(r.Fan))
		}
	}
	return errors.Join(bad...)
}

// Run follows the rules until stop is closed. alive is called after each round.
func (k *Keeper) Run(stop <-chan struct{}, rules []Rule, every time.Duration, alive func()) error {
	for t := time.NewTicker(every); ; {
		k.Step(rules)
		alive()
		select {
		case <-stop:
			return k.Free(rules)
		case <-t.C:
		}
	}
}
