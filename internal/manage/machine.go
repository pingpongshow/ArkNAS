package manage

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/bays"
	"arrayinspect/internal/cooling"
	"arrayinspect/internal/idle"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/task"
	"arrayinspect/internal/tune"
)

// CoolingView is all temperatures and fans of the computer, and how fans are set.
type CoolingView struct {
	Sensors  []cooling.Sensor `json:"sensors"`
	Fans     []cooling.Fan    `json:"fans"`
	Rules    []cooling.Rule   `json:"rules"`
	Chips    []string         `json:"chips"`            // drivers that were found
	Warmest  *int             `json:"drives,omitempty"` // the warmest drive that is awake
	Running  bool             `json:"running"`          // fans are set by the rules
	Settings string           `json:"problem,omitempty"`
}

// CoolingSet changes the rules.
type CoolingSet struct {
	Rules []cooling.Rule `json:"rules"`
}

// Cooler looks after temperatures and fans. What sets the fans is a service of its own, so
// that it goes on whatever happens to this one.
type Cooler struct {
	File    string
	Sys     cooling.Sys
	Persist func() error
	// Service starts it anew, or ends it.
	Service func(on bool) error
	Running func() bool

	mu sync.Mutex
}

func (c *Cooler) set(s cooling.Settings) error {
	if err := s.Valid(); err != nil {
		return err
	}
	b, err := toml.Marshal(s)
	if err != nil {
		return err
	}
	old, e := os.ReadFile(c.File)
	if err := put(c.File, string(b), 0o600); err != nil {
		return err
	}
	if err := c.Persist(); err != nil {
		if e == nil {
			return errors.Join(err, put(c.File, string(old), 0o600))
		}
		return errors.Join(err, os.Remove(c.File))
	}
	return c.Service(len(s.Rules) > 0 || len(s.Chips) > 0)
}

// Begin starts the service with the server, if there is anything to do for it.
func (c *Cooler) Begin() error {
	s, err := cooling.Load(c.File)
	if err != nil {
		return err
	}
	if len(s.Rules) == 0 && len(s.Chips) == 0 || c.Running() {
		return nil
	}
	return c.Service(true)
}

// FindSensors is the task that looks for chips on the motherboard.
const FindSensors = "find sensors"

// FindTask does that.
func (s *Server) FindTask(ctx context.Context, _ task.Task, step task.Step) error {
	step("Trying the drivers for sensors", 0, 0)
	found, err := cooling.Find(ctx, s.Cooler.Sys)
	if err != nil {
		return err
	}
	s.Cooler.mu.Lock()
	defer s.Cooler.mu.Unlock()
	x, err := cooling.Load(s.Cooler.File)
	if err != nil {
		return err
	}
	board := s.Cooler.Sys.Board()
	if slices.Equal(x.Chips, found) && x.Board == board {
		return nil
	}
	x.Chips, x.Board = found, board
	return s.Cooler.set(x)
}

// Unsearched says whether the sensors of this motherboard haven't been looked for yet: on a
// new server, or after the disks moved to another computer.
func (c *Cooler) Unsearched() bool {
	x, err := cooling.Load(c.File)
	return err == nil && x.Board != c.Sys.Board()
}

func (s *Server) cooling(http.ResponseWriter, *http.Request, access.Who) (any, error) {
	v := CoolingView{Rules: []cooling.Rule{}, Chips: []string{}, Running: s.Cooler.Running()}
	v.Sensors, v.Fans = s.Cooler.Sys.Look()
	x, err := cooling.Load(s.Cooler.File)
	if err != nil {
		v.Settings = err.Error()
	}
	v.Rules, v.Chips = append(v.Rules, x.Rules...), append(v.Chips, x.Chips...)
	var ds []api.Drive
	if s.api.Do("GET", "/drives", nil, &ds) == nil {
		if c, some, _ := Warmest(ds); some {
			n := int(c)
			v.Warmest = &n
		}
	}
	return v, nil
}

// Warmest is the warmest drive that is awake. If some are awake, but none says how warm it
// is, that's a mistake and not a cool drive.
func Warmest(ds []api.Drive) (c float64, some bool, err error) {
	awake := false
	for _, d := range ds {
		if d.Power == "sleeping" {
			continue
		}
		awake = awake || d.Kind != "" && !d.Silent
		if d.Celsius > 0 {
			some, c = true, max(c, float64(d.Celsius))
		}
	}
	if awake && !some {
		return 0, false, errors.New("no drive says how warm it is")
	}
	return c, some, nil
}

func coolingFacts(c *Cooler, add func(key string, l notify.Level, title, text, do, page string)) {
	temps, fans := c.Sys.Look()
	for _, t := range temps {
		if t.Celsius != nil && t.High > 0 && *t.Celsius >= t.High-2 {
			add("server:hot "+t.Key, notify.Urgent, t.Name+" is too hot", fmt.Sprintf("It has %.0f °C, and its limit is %.0f °C.", *t.Celsius, t.High), "Look whether the fans turn and nothing is full of dust", "/settings/cooling")
		}
	}
	x, err := cooling.Load(c.File)
	if err != nil {
		add("server:fans", notify.Warning, "Fans aren't set by your rules", err.Error(), "Until then, the motherboard looks after them", "/settings/cooling")
		return
	}
	if len(x.Rules) > 0 && !c.Running() {
		add("server:fans", notify.Warning, "Fans aren't set by your rules", "The service for that doesn't run.", "Until then, the motherboard looks after them, or they run at full speed", "/settings/cooling")
	}
	for _, r := range x.Rules {
		for _, f := range fans {
			if f.Key == r.Fan && f.RPM != nil && *f.RPM == 0 && f.Percent >= 40 {
				add("server:fan "+f.Key, notify.Urgent, "A fan stands still", fmt.Sprintf("%s gets %.0f percent power and doesn't turn.", name(r.Name, f.Name), f.Percent), "Look whether something blocks it, or whether it's plugged in", "/settings/cooling")
			}
		}
	}
}

func name(own, usual string) string {
	if own != "" {
		return own
	}
	return usual
}

// Working says what the server does that sleep would interrupt.
func (s *Server) Working() []string {
	out := []string{}
	var a api.Array
	if err := s.api.Do("GET", "/array", nil, &a); err != nil {
		out = append(out, "the storage service doesn't answer")
	} else if a.Busy || a.Work != nil || len(a.Jobs) > 0 {
		out = append(out, "the array is working, such as on a parity check")
	}
	var m api.Mover
	if s.api.Do("GET", "/mover", nil, &m) == nil && m.Now != nil {
		out = append(out, "the mover is running")
	}
	for _, t := range s.Tasks.List() {
		if t.State == task.Running || t.State == task.Waiting {
			out = append(out, "a task is being done: "+t.Kind)
			break
		}
	}
	if s.Files.Busy() {
		out = append(out, "files are being copied")
	}
	if v, err := s.VMs.Look(); err == nil {
		for _, x := range v.Machines {
			if x.State != "stopped" && x.State != "saved" {
				out = append(out, "the virtual machine "+x.Name+" is running")
				break
			}
		}
	}
	for _, x := range s.Scripts.List() {
		if x.Running {
			out = append(out, "the script "+x.Name+" is running")
			break
		}
	}
	if s.Lines.Some() {
		out = append(out, "a terminal is open")
	}
	if l, _ := filepath.Glob("/run/systemd/sessions/*"); len(l) > 0 {
		out = append(out, "somebody is signed in at the server's screen or with SSH")
	}
	return out
}

func machineRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	read, change := Right{Group: "system"}, Right{Group: "system", Change: true}
	sleeps := func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
		return s.Idle.Look(), nil
	}
	seeBays := func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) { return s.bays() }
	seeTune := func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
		return s.tuning(), nil
	}
	storage, changeStorage := Right{Group: "storage"}, Right{Group: "storage", Change: true}
	return []Route{
		r("GET", "/system/bays", "Which drive is in which bay of the case, and where it's plugged in.", storage, nil, BayView{}, seeBays),
		r("PUT", "/system/bays", "Changes the map of the bays.", changeStorage, bays.Settings{}, BayView{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x bays.Settings
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.Bays.Save(x); err != nil {
				return nil, refuse(err)
			}
			return s.bays()
		}),
		r("POST", "/system/bays/light", "Lets a drive blink for two minutes, or ends that. Nothing on it is changed.", changeStorage, Blink{}, BayView{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x Blink
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			var ds []api.Drive
			if err := s.api.Do("GET", "/drives", nil, &ds); err != nil {
				return nil, err
			}
			i := slices.IndexFunc(ds, func(d api.Drive) bool { return d.ID == x.Drive })
			if i < 0 {
				return nil, rest.Fail(http.StatusNotFound, "unknown", "this drive isn't connected")
			}
			if err := s.Bays.Light(ds[i].Device, x.On); err != nil {
				return nil, refuse(err)
			}
			return s.bays()
		}),
		r("GET", "/system/tuning", "How much of the memory may wait to be written, and settings for fast networks.", read, nil, Tuning{}, seeTune),
		r("PUT", "/system/tuning", "Changes these. Zero and nothing mean what the system does by itself.", change, tune.Settings{}, Tuning{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x tune.Settings
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.Tune.Set(x); err != nil {
				return nil, refuse(err)
			}
			return s.tuning(), nil
		}),
		r("GET", "/system/cooling", "Temperatures and fans of the computer, and how fast fans turn.", read, nil, CoolingView{}, (*Server).cooling),
		r("PUT", "/system/cooling", "Sets by which temperatures fans turn. Those without a rule stay with the motherboard. Whenever a temperature can't be read, a fan runs at full speed.", change, CoolingSet{}, CoolingView{}, func(s *Server, w http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			var x CoolingSet
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			s.Cooler.mu.Lock()
			old, err := cooling.Load(s.Cooler.File)
			if err == nil || len(x.Rules) > 0 {
				old.Rules = x.Rules
				err = s.Cooler.set(old)
			}
			s.Cooler.mu.Unlock()
			if err != nil {
				return nil, refuse(err)
			}
			return s.cooling(w, q, who)
		}),
		r("POST", "/system/cooling/find", "Looks for chips on the motherboard that know temperatures and fans.", change, nil, Accepted{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, who access.Who) (any, error) {
			return accept(s.Tasks.Add(FindSensors, "sensors", who.Name, nil))
		}),
		r("GET", "/system/sleep", "Whether the server can sleep, and what wakes it. It never sleeps by itself.", read, nil, idle.View{}, sleeps),
		r("PUT", "/system/sleep", "Changes that. What isn't given stays as it was.", change, idle.Settings{}, idle.View{}, func(s *Server, w http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			x := s.Idle.Settings()
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.Idle.Set(x); err != nil {
				return nil, refuse(err)
			}
			return sleeps(s, w, q, who)
		}),
		r("POST", "/system/sleep", "Lets the server sleep now. Nothing is stopped: it goes on where it was when it wakes.", change, nil, nil, func(s *Server, w http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			if err := s.busy(); err != nil {
				return nil, err
			}
			if !s.Idle.Look().Can {
				return nil, rest.Fail(http.StatusConflict, "refused", "this computer can't sleep in a way that Linux knows")
			}
			time.AfterFunc(time.Second, func() { s.Idle.Sleep() }) // the answer goes out first
			w.WriteHeader(http.StatusAccepted)
			return nil, nil
		}),
	}
}

// BayDrive is where a connected drive is.
type BayDrive struct {
	ID     string `json:"id"`
	Device string `json:"device"`
	Lit    bool   `json:"lit,omitempty"`
	bays.Place
}

// BayView is the map of the case.
type BayView struct {
	bays.Settings
	Connected []BayDrive `json:"connected"`
}

// Blink asks for a drive's light.
type Blink struct {
	Drive string `json:"drive"` // its model and serial number
	On    bool   `json:"on"`
}

func (s *Server) bays() (any, error) {
	x, err := s.Bays.Load()
	if err != nil {
		return nil, err
	}
	v := BayView{Settings: x, Connected: []BayDrive{}}
	if v.Notes == nil {
		v.Notes = map[string]string{}
	}
	var ds []api.Drive
	if err := s.api.Do("GET", "/drives", nil, &ds); err != nil {
		return nil, err
	}
	places, lit := s.Bays.Places(), s.Bays.Lit()
	for _, d := range ds {
		v.Connected = append(v.Connected, BayDrive{d.ID, d.Device, slices.Contains(lit, d.Device), places[d.Device]})
	}
	return v, nil
}

// Tuning is the settings for the kernel, and the cards that there are.
type Tuning struct {
	tune.Settings
	Cards []string `json:"cards"`
}

func (s *Server) tuning() Tuning {
	return Tuning{s.Tune.Get(), append([]string{}, s.Tune.Cards()...)}
}
