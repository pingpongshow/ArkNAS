package vm

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Image is what is known about the file of a virtual disk.
type Image struct {
	File   string `json:"file"`
	Format string `json:"format"` // "raw", "qcow2", "vmdk", "vhdx", "vpc" or "vdi"
	Bytes  int64  `json:"bytes"`  // as a machine sees it
	Used   int64  `json:"used_bytes"`
	Packed string `json:"packed,omitempty"` // "xz" or "gz". Then nothing else is known before it's unpacked
}

// Store does with the files of machines, and with the server, what needs the running system.
type Store interface {
	// Server is how much memory the server has, and how much of it is free or could be.
	Server() (total, free int64)
	There(file string) bool
	Room(dir string) int64
	// Touch makes an empty file that only the system uses, with its folder. Drop removes one,
	// and Rename gives it another name in the same folder.
	Touch(file string) error
	Drop(file string) error
	Rename(from, to string) error
	// Grow makes the disk of a machine that is off larger.
	Grow(file, format string, gb int) error
	// Look reads what a disk file is. It refuses those that name other files.
	Look(ctx context.Context, file string) (Image, error)
	// Convert copies a disk into a new file with another format. The original stays.
	Convert(ctx context.Context, x Image, to, format string, step func(done, total int64)) error
	// List are the files in a folder, with their sizes.
	List(dir string) map[string]int64
	// Write makes a new file. If it isn't complete, nothing stays.
	Write(ctx context.Context, file string, r io.Reader) error
	Log(name string) (string, error)
	// Draws says whether the server can draw three dimensions for a machine.
	Draws() bool
	// Answers says whether something answers at an address such as "192.168.1.5:3389".
	Answers(address string) bool
	// Elsewhere says that an address belongs to another network inside the server than a bridge.
	Elsewhere(address, bridge string) bool
}

// Card is a network card of a machine, with what is known of its addresses.
type Card struct {
	MAC       string   `json:"mac"`
	To        string   `json:"to"`
	Model     string   `json:"model"`
	Addresses []string `json:"addresses"`
}

// Drive is a disk or disc of a machine.
type Drive struct {
	Target string `json:"target"`
	Kind   string `json:"kind"` // "disk" or "disc"
	File   string `json:"file"`
	Bus    string `json:"bus"`
	Format string `json:"format"`
	Bytes  int64  `json:"bytes,omitempty"`
	Used   int64  `json:"used_bytes,omitempty"`
}

// watch is what is known about a machine that runs.
type watch struct {
	last    Counted
	at      time.Time
	began   time.Time
	load    *Load
	looked  time.Time
	busy    bool
	found   []Found
	from    string // "agent" or "seen"
	agent   bool
	desktop string
	plugged []string
}

func (m *Manager) more() (More, bool) { x, ok := m.Engine.(More); return x, ok }

// watching is a part of Tick. It looks how much each machine uses, and where it can be reached.
func (m *Manager) watching(ds []Dom) {
	e, ok := m.more()
	if !ok {
		return
	}
	c, err := e.Counted()
	if err != nil {
		m.say("how much they use can't be read: " + err.Error())
		c = map[string]Counted{}
	}
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.eyes == nil {
		m.eyes = map[string]*watch{}
	}
	runs := map[string]bool{}
	for _, d := range ds {
		if d.State == "stopped" {
			continue
		}
		runs[d.ID] = true
		w := m.eyes[d.ID]
		if w == nil {
			w = &watch{began: now}
			m.eyes[d.ID] = w
		}
		if x, ok := c[d.ID]; ok {
			if x.CPU < w.last.CPU { // it was started anew since, perhaps in another network
				w = &watch{began: now}
				m.eyes[d.ID] = w
			}
			if s := now.Sub(w.at).Seconds(); !w.at.IsZero() && s > 0 && x.CPU >= w.last.CPU {
				per := func(a, b int64) int64 { return max(0, int64(float64(a-b)/s)) }
				w.load = &Load{CPU: float64(x.CPU-w.last.CPU) / 1e7 / s, Memory: x.Memory, Given: x.Given, Read: x.Read, Written: x.Written, In: x.In, Out: x.Out,
					Reads: per(x.Read, w.last.Read), Writes: per(x.Written, w.last.Written), Gets: per(x.In, w.last.In), Sends: per(x.Out, w.last.Out)}
			}
			w.last, w.at = x, now
		}
		wait := 30 * time.Second
		if len(w.found) == 0 && now.Sub(w.began) < 3*time.Minute {
			wait = 6 * time.Second
		}
		if t, ok := m.all[d.ID]; ok && d.State == "running" && !w.busy && now.Sub(w.looked) >= wait {
			w.busy = true
			go m.find(d.ID, t, w)
		}
	}
	maps.DeleteFunc(m.eyes, func(id string, _ *watch) bool { return !runs[id] })
}

// elsewhere says whether an address belongs to one of the networks inside the server, and not to
// that of the bridge. nets has the addresses of the server in each of them.
func elsewhere(address, bridge string, nets map[string][]netip.Prefix) bool {
	a, err := netip.ParseAddr(address)
	if err != nil {
		return false
	}
	for name, ps := range nets {
		for _, p := range ps {
			if strings.HasPrefix(name, "virbr") && name != bridge && p.Contains(a) {
				return true
			}
		}
	}
	return false
}

// find asks a machine for its addresses. That may take seconds, so nobody waits for it.
func (m *Manager) find(id, text string, w *watch) {
	e, _ := m.more()
	x, _ := Read(text)
	var found []Found
	var plugged []string
	from, agent, desktop := "seen", false, ""
	links := x.Links
	if t, err := m.Engine.Live(id); err == nil {
		n, _ := parse(t)
		for _, c := range n.find("devices").all("channel") {
			if t := c.find("target"); t.get("name") == "org.qemu.guest_agent.0" && t.get("state") == "connected" {
				agent = true
			}
		}
		y, _ := read(n)
		links = y.Links
		for _, u := range y.USB {
			if !slices.Contains(x.USB, u) {
				plugged = append(plugged, u)
			}
		}
	}
	if agent {
		found, _ = e.Addresses(id, "agent")
		from = "agent"
	}
	if len(found) == 0 {
		found, _ = e.Addresses(id, "seen")
		from = "seen"
		// The server remembers for a while what it saw before the machine moved to another network.
		found = slices.DeleteFunc(found, func(f Found) bool {
			i := slices.IndexFunc(links, func(l Link) bool { return l.MAC == f.MAC })
			return i >= 0 && m.Store != nil && m.Store.Elsewhere(f.Address, links[i].To)
		})
	}
	if x.OS == "windows" && m.Store != nil {
		for _, f := range found {
			if !strings.Contains(f.Address, ":") && m.Store.Answers(f.Address+":3389") {
				desktop = f.Address
				break
			}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	w.busy, w.looked, w.found, w.from, w.agent, w.desktop, w.plugged = false, time.Now(), found, from, agent, desktop, plugged
}

// ---- memory

// part is how much memory a machine has now, in MB, and between what it may be.
type part struct {
	id               string
	now, least, most int
}

// balance shares the server's memory out. When it runs short, machines give back some of what
// is above their least. When there is enough again, they get it back, a little each time.
func balance(total, free int, ps []part) map[string]int {
	out := map[string]int{}
	give, n := 0, 0
	for _, p := range ps {
		if give += max(0, p.now-p.least); p.now < p.most {
			n++
		}
	}
	switch {
	case total <= 0:
	case free < total/10 && give > 0:
		need := total*15/100 - free
		for _, p := range ps {
			if d := min(p.now-p.least, (p.now-p.least)*need/give+1); p.now > p.least && d >= 16 {
				out[p.id] = p.now - d
			}
		}
	case free > total/5 && n > 0:
		for _, p := range ps {
			if d := min(p.most-p.now, (free-total*18/100)/n, max(256, p.most/10)); d > 0 {
				out[p.id] = p.now + d
			}
		}
	}
	return out
}

// sharing does that for those machines that have a least.
func (m *Manager) sharing(ds []Dom) {
	e, ok := m.more()
	if !ok || m.Store == nil || time.Since(m.shared) < 10*time.Second {
		return
	}
	m.shared = time.Now()
	var ps []part
	m.mu.Lock()
	for _, d := range ds {
		x, err := Read(m.all[d.ID])
		// The memory of one with a device of the server is all held, so nothing would come back.
		if w := m.eyes[d.ID]; err == nil && d.State == "running" && x.Least > 0 && len(x.PCI) == 0 && w != nil && w.last.Given > 0 && time.Since(w.began) > time.Minute {
			ps = append(ps, part{d.ID, int(w.last.Given >> 20), x.Least, x.Memory})
		}
	}
	m.mu.Unlock()
	if len(ps) == 0 {
		return
	}
	total, free := m.Store.Server()
	for id, mb := range balance(int(total>>20), int(free>>20), ps) {
		if err := e.Memory(id, mb); err != nil {
			m.say("the memory of a machine can't be changed: " + err.Error())
		}
	}
}

// ---- keeping the state of a machine on storage

func stateFile(pool, id string) string { return HomeOf(pool) + "/save/" + id + ".state" }

// again marks one that the server itself has put there, so that it goes on by itself.
const again = ".again"

func (m *Manager) stateFile(id string) string { return stateFile(m.Settings().Pool, id) }

// Saved says whether a machine's state is kept.
func (m *Manager) Saved(id string) bool {
	return m.Store != nil && m.Settings().Pool != "" && m.Store.There(m.stateFile(id))
}

var errSaved = errors.New("the machine is hibernated. Start it first, or let it forget its kept state")

// firm says why a machine's state can't be kept, or "".
func firm(x Machine) string {
	switch {
	case len(x.PCI) > 0:
		return "it has a device of the server for itself, and the state of that can't be kept"
	case slices.ContainsFunc(x.Folders, func(f Folder) bool { return f.Fast }):
		return "it sees a folder of the server directly, and the state of that can't be kept"
	case x.Video == "virtio3d":
		return "the server draws three dimensions for it, and the state of that can't be kept"
	}
	return ""
}

func freeze(e More, st Store, pool string, x Machine, back bool) error {
	if why := firm(x); why != "" {
		return errors.New(why)
	}
	f := stateFile(pool, x.ID)
	if err := st.Touch(f); err != nil {
		return err
	}
	st.Drop(f)
	if need := int64(x.Memory+256) << 20; st.Room(filepath.Dir(f)) < need {
		return fmt.Errorf("there isn't enough room on %s for its memory", pool)
	}
	if back {
		if err := st.Touch(f + again); err != nil {
			return err
		}
	}
	// It gets its name only when it's complete.
	err := e.Save(x.ID, f+".new")
	if err == nil {
		err = st.Rename(f+".new", f)
	}
	if err != nil {
		st.Drop(f + ".new")
		st.Drop(f + again)
	}
	return err
}

// save keeps the state of one, and ends it. The caller holds act.
func (m *Manager) save(id string, back bool) error {
	e, ok := m.more()
	t, _ := m.Text(id)
	x, err := Read(t)
	if err != nil || !ok || m.Store == nil {
		return cmp.Or(err, errors.New("this isn't possible here"))
	}
	if !m.runs(id) {
		return errors.New("the machine doesn't run")
	}
	return freeze(e, m.Store, m.Settings().Pool, x, back)
}

// goOn goes on with a kept state.
func (m *Manager) goOn(id string) error {
	e, ok := m.more()
	if !ok {
		return errors.New("this isn't possible here")
	}
	f := m.stateFile(id)
	if err := e.Restore(f); err != nil {
		return fmt.Errorf("it can't go on from where it was: %w. You can let it forget that, and start anew", err)
	}
	m.Store.Drop(f + again)
	if err := m.Store.Drop(f); err != nil { // it would go back in time at its next start
		return err
	}
	go func() {
		for range 5 { // the agent in it needs a moment
			time.Sleep(3 * time.Second)
			if e.Clock(id) == nil {
				return
			}
		}
	}()
	return nil
}

func (m *Manager) forget(id string) error {
	if m.Store == nil || m.Settings().Pool == "" {
		return nil
	}
	f := m.stateFile(id)
	return errors.Join(m.Store.Drop(f+again), m.Store.Drop(f))
}

// way is what becomes of a machine when the server or its storage is closed.
func way(s Service, x Machine) string {
	if w := cmp.Or(x.End, s.End, "stop"); w == "save" && firm(x) == "" {
		return w
	}
	return "stop"
}

// EndService is for the moment before libvirt ends: the state of some machines is kept, and
// the others are shut down. dir has the descriptions.
func EndService(dir string, e Engine, st Store, say func(string)) error {
	s := Usual
	toml.DecodeFile(filepath.Join(dir, "vms.toml"), &s)
	more, ok := e.(More)
	ds, err := e.List()
	if err != nil {
		return err
	}
	wait := time.Duration(s.Wait) * time.Second
	var keep []Machine
	mine := map[string]bool{}
	for _, d := range ds {
		b, _ := os.ReadFile(filepath.Join(dir, "machines", d.ID+".xml"))
		x, err := Read(string(b))
		if err == nil && ok && s.Pool != "" && d.State == "running" && way(s, x) == "save" {
			keep, mine[d.ID] = append(keep, x), true
		}
	}
	others := make(chan error, 1)
	go func() { others <- end(e, func(d Dom) bool { return !mine[d.ID] }, wait) }()
	for _, x := range keep {
		if err := freeze(more, st, s.Pool, x, true); err != nil {
			say(fmt.Sprintf("the state of %s can't be kept, so it's shut down: %v", x.Name, err))
		}
	}
	return errors.Join(<-others, EndAll(e, wait))
}

// ---- changing one that may be running

// same says whether only things differ that count for nobody but this server.
func same(a, b Machine) bool {
	for _, x := range []*Machine{&a, &b} {
		x.Start, x.Order, x.Wait, x.Comment, x.Web, x.End, x.System = false, 0, 0, "", "", "", ""
	}
	return fmt.Sprintf("%+v", a) == fmt.Sprintf("%+v", b)
}

func (m *Manager) runs(id string) bool { s, err := m.stateOf(id); return err == nil && s != "stopped" }

// now changes the description while the machine already has got the change, so that it
// doesn't say that this waits for the next start.
func (m *Manager) now(x Machine) error {
	m.mu.Lock()
	current := m.live.Ran[x.ID] == mark(m.all[x.ID])
	m.mu.Unlock()
	if _, err := m.Set(x); err != nil {
		return err
	}
	if current {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.live.Ran[x.ID] = mark(m.all[x.ID])
		m.keep()
	}
	return nil
}

// Disc puts another one into a drive, or takes it out if file is empty.
func (m *Manager) Disc(id, target, file string) error {
	t, ok := m.Text(id)
	if !ok {
		return errors.New("there is no such machine")
	}
	x, err := Read(t)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(x.Disks, func(d Disk) bool { return d.Target == target && d.Kind == "disc" })
	if i < 0 {
		return errors.New("the machine has no such drive for discs")
	}
	x.Disks[i].File = file
	if err := x.Valid(); err != nil {
		return err
	}
	if file != "" {
		if ok, why := m.ready(file); !ok {
			return fmt.Errorf("%s can't be used: %s", file, why)
		}
	}
	if m.runs(id) {
		e, ok := m.more()
		if !ok {
			return errors.New("this isn't possible here")
		}
		d := el("disk", "type", "file", "device", "cdrom")
		d.add(el("driver", "name", "qemu", "type", "raw"))
		if file != "" {
			d.add(el("source", "file", file))
		}
		d.add(el("target", "dev", target, "bus", x.Disks[i].Bus))
		d.add(el("readonly"))
		if err := e.Device(id, "update", d.String()); err != nil {
			return err
		}
	}
	return m.now(x)
}

// Plug gives a running machine a device at USB until it ends, or takes it back.
func (m *Manager) Plug(id, usb string, in bool) error {
	t, ok := m.Text(id)
	e, can := m.more()
	if !ok || !can {
		return errors.New("there is no such machine")
	}
	if !goodUSB.MatchString(usb) {
		return fmt.Errorf("%q isn't a USB device", usb)
	}
	if !m.runs(id) {
		return errors.New("the machine doesn't run. Choose the device in its settings instead")
	}
	if in && m.Free != nil {
		x, _ := Read(t)
		x.PCI, x.Disks, x.USB = nil, nil, []string{usb}
		if err := m.Free(x); err != nil {
			return err
		}
	}
	err := e.Device(id, map[bool]string{true: "attach", false: "detach"}[in], usbNode(usb).String())
	m.mu.Lock()
	if w := m.eyes[id]; w != nil {
		w.looked = time.Time{}
		if w.plugged = slices.DeleteFunc(w.plugged, func(u string) bool { return u == usb }); in && err == nil {
			w.plugged = append(w.plugged, usb)
		}
	}
	m.mu.Unlock()
	return err
}

// Grow makes a virtual disk larger. The system in the machine then has to make its partition
// larger itself.
func (m *Manager) Grow(id, target string, gb int) error {
	t, ok := m.Text(id)
	if !ok {
		return errors.New("there is no such machine")
	}
	x, err := Read(t)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(x.Disks, func(d Disk) bool { return d.Target == target && d.Kind == "disk" })
	if i < 0 || !strings.HasPrefix(x.Disks[i].File, "/mnt/") {
		return errors.New("the machine has no such virtual disk")
	}
	d := x.Disks[i]
	if ok, why := m.ready(d.File); !ok {
		return fmt.Errorf("%s can't be used: %s", d.File, why)
	}
	if gb > 100000 || int64(gb)*gib <= space(d).Bytes {
		return errors.New("a disk can only become larger. What is at its end would be lost otherwise")
	}
	if m.Saved(id) {
		return errSaved
	}
	m.act.Lock()
	defer m.act.Unlock()
	if m.runs(id) {
		e, ok := m.more()
		if !ok {
			return errors.New("this isn't possible here")
		}
		return e.Resize(id, target, int64(gb)*gib)
	}
	if m.Store == nil {
		return errors.New("this isn't possible here")
	}
	return m.Store.Grow(d.File, d.Format, gb)
}

// Said is what QEMU said about a machine, since the server was started.
func (m *Manager) Said(id string) (string, error) {
	t, ok := m.Text(id)
	if !ok || m.Store == nil {
		return "", errors.New("there is no such machine")
	}
	x, err := Read(t)
	if err != nil {
		return "", err
	}
	return m.Store.Log(x.Name)
}

// All starts everything that is off, or asks everything that runs to shut down.
func (m *Manager) All(what string) error {
	if what != "start" && what != "stop" {
		return fmt.Errorf("%q isn't possible", what)
	}
	v, err := m.Look()
	if err != nil {
		return err
	}
	var bad []error
	for _, x := range v.Machines {
		off := x.State == "stopped" || x.State == "waiting" || x.State == "saved"
		if off != (what == "start") || x.State == "stopping" {
			continue
		}
		if x.State == "paused" {
			m.Do(x.ID, "resume")
		}
		if err := m.Do(x.ID, what); err != nil {
			bad = append(bad, fmt.Errorf("%s: %w", x.Name, err))
		}
	}
	return errors.Join(bad...)
}
