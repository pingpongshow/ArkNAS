package manage

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"arrayinspect/internal/access"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/task"
	"arrayinspect/internal/vm"
)

// VMSystems is what a new machine can begin with.
type VMSystems struct {
	Systems   []vm.System   `json:"systems"`
	Templates []vm.Template `json:"templates"`
}

// VMChoices is what can be chosen in a machine's form.
type VMChoices struct {
	Hardware []string      `json:"hardware"` // the versions of both kinds
	Models   []string      `json:"models"`   // of processors
	Draws    bool          `json:"draws"`    // the server can draw three dimensions for a machine
	Drives   []vm.OwnDrive `json:"drives"`
}

// VMDisc is put into a drive. An empty file takes out what is in it.
type VMDisc struct {
	Target string `json:"target"`
	File   string `json:"file"`
}

// VMPlug is a USB device for a machine that runs.
type VMPlug struct {
	USB string `json:"usb"`
	In  bool   `json:"in"`
}

// VMGrow makes a virtual disk larger.
type VMGrow struct {
	Target string `json:"target"`
	GB     int    `json:"gb"`
}

// VMCopy is the name of a machine's copy, or of a template.
type VMCopy struct {
	Name  string `json:"name"`
	Whole bool   `json:"whole,omitempty"` // copy the disks completely, if the filesystem can't share their data
}

// VMImport makes a machine whose first disk is a copy of a file that is there.
type VMImport struct {
	Machine vm.Machine `json:"machine"`
	From    string     `json:"from"`
}

// VMDrivers is which version of the drivers for Windows to load: such as 0.1.271-1, or empty
// for the one that their makers recommend.
type VMDrivers struct {
	Version string `json:"version"`
}

// VMFile is one to choose.
type VMFile struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
}

// VMFiles is a folder with what can be chosen in it.
type VMFiles struct {
	Path    string   `json:"path"`
	Folders []string `json:"folders"`
	Files   []VMFile `json:"files"`
}

const (
	importKind = "vm disk"
	driverKind = "vm drivers"
)

var vmKinds = map[string][]string{
	"disc": {".iso"},
	"disk": {".img", ".raw", ".qcow2", ".vmdk", ".vhdx", ".vhd", ".vdi"},
	"more": {".img", ".raw", ".qcow2", ".vmdk", ".vhdx", ".vhd", ".vdi", ".xz", ".gz"}, // what can be copied into a new disk
	"rom":  {".rom", ".bin"},
}

// VMTask does what takes a while for machines.
func (s *Server) VMTask(ctx context.Context, t task.Task, step task.Step) error {
	if t.Kind == driverKind {
		var x VMDrivers
		if err := json.Unmarshal(t.Args, &x); err != nil {
			return err
		}
		return s.VMs.GetDrivers(ctx, x.Version, step)
	}
	var x VMImport
	if err := json.Unmarshal(t.Args, &x); err != nil {
		return err
	}
	return s.VMs.Import(ctx, x.Machine, x.From, step)
}

// VMKinds are the tasks that VMTask does.
var VMKinds = []string{importKind, driverKind}

func (s *Server) vmTasks() []task.Task {
	return slices.DeleteFunc(s.Tasks.List(), func(t task.Task) bool { return !slices.Contains(VMKinds, t.Kind) })
}

// ownLines refuses lines for QEMU from those who may only change machines: with them one can
// read and change everything on the server.
func (s *Server) ownLines(x vm.Machine, w access.Who) error {
	if x.Own == nil {
		return nil
	}
	var was []string
	if t, ok := s.VMs.Text(x.ID); ok && x.ID != "" {
		o, _ := vm.Read(t)
		was = o.Own
	}
	if slices.Equal(was, x.Own) || w.Local || w.Role == "admin" && w.Token == "" {
		return nil
	}
	return rest.Fail(http.StatusForbidden, "forbidden", "only administrators can change the own lines for QEMU")
}

func vmMoreRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, func(s *Server, _ http.ResponseWriter, q *http.Request, w access.Who) (any, error) {
			return do(s, q, w)
		}}
	}
	read, change := Right{Group: "vms"}, Right{Group: "vms", Change: true}
	systems := func(s *Server) VMSystems { return VMSystems{vm.Systems, s.VMs.Templates()} }
	return []Route{
		r("GET", "/vms/systems", "The systems and own templates with which a new machine can begin.", read, nil, VMSystems{}, func(s *Server, _ *http.Request, _ access.Who) (any, error) { return systems(s), nil }),
		r("DELETE", "/vms/templates/{name}", "Removes an own template. Machines that were made with it stay.", change, nil, VMSystems{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			if err := s.VMs.DropTemplate(q.PathValue("name")); err != nil {
				return nil, refuse(err)
			}
			return systems(s), nil
		}),
		r("GET", "/vms/choices", "What can be chosen for a machine here: versions of its hardware, processors, and whole drives that the server doesn't use.", read, nil, VMChoices{}, func(s *Server, _ *http.Request, _ access.Who) (any, error) {
			v := VMChoices{Hardware: []string{}, Models: []string{}, Drives: []vm.OwnDrive{}}
			if v.Hardware = append(v.Hardware, s.VMs.Host.Hardware()...); s.VMs.Store != nil {
				v.Draws = s.VMs.Store.Draws()
			}
			if e, ok := s.VMs.Engine.(vm.More); ok {
				if l, err := e.Models(); err == nil {
					v.Models = append(v.Models, l...)
				}
			}
			if disks, err := s.disks(); err == nil {
				v.Drives = vm.FreeDrives("/sys", "/dev", disks)
			}
			if l, err := s.VMs.Look(); err == nil {
				for i, d := range v.Drives {
					for _, m := range l.Machines {
						if slices.ContainsFunc(m.Drives, func(x vm.Drive) bool { return x.File == d.File }) {
							v.Drives[i].By = m.Name
						}
					}
				}
			}
			return v, nil
		}),
		r("GET", "/vms/files", "The folders and files in a folder below /mnt, which is given as “path”. “kind” says which files count: disc, disk, more (also packed disks) or rom.", change, nil, VMFiles{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			ends := vmKinds[q.URL.Query().Get("kind")]
			if ends == nil {
				return nil, rest.Fail(http.StatusBadRequest, "invalid", "the kind is disc, disk, more or rom")
			}
			l, err := s.Files.List(q.Context(), q.URL.Query().Get("path"))
			if err != nil {
				return nil, refuse(err)
			}
			v := VMFiles{Path: l.Path, Folders: []string{}, Files: []VMFile{}}
			for _, e := range l.Entries {
				if strings.HasPrefix(e.Name, ".") {
					continue
				}
				if e.Kind == "folder" {
					v.Folders = append(v.Folders, e.Name)
				} else if e.Kind == "file" && slices.Contains(ends, strings.ToLower(filepath.Ext(e.Name))) {
					v.Files = append(v.Files, VMFile{e.Name, e.Bytes})
				}
			}
			return v, nil
		}),
		r("GET", "/vms/image", "What the disk file “file” is. Own templates and other virtual machine programs make several kinds.", change, nil, vm.Image{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			x, err := s.VMs.Image(q.Context(), q.URL.Query().Get("file"))
			return x, refuse(err)
		}),
		r("POST", "/vms/new", "Makes a machine whose first disk is a copy of a file that is there (raw, qcow2, vmdk, vhdx, vhd or vdi, also packed with xz or gz). The original stays. It's done in the background.", change, VMImport{}, task.Task{}, func(s *Server, q *http.Request, w access.Who) (any, error) {
			var x VMImport
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := cmp.Or(x.Machine.Valid(), vm.Allowed(x.From)); err != nil {
				return nil, refuse(err)
			}
			if err := cmp.Or(s.ownLines(x.Machine, w), s.Free(x.Machine)); err != nil {
				return nil, err
			}
			t, err := s.Tasks.Add(importKind, x.Machine.Name, w.Name, x)
			return t, refuse(err)
		}),
		r("GET", "/vms/tasks", "What is made for machines in the background, and what has ended recently.", read, nil, []task.Task{}, func(s *Server, _ *http.Request, _ access.Who) (any, error) { return s.vmTasks(), nil }),
		r("DELETE", "/vms/tasks/{id}", "Cancels one of these.", change, nil, []task.Task{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			if !slices.ContainsFunc(s.vmTasks(), func(t task.Task) bool { return t.ID == q.PathValue("id") }) {
				return nil, rest.Fail(http.StatusNotFound, "unknown", "there is no such task")
			}
			if err := s.Tasks.Cancel(q.PathValue("id")); err != nil {
				return nil, refuse(err)
			}
			return s.vmTasks(), nil
		}),
		r("GET", "/vms/drivers", "The discs with drivers for Windows that are here.", read, nil, vm.Drivers{}, func(s *Server, _ *http.Request, _ access.Who) (any, error) { return s.VMs.Drivers(), nil }),
		r("GET", "/vms/drivers/newest", "Asks the makers of the drivers which version they recommend, how large it is and where it comes from. Nothing is loaded.", change, nil, vm.Driver{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			x, err := s.VMs.Depot.Newest(q.Context())
			return x, refuse(err)
		}),
		r("GET", "/vms/drivers/older", "All versions that the makers of the drivers still have. With ?version= it's one of them, with its size.", change, nil, []vm.Driver{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			if v := q.URL.Query().Get("version"); v != "" {
				x, err := s.VMs.Depot.One(q.Context(), v)
				return []vm.Driver{x}, refuse(err)
			}
			l, err := s.VMs.Depot.Older(q.Context())
			return l, refuse(err)
		}),
		r("POST", "/vms/drivers", "Loads one into the folder with discs, in the background.", change, VMDrivers{}, task.Task{}, func(s *Server, q *http.Request, w access.Who) (any, error) {
			var x VMDrivers
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			t, err := s.Tasks.Add(driverKind, "drivers for Windows", w.Name, x)
			return t, refuse(err)
		}),
		r("POST", "/vms/all/{do}", "start: starts all machines that are off. stop: asks the systems in all that run to shut down.", change, nil, Accepted{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			return Accepted{}, refuse(s.VMs.All(q.PathValue("do")))
		}),
		r("POST", "/vms/machines/{id}/disc", "Puts a disc into a drive, also while the machine runs. Without a file it's ejected.", change, VMDisc{}, Accepted{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			var x VMDisc
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return Accepted{}, refuse(s.VMs.Disc(q.PathValue("id"), x.Target, x.File))
		}),
		r("POST", "/vms/machines/{id}/plug", "Gives a USB device to a machine that runs, until it ends, or takes it back.", change, VMPlug{}, Accepted{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			var x VMPlug
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return Accepted{}, refuse(s.VMs.Plug(q.PathValue("id"), x.USB, x.In))
		}),
		r("POST", "/vms/machines/{id}/grow", "Makes a virtual disk larger, also while the machine runs. It can't become smaller.", change, VMGrow{}, Accepted{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			var x VMGrow
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return Accepted{}, refuse(s.VMs.Grow(q.PathValue("id"), x.Target, x.GB))
		}),
		r("POST", "/vms/machines/{id}/copy", "Makes a second machine from one that is off, with a number and network addresses of its own. The disks share their data if the filesystem can do that.", change, VMCopy{}, Accepted{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			var x VMCopy
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			err := s.VMs.Copy(q.PathValue("id"), x.Name, x.Whole)
			if errors.Is(err, vm.ErrWhole) {
				return nil, rest.Fail(http.StatusConflict, "whole", "%v", err)
			}
			return Accepted{}, refuse(err)
		}),
		r("POST", "/vms/machines/{id}/template", "Keeps the settings of a machine as a beginning for new ones, without its disks and devices.", change, VMCopy{}, VMSystems{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			var x VMCopy
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.VMs.Template(q.PathValue("id"), x.Name); err != nil {
				return nil, refuse(err)
			}
			return systems(s), nil
		}),
		r("GET", "/vms/machines/{id}/log", "What QEMU said about a machine since the server was started.", read, nil, "", func(s *Server, q *http.Request, _ access.Who) (any, error) {
			x, err := s.VMs.Said(q.PathValue("id"))
			return x, refuse(err)
		}),
	}
}

// ups keeps the battery backup that the server watches from machines.
func (s *Server) ups(ds []vm.Device) {
	if s.UPS == nil || s.UPS.View().Settings.Mode != "usb" {
		return
	}
	for i, d := range ds {
		if d.Battery && d.Busy == "" {
			ds[i].Busy = "the server watches this battery backup (UPS) itself"
		}
	}
}
