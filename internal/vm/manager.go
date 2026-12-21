package vm

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
)

// Service is the settings of all virtual machines.
type Service struct {
	Enabled bool   `toml:"enabled" json:"enabled"`
	Pool    string `toml:"pool" json:"pool"`                 // where the machines' firmware settings are
	Wait    int    `toml:"stop_seconds" json:"stop_seconds"` // to end by themselves
	Folder  string `toml:"folder" json:"folder"`             // for new disks
	Discs   string `toml:"discs" json:"discs"`               // with the discs for setting up systems
	Network string `toml:"network" json:"network"`           // for new machines, as in Link.To
	End     string `toml:"end" json:"end"`                   // when the server shuts down: "stop" or "save", which keeps their state on the pool
	Hold    bool   `toml:"hold" json:"hold"`                 // none starts by itself for now
	Drivers string `toml:"drivers" json:"drivers"`           // the disc with drivers for new Windows machines. Empty for the newest that is there
}

// Usual are the settings before somebody changes them.
var Usual = Service{Wait: 120, Folder: "/mnt/user/domains", Discs: "/mnt/user/isos", Network: nat, End: "stop"}

var pools = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

func (s Service) Valid() error {
	if s.Enabled && s.Pool == "" {
		return errors.New("the machines' firmware is kept in the system folder, which isn't on an open pool yet. Choose its pool on the page System folder")
	}
	if s.Pool != "" && (!pools.MatchString(s.Pool) || s.Pool == "user") {
		return fmt.Errorf("%q isn't a pool", s.Pool)
	}
	if s.Wait < 1 || s.Wait > 600 {
		return errors.New("machines get from 1 to 600 seconds to end")
	}
	if !goodIface.MatchString(s.Network) {
		return errors.New("a network is the name of a bridge, or direct: and that of a connection")
	}
	if s.End != "stop" && s.End != "save" {
		return errors.New("when the server shuts down, machines are shut down (stop) or their state is kept (save)")
	}
	if s.Drivers != "" && (!clean(s.Drivers) || !strings.HasPrefix(s.Drivers, "/mnt/")) {
		return fmt.Errorf("the file %q has to be below /mnt", s.Drivers)
	}
	for _, f := range []string{s.Folder, s.Discs} {
		if !clean(f) || !strings.HasPrefix(f, "/mnt/") {
			return fmt.Errorf("the folder %q has to be below /mnt", f)
		}
	}
	return nil
}

// Host does what needs the running system.
type Host interface {
	Ready(path string) (ok bool, why string)
	Up(s Service) error
	Down() error // ends all machines too
	Running() bool
	// MakeDisk makes an empty virtual disk, and the folder that it's in.
	MakeDisk(file, format string, gb int) error
	// Give lets a whole drive, or a partition of one, be written. All are protected at first.
	Give(dev string) error
	// Hardware are the kinds that a machine can have, such as pc-q35-9.2.
	Hardware() []string
	// Note writes a file that belongs to a machine's firmware or security chip. What is in
	// it can be made from a template.
	Note(dir, name string, what func(template []byte) ([]byte, error), template string) error
	// Noted reads such a file.
	Noted(file string) ([]byte, error)
}

// Manager looks after the machines.
type Manager struct {
	Dir     string // with the descriptions, such as /etc/arknas/vms
	Run     string // a folder that is empty after a restart of the server
	Persist func() error
	Host    Host
	Engine  Engine
	Log     func(string)
	// Free may refuse devices that the server needs itself. It's asked before each start.
	Free     func(Machine) error
	Files    Files
	Store    Store
	Depot    Depot         // where drivers for Windows come from
	Safe     bool          // none starts by itself this time
	Keep     string        // the folder for snapshots. Only for tests
	Patience time.Duration // how long somebody waits for a snapshot. Replaced in tests
	Listen   string        // where screens can be reached from outside. Empty for all addresses
	// System is the system folder, such as /mnt/data/system, or "" while it isn't known. The
	// machines' firmware settings follow it to its pool.
	System func() string

	mu      sync.Mutex
	set     Service
	stayed  string            // why the firmware settings wait to be moved, as said last
	again   bool              // the descriptions changed while libvirt was off: it's told them all anew
	all     map[string]string // the descriptions, by ID
	broken  []string
	live    live
	state   string // "off", "waiting", "starting", "running" or "failed"
	why     string
	held    map[string]int
	waits   map[string]string
	errs    map[string]string
	next    time.Time // after it didn't work
	tries   int
	ending  map[string]time.Time // machines that were asked to end
	calm    time.Time            // when starting with the server counts as having worked
	last    string
	act     sync.Mutex
	pause   time.Time // nothing else is started before this
	wake    chan bool
	out     map[string]Outside
	doors   map[string]*door
	snap    map[string]*busy
	snapErr map[string]string
	eyes    map[string]*watch
	shared  time.Time // when memory was last shared out. Only Tick uses it
	version [2]string // of libvirt and QEMU
}

// live outlasts a restart of this service, but not of the server.
type live struct {
	Booted bool              `json:"booted"`
	Want   []string          `json:"want"` // what should run
	Ran    map[string]string `json:"ran"`  // what was started and hasn't been ended by us, with the mark of its description then
	Notes  []string          `json:"notes"`
}

// Load reads everything.
func (m *Manager) Load() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.set, m.all, m.broken, m.state, m.live = Usual, map[string]string{}, nil, "off", live{}
	m.held, m.waits, m.errs, m.ending, m.wake = map[string]int{}, map[string]string{}, map[string]string{}, map[string]time.Time{}, make(chan bool, 1)
	bad := func(f string, err error) { m.broken = append(m.broken, fmt.Sprintf("%s can't be used: %v", f, err)) }
	if b, err := os.ReadFile(m.file()); err == nil {
		x := Usual
		if _, err = toml.Decode(string(b), &x); err == nil {
			err = x.Valid()
		}
		if err != nil {
			bad("vms.toml", err)
		} else {
			m.set = x
		}
	} else if !os.IsNotExist(err) {
		bad("vms.toml", err)
	}
	fs, _ := filepath.Glob(filepath.Join(m.Dir, "machines", "*.xml"))
	for _, f := range fs {
		b, err := os.ReadFile(f)
		var x Machine
		if err == nil {
			x, err = Read(string(b))
		}
		if err == nil && x.ID+".xml" != filepath.Base(f) {
			err = errors.New("it's about another machine")
		}
		if err != nil {
			bad(filepath.Base(f), err)
			continue
		}
		m.all[x.ID] = string(b)
	}
	if err := m.readOutside(); err != nil {
		bad("screens.toml", err)
		m.out = map[string]Outside{}
	}
	if b, err := os.ReadFile(filepath.Join(m.Run, "vms")); err == nil {
		json.Unmarshal(b, &m.live)
	}
	if m.live.Ran == nil {
		m.live.Ran = map[string]string{}
	}
}

func (m *Manager) file() string              { return filepath.Join(m.Dir, "vms.toml") }
func (m *Manager) textFile(id string) string { return filepath.Join(m.Dir, "machines", id+".xml") }
func (m *Manager) countFile() string         { return filepath.Join(m.Dir, "begun") }

func (m *Manager) keep() {
	b, _ := json.Marshal(m.live)
	put(filepath.Join(m.Run, "vms"), b)
}

func put(f string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(f+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(f+".new", f)
}

// store writes a file of the settings, or removes it if b is nil. If it can't be saved on
// the boot stick, the old one comes back.
func (m *Manager) store(f string, b []byte) error {
	old, had := os.ReadFile(f)
	set := func(b []byte, is bool) error {
		if is {
			return put(f, b)
		}
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := set(b, b != nil); err != nil {
		return err
	}
	if err := m.Persist(); err != nil {
		return errors.Join(err, set(old, had == nil))
	}
	return nil
}

func (m *Manager) wants(id string, yes bool) {
	m.live.Want = slices.DeleteFunc(m.live.Want, func(w string) bool { return w == id })
	if yes {
		m.live.Want = append(m.live.Want, id)
	}
	m.keep()
}

func mark(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text)))[:16] }

func (m *Manager) Nudge() {
	select {
	case m.wake <- true:
	default:
	}
}

func (m *Manager) Settings() Service {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.set
}

// SetSettings takes other ones into use.
func (m *Manager) SetSettings(s Service) error {
	follows := m.systemPool() != ""
	if follows { // the pool is that of the system folder. The machines' files go there by themselves
		s.Pool = cmp.Or(m.Settings().Pool, m.systemPool())
	}
	if err := s.Valid(); err != nil {
		return err
	}
	m.act.Lock()
	defer m.act.Unlock()
	old := m.Settings()
	m.mu.Lock()
	moved := !follows && old.Pool != "" && s.Pool != old.Pool && slices.ContainsFunc(m.sorted(), func(x Machine) bool { return x.TPM || x.Firmware != "bios" })
	m.mu.Unlock()
	if moved {
		return fmt.Errorf("the pool can't be changed now, because the settings of your machines' firmware are on %s", old.Pool)
	}
	b, err := toml.Marshal(s)
	if err == nil {
		err = m.store(m.file(), b)
	}
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.set, m.next = s, time.Time{}
	m.mu.Unlock()
	if m.Host.Running() && (!s.Enabled || s.Pool != old.Pool) {
		err = m.down()
	}
	m.Nudge()
	return err
}

// sorted are all machines in their order. The caller holds mu.
func (m *Manager) sorted() []Machine {
	out := []Machine{}
	for _, t := range m.all {
		if x, err := Read(t); err == nil {
			out = append(out, x)
		}
	}
	slices.SortFunc(out, func(a, b Machine) int {
		return cmp.Or(cmp.Compare(a.Order, b.Order), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// Work looks after everything until ctx ends.
func (m *Manager) Work(ctx context.Context) {
	for t := time.NewTicker(3 * time.Second); ctx.Err() == nil; {
		m.Doors()
		if err := m.Tick(ctx); err != nil && ctx.Err() == nil {
			m.say(err.Error())
		}
		select {
		case <-ctx.Done():
		case <-t.C:
		case <-m.wake:
		}
	}
	m.mu.Lock()
	begun := !m.calm.IsZero()
	m.mu.Unlock()
	if begun { // the server is switched off properly
		m.store(m.countFile(), nil)
	}
}

func (m *Manager) say(s string) {
	m.mu.Lock()
	again := s == m.last
	m.last = s
	m.mu.Unlock()
	if !again && m.Log != nil {
		m.Log("virtual machines: " + s)
	}
}

func within(p, dir string) bool { return p == dir || strings.HasPrefix(p, dir+"/") }

func (m *Manager) ready(path string) (bool, string) {
	m.mu.Lock()
	for d := range m.held {
		if within(path, d) {
			m.mu.Unlock()
			return false, "its storage is being closed"
		}
	}
	m.mu.Unlock()
	ok, why := m.Host.Ready(path)
	if !ok && why == "" {
		why = "its storage isn't there"
	}
	return ok, why
}

func (m *Manager) be(state, why string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state, m.why = state, why
}

// State says whether machines can run.
func (m *Manager) State() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

func (m *Manager) up() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch m.state {
	case "running":
		return nil
	case "off":
		return errors.New("virtual machines are switched off in the settings")
	case "failed":
		return errors.New("the service for virtual machines doesn't run: " + m.why)
	}
	return errors.New("virtual machines aren't ready yet. " + m.why)
}

// down ends all machines and libvirt. They start again with it.
func (m *Manager) down() error {
	if c, ok := m.Engine.(interface{ Close() }); ok {
		c.Close()
	}
	m.be("waiting", "")
	m.mu.Lock()
	m.live.Ran = map[string]string{}
	m.keep()
	m.mu.Unlock()
	return m.Host.Down()
}

// Tick makes everything as it should be.
func (m *Manager) Tick(ctx context.Context) error {
	m.act.Lock()
	defer m.act.Unlock()
	s, up := m.Settings(), m.Host.Running()
	if !s.Enabled {
		if up {
			return m.down()
		}
		m.be("off", "")
		return nil
	}
	var err error
	if s, up, err = m.toSystem(s, up); err != nil {
		return err
	}
	if ok, why := m.ready("/mnt/" + s.Pool); !ok {
		if up {
			if err := m.down(); err != nil {
				return err
			}
		}
		m.be("waiting", "The pool "+s.Pool+" is needed: "+why)
		return nil
	}
	m.mu.Lock()
	first, rest := m.state != "running", time.Now().Before(m.next)
	m.mu.Unlock()
	if !up {
		if rest {
			return nil
		}
		m.be("starting", "")
		if err := m.Host.Up(s); err != nil {
			m.be("failed", err.Error())
			m.mu.Lock()
			defer m.mu.Unlock()
			m.tries++
			m.next = time.Now().Add(time.Second << min(m.tries+2, 9))
			return err
		}
		first = true
	}
	ds, err := m.Engine.List()
	if err != nil {
		if first {
			m.be("failed", err.Error())
		}
		return err
	}
	if first {
		m.mu.Lock()
		all := m.sorted()
		m.mu.Unlock()
		if e, ok := m.more(); ok {
			if a, b, err := e.Versions(); err == nil {
				m.mu.Lock()
				m.version = [2]string{a, b}
				m.mu.Unlock()
			}
		}
		m.mu.Lock()
		again := m.again
		m.again = false
		m.mu.Unlock()
		for _, x := range all {
			if again || !slices.ContainsFunc(ds, func(d Dom) bool { return d.ID == x.ID }) {
				if err := m.define(x.ID); err != nil {
					m.mu.Lock()
					m.errs[x.ID] = err.Error()
					m.mu.Unlock()
				}
			}
		}
		if ds, err = m.Engine.List(); err != nil {
			return err
		}
		m.boot(all)
		m.mu.Lock()
		m.state, m.why, m.tries = "running", "", 0
		m.mu.Unlock()
	}
	m.mu.Lock()
	calm := !m.calm.IsZero() && time.Now().After(m.calm)
	if calm {
		m.calm = time.Time{}
	}
	m.mu.Unlock()
	if calm {
		if err := m.store(m.countFile(), nil); err != nil {
			m.say(err.Error())
		}
	}
	m.watching(ds)
	m.sharing(ds)
	return m.follow(ctx, ds)
}

// boot decides once after each start of the server which machines start with it. If one
// that has a device of the server for itself stopped the whole server twice soon after it
// was started, the server would never come up again. So then they wait for somebody.
func (m *Manager) boot(all []Machine) {
	// These were running when the server was shut down, so they go on.
	back := map[string]bool{}
	if m.Store != nil {
		for _, x := range all {
			back[x.ID] = m.Saved(x.ID) && m.Store.There(m.stateFile(x.ID)+again)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.live.Booted {
		return
	}
	m.live.Booted, m.live.Notes = true, nil
	if m.set.Hold {
		m.live.Notes = []string{"No machine was started by itself, because that is switched off in the settings for now"}
		m.keep()
		return
	}
	var bold, names []string
	for _, x := range all {
		if x.Start && !m.Safe && len(x.PCI) > 0 {
			bold, names = append(bold, x.ID), append(names, x.Name)
		}
	}
	if len(bold) > 0 {
		b, _ := os.ReadFile(m.countFile())
		n := strings.Count(string(b), "x")
		if n >= 2 {
			m.live.Notes = []string{fmt.Sprintf("The server was cut off twice soon after machines with devices of their own had started. So these weren't started this time: %s. Start them yourself when you know the reason", strings.Join(names, ", "))}
			m.mu.Unlock()
			m.store(m.countFile(), nil)
			m.mu.Lock()
		} else {
			m.mu.Unlock()
			err := m.store(m.countFile(), []byte(strings.Repeat("x", n+1)))
			m.mu.Lock()
			if err == nil {
				m.calm = time.Now().Add(10 * time.Minute)
			}
			bold = nil
		}
	}
	for _, x := range all {
		if (x.Start || back[x.ID]) && !m.Safe && !slices.Contains(bold, x.ID) {
			m.wants(x.ID, true)
		}
	}
	m.keep()
}

// define tells libvirt about a machine, and keeps what it adds, such as the places of its
// devices. Otherwise these could change later, and Windows would ask to be activated again.
func (m *Manager) define(id string) error {
	m.mu.Lock()
	t := m.all[id]
	m.mu.Unlock()
	now, err := m.Engine.Define(t)
	if err != nil {
		return err
	}
	n, err := parse(now)
	if err != nil {
		return err
	}
	if now = n.String(); now == t {
		return nil
	}
	if err := m.store(m.textFile(id), []byte(now)); err != nil {
		return err
	}
	m.mu.Lock()
	m.all[id] = now
	m.mu.Unlock()
	return nil
}

// places says which of a machine's files can't be used now, or "".
func (m *Manager) places(text string) string {
	n, err := parse(text)
	if err != nil {
		return err.Error()
	}
	home := HomeOf(m.Settings().Pool)
	for _, f := range uses(n) {
		if within(f, home) {
			continue
		}
		if ok, why := m.ready(f); !ok {
			return f + " can't be used: " + why
		}
	}
	return ""
}

// Home is where the machines' firmware settings are on a pool. Shares don't show it.
func Home(pool string) string { return mntDir + "/" + pool + "/system/vms" }

// OldHome is where versions before 1.0.6 kept them, at the top of a pool.
func OldHome(pool string) string { return mntDir + "/" + pool + "/.arknas-vms" }

var mntDir = "/mnt" // replaced in tests

// HomeOf is where they are on a pool now: at the old place until they are carried to the
// system folder, which waits until no machine runs.
func HomeOf(pool string) string {
	if _, err := os.Lstat(Home(pool)); err != nil {
		if st, err := os.Lstat(OldHome(pool)); err == nil && st.IsDir() {
			return OldHome(pool)
		}
	}
	return Home(pool)
}

// follow starts what should run and can, and ends what lost its files.
func (m *Manager) follow(ctx context.Context, ds []Dom) error {
	m.mu.Lock()
	all := m.sorted()
	want := slices.Clone(m.live.Want)
	m.mu.Unlock()
	waits := map[string]string{}
	by := map[string]Dom{}
	for _, d := range ds {
		by[d.ID] = d
	}
	var bad []error
	for _, x := range all {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		d, there := by[x.ID]
		m.mu.Lock()
		text := m.all[x.ID]
		_, ran := m.live.Ran[x.ID]
		failed := m.errs[x.ID] != ""
		m.mu.Unlock()
		wanted := slices.Contains(want, x.ID)
		if there && d.State != "stopped" {
			if why := m.places(text); why != "" {
				m.say(x.Name + " ends: " + why)
				if err := m.drop(x.ID); err != nil {
					bad = append(bad, err)
				}
				if !wanted {
					m.mu.Lock()
					m.wants(x.ID, true)
					m.mu.Unlock()
				}
				waits[x.ID] = why
			} else if !ran { // somebody started it with another program
				m.mu.Lock()
				m.live.Ran[x.ID] = mark(text)
				m.wants(x.ID, true)
				m.mu.Unlock()
			}
			continue
		}
		m.mu.Lock()
		delete(m.ending, x.ID)
		m.mu.Unlock()
		if ran { // it has ended by itself, as a computer that somebody switches off
			m.mu.Lock()
			delete(m.live.Ran, x.ID)
			m.wants(x.ID, false)
			if d.Bad != "" {
				m.errs[x.ID] = d.Bad
			}
			m.mu.Unlock()
			continue
		}
		if !wanted || failed {
			continue
		}
		m.mu.Lock()
		wait := time.Until(m.pause)
		m.mu.Unlock()
		if wait > 0 {
			waits[x.ID] = fmt.Sprintf("it's started in %d seconds, after the one before it", int(wait.Seconds())+1)
			continue
		}
		if why := m.places(text); why != "" {
			waits[x.ID] = why
			continue
		}
		if err := m.begin(x.ID); err != nil {
			bad = append(bad, fmt.Errorf("%s doesn't start: %w", x.Name, err))
			continue
		}
		if x.Wait > 0 {
			m.mu.Lock()
			m.pause = time.Now().Add(time.Duration(x.Wait) * time.Second) // nobody waits here, because storage may have to be closed
			m.mu.Unlock()
		}
	}
	m.mu.Lock()
	m.waits = waits
	m.mu.Unlock()
	return errors.Join(bad...)
}

// begin starts a machine. The caller holds act, and has looked at its files.
func (m *Manager) begin(id string) error {
	var err error
	m.mu.Lock()
	delete(m.eyes, id) // what was seen before its last end, such as its address, may have changed
	m.mu.Unlock()
	if m.Free != nil {
		t, _ := m.Text(id)
		x, _ := Read(t)
		err = m.Free(x)
		for _, d := range x.Disks {
			if err == nil && d.Kind == "disk" && strings.HasPrefix(d.File, "/dev/") {
				err = m.Host.Give(d.File)
			}
		}
	}
	if err == nil {
		err = m.recall(id)
	}
	if err == nil {
		err = m.define(id)
	}
	if err == nil {
		if m.Saved(id) {
			err = m.goOn(id)
		} else {
			err = m.Engine.Do(id, "start")
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.errs[id] = err.Error()
		return err
	}
	delete(m.errs, id)
	m.live.Ran[id] = mark(m.all[id])
	m.wants(id, true)
	return nil
}

// drop ends a machine because its files go away. It starts again when they're back.
func (m *Manager) drop(id string) error {
	m.mu.Lock()
	delete(m.live.Ran, id)
	m.keep()
	wait := time.Duration(m.set.Wait) * time.Second
	m.mu.Unlock()
	return end(m.Engine, func(d Dom) bool { return d.ID == id }, wait)
}

// Leave lets go of a disk or pool, so that it can be unmounted.
func (m *Manager) Leave(folders []string) (done func(), err error) {
	step := func(n int) {
		m.mu.Lock()
		defer m.mu.Unlock()
		for _, f := range folders {
			if m.held[f] += n; m.held[f] <= 0 {
				delete(m.held, f)
			}
		}
	}
	step(1)
	done = func() { step(-1); m.Nudge() }
	m.stopSnaps()
	m.act.Lock()
	defer m.act.Unlock()
	if !m.Host.Running() {
		return done, nil
	}
	if slices.Contains(folders, "/mnt/"+m.Settings().Pool) {
		if err := m.down(); err != nil {
			done()
			return nil, err
		}
		return done, nil
	}
	ds, err := m.Engine.List()
	if err != nil {
		done()
		return nil, err
	}
	var all sync.WaitGroup
	bad := make([]error, len(ds))
	for i, d := range ds {
		m.mu.Lock()
		t := m.all[d.ID]
		m.mu.Unlock()
		n, err := parse(t)
		if err != nil || d.State == "stopped" {
			continue
		}
		if slices.ContainsFunc(uses(n), func(u string) bool {
			return slices.ContainsFunc(folders, func(f string) bool { return within(u, f) || within(f, u) })
		}) {
			all.Add(1)
			go func() {
				defer all.Done()
				m.mu.Lock()
				if !slices.Contains(m.live.Want, d.ID) {
					m.wants(d.ID, true)
				}
				m.mu.Unlock()
				if x, err := read(n); err == nil && d.State == "running" && way(m.Settings(), x) == "save" && m.Store != nil && !slices.ContainsFunc(folders, func(f string) bool { return within(m.stateFile(d.ID), f) }) {
					if err := m.save(d.ID, true); err == nil {
						m.mu.Lock()
						delete(m.live.Ran, d.ID)
						m.keep()
						m.mu.Unlock()
						return
					}
				}
				bad[i] = m.drop(d.ID)
			}()
		}
	}
	all.Wait()
	if err := errors.Join(bad...); err != nil {
		done()
		return nil, err
	}
	return done, nil
}

// Text is a machine's description.
func (m *Manager) Text(id string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.all[id]
	return t, ok
}

// Risks say what a machine could do to the server.
func Risks(text string) []string {
	n, err := parse(text)
	if err != nil {
		return nil
	}
	return risks(n)
}

// Judge says what a new description would become: what is wrong with it, or its risks.
func Judge(text string) ([]string, error) {
	n, err := parse(text)
	if err != nil {
		return nil, fmt.Errorf("the description has a mistake: %w", err)
	}
	if _, err := read(n); err != nil {
		return nil, err
	}
	plain(n)
	return risks(n), wrong(n)
}

// Set changes a machine, or makes one if x has no ID. Missing disks with a size are made.
func (m *Manager) Set(x Machine) (Machine, error) {
	if err := x.Valid(); err != nil {
		return x, err
	}
	var n *node
	if x.ID != "" {
		t, ok := m.Text(x.ID)
		if !ok {
			return x, errors.New("there is no such machine")
		}
		n, _ = parse(t)
	}
	s := m.Settings()
	if s.Pool == "" {
		return x, errors.New("choose a pool for virtual machines in the settings first")
	}
	n, err := write(n, x, HomeOf(s.Pool))
	if err != nil {
		return x, err
	}
	made := []string{}
	undo := func() {
		for _, f := range made {
			os.Remove(f)
		}
	}
	for _, d := range x.Disks {
		if d.New == 0 || d.File == "" {
			continue
		}
		if ok, why := m.ready(d.File); !ok {
			undo()
			return x, fmt.Errorf("%s can't be used: %s", d.File, why)
		}
		if err := m.Host.MakeDisk(d.File, d.Format, d.New); err != nil {
			undo()
			return x, err
		}
		made = append(made, d.File)
	}
	out, err := m.take(n)
	if err != nil {
		undo()
	}
	return out, err
}

// SetText changes a machine's whole description, or makes one from it.
func (m *Manager) SetText(id, text string) (Machine, error) {
	n, err := parse(text)
	if err != nil {
		return Machine{}, fmt.Errorf("the description has a mistake: %w", err)
	}
	if n.find("uuid").val() == "" {
		n.need("uuid").say(cmp.Or(id, newID()))
	}
	x, err := read(n)
	if err == nil {
		err = wrong(n)
	}
	if err != nil {
		return x, err
	}
	if !goodName.MatchString(x.Name) || len(x.ID) != 36 || strings.ContainsAny(x.ID, "/. ") {
		return x, errors.New("the description needs a name with up to 63 letters, digits, spaces and . _ - + ( ), and a uuid")
	}
	x.ID = strings.ToLower(x.ID)
	n.find("uuid").say(x.ID)
	if id != "" && x.ID != id {
		return x, errors.New("a machine's own number (uuid) can't be changed")
	}
	if _, ok := m.Text(x.ID); ok && id == "" {
		return x, errors.New("there is a machine with this number (uuid) already")
	}
	return m.take(n)
}

// take saves a description and tells libvirt. If libvirt refuses it, nothing changes.
func (m *Manager) take(n *node) (Machine, error) {
	plain(n)
	x, err := read(n)
	if err != nil {
		return x, err
	}
	m.act.Lock()
	defer m.act.Unlock()
	return m.takeNow(n)
}

func (m *Manager) takeNow(n *node) (Machine, error) {
	x, err := read(n)
	if err != nil {
		return x, err
	}
	m.mu.Lock()
	old, had := m.all[x.ID]
	taken := slices.ContainsFunc(m.sorted(), func(o Machine) bool { return o.Name == x.Name && o.ID != x.ID })
	m.mu.Unlock()
	if taken {
		return x, fmt.Errorf("there is a machine %s already", x.Name)
	}
	if err := m.up(); err != nil { // only libvirt can say whether it's right
		return x, err
	}
	was, _ := Read(old)
	if had && !same(was, x) && m.Saved(x.ID) { // its kept state knows nothing of it
		return x, errSaved
	}
	if had && was.Name != x.Name {
		ds, err := m.Engine.List()
		if err != nil {
			return x, err
		}
		for _, d := range ds {
			if d.ID == x.ID && d.State != "stopped" {
				return x, errors.New("the name can only be changed while the machine is off")
			}
		}
		if err := m.Engine.Forget(x.ID); err != nil {
			return x, err
		}
	}
	back := func() {
		if had {
			m.Engine.Define(old)
		} else {
			m.Engine.Forget(x.ID)
		}
	}
	now, err := m.Engine.Define(n.String())
	if err != nil {
		if had && was.Name != x.Name {
			back()
		}
		return x, fmt.Errorf("the machine can't be like that: %w", err)
	}
	if n, err = parse(now); err == nil {
		err = m.store(m.textFile(x.ID), []byte(n.String()))
	}
	if err != nil {
		back()
		return x, err
	}
	m.mu.Lock()
	m.all[x.ID] = n.String()
	delete(m.errs, x.ID)
	m.mu.Unlock()
	return read(n)
}

// Arrange says whether a machine starts with the server, and when.
func (m *Manager) Arrange(id string, start bool, order, wait int) error {
	t, ok := m.Text(id)
	if !ok {
		return errors.New("there is no such machine")
	}
	x, err := Read(t)
	if err != nil {
		return err
	}
	x.Start, x.Order, x.Wait = start, order, wait
	_, err = m.Set(x)
	return err
}

// Do is start, stop, end, restart, reset, pause, resume, save (its state is kept, and it's
// off) or forget (that state).
func (m *Manager) Do(id, what string) error {
	if err := m.up(); err != nil {
		return err
	}
	t, ok := m.Text(id)
	if !ok {
		return errors.New("there is no such machine")
	}
	want := func(yes bool) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.wants(id, yes)
		delete(m.errs, id)
	}
	// Much memory takes a while to write or read, so those who ask only wait a little.
	if what == "save" {
		return m.startSnap(id, "keeping its state", func(context.Context) error {
			if err := m.save(id, false); err != nil {
				return err
			}
			want(false)
			m.mu.Lock()
			defer m.mu.Unlock()
			delete(m.live.Ran, id)
			m.keep()
			return nil
		})
	}
	if what == "start" && m.Saved(id) {
		if why := m.places(t); why != "" {
			return errors.New(why)
		}
		return m.startSnap(id, "going on from where it was", func(context.Context) error { return m.begin(id) })
	}
	m.act.Lock()
	defer m.act.Unlock()
	switch what {
	case "start":
		if why := m.places(t); why != "" {
			return errors.New(why)
		}
		return m.begin(id)
	case "stop": // it may take a while, so nobody waits for it here
		if err := m.Engine.Do(id, "shutdown"); err != nil {
			return err
		}
		want(false)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.ending[id] = time.Now()
		return nil
	case "end":
		want(false)
		return m.Engine.Do(id, "end")
	case "forget":
		want(false)
		return m.forget(id)
	case "restart":
		return m.Engine.Do(id, "reboot")
	case "reset", "pause", "resume":
		return m.Engine.Do(id, what)
	}
	return fmt.Errorf("%q isn't possible", what)
}

// Remove removes a machine's description, and its virtual disks only if disks is true. A
// file that another machine uses too stays.
func (m *Manager) Remove(id string, disks bool) (left []string, err error) {
	t, ok := m.Text(id)
	if !ok {
		return nil, errors.New("there is no such machine")
	}
	if err := m.up(); err != nil {
		return nil, err
	}
	m.act.Lock()
	defer m.act.Unlock()
	snaps := m.snapshots(id)
	if len(snaps) > 0 && !disks {
		return nil, errors.New("it still has snapshots. Remove them first, or remove the machine together with its disks")
	}
	ds, err := m.Engine.List()
	if err != nil {
		return nil, err
	}
	for _, d := range ds {
		if d.ID == id && d.State != "stopped" {
			return nil, errors.New("the machine has to be off")
		}
		if d.ID == id {
			if err := m.Engine.Forget(id); err != nil {
				return nil, err
			}
		}
	}
	if err := m.store(m.textFile(id), nil); err != nil {
		m.Engine.Define(t)
		return nil, err
	}
	m.forget(id)
	m.mu.Lock()
	o := maps.Clone(m.out)
	m.mu.Unlock()
	if o[id].Port > 0 {
		if delete(o, id); m.saveOutside(o) != nil {
			o = nil // what is left of it has no machine, so it does nothing
		}
	}
	m.mu.Lock()
	if o != nil {
		m.out = o
	}
	delete(m.all, id)
	delete(m.live.Ran, id)
	delete(m.errs, id)
	m.wants(id, false)
	others := m.sorted()
	m.mu.Unlock()
	x, _ := Read(t)
	for _, d := range x.Disks {
		if d.Kind != "disk" || !strings.HasPrefix(d.File, "/mnt/") {
			continue
		}
		shared := slices.ContainsFunc(others, func(o Machine) bool {
			return slices.ContainsFunc(o.Disks, func(e Disk) bool { return e.File == d.File })
		})
		if !disks || shared {
			left = append(left, d.File)
			continue
		}
		if err := os.Remove(d.File); err != nil && !os.IsNotExist(err) {
			left = append(left, d.File)
		}
		os.Remove(filepath.Dir(d.File)) // if it's empty now
	}
	for _, s := range snaps {
		if err := m.dropSnap(filepath.Join(m.snapHome(id), s.Name), s); err != nil {
			m.Log(fmt.Sprintf("snapshots of %s: %v", x.Name, err))
		}
	}
	if disks { // without its disks, nobody needs these
		n, _ := parse(t)
		if v := n.find("os/nvram").val(); within(v, HomeOf(m.Settings().Pool)) && clean(v) {
			os.Remove(v)
		}
		os.RemoveAll(filepath.Join(HomeOf(m.Settings().Pool), "tpm", id))
	}
	return left, nil
}

// Seen is a machine in the list.
type Seen struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Comment string  `json:"comment,omitempty"`
	OS      string  `json:"os"`
	State   string  `json:"state"` // "running", "paused", "sleeping", "stopping", "stopped", "waiting" or "saved" (off, but its state is kept)
	Why     string  `json:"why,omitempty"`
	Start   bool    `json:"start"`
	Order   int     `json:"order"`
	Wait    int     `json:"wait_seconds"`
	Memory  int     `json:"memory_mb"`
	CPUs    int     `json:"cpus"`
	Screen  bool    `json:"screen"`                 // can be shown
	Outside int     `json:"outside_port,omitempty"` // where programs on other computers reach it
	Changed bool    `json:"changed"`                // it was changed since it was started, and needs a start for that
	Disks   []Space `json:"disks"`
	PCI     int     `json:"devices"`

	System    string   `json:"system,omitempty"` // a key of Systems
	Web       string   `json:"web,omitempty"`
	Pinned    string   `json:"pinned,omitempty"`
	Drives    []Drive  `json:"drives"`
	Cards     []Card   `json:"networks"`
	From      string   `json:"addresses_from,omitempty"` // "agent" if the machine said them, "seen" if the server saw them in its network
	Agent     bool     `json:"agent"`                    // the program in it that answers questions of the server
	Desktop   string   `json:"desktop,omitempty"`        // the address where Windows lets others use its screen
	Devices   []string `json:"own"`                      // the server's devices that it has, as in Device.ID
	Plugged   []string `json:"plugged"`                  // those at USB that it only has until it ends
	Folders   []string `json:"folders"`
	Snapshots int      `json:"snapshots"`
	Use       *Load    `json:"use,omitempty"`
	End       string   `json:"end,omitempty"`
	Firm      string   `json:"no_save,omitempty"` // why its state can't be kept
	Busy      string   `json:"busy,omitempty"`    // what is being done with it
	Failed    string   `json:"failed,omitempty"`  // why the last of these didn't work
}

// Space is how much a virtual disk needs.
type Space struct {
	File  string `json:"file"`
	Bytes int64  `json:"bytes"`
	Used  int64  `json:"used_bytes"`
}

// View is everything on the page.
type View struct {
	State    string   `json:"state"` // "off", "waiting", "starting", "running" or "failed"
	Why      string   `json:"why,omitempty"`
	Notes    []string `json:"notes"`
	Machines []Seen   `json:"machines"`
	Libvirt  string   `json:"libvirt,omitempty"` // the versions
	QEMU     string   `json:"qemu,omitempty"`
	Hold     bool     `json:"hold,omitempty"` // none starts by itself for now
}

// Look puts everything together.
func (m *Manager) Look() (View, error) {
	by := map[string]Dom{}
	if m.up() == nil {
		ds, err := m.Engine.List()
		if err != nil {
			return View{Notes: []string{}, Machines: []Seen{}}, err
		}
		for _, d := range ds {
			by[d.ID] = d
		}
	}
	m.mu.Lock()
	saved, count := map[string]bool{}, map[string]int{}
	ids := slices.Collect(maps.Keys(m.all))
	m.mu.Unlock()
	for _, id := range ids {
		saved[id] = by[id].State == "stopped" && m.Saved(id)
		if m.Settings().Pool != "" {
			l, _ := os.ReadDir(m.snapHome(id))
			count[id] = len(l)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	v := View{State: m.state, Why: m.why, Libvirt: m.version[0], QEMU: m.version[1], Hold: m.set.Hold, Notes: append(slices.Clone(m.broken), m.live.Notes...), Machines: []Seen{}}
	if v.Notes == nil {
		v.Notes = []string{}
	}
	for _, x := range m.sorted() {
		d := by[x.ID]
		s := Seen{ID: x.ID, Name: x.Name, Comment: x.Comment, OS: x.OS, State: cmp.Or(d.State, "stopped"), Why: cmp.Or(m.errs[x.ID], d.Bad), Start: x.Start, Order: x.Order, Wait: x.Wait, Memory: x.Memory, CPUs: x.CPUs, PCI: len(x.PCI), Disks: []Space{},
			System: x.System, Web: x.Web, Pinned: x.Pinned, Drives: []Drive{}, Cards: []Card{}, Devices: append(append([]string{}, x.PCI...), x.USB...), Plugged: []string{}, Folders: []string{}, Snapshots: count[x.ID], End: x.End, Firm: firm(x)}
		for _, f := range x.Folders {
			s.Folders = append(s.Folders, f.Outside)
		}
		if b := m.snap[x.ID]; b != nil {
			s.Busy = b.what
		}
		s.Failed = m.snapErr[x.ID]
		w := m.eyes[x.ID]
		if w != nil && s.State != "stopped" {
			s.Use, s.Agent, s.Desktop, s.Plugged = w.load, w.agent, w.desktop, append(s.Plugged, w.plugged...)
			if len(w.found) > 0 {
				s.From = w.from
			}
		} else {
			w = nil
		}
		for _, l := range x.Links {
			c := Card{MAC: l.MAC, To: l.To, Model: l.Model, Addresses: []string{}}
			for i := 0; w != nil && i < len(w.found); i++ {
				if w.found[i].MAC == l.MAC {
					c.Addresses = append(c.Addresses, w.found[i].Address)
				}
			}
			s.Cards = append(s.Cards, c)
		}
		if o := m.out[x.ID]; o.On {
			s.Outside = o.Port
			if d := m.doors[x.ID]; d != nil && d.why != "" && s.Why == "" {
				s.Why = "its screen can't be reached by other programs: " + d.why
			}
		}
		if s.State == "stopped" {
			if w := m.waits[x.ID]; w != "" {
				s.State, s.Why = "waiting", w
			} else if saved[x.ID] {
				s.State = "saved"
			}
		} else {
			s.Screen = x.Screen == "vnc"
			if r := m.live.Ran[x.ID]; r != "" && r != mark(m.all[x.ID]) {
				s.Changed = true
			}
			if t := m.ending[x.ID]; !t.IsZero() && s.State == "running" {
				if s.State = "stopping"; time.Since(t) > time.Minute {
					s.Why = "it doesn't react to the request to shut down"
				}
			}
		}
		for _, d := range x.Disks {
			q := Drive{Target: d.Target, Kind: d.Kind, File: d.File, Bus: d.Bus, Format: d.Format}
			if d.Kind == "disk" && strings.HasPrefix(d.File, "/mnt/") {
				f := space(d)
				s.Disks, q.Bytes, q.Used = append(s.Disks, f), f.Bytes, f.Used
			}
			s.Drives = append(s.Drives, q)
		}
		v.Machines = append(v.Machines, s)
	}
	return v, nil
}

// Use is what a machine uses now.
func (m *Manager) Use(id string) (Load, error) {
	if err := m.up(); err != nil {
		return Load{}, err
	}
	return m.Engine.Use(id)
}

// Screen connects to a machine's picture.
func (m *Manager) Screen(id string) (net.Conn, error) {
	if err := m.up(); err != nil {
		return nil, err
	}
	t, err := m.Engine.Live(id)
	if err != nil {
		return nil, err
	}
	return screen(t)
}

// Place is which files and folders a machine knows by their names.
type Place struct {
	Name  string
	Runs  bool
	Files []string
}

// Places lists them for all machines, also those that don't run.
func (m *Manager) Places() ([]Place, error) {
	v, err := m.Look()
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Place
	for _, s := range v.Machines {
		n, err := parse(m.all[s.ID])
		if err != nil {
			continue // it can't be started either
		}
		p := Place{Name: s.Name, Runs: s.State != "stopped" && s.State != "waiting", Files: uses(n)}
		for _, d := range n.find("devices").all("disk") {
			if f := d.find("source").get("dev"); f != "" {
				p.Files = append(p.Files, f)
			}
		}
		out = append(out, p)
	}
	return out, nil
}
