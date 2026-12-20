package manage

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/array"
	"arrayinspect/internal/backup"
	"arrayinspect/internal/docker"
	"arrayinspect/internal/mover"
	"arrayinspect/internal/network"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/script"
	"arrayinspect/internal/share"
	"arrayinspect/internal/takeover"
	"arrayinspect/internal/task"
	"arrayinspect/internal/trial"
	"arrayinspect/internal/unraidcfg"
	"arrayinspect/internal/users"
	"arrayinspect/internal/vm"
	"arrayinspect/internal/zfs"
)

// Coming is everything that can be taken over from an Unraid system. Only what is asked for
// is taken, one part after another, and nothing on Unraid's side changes.
type Coming struct {
	Sticks []takeover.Stick `json:"sticks"` // that are plugged in
	// The rest is only there once a stick was read.
	From    string   `json:"from,omitempty"` // the copy of its settings, for the plans of the array and pools
	Server  string   `json:"server,omitempty"`
	Version string   `json:"version,omitempty"`
	Left    []string `json:"left"` // files that were too large to be read

	Array    bool           `json:"array"` // it had one
	Pools    []ComingPool   `json:"pools"`
	Users    *users.Offer   `json:"users,omitempty"`
	Pictures []string       `json:"pictures"` // the people whose pictures can be taken
	Shares   *share.Offer   `json:"shares,omitempty"`
	Own      []OwnSetting   `json:"settings"`
	Docker   ComingDocker   `json:"docker"`
	Machines ComingVMs      `json:"vms"`
	Network  *ComingNet     `json:"network,omitempty"`
	Scripts  []ComingScript `json:"scripts"`
	Plugins  []ComingPlugin `json:"plugins"`
	VPN      *ComingVPN     `json:"vpn,omitempty"`
	Backup   *backup.Offer  `json:"backup,omitempty"`
	Plans    []ComingPlan   `json:"plans"`
	Others   []string       `json:"others"` // what isn't taken over
}

// ComingPool is a pool that Unraid had.
type ComingPool struct {
	Name   string `json:"name"`
	Drives int    `json:"drives"`
	Here   bool   `json:"here"` // it's known already
}

// OwnSetting is one of the server's own.
type OwnSetting struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	Was   string `json:"was"` // on Unraid
	Now   string `json:"now"`
	Note  string `json:"note,omitempty"`
}

// ComingItem is a container, a group of them, or a machine.
type ComingItem struct {
	Name  string   `json:"name"`
	Here  bool     `json:"here"`  // there is one with this name already
	Used  bool     `json:"used"`  // Unraid had it when it was used last, and not only its template
	Start bool     `json:"start"` // with the server
	Notes []string `json:"notes"`
	Risks []string `json:"risks"`
}

// ComingDocker are Unraid's containers.
type ComingDocker struct {
	On       bool             `json:"on"`            // Unraid used Docker
	Image    string           `json:"image"`         // where Docker's own files are
	Why      string           `json:"why,omitempty"` // it can't be read
	Images   bool             `json:"images"`        // in a trial, they are used as they are
	Pool     string           `json:"pool"`          // which one would be the same as there
	Apps     []ComingItem     `json:"apps"`
	Groups   []ComingItem     `json:"groups"`
	Networks []docker.Network `json:"networks"`
	Notes    []string         `json:"notes"`
}

// ComingVMs are Unraid's virtual machines.
type ComingVMs struct {
	On       bool         `json:"on"`
	Image    string       `json:"image"`
	Why      string       `json:"why,omitempty"`
	Pool     string       `json:"pool"`
	Machines []ComingItem `json:"machines"`
}

// ComingNet is how Unraid was connected.
type ComingNet struct {
	Config network.Config `json:"config"`
	Notes  []string       `json:"notes"`
	Sure   bool           `json:"sure"` // which network card is which
}

// ComingVPN says that Unraid had one.
type ComingVPN struct {
	Here  bool     `json:"here"`  // there are devices here already
	Notes []string `json:"notes"` // after it was taken over
}

// ComingScript is one of the owner's scripts.
type ComingScript struct {
	takeover.Script
	Here  bool     `json:"here"`
	Known []string `json:"known,omitempty"` // what of its job is built in here
}

// ComingPlugin is a plugin of Unraid, and what does its job here.
type ComingPlugin struct {
	Name string `json:"name"`
	Here string `json:"here,omitempty"`
	// Package is what has to be installed for it: "tailscale" or "nvidia", if it isn't yet.
	Package string `json:"package,omitempty"`
}

// ComingPlan is what Sanoid did with a dataset.
type ComingPlan struct {
	takeover.SnapRule
	There bool `json:"there"` // the dataset can be reached now
	Here  bool `json:"here"`  // it has a schedule here already
}

// ReadStick says from where the settings are read.
type ReadStick struct {
	Part   string `json:"part,omitempty"`   // a stick's partition
	Folder string `json:"folder,omitempty"` // or a copy of a stick, below /mnt
}

// TakeOver says what is taken.
type TakeOver struct {
	Settings []string `json:"settings,omitempty"`
	Pool     string   `json:"pool,omitempty"`   // for Docker or the machines, if they aren't switched on yet
	Docker   bool     `json:"docker,omitempty"` // switch it on, with Unraid's networks
	Apps     []string `json:"apps,omitempty"`
	Groups   []string `json:"groups,omitempty"`
	VMs      bool     `json:"vms,omitempty"` // switch them on
	Machines []string `json:"machines,omitempty"`
	Scripts  []string `json:"scripts,omitempty"`
	VPN      bool     `json:"vpn,omitempty"`
	Backup   bool     `json:"backup,omitempty"`
	Plans    []string `json:"plans,omitempty"`    // the datasets whose snapshots go on here
	Pictures bool     `json:"pictures,omitempty"` // of people who are here and have none
}

// old is what was read from an Unraid system. It stays in memory, and in a folder that only
// root can read, until somebody says that it's finished or the server restarts.
type old struct {
	mu    sync.Mutex
	found *takeover.Found
	left  []string
	boxes []takeover.Box
	// From where it was read, because the keys of the VPN aren't copied.
	part, folder string
	vpn          []string // notes about it
	vms          []takeover.VM
	stop         context.CancelFunc // files are being copied from Docker's image
	idle         sync.WaitGroup
}

func takeoverRoutes() []Route {
	r := func(method, path, says string, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, Right{Group: "system", Change: true, Person: true, Admin: true}, do}
	}
	return []Route{
		r("GET", "/takeover/back", "Whether the server may be started with Unraid again. Compares what its stick says about the disks, which was read before, with how they are used now.", nil, takeover.Back{}, (*Server).wayBack),
		r("GET", "/takeover/next", "Whether the next start can be with Unraid's stick, if both sticks are plugged in.", nil, takeover.Next{}, (*Server).nextStart),
		r("POST", "/takeover/next", "Lets the computer start from Unraid's stick once, at its next start. Its usual order stays as it is. Restart the server afterwards.", nil, nil, (*Server).startUnraid),
		r("GET", "/takeover", "What can be taken over from an Unraid system: its boot sticks that are plugged in and, once one was read, everything that it had set up.", nil, Coming{}, (*Server).coming),
		r("POST", "/takeover", "Reads the settings on a boot stick of Unraid, or in a copy of one. Nothing there is changed.", ReadStick{}, Coming{}, (*Server).readStick),
		r("POST", "/takeover/take", "Takes over what is named. Users and shares have requests of their own, and the array and pools are taken over with a plan.", TakeOver{}, Accepted{}, (*Server).takeOver),
		r("DELETE", "/takeover", "Forgets what was read. What was taken over stays.", nil, nil, (*Server).forget),
	}
}

func (s *Server) oldDir() string { return filepath.Join(s.Private, "unraid") }

// found returns what was read, also after this service was started again. old.mu must be held.
func (s *Server) found() (*takeover.Found, error) {
	if s.old.found == nil {
		f, err := takeover.Load(s.oldDir())
		if err != nil {
			return nil, rest.Fail(http.StatusConflict, "refused", "no stick of an Unraid system was read yet")
		}
		s.old.found = f
	}
	return s.old.found, nil
}

func (s *Server) forget(http.ResponseWriter, *http.Request, access.Who) (any, error) {
	s.old.mu.Lock()
	defer s.old.mu.Unlock()
	s.old.found, s.old.left, s.old.boxes, s.old.vms, s.old.vpn = nil, nil, nil, nil, nil
	s.old.part, s.old.folder = "", ""
	return Accepted{}, os.RemoveAll(s.oldDir())
}

func (s *Server) readStick(w http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	var x ReadStick
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	dir := s.oldDir()
	s.old.mu.Lock()
	err := os.RemoveAll(dir)
	s.old.found, s.old.left, s.old.boxes, s.old.vms, s.old.vpn = nil, nil, nil, nil, nil
	s.old.part, s.old.folder = "", ""
	if err == nil {
		switch {
		case x.Part != "":
			s.old.left, err = takeover.FromStick(x.Part, dir)
		case strings.HasPrefix(filepath.Clean(x.Folder), "/mnt/"):
			if ok, why := s.Docker.Host.Ready(x.Folder); !ok {
				err = fmt.Errorf("this folder can't be used: %s", why)
			} else {
				s.old.left, err = takeover.Copy(filepath.Clean(x.Folder), dir)
			}
		default:
			err = errors.New("choose a stick, or a folder below /mnt")
		}
	}
	if err == nil {
		_, err = takeover.Load(dir)
	}
	if err != nil {
		os.RemoveAll(dir)
	} else if x.Part != "" {
		s.old.part = x.Part
	} else {
		s.old.folder = filepath.Clean(x.Folder)
	}
	s.old.mu.Unlock()
	if err != nil {
		return nil, refuse(err)
	}
	return s.coming(w, q, who)
}

// poolOf is where a path of Unraid is. For one in a share, that's where the share has its files.
func poolOf(path string, shares *share.Offer, pools []unraidcfg.Pool) string {
	f := strings.Split(strings.TrimPrefix(path, "/mnt/"), "/")
	name := f[0]
	if name == "user" && len(f) > 1 {
		name = ""
		if shares != nil {
			for _, x := range shares.Shares {
				if x.Name == f[1] {
					name = strings.TrimPrefix(x.Place.Primary, "pool:")
				}
			}
		}
	}
	if slices.ContainsFunc(pools, func(p unraidcfg.Pool) bool { return p.Name == name }) {
		return name
	}
	return ""
}

func (s *Server) coming(_ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	c := Coming{Sticks: append([]takeover.Stick{}, takeover.Sticks()...), Left: []string{}, Pictures: []string{}, Pools: []ComingPool{}, Own: []OwnSetting{}, Scripts: []ComingScript{}, Plugins: []ComingPlugin{}, Plans: []ComingPlan{}, Others: []string{},
		Docker: ComingDocker{Apps: []ComingItem{}, Groups: []ComingItem{}, Networks: []docker.Network{}, Notes: []string{}}, Machines: ComingVMs{Machines: []ComingItem{}}}
	s.old.mu.Lock()
	defer s.old.mu.Unlock()
	f, err := s.found()
	if err != nil {
		return c, nil
	}
	c.From, c.Server, c.Version, c.Left = f.Dir(), f.ServerName, f.Version, append(c.Left, s.old.left...)
	c.Array = f.HasArray()
	if f.HasVPN() {
		c.VPN = &ComingVPN{len(s.VPN.View().Devices) > 0, append([]string{}, s.old.vpn...)}
	}
	var here []api.Pool
	s.api.Do("GET", "/pools", nil, &here)
	for _, p := range f.Pools {
		c.Pools = append(c.Pools, ComingPool{p.Name, len(p.DiskIDs), slices.ContainsFunc(here, func(h api.Pool) bool { return h.Name == p.Name && h.Known })})
	}
	var us users.Offer
	if s.api.Do("POST", "/users/import", api.Takeover{From: c.From}, &us) == nil {
		c.Users = &us
	}
	if n, err := s.takeFaces(f.Dir(), false); err == nil {
		for _, n := range n {
			here, _ := s.someone(n)
			if here.Name != "" || slices.ContainsFunc(us.Users, func(u users.User) bool { return u.Name == n }) {
				c.Pictures = append(c.Pictures, n)
			}
		}
	}
	var sh share.Offer
	if s.api.Do("POST", "/shares/import", api.Takeover{From: c.From}, &sh) == nil {
		c.Shares = &sh
	}
	c.Own = s.ownSettings(f)
	s.comingBoxes(f, &c)
	s.comingVMs(f, &c)
	if v, err := s.Network.Look(); err == nil {
		if n, notes, sure := f.Network(v.Cards); len(n.Links) > 0 {
			c.Network = &ComingNet{n, append([]string{}, notes...), sure}
		}
	}
	have := map[string]bool{}
	for _, x := range s.Scripts.List() {
		have[x.Name] = true
	}
	for _, x := range f.ScriptList() {
		c.Scripts = append(c.Scripts, ComingScript{x, have[scriptName(x.Name)], script.Known(x.Text)})
	}
	if f := s.oldBackups(f); f != nil {
		s.Backups.Look(f)
		c.Backup = f
	}
	if l := f.SnapRules(); len(l) > 0 {
		sets, _ := s.ZFS.Look(q.Context())
		for _, x := range l {
			p := ComingPlan{SnapRule: x}
			for _, d := range sets {
				if d.Name == x.Dataset {
					p.There, p.Here = true, d.Rule != nil
				}
			}
			c.Plans = append(c.Plans, p)
		}
	}
	for _, p := range f.Plugins {
		x := ComingPlugin{Name: p.Name, Here: p.Replacement}
		if n := strings.ToLower(p.File); strings.HasPrefix(n, "tailscale") && s.Tail.View().Package == nil {
			x.Package = "tailscale"
		} else if n == "nvidia-driver" && s.Extra.View().Package == nil {
			x.Package = "nvidia"
		}
		c.Plugins = append(c.Plugins, x)
	}
	c.Others = append(c.Others, f.Others()...)
	return c, nil
}

// look opens the image or folder in which Unraid kept something.
func (s *Server) look(file string, do func(dir string) error) error {
	if file == "" {
		return errors.New("its place isn't known")
	}
	if d := s.Docker.Settings(); file == d.Copy {
		if dir := d.Unraids(); dir != "" { // it's in use, and what was in it is there
			return do(dir)
		}
	}
	if ok, why := s.Docker.Host.Ready(file); !ok {
		return fmt.Errorf("%s can't be read yet, because its storage isn't there: %s. Take over the array and pools first, and start them", file, why)
	}
	if _, err := os.Stat(file); err != nil {
		return fmt.Errorf("%s isn't there", file)
	}
	return takeover.Open(file, s.oldDir()+".image", do)
}

func (s *Server) comingBoxes(f *takeover.Found, c *Coming) {
	d := &c.Docker
	d.On, d.Image = f.Docker.Yes("DOCKER_ENABLED"), f.Image()
	d.Pool = cmp.Or(s.Docker.Settings().Pool, poolOf(d.Image, c.Shares, f.Pools))
	if s.old.boxes == nil {
		if err := s.look(d.Image, func(dir string) (err error) { s.old.boxes, err = takeover.Boxes(dir); return err }); err != nil {
			d.Why = err.Error()
		}
	}
	trying := trial.Now(s.Config) != nil
	d.Images = trying && d.Why == "" && s.oldImages(d.Image)
	keeps := func(b takeover.Box) []string {
		if d.Images && len(b.Keeps) > 0 { // nothing is copied, because it's all there
			b.Keeps = nil
		}
		return keeps(b)
	}
	tempts, bad := f.Apps(s.old.boxes)
	d.Notes = append(d.Notes, bad...)
	have := s.Docker.Names()
	var all []docker.App
	for _, t := range tempts {
		x := ComingItem{Name: t.App.Name, Here: slices.Contains(have, t.App.Name), Used: t.Was != nil, Start: t.App.Start, Notes: append([]string{}, t.Notes...), Risks: append([]string{}, t.App.Risks()...)}
		if t.Was != nil {
			x.Notes = append(x.Notes, keeps(*t.Was)...)
			all = append(all, t.App)
		}
		d.Apps = append(d.Apps, x)
	}
	if d.Why != "" { // it isn't known which ones there were
		for _, t := range tempts {
			all = append(all, t.App)
		}
	}
	nets, notes := f.Networks(all, s.old.boxes, parent)
	d.Networks, d.Notes = append(d.Networks, nets...), append(d.Notes, notes...)
	groups, why := f.Groups(s.old.boxes)
	for _, g := range groups {
		x := ComingItem{Name: g.Name, Here: slices.Contains(s.Docker.Stacks(), g.Name), Start: g.Start, Notes: append([]string{}, why[g.Name]...), Risks: []string{}}
		if g.Home != "" {
			x.Notes = append(x.Notes, "Its file stays in "+g.Home+", and ArkNAS keeps a copy. Images made there are used as they are")
		}
		if g.Renew == "no" {
			x.Notes = append(x.Notes, "Its images were made on Unraid, so it isn't updated by itself")
		}
		for _, b := range s.old.boxes {
			if b.Group == g.Name {
				x.Used = true
				for _, n := range keeps(b) {
					x.Notes = append(x.Notes, b.Name+": "+strings.ToLower(n[:1])+n[1:])
				}
			}
		}
		d.Groups = append(d.Groups, x)
	}
	for _, b := range s.old.boxes {
		switch {
		case b.Group != "" && !slices.ContainsFunc(groups, func(g docker.Stack) bool { return g.Name == b.Group }) && !slices.ContainsFunc(tempts, func(t takeover.Template) bool { return t.Was != nil && t.Was.Name == b.Name }):
			n := b.Name + " of the Compose project " + b.Group + " can't be taken over: Docker doesn't know its file, and it has no template. Make it anew"
			if len(why[b.Group]) > 0 {
				n = "The Compose project " + b.Group + " can't be taken over. " + why[b.Group][0]
			} else if len(b.Files) > 0 {
				continue
			}
			if !slices.Contains(d.Notes, n) {
				d.Notes = append(d.Notes, n)
			}
		case b.Group == "" && !slices.ContainsFunc(tempts, func(t takeover.Template) bool { return t.App.Name == b.Name }):
			d.Notes = append(d.Notes, "The container "+b.Name+" ("+b.Image+") has no template, so it was made by hand and can't be taken over")
		}
	}
}

func keeps(b takeover.Box) (out []string) {
	if len(b.Keeps) > 0 {
		out = append(out, "Its files in Docker's volume "+strings.Join(b.Keeps, ", ")+" are copied")
	}
	if len(b.Hidden) > 0 {
		out = append(out, "What it has in "+strings.Join(b.Hidden, ", ")+" isn't in any folder that you chose, so it isn't taken over. On Unraid it was lost with each update too")
	}
	return out
}

// parent is the connection here that takes the place of one of Unraid.
func parent(name string) string {
	if _, err := os.Stat("/sys/class/net/" + name); err == nil {
		return name
	}
	if _, id, ok := strings.Cut(name, "."); ok {
		return "br0." + id
	}
	return "br0"
}

func (s *Server) oldVMs(f *takeover.Found) error {
	if s.old.vms != nil {
		return nil
	}
	return s.look(f.VMImage(), func(dir string) (err error) {
		s.old.vms, err = takeover.Machines(dir, filepath.Join(s.oldDir(), "machines"))
		return err
	})
}

func (s *Server) comingVMs(f *takeover.Found, c *Coming) {
	d := &c.Machines
	d.On, d.Image = f.VMs.Yes("SERVICE"), f.VMImage()
	d.Pool = cmp.Or(s.VMs.Settings().Pool, poolOf(cmp.Or(f.VMs["DOMAINDIR"], "/mnt/user/domains/"), c.Shares, f.Pools))
	if !d.On && s.old.vms == nil && d.Image == "" {
		return
	}
	if err := s.oldVMs(f); err != nil {
		d.Why = err.Error()
		return
	}
	for _, o := range s.old.vms {
		y := oldVM(o, false)
		x, notes, risks, err := s.VMs.Preview(y)
		if err != nil {
			notes = append(notes, "It can't be taken over: "+err.Error())
		}
		_, has := s.VMs.Text(strings.ToLower(x.ID))
		d.Machines = append(d.Machines, ComingItem{Name: cmp.Or(x.Name, "?"), Here: has, Used: true, Start: o.Start, Notes: append([]string{}, notes...), Risks: append([]string{}, risks...)})
	}
}

// oldVM is a machine as the service for machines wants it. Without whole, only whether the
// files are there counts.
func oldVM(o takeover.VM, whole bool) vm.Old {
	x := vm.Old{Text: o.Text, Start: o.Start}
	get := func(f string) []byte {
		if f == "" {
			return nil
		} else if !whole {
			return []byte("x")
		}
		b, _ := os.ReadFile(f)
		return b
	}
	x.Vars, x.TPM = get(o.Vars), get(o.TPM)
	return x
}

// ownSettings compares the server's own settings with those of Unraid.
func (s *Server) ownSettings(f *takeover.Found) []OwnSetting {
	out := []OwnSetting{}
	add := func(key, title, was, now, note string) {
		if was != "" && was != now {
			out = append(out, OwnSetting{key, title, was, now, note})
		}
	}
	add("name", "Name in the network", f.Name(), s.Host.Name(), "")
	m, _ := s.Book.Load()
	add("zone", "Time zone", f.Zone(), m.Zone, "")
	add("time", "Time servers", strings.Join(f.TimeServers(), ", "), strings.Join(m.Time, ", "), "")
	var x api.Settings
	if s.api.Do("GET", "/array/settings", nil, &x) != nil {
		return out
	}
	add("workgroup", "Windows workgroup", f.Workgroup(), x.SMB.Workgroup, "")
	if len(f.Disk) > 0 {
		yes := map[bool]string{true: "by itself", false: "by hand"}
		add("autostart", "The array starts", yes[f.Disk["startArray"] == "yes"], yes[x.Autostart], "")
	}
	p, note := f.Parity()
	add("parity", "Parity check", plan(p), plan(x.Parity), note)
	if u, ok := f.UPS(); ok && s.UPS != nil {
		add("ups", "Battery backup (UPS)", takeover.UPSText(u), takeover.UPSText(s.UPS.View().Settings), "")
	}
	if c, note, ok := f.Mover(x.Mover); ok {
		add("mover", "Moving files from pools", when(c), when(x.Mover), note)
	} else if note != "" {
		add("", "Moving files from pools", "a plan of your own", when(x.Mover), note)
	}
	return out
}

func (s *Server) takeOver(_ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	var x TakeOver
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	s.old.mu.Lock()
	defer s.old.mu.Unlock()
	f, err := s.found()
	if err != nil {
		return nil, err
	}
	if len(x.Settings) > 0 {
		if err := s.takeSettings(f, x.Settings); err != nil {
			return nil, refuse(err)
		}
	}
	if x.VMs {
		v := s.VMs.Settings()
		v.Enabled, v.Pool = true, cmp.Or(x.Pool, v.Pool)
		if err := s.VMs.SetSettings(v); err != nil {
			return nil, refuse(err)
		}
	}
	if len(x.Machines) > 0 {
		if err := s.oldVMs(f); err != nil {
			return nil, refuse(err)
		}
		var bad []error
		for _, o := range s.old.vms {
			if y, _ := vm.Read(o.Text); slices.Contains(x.Machines, y.Name) {
				if _, err := s.VMs.Adopt(oldVM(o, true)); err != nil {
					bad = append(bad, fmt.Errorf("%s: %w", y.Name, err))
				}
			}
		}
		if err := errors.Join(bad...); err != nil {
			return nil, refuse(err)
		}
	}
	if x.Docker {
		d := s.Docker.Settings()
		was := d.Enabled
		if err := s.tried(); err != nil {
			return nil, err
		}
		d.Enabled, d.Pool = true, cmp.Or(x.Pool, d.Pool)
		if t := trial.Now(s.Config); t != nil && !was && d.Copy == "" {
			if _, err := os.Lstat(docker.HomeOf(d.Pool)); s.oldImages(f.Image()) {
				d.Copy = f.Image()
			} else if os.IsNotExist(err) && !t.Docker {
				t.Docker = true
				if err := s.setTrial(t); err != nil {
					return nil, err
				}
			}
		}
		tempts, _ := f.Apps(s.old.boxes)
		var all []docker.App
		for _, t := range tempts {
			if t.Was != nil || s.old.boxes == nil {
				all = append(all, t.App)
			}
		}
		nets, _ := f.Networks(all, s.old.boxes, parent)
		d.Networks = slices.Clone(d.Networks)
		for _, n := range nets {
			if !slices.ContainsFunc(d.Networks, func(o docker.Network) bool { return o.Name == n.Name }) {
				d.Networks = append(d.Networks, n)
			}
		}
		if err := s.Docker.SetSettings(d); err != nil {
			return nil, refuse(err)
		}
	}
	if len(x.Scripts) > 0 {
		if err := s.takeScripts(f, x.Scripts); err != nil {
			return nil, refuse(err)
		}
	}
	if x.Pictures {
		if _, err := s.takeFaces(f.Dir(), true); err != nil {
			return nil, refuse(err)
		}
	}
	if x.VPN {
		if s.old.vpn, err = s.takeVPN(); err != nil {
			return nil, refuse(err)
		}
	}
	if x.Backup {
		o := s.oldBackups(f)
		if o == nil {
			return nil, rest.Invalid("Unraid had no backups that can be taken over")
		}
		if err := s.Backups.Take(o); err != nil {
			return nil, refuse(err)
		}
	}
	if len(x.Plans) > 0 {
		var bad []error
		for _, o := range f.SnapRules() {
			if slices.Contains(x.Plans, o.Dataset) {
				if err := s.ZFS.Plan(q.Context(), o.Dataset, &zfs.Rule{Hours: o.Hours, Days: o.Days, Weeks: o.Weeks, Months: o.Months, Years: o.Years, Children: o.Children}); err != nil {
					bad = append(bad, fmt.Errorf("%s: %w", o.Dataset, err))
				}
			}
		}
		if err := errors.Join(bad...); err != nil {
			return nil, refuse(err)
		}
	}
	if len(x.Apps)+len(x.Groups) > 0 {
		if l := s.sharesFirst(f, x); len(l) > 0 {
			return nil, rest.Fail(http.StatusConflict, "refused", "take over the shares first, because these containers use %s. Without their settings, new files could land on another disk or pool than on Unraid", strings.Join(l, ", "))
		}
		return accept(s.Tasks.Add("unraid docker", "containers from Unraid", who.Name, x))
	}
	return Accepted{}, nil
}

// oldBackups is what the plugin for backups had set up, if it can be used here.
func (s *Server) oldBackups(f *takeover.Found) *backup.Offer {
	c, known := f.Backups()
	if len(c) == 0 {
		return nil
	}
	o, err := backup.Read(c, known)
	if err != nil {
		return nil
	}
	return o
}

// sharesFirst names the shares of containers that Unraid had settings for, and that have none
// here yet.
func (s *Server) sharesFirst(f *takeover.Found, x TakeOver) []string {
	var offer share.Offer
	var here api.Shares
	if s.api.Do("POST", "/shares/import", api.Takeover{From: f.Dir()}, &offer) != nil || s.api.Do("GET", "/shares", nil, &here) != nil {
		return nil
	}
	var text []string
	tempts, _ := f.Apps(s.old.boxes)
	for _, t := range tempts {
		if slices.Contains(x.Apps, t.App.Name) {
			text = append(text, t.App.Uses()...)
		}
	}
	groups, _ := f.Groups(s.old.boxes)
	for _, g := range groups {
		if slices.Contains(x.Groups, g.Name) {
			text = append(text, g.Compose, g.Override, g.Env)
		}
	}
	var out []string
	for _, o := range offer.Shares {
		set := slices.ContainsFunc(here.Shares, func(h share.Seen) bool { return h.Name == o.Name && h.Set })
		if !set && uses(text, o.Name) {
			out = append(out, o.Name)
		}
	}
	return out
}

// uses tells whether a share is named in paths or in the text of a Compose file.
func uses(text []string, name string) bool {
	re := regexp.MustCompile(`/mnt/user0?/` + regexp.QuoteMeta(name) + `($|[/:"'\s])`)
	return slices.ContainsFunc(text, re.MatchString)
}

func (s *Server) takeSettings(f *takeover.Found, keys []string) error {
	has := func(k string) bool { return slices.Contains(keys, k) }
	if has("zone") || has("time") {
		s.setting.Lock()
		defer s.setting.Unlock()
		was, _ := s.Book.Load()
		now := was
		if has("zone") {
			now.Zone = f.Zone()
		}
		if has("time") {
			now.Time = f.TimeServers()
		}
		if err := now.valid(); err != nil {
			return err
		}
		if err := s.Book.save(now); err != nil {
			return err
		}
		if err := s.Host.Apply(was, now); err != nil {
			return err
		}
	}
	if has("workgroup") || has("autostart") || has("parity") || has("mover") {
		var x api.Settings
		if err := s.api.Do("GET", "/array/settings", nil, &x); err != nil {
			return err
		}
		if has("workgroup") {
			x.SMB.Workgroup = f.Workgroup()
		}
		if has("autostart") {
			x.Autostart = f.Disk["startArray"] == "yes"
		}
		if has("parity") {
			x.Parity, _ = f.Parity()
		}
		if c, _, ok := f.Mover(x.Mover); ok && has("mover") {
			x.Mover = c
		}
		if err := s.api.Do("PUT", "/array/settings", x, nil); err != nil {
			return err
		}
	}
	if u, ok := f.UPS(); ok && has("ups") && s.UPS != nil {
		if err := s.UPS.Set(u); err != nil {
			return err
		}
	}
	if has("name") { // last, because browsers have to accept another certificate then
		if err := validName(f.Name()); err != nil {
			return err
		}
		return s.Host.Rename(f.Name())
	}
	return nil
}

// takeScripts saves them, but none runs by itself before its owner has looked at it.
func (s *Server) takeScripts(f *takeover.Found, names []string) error {
	var bad []error
	for _, o := range f.ScriptList() {
		if !slices.Contains(names, o.Name) {
			continue
		}
		x := script.Script{Name: scriptName(o.Name), Comment: o.Says, When: cmp.Or(o.Plan, "hand"), Off: true, Tell: true, Storage: strings.Contains(o.Text, "/mnt/"), Text: o.Text}
		if x.Valid() != nil { // a plan that only Unraid's cron understands
			x.When = "hand"
		}
		if _, err := s.Scripts.Set("", x); err != nil {
			bad = append(bad, fmt.Errorf("%s: %w", o.Name, err))
		}
	}
	return errors.Join(bad...)
}

var oddName = regexp.MustCompile(`[^\pL\pN _.()+-]+`)

func scriptName(s string) string {
	r := []rune(strings.TrimLeft(strings.TrimSpace(oddName.ReplaceAllString(s, " ")), " _.()+-"))
	return cmp.Or(strings.TrimSpace(string(r[:min(len(r), 60)])), "script")
}

// Bring is the task that takes containers over. It copies what they have in Docker's volumes
// first, because a container that starts without its files would begin anew.
func (s *Server) Bring(ctx context.Context, x TakeOver, by string, step task.Step) error {
	s.old.mu.Lock()
	f, err := s.found()
	boxes := s.old.boxes
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	s.old.stop = stop
	s.old.idle.Add(1)
	s.old.mu.Unlock()
	defer func() {
		s.old.mu.Lock()
		s.old.stop = nil
		s.old.mu.Unlock()
	}()
	done := sync.OnceFunc(s.old.idle.Done)
	defer done()
	if err != nil {
		return err
	}
	want := map[string]map[string]string{} // volumes, with Docker's notes about them
	for _, b := range boxes {
		if b.Group == "" && !slices.Contains(x.Apps, b.Name) || b.Group != "" && !slices.Contains(x.Groups, b.Group) {
			continue
		}
		for _, v := range b.Keeps {
			want[v] = map[string]string{}
			if n, ok := strings.CutPrefix(v, b.Group+"_"); ok && b.Group != "" {
				want[v] = map[string]string{"com.docker.compose.project": b.Group, "com.docker.compose.volume": n}
			}
		}
	}
	if len(want) > 0 && s.Docker.Settings().Copy == "" {
		if err := s.look(f.Image(), func(dir string) error {
			n := int64(0)
			for v, labels := range want {
				step("Copying the files of the volume "+v, n, int64(len(want)))
				n++
				from, err := takeover.Volume(dir, v)
				if err != nil {
					return err
				}
				if _, err := s.Docker.Bring(ctx, v, from, labels); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	done() // Docker's old files aren't needed any more
	var bad []error
	tempts, _ := f.Apps(boxes)
	total, n := int64(len(x.Apps)+len(x.Groups)), int64(0)
	for _, t := range tempts {
		if !slices.Contains(x.Apps, t.App.Name) {
			continue
		}
		step(t.App.Name, n, total)
		n++
		if _, err := s.Docker.SetApp("", t.App, by); err != nil {
			bad = append(bad, fmt.Errorf("%s: %w", t.App.Name, err))
		}
	}
	groups, _ := f.Groups(boxes)
	for _, g := range groups {
		if !slices.Contains(x.Groups, g.Name) {
			continue
		}
		step(g.Name, n, total)
		n++
		if _, ok := s.Docker.Stack(g.Name); ok {
			bad = append(bad, fmt.Errorf("%s: there is a group with this name already", g.Name))
		} else if _, err := s.Docker.SetStack(ctx, g, by); err != nil {
			bad = append(bad, fmt.Errorf("%s: %w", g.Name, err))
		}
	}
	return errors.Join(bad...)
}

// leaveOld ends copying from Docker's image, because it keeps storage from being closed.
func (s *Server) leaveOld() {
	s.old.mu.Lock()
	if s.old.stop != nil {
		s.old.stop()
	}
	s.old.mu.Unlock()
	s.old.idle.Wait()
}

// plan and when say in words when something is done.
func plan(s array.Schedule) string {
	var t string
	switch s.Every {
	case "week":
		t = "every " + s.Weekday.String()
	case "month":
		t = fmt.Sprintf("on day %d of every month", s.Day)
	case "quarter":
		t = fmt.Sprintf("on day %d of every third month", s.Day)
	case "year":
		t = fmt.Sprintf("on day %d of %s", s.Day, s.Month)
	default:
		return "never"
	}
	t += " at " + api.Hours(s.From)
	if s.To != s.From {
		t += ", until " + api.Hours(s.To) + " each night"
	}
	if s.Correct {
		t += ", and corrects parity"
	}
	return t
}

func when(c mover.Care) string {
	switch c.Every {
	case "hour":
		return "every hour"
	case "day":
		return "every day at " + c.At
	case "week":
		return "every " + strings.ToUpper(c.Weekday[:1]) + c.Weekday[1:] + " at " + c.At
	}
	return "never"
}

func (s *Server) wayBack(http.ResponseWriter, *http.Request, access.Who) (any, error) {
	return s.back()
}

const nextLook = "/run/arknas/manager/next"

func (s *Server) nextStart(http.ResponseWriter, *http.Request, access.Who) (any, error) {
	s.next.Lock()
	defer s.next.Unlock()
	return takeover.LookNext(nextLook), nil
}

func (s *Server) startUnraid(http.ResponseWriter, *http.Request, access.Who) (any, error) {
	if t := trial.Now(s.Config); t != nil && t.Ended.IsZero() {
		return nil, rest.Fail(http.StatusConflict, "refused", "end the trial first, so that everything is ready for Unraid")
	} else if t == nil {
		b, err := s.back()
		if err != nil {
			return nil, err
		}
		if b.Answer == "no" {
			return nil, rest.Fail(http.StatusConflict, "refused", "Unraid could damage files now: %s", strings.Join(b.Why, ". "))
		}
	}
	s.next.Lock()
	defer s.next.Unlock()
	if err := takeover.StartNext(nextLook); err != nil {
		return nil, rest.Fail(http.StatusConflict, "refused", "%v", err)
	}
	return nil, nil
}

func (s *Server) back() (b takeover.Back, err error) {
	s.old.mu.Lock()
	defer s.old.mu.Unlock()
	f, err := s.found()
	if err != nil {
		return b, err
	}
	var a api.Array
	var ps []api.Pool
	if err := s.api.Do("GET", "/array", nil, &a); err != nil {
		return b, err
	}
	if err := s.api.Do("GET", "/pools", nil, &ps); err != nil {
		return b, err
	}
	return f.Compare(a, ps), nil
}
