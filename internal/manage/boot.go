package manage

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"arrayinspect/internal/access"
	"arrayinspect/internal/bootopt"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/vm"
)

// BootView is how the server starts, and what could be kept for machines.
type BootView struct {
	bootopt.View
	Devices []vm.Device `json:"devices"`
	Unknown string      `json:"unknown,omitempty"` // why the devices can't be listed now
}

// CoreRow is a container or machine, and the threads it may use.
type CoreRow struct {
	Kind    string `json:"kind"` // "container" or "vm"
	ID      string `json:"id"`   // a container's name, or a machine's own number
	Name    string `json:"name"`
	Threads string `json:"threads"`        // such as "2-5". Empty is any that isn't reserved
	CPUs    int    `json:"cpus,omitempty"` // how many a machine sees
	Running bool   `json:"running"`
}

// CoreView is the whole grid.
type CoreView struct {
	Cores    []bootopt.Core `json:"cores"`
	Reserved string         `json:"reserved"` // which the server itself doesn't use now
	Coming   string         `json:"coming"`   // from the next start on
	Rows     []CoreRow      `json:"rows"`
}

// Cores changes some rows. Only their kind, ID and threads count.
type Cores struct {
	Rows []CoreRow `json:"rows"`
	// Kept are the threads that the server itself doesn't use from its next start on. Without
	// this they stay as they are.
	Kept *string `json:"kept,omitempty"`
}

// BootLine is with what the kernel would be started.
type BootLine struct {
	Line string `json:"line"`
	Bad  string `json:"error,omitempty"` // why that isn't possible
}

// SnapshotAsk makes a snapshot of a machine.
type SnapshotAsk struct {
	Name    string `json:"name"`
	Comment string `json:"comment"`
	Whole   bool   `json:"whole"` // copy the disks completely, if the filesystem can't share their data
}

func bootRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, func(s *Server, _ http.ResponseWriter, q *http.Request, w access.Who) (any, error) {
			return do(s, q, w)
		}}
	}
	see, vms := Right{Group: "system", Person: true, Admin: true}, Right{Group: "vms", Change: true}
	view := func(s *Server, q *http.Request) (any, error) {
		v := BootView{View: s.Boot.See(q.Context()), Devices: []vm.Device{}}
		ds, err := s.hardware(vm.Devices)
		if err != nil {
			v.Unknown = err.Error()
		}
		v.Devices = append(v.Devices, slices.DeleteFunc(ds, func(d vm.Device) bool { return d.Kind != "pci" })...)
		return v, nil
	}
	snaps := func(s *Server, q *http.Request, err error) (any, error) {
		if errors.Is(err, vm.ErrWhole) {
			return nil, rest.Fail(http.StatusConflict, "whole", "%v", err)
		} else if err != nil {
			return nil, refuse(err)
		}
		l, err := s.VMs.Snapshots(q.PathValue("id"))
		if err != nil {
			return nil, refuse(err)
		}
		return l, nil
	}
	return []Route{
		r("GET", "/system/boot", "The options with which the server starts, and the cores and devices that are kept for machines.", see, nil, BootView{}, func(s *Server, q *http.Request, _ access.Who) (any, error) { return view(s, q) }),
		r("PUT", "/system/boot", "Changes them. The next start tries them, and if it doesn't work, the former ones are used again.", commander, bootopt.Settings{}, BootView{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			var x bootopt.Settings
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.hold(&x); err != nil {
				return nil, refuse(err)
			}
			if err := s.Boot.Set(q.Context(), x); err != nil {
				return nil, refuse(err)
			}
			return view(s, q)
		}),
		r("POST", "/system/boot/look", "Says what the kernel would get with these settings. Nothing is changed.", see, bootopt.Settings{}, BootLine{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			var x bootopt.Settings
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			err := s.hold(&x)
			l := BootLine{}
			if err == nil {
				l.Line, err = s.Boot.Try(x)
			}
			if err != nil {
				l.Bad = err.Error()
			}
			return l, nil
		}),
		r("PUT", "/system/boot/menu", "How long the menu at the start waits, and whether it starts the server in safe mode then.", commander, bootopt.Menu{}, BootView{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			var x bootopt.Menu
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.Boot.SetMenu(q.Context(), x); err != nil {
				return nil, refuse(err)
			}
			return view(s, q)
		}),
		r("GET", "/system/cores", "Which containers and machines may use which threads of the processor.", see, nil, CoreView{}, func(s *Server, q *http.Request, _ access.Who) (any, error) { return s.cores(q) }),
		r("PUT", "/system/cores", "Changes that for some of them. Containers are made anew with it, and machines use it from their next start on.", commander, Cores{}, CoreView{}, func(s *Server, q *http.Request, w access.Who) (any, error) {
			var x Cores
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if x.Kept != nil { // first, because it can be refused as a whole
				if err := s.keepCores(q, *x.Kept); err != nil {
					return nil, refuse(err)
				}
			}
			if err := s.pin(x.Rows, w.Name); err != nil {
				return nil, refuse(err)
			}
			return s.cores(q)
		}),
		r("GET", "/vms/machines/{id}/snapshots", "The snapshots of a machine, the newest first.", Right{Group: "vms"}, nil, vm.Snapshots{}, func(s *Server, q *http.Request, _ access.Who) (any, error) { return snaps(s, q, nil) }),
		r("POST", "/vms/machines/{id}/snapshots", "Makes one. A machine that runs stands still for a moment.", vms, SnapshotAsk{}, vm.Snapshots{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			var x SnapshotAsk
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return snaps(s, q, s.VMs.TakeSnapshot(q.PathValue("id"), x.Name, x.Comment, x.Whole))
		}),
		r("POST", "/vms/machines/{id}/snapshots/{name}/back", "Makes a machine that is off as it was then. What its disks have now is lost.", vms, nil, vm.Snapshots{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			return snaps(s, q, s.VMs.BackTo(q.PathValue("id"), q.PathValue("name")))
		}),
		r("DELETE", "/vms/machines/{id}/snapshots/{name}", "Removes a snapshot. The machine stays as it is.", vms, nil, vm.Snapshots{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			return snaps(s, q, s.VMs.DropSnapshot(q.PathValue("id"), q.PathValue("name")))
		}),
	}
}

// hold checks the devices that are to be kept, and takes all others of their groups too.
func (s *Server) hold(x *bootopt.Settings) error {
	if len(x.Devices) == 0 {
		return nil
	}
	ds, err := s.hardware(vm.Devices)
	if err != nil {
		return err
	}
	var all []bootopt.Held
	for _, h := range x.Devices {
		i := slices.IndexFunc(ds, func(d vm.Device) bool { return d.ID == h.At && d.Kind == "pci" })
		if i < 0 {
			return fmt.Errorf("there is no device at %s now", h.At)
		}
		for _, d := range ds {
			if d.Kind != "pci" || d.ID != h.At && (d.Group == "" || d.Group != ds[i].Group) {
				continue
			}
			if d.Busy != "" {
				return fmt.Errorf("%s can't be kept for a machine: %s", d.Name, d.Busy)
			}
			if n := (bootopt.Held{At: d.ID, Is: d.Is}); !slices.Contains(all, n) {
				all = append(all, n)
			}
		}
	}
	x.Devices = all
	return nil
}

func (s *Server) cores(q *http.Request) (any, error) {
	v := CoreView{Cores: s.Boot.Cores(), Reserved: s.Boot.Reserved(), Rows: []CoreRow{}}
	if b := s.Boot.See(q.Context()); b.State != "failed" {
		v.Coming = b.Settings.Cores
	}
	if d, err := s.Docker.Look(q.Context(), ""); err == nil {
		for _, a := range d.Apps {
			if x, ok := s.Docker.App(a.Name); ok && a.App {
				v.Rows = append(v.Rows, CoreRow{Kind: "container", ID: a.Name, Name: a.Name, Threads: x.CPUs, Running: a.State == "running"})
			}
		}
	}
	if l, err := s.VMs.Look(); err == nil {
		for _, m := range l.Machines {
			if t, ok := s.VMs.Text(m.ID); ok {
				x, _ := vm.Read(t)
				v.Rows = append(v.Rows, CoreRow{Kind: "vm", ID: m.ID, Name: m.Name, Threads: x.Pinned, CPUs: x.CPUs, Running: m.State != "stopped" && m.State != "waiting" && m.State != "saved"})
			}
		}
	}
	return v, nil
}

// keepCores changes which threads the server itself doesn't use from its next start on. The
// other options stay.
func (s *Server) keepCores(q *http.Request, threads string) error {
	ts, err := bootopt.Threads(threads)
	if err != nil {
		return err
	}
	v := s.Boot.See(q.Context())
	x := v.Settings
	if x.Cores == bootopt.List(ts) {
		return nil
	}
	if v.State == "failed" { // they would be tried again together with this
		return errors.New("the server didn't run well with your last boot options. Change or remove them on the page Boot options first")
	}
	x.Cores = bootopt.List(ts)
	return s.Boot.Set(q.Context(), x)
}

// pin changes the threads of containers and machines. All are checked before the first one
// is changed.
func (s *Server) pin(rows []CoreRow, by string) error {
	last := -1
	for _, c := range s.Boot.Cores() {
		last = max(last, slices.Max(c.Threads))
	}
	for i, r := range rows {
		ts, err := bootopt.Threads(r.Threads)
		if err != nil {
			return err
		}
		if len(ts) > 0 && ts[len(ts)-1] > last {
			return fmt.Errorf("this processor has no thread %d", ts[len(ts)-1])
		}
		rows[i].Threads = bootopt.List(ts)
		ok := false
		switch r.Kind {
		case "container":
			_, ok = s.Docker.App(r.ID)
		case "vm":
			_, ok = s.VMs.Text(r.ID)
		}
		if !ok {
			return fmt.Errorf("there is no %s %s", strings.Replace(r.Kind, "vm", "machine", 1), r.ID)
		}
	}
	for _, r := range rows {
		if r.Kind == "container" {
			a, _ := s.Docker.App(r.ID)
			if a.CPUs == r.Threads {
				continue
			}
			a.CPUs = r.Threads
			if _, err := s.Docker.SetApp(r.ID, a, by); err != nil {
				return fmt.Errorf("%s: %w", r.ID, err)
			}
			continue
		}
		t, _ := s.VMs.Text(r.ID)
		x, err := vm.Read(t)
		if err != nil {
			return err
		}
		if x.Pinned == r.Threads {
			continue
		}
		x.Pinned = r.Threads
		if _, err := s.VMs.Set(x); err != nil {
			return fmt.Errorf("%s: %w", x.Name, err)
		}
	}
	return nil
}
