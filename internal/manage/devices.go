package manage

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/about"
	"arrayinspect/internal/access"
	"arrayinspect/internal/bootopt"
	"arrayinspect/internal/extra"
	"arrayinspect/internal/gear"
	"arrayinspect/internal/logview"
	"arrayinspect/internal/programs"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/vm"
)

// DiskAt is a drive by the kernel's name.
type DiskAt struct {
	Name  string `json:"name"` // "sda"
	Bytes uint64 `json:"bytes"`
	Model string `json:"model,omitempty"`
	Boot  bool   `json:"boot,omitempty"` // the server starts from it
}

// DevicesView is what is in the server and plugged into it.
type DevicesView struct {
	Devices []gear.Device  `json:"devices"`
	USB     []gear.USB     `json:"usb"`
	Nets    []gear.Net     `json:"nets"`
	Disks   []DiskAt       `json:"disks"`
	UPS     string         `json:"ups,omitempty"`   // the driver of the one that the server uses at USB
	Kept    []bootopt.Held `json:"kept"`            // for machines, from the next start on
	State   string         `json:"state,omitempty"` // as for the options of the start: "waiting", "trial", "failed" or "other"
	Why     string         `json:"why,omitempty"`
	Changes []gear.Change  `json:"changes"`         // since somebody last looked at them
	Board   string         `json:"board,omitempty"` // the former one, if it was changed
}

// Kept are the devices for machines, by their addresses.
type Kept struct {
	Devices []string `json:"devices"`
}

// DriverFault is what a driver reported since the start.
type DriverFault struct {
	Driver string `json:"driver"`
	Count  int    `json:"count"`
	Lines  []Line `json:"lines"` // the last ones
}

// DriversView is the kernel's drivers, and what was changed about them.
type DriversView struct {
	Kernel  string          `json:"kernel"`
	Drivers []gear.Driver   `json:"drivers"`
	Without []vm.Device     `json:"without"` // devices that should have a driver, and have none
	Faults  []DriverFault   `json:"faults"`
	Nvidia  *extra.View     `json:"nvidia,omitempty"`
	Off     []string        `json:"off"` // from the next start on
	Params  []bootopt.Param `json:"params"`
	State   string          `json:"state,omitempty"`
	Why     string          `json:"why,omitempty"`
	Old     []gear.Old      `json:"old"`           // from the stick of Unraid that was read
	SDR     *gear.SDRView   `json:"sdr,omitempty"` // the TV drivers of RTL2832 sticks, which the system keeps off
}

// SDRWish says whether the TV drivers of RTL2832 sticks may be loaded.
type SDRWish struct {
	TV bool `json:"tv"`
}

// DriverMore is one, with all its options.
type DriverMore struct {
	Params []gear.Param `json:"params"`
	File   string       `json:"file,omitempty"`
	By     string       `json:"author,omitempty"`
	Terms  string       `json:"licence,omitempty"`
}

// DriverWish changes which drivers are loaded and how.
type DriverWish struct {
	Off    []string        `json:"off"`
	Params []bootopt.Param `json:"params"`
}

// seenBefore is the file with the devices that somebody has seen.
type seenBefore struct {
	Board   string       `json:"board"`
	Devices []gear.Known `json:"devices"`
}

func (s *Server) knownFile() string { return filepath.Join(s.Config, "devices.json") }

func (s *Server) knownDevices() *seenBefore {
	b, err := os.ReadFile(s.knownFile())
	var k seenBefore
	if err != nil || json.Unmarshal(b, &k) != nil {
		return nil
	}
	return &k
}

func (s *Server) know(ds []gear.Device) error {
	b, err := json.Marshal(seenBefore{boardName(), gear.Remember(ds)})
	if err != nil {
		return err
	}
	if err := put(s.knownFile(), string(b)+"\n", 0o600); err != nil {
		return err
	}
	return s.Persist()
}

func boardName() string {
	a := about.Look("").Board
	return strings.TrimSpace(a.Maker + " " + a.Model)
}

func readWord(f string) string { b, _ := os.ReadFile(f); return strings.TrimSpace(string(b)) }

// cardSpeeds remembers what the tool said about a card as long as its speed stays.
var cardSpeeds struct {
	sync.Mutex
	was map[string]gear.Net
}

func (s *Server) netCards(ctx context.Context, ds []gear.Device) []gear.Net {
	out := []gear.Net{}
	if s.Network == nil {
		return out
	}
	v, err := s.Network.Look()
	if err != nil {
		return out
	}
	cardSpeeds.Lock()
	defer cardSpeeds.Unlock()
	if cardSpeeds.was == nil {
		cardSpeeds.was = map[string]gear.Net{}
	}
	for _, c := range v.Cards {
		n := gear.Net{Name: c.Name, Model: c.Model, Plug: c.Plug, WiFi: c.WiFi, Mbit: c.Mbit}
		for _, d := range ds {
			if slices.Contains(d.Nets, c.Name) {
				n.At, n.Driver = d.ID, d.Runs
			}
		}
		if n.Driver == "" {
			if at, err := filepath.EvalSymlinks("/sys/class/net/" + c.Name + "/device/driver"); err == nil {
				n.Driver = filepath.Base(at)
			}
		}
		if !c.WiFi {
			key := fmt.Sprint(c.Name, c.MAC, c.Plug, c.Mbit)
			if o, ok := cardSpeeds.was[key]; ok {
				n.Most, n.Other, n.Slow = o.Most, o.Other, o.Slow
			} else if b, err := exec.CommandContext(ctx, "ethtool", c.Name).Output(); err == nil {
				n.Ethtool(string(b))
				cardSpeeds.was[key] = n
			}
		}
		out = append(out, n)
	}
	return out
}

func (s *Server) diskList() []DiskAt {
	out := []DiskAt{}
	var boot []string
	if s.Stick != nil {
		ns, _ := s.Stick()
		for _, n := range ns {
			boot = append(boot, vm.Whole("/sys", n))
		}
	}
	bs, _ := filepath.Glob("/sys/class/block/*/device")
	for _, b := range bs {
		n := filepath.Base(filepath.Dir(b))
		size, _ := strconv.ParseUint(readWord("/sys/class/block/"+n+"/size"), 10, 64)
		out = append(out, DiskAt{n, size * 512, readWord(b + "/model"), slices.Contains(boot, n)})
	}
	return out
}

func (s *Server) gear() ([]gear.Device, []gear.USB, error) {
	all, err := s.hardware(vm.All)
	if err != nil {
		return nil, nil, err
	}
	return gear.Look("/sys", all), gear.Tree("/sys", all), nil
}

func (s *Server) devicesView(ctx context.Context) (DevicesView, error) {
	ds, usb, err := s.gear()
	if err != nil {
		return DevicesView{}, refuse(err)
	}
	b := s.Boot.See(ctx)
	v := DevicesView{Devices: ds, USB: usb, Nets: s.netCards(ctx, ds), Disks: s.diskList(), Kept: b.Settings.Devices, State: b.State, Why: b.Why, Changes: []gear.Change{}}
	if s.UPS != nil {
		if u := s.UPS.View(); u.Settings.Mode == "usb" {
			v.UPS = cmp.Or(u.Settings.Driver, "usbhid-ups")
		}
	}
	if k := s.knownDevices(); k != nil {
		if now := boardName(); k.Board != now && k.Board != "" && now != "" {
			v.Board = k.Board
		} else {
			v.Changes = gear.Changes(k.Devices, gear.Remember(ds))
		}
	}
	return v, nil
}

func (s *Server) driversView(ctx context.Context) (DriversView, error) {
	ds, usb, err := s.gear()
	if err != nil {
		return DriversView{}, refuse(err)
	}
	b := s.Boot.See(ctx)
	v := DriversView{Kernel: readWord("/proc/sys/kernel/osrelease"), Drivers: gear.Drivers(programs.Drivers("/proc", "/sys", programs.Info), ds, usb), Without: []vm.Device{}, Faults: []DriverFault{},
		Off: append([]string{}, b.Settings.Off...), Params: append([]bootopt.Param{}, b.Settings.Params...), State: b.State, Why: b.Why, Old: s.oldDrivers(b.Settings)}
	names, ats := map[string]bool{}, map[string]string{}
	for i, d := range v.Drivers {
		names[d.Name] = true
		v.Drivers[i].Off = slices.Contains(v.Off, d.Name)
		v.Drivers[i].Set = slices.ContainsFunc(v.Params, func(p bootopt.Param) bool { return p.Driver == d.Name })
	}
	for _, d := range ds {
		if d.Runs != "" {
			ats[d.ID] = strings.ReplaceAll(d.Runs, "-", "_")
		} else if d.Sort != "board" {
			v.Without = append(v.Without, d.Device)
		}
	}
	if ls, err := lately(ctx, "-k", "-p", "3", "-n", "500"); err == nil {
		for _, l := range ls {
			l = logview.Plain(l)
			n := gear.Blames(l.Text, names, ats)
			if l.Level > 3 || n == "" {
				continue
			}
			i := slices.IndexFunc(v.Faults, func(f DriverFault) bool { return f.Driver == n })
			if i < 0 {
				i = len(v.Faults)
				v.Faults = append(v.Faults, DriverFault{Driver: n})
			}
			f := &v.Faults[i]
			f.Count++
			if f.Lines = append(f.Lines, l); len(f.Lines) > 5 {
				f.Lines = f.Lines[1:]
			}
		}
	}
	if s.SDR != nil {
		x := s.SDR.View()
		v.SDR = &x
	}
	if s.Extra != nil {
		if x := s.Extra.View(); x.State != "none" {
			v.Nvidia = &x
		}
	}
	return v, nil
}

// oldDrivers are settings for drivers in what was read from a stick of Unraid.
func (s *Server) oldDrivers(now bootopt.Settings) []gear.Old {
	out := []gear.Old{}
	for _, dir := range []string{"modprobe.d", "config/modprobe.d"} {
		fs, _ := filepath.Glob(filepath.Join(s.oldDir(), dir, "*.conf"))
		for _, f := range fs {
			b, err := os.ReadFile(f)
			if err != nil || len(b) > 1<<20 {
				continue
			}
			for _, o := range gear.Modprobe(string(b)) {
				o.Done = o.Off && slices.Contains(now.Off, o.Driver) || o.Name != "" && slices.Contains(now.Params, bootopt.Param{Driver: o.Driver, Name: o.Name, Value: o.Value})
				if !slices.Contains(out, o) {
					out = append(out, o)
				}
			}
		}
	}
	return out
}

// changeDrivers lets the next start try other drivers.
func (s *Server) changeDrivers(ctx context.Context, x DriverWish) error {
	b := s.Boot.See(ctx)
	if len(x.Off) > 0 {
		ds, usb, err := s.gear()
		if err != nil {
			return err
		}
		all := gear.Drivers(programs.Drivers("/proc", "/sys", func([]string) string { return "" }), ds, usb)
		for i, n := range x.Off {
			n = strings.ReplaceAll(strings.TrimSpace(n), "-", "_")
			x.Off[i] = n
			if slices.Contains(b.Settings.Off, n) {
				continue
			}
			if j := slices.IndexFunc(all, func(d gear.Driver) bool { return d.Name == n }); j >= 0 && all[j].Needed != "" {
				return fmt.Errorf("%s has to stay: %s", n, all[j].Needed)
			} else if gear.Vital(n) {
				return fmt.Errorf("%s has to stay: the server needs it", n)
			}
		}
	}
	set := b.Settings
	set.Off, set.Params = x.Off, x.Params
	return s.Boot.Set(ctx, set)
}

func deviceRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, *http.Request) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return do(s, q)
		}}
	}
	see := Right{Group: "system", Person: true, Admin: true}
	view := func(s *Server, q *http.Request) (any, error) { return s.devicesView(q.Context()) }
	return []Route{
		r("GET", "/system/devices", "Everything that is in the server and plugged into it: how it's connected, what uses it, and what was changed since somebody last looked.", see, nil, DevicesView{}, view),
		r("PUT", "/system/devices/kept", "Chooses the devices that no driver of the server touches, so that machines can have them. All others of their groups are kept too. It counts from the next start on.", commander, Kept{}, DevicesView{}, func(s *Server, q *http.Request) (any, error) {
			var x Kept
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			set := s.Boot.See(q.Context()).Settings
			was := set.Devices
			set.Devices = nil
			for _, at := range x.Devices {
				h := bootopt.Held{At: at}
				if i := slices.IndexFunc(was, func(o bootopt.Held) bool { return o.At == at }); i >= 0 {
					h = was[i]
				}
				set.Devices = append(set.Devices, h)
			}
			if err := s.hold(&set); err != nil {
				return nil, refuse(err)
			}
			if err := s.Boot.Set(q.Context(), set); err != nil {
				return nil, refuse(err)
			}
			return view(s, q)
		}),
		r("POST", "/system/devices/seen", "Remembers the present devices. The list of changes begins anew.", Right{Group: "system", Change: true}, nil, DevicesView{}, func(s *Server, q *http.Request) (any, error) {
			ds, _, err := s.gear()
			if err == nil {
				err = s.know(ds)
			}
			if err != nil {
				return nil, refuse(err)
			}
			return view(s, q)
		}),
		r("POST", "/system/devices/{id}/reset", "Resets a device that nothing uses, as if it had been switched off and on.", commander, nil, Accepted{}, func(s *Server, q *http.Request) (any, error) {
			ds, _, err := s.gear()
			if err != nil {
				return nil, refuse(err)
			}
			for _, d := range ds {
				if d.ID != q.PathValue("id") {
					continue
				}
				if !d.Reset || d.Runs != "" && d.Runs != "vfio-pci" {
					return nil, refuse(fmt.Errorf("%s can't be reset now, because a driver uses it or it can't do that", d.Name))
				}
				if d.By != "" {
					if v, err := s.VMs.Look(); err != nil || slices.ContainsFunc(v.Machines, func(m vm.Seen) bool { return m.Name == d.By && m.State != "stopped" }) {
						return nil, refuse(fmt.Errorf("%s uses it. Switch the machine off first", d.By))
					}
				}
				return Accepted{}, refuse(os.WriteFile(filepath.Join("/sys/bus/pci/devices", d.ID, "reset"), []byte("1"), 0o200))
			}
			return nil, rest.Fail(http.StatusNotFound, "unknown", "there is no such device")
		}),
		r("GET", "/system/drivers", "The kernel's drivers, what each is for in this server, and what they reported.", see, nil, DriversView{}, func(s *Server, q *http.Request) (any, error) { return s.driversView(q.Context()) }),
		r("GET", "/system/drivers/{name}", "The options that one has, with their present values.", see, nil, DriverMore{}, func(_ *Server, q *http.Request) (any, error) {
			n := q.PathValue("name")
			if strings.HasPrefix(n, "-") || strings.ContainsAny(n, "/ \n") {
				return nil, rest.Invalid("there is no such driver")
			}
			info := gear.ModInfo(n)
			x := DriverMore{Params: gear.Params("/sys", strings.ReplaceAll(n, "-", "_"), info)}
			for _, l := range strings.Split(info, "\n") {
				k, v, _ := strings.Cut(l, ":")
				v = strings.TrimSpace(v)
				switch {
				case k == "filename":
					x.File = v
				case k == "license":
					x.Terms = v
				case k == "author" && x.By == "":
					x.By = v
				}
			}
			return x, nil
		}),
		r("PUT", "/system/drivers", "Chooses drivers that aren't loaded, and options for others. The next start tries it, and if the server doesn't run well, the former ones are used again.", commander, DriverWish{}, DriversView{}, func(s *Server, q *http.Request) (any, error) {
			var x DriverWish
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.changeDrivers(q.Context(), x); err != nil {
				return nil, refuse(err)
			}
			return s.driversView(q.Context())
		}),
		r("PUT", "/system/drivers/sdr", "Lets the kernel's TV drivers take RTL2832 sticks again, or keeps them off, as usual. Off, programs in containers can use such a stick as a radio. It counts at once, as far as no program uses the drivers.", commander, SDRWish{}, DriversView{}, func(s *Server, q *http.Request) (any, error) {
			var x SDRWish
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if s.SDR == nil {
				return nil, rest.Fail(http.StatusNotFound, "unknown", "this can't be changed here")
			}
			changed, err := s.SDR.Set(x.TV)
			if err == nil && changed {
				err = s.Persist()
			}
			if err != nil {
				return nil, refuse(err)
			}
			return s.driversView(q.Context())
		}),
	}
}

// remember keeps the devices that are there when the server is new, so that later changes show.
func (s *Server) remember() {
	if s.Config == "" || s.knownDevices() != nil || time.Since(begun) < 3*time.Minute {
		return
	}
	if ds, _, err := s.gear(); err == nil && len(ds) > 0 {
		s.know(ds)
	}
}

var begun = time.Now()
