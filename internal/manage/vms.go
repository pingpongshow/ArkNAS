package manage

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/disk"
	"arrayinspect/internal/guard"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/vm"
)

// MachineSeen is everything about one machine, to change it.
type MachineSeen struct {
	Machine vm.Machine `json:"machine"`
	Text    string     `json:"text"` // libvirt's whole description
	Risks   []string   `json:"risks"`
}

// MachineText is a whole description.
type MachineText struct {
	ID   string `json:"id,omitempty"` // empty for a new machine
	Text string `json:"text"`
	Look bool   `json:"look,omitempty"` // only says what it could do to the server
}

// Left are files that stayed when something was removed.
type Left struct {
	Files []string `json:"files"`
}

func vmRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	read, change := Right{Group: "vms"}, Right{Group: "vms", Change: true}
	seen := func(s *Server, id string) (any, error) {
		t, ok := s.VMs.Text(id)
		if !ok {
			return nil, rest.Fail(http.StatusNotFound, "unknown", "there is no such machine")
		}
		m, err := vm.Read(t)
		return MachineSeen{m, t, append([]string{}, vm.Risks(t)...)}, err
	}
	return append(vmMoreRoutes(), []Route{
		r("GET", "/vms", "All virtual machines, and whether they can run.", read, nil, vm.View{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.VMs.Look()
		}),
		r("GET", "/vms/settings", "The settings of all virtual machines.", read, nil, vm.Service{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.VMs.Settings(), nil
		}),
		r("PUT", "/vms/settings", "Changes them. What isn't given stays as it was.", change, vm.Service{}, vm.Service{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x := s.VMs.Settings()
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if x.End == "save" && x.End != s.VMs.Settings().End {
				if err := s.trying("Keeping the state of machines at shutdown"); err != nil {
					return nil, err
				}
			}
			if err := s.VMs.SetSettings(x); err != nil {
				return nil, refuse(err)
			}
			return s.VMs.Settings(), nil
		}),
		r("GET", "/vms/new", "A usual machine for a system, as a beginning. ?os= is one of /vms/systems, or template: and the name of an own template.", read, nil, vm.Machine{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x, err := s.VMs.Fresh(q.URL.Query().Get("os"))
			return x, refuse(err)
		}),
		r("GET", "/vms/devices", "The server's devices that a machine could have for itself.", read, nil, []vm.Device{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.devices()
		}),
		// The description may have the password of the machine's screen.
		r("GET", "/vms/machines/{id}", "One machine with its description.", change, nil, MachineSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return seen(s, q.PathValue("id"))
		}),
		r("PUT", "/vms/machines", "Makes a machine, or changes the one with this ID. Only what differs is changed in its description. If it runs, that counts from its next start. A disk with a size is made.", change, vm.Machine{}, MachineSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, w access.Who) (any, error) {
			var x vm.Machine
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.ownLines(x, w); err != nil {
				return nil, err
			}
			if err := s.Free(x); err != nil {
				return nil, err
			}
			x, err := s.VMs.Set(x)
			if err != nil {
				return nil, refuse(err)
			}
			return seen(s, x.ID)
		}),
		r("PUT", "/vms/text", "The same with a whole description in libvirt's format.", Right{Admin: true, Person: true}, MachineText{}, MachineSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var t MachineText
			if err := rest.Read(q, &t); err != nil {
				return nil, err
			}
			x, err := vm.Read(t.Text)
			if err != nil {
				return nil, refuse(err)
			}
			risks, err := vm.Judge(t.Text)
			if err != nil {
				return nil, refuse(err)
			}
			if err := s.Free(x); err != nil {
				return nil, err
			}
			if t.Look {
				return MachineSeen{x, t.Text, append([]string{}, risks...)}, nil
			}
			if x, err = s.VMs.SetText(t.ID, t.Text); err != nil {
				return nil, refuse(err)
			}
			return seen(s, x.ID)
		}),
		r("PUT", "/vms/machines/{id}/start", "Says whether a machine starts with the server, and in which order.", change, Arranged{}, Accepted{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x Arranged
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return Accepted{}, refuse(s.VMs.Arrange(q.PathValue("id"), x.Start, x.Order, x.Wait))
		}),
		r("GET", "/vms/machines/{id}/outside", "Whether programs on other computers, such as a VNC viewer, can use its screen.", change, nil, vm.Outside{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x, err := s.VMs.Outside(q.PathValue("id"))
			return x, refuse(err)
		}),
		r("PUT", "/vms/machines/{id}/outside", "Changes that at once. The port is from 5900 to 5999, and the password has 6 to 8 letters.", change, vm.Outside{}, Accepted{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x vm.Outside
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return Accepted{}, refuse(s.VMs.SetOutside(q.PathValue("id"), x))
		}),
		r("POST", "/vms/machines/{id}/{do}", "start, stop (asks the system in it to shut down), end (switches it off), restart, reset, pause, resume, save (hibernates it: its state is kept on the pool) or forget (that state).", change, nil, Accepted{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return Accepted{}, refuse(s.VMs.Do(q.PathValue("id"), q.PathValue("do")))
		}),
		r("DELETE", "/vms/machines/{id}", "Removes a machine that is off. Its virtual disks stay, except with ?disks=1.", change, nil, Left{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			left, err := s.VMs.Remove(q.PathValue("id"), q.URL.Query().Get("disks") == "1")
			return Left{append([]string{}, left...)}, refuse(err)
		}),
		r("GET", "/vms/machines/{id}/use", "How much it uses now. This takes about a second.", read, nil, vm.Load{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x, err := s.VMs.Use(q.PathValue("id"))
			return x, refuse(err)
		}),
		r("GET", "/vms/machines/{id}/screen", "Its screen, keyboard and mouse in VNC's language, over a WebSocket.", change, nil, nil, (*Server).screen),
	}...)
}

func (s *Server) screen(w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	c, err := s.VMs.Screen(q.PathValue("id"))
	if err != nil {
		return nil, refuse(err)
	}
	b, err := upgrade(w, q)
	if err != nil {
		c.Close()
		return nil, err
	}
	join(b, c, func() bool { _, err := s.allowed(q, Right{Group: "vms", Change: true}); return err == nil })
	return nil, nil
}

// disks are the kernel's names of those that the server uses.
func (s *Server) disks() ([]string, error) {
	var a api.Array
	var ps []api.Pool
	c := api.Dial(s.Storage)
	if err := c.Do("GET", "/array", nil, &a); err != nil {
		return nil, err // without this we don't know what the server needs
	}
	if err := c.Do("GET", "/pools", nil, &ps); err != nil {
		return nil, err
	}
	disks := vm.Mounted("/proc/self/mountinfo", "/sys")
	if s.Stick != nil { // it has all settings and keys, and isn't mounted
		n, err := s.Stick()
		if err != nil {
			return nil, err
		}
		disks = append(disks, n...)
	}
	for _, x := range a.Slots {
		disks = append(disks, x.Device)
	}
	if guard.Left() {
		ds, err := disk.Scan("/sys")
		if err != nil {
			return nil, err
		}
		for _, d := range ds {
			if guard.May(d.Name) != nil {
				disks = append(disks, d.Name)
			}
		}
	}
	for _, p := range ps {
		for _, d := range p.Drives {
			disks = append(disks, d.Device)
		}
	}
	return slices.DeleteFunc(disks, func(d string) bool { return d == "" }), nil
}

// used says whether the server uses the disk with this path itself.
func (s *Server) used(file string) (bool, error) {
	at, err := filepath.EvalSymlinks(file)
	if err != nil {
		return false, rest.Fail(http.StatusConflict, "refused", "there is no disk %s", file)
	}
	disks, err := s.disks()
	if err != nil {
		return false, err
	}
	name := filepath.Base(at)
	if !strings.HasPrefix(at, "/dev/") || strings.HasPrefix(name, "nmd") { // a disk of the array, seen through parity
		return true, nil
	}
	return slices.ContainsFunc(disks, func(d string) bool { return vm.Shared("/sys", d, name) }), nil
}

// devices are the server's, with why it needs some itself.
func (s *Server) devices() ([]vm.Device, error) { return s.hardware(vm.Devices) }

func (s *Server) hardware(list func(sys string, disks []string) []vm.Device) ([]vm.Device, error) {
	disks, err := s.disks()
	if err != nil {
		return nil, err
	}
	ds := list("/sys", disks)
	s.ups(ds)
	if v, err := s.VMs.Look(); err == nil {
		for _, m := range v.Machines {
			if t, ok := s.VMs.Text(m.ID); ok {
				x, _ := vm.Read(t)
				for i, d := range ds {
					if slices.Contains(x.PCI, d.ID) || slices.Contains(x.USB, d.ID) {
						ds[i].By = m.Name
					}
				}
			}
		}
	}
	return ds, nil
}

// Free refuses devices that the server needs itself.
func (s *Server) Free(x vm.Machine) error {
	for _, d := range x.Disks {
		if strings.HasPrefix(d.File, "/dev/") {
			if used, err := s.used(d.File); err != nil {
				return err
			} else if used {
				return rest.Fail(http.StatusConflict, "refused", "%s belongs to the server's storage", d.File)
			}
		}
	}
	for _, p := range x.PCI {
		if err := guard.MayGive(p); err != nil {
			return refuse(err)
		}
	}
	if len(x.PCI)+len(x.USB) == 0 {
		return nil
	}
	ds, err := s.devices()
	if err != nil {
		return err
	}
	for _, id := range append(slices.Clone(x.PCI), x.USB...) {
		for _, d := range ds {
			if d.ID == id && d.Busy != "" {
				return rest.Fail(http.StatusConflict, "refused", "%s can't be given to a machine: %s", d.Name, d.Busy)
			}
		}
	}
	return nil
}
