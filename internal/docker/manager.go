package docker

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/task"
)

// Settings are for all containers together.
type Daemon struct {
	Enabled  bool   `toml:"enabled" json:"enabled"`
	Pool     string `toml:"pool" json:"pool"`                   // where Docker keeps images and its own files
	Check    bool   `toml:"check_updates" json:"check_updates"` // every day
	Renew    Renew  `toml:"updates" json:"updates"`
	LogSize  int    `toml:"log_mb" json:"log_mb"`             // of each container, at most
	StopTime int    `toml:"stop_seconds" json:"stop_seconds"` // that containers get to end by themselves
	// Copy is Unraid's file with its images and volumes. During a trial, Docker uses what is in
	// it, and keeps every change elsewhere. Only the trial sets it.
	Copy     string    `toml:"copy,omitempty" json:"copy,omitempty"`
	Networks []Network `toml:"networks,omitempty" json:"networks"`
	Pids     int       `toml:"processes" json:"processes"` // of each container, at most. 0 is no limit
	// Reach lets the server and the containers with an address of their own reach each other.
	// The kernel keeps them apart otherwise.
	Reach bool   `toml:"reach,omitempty" json:"reach"`
	Data  string `toml:"appdata" json:"appdata"`   // where programs keep their settings, if nobody says otherwise
	Keep  int    `toml:"versions" json:"versions"` // how many earlier versions of a Compose file are kept
	Build bool   `toml:"build" json:"build"`       // Compose files may make programs from a Dockerfile
}

// Data is the usual place for programs' own files.
const Data = "/mnt/user/appdata"

// Usual is what a new server has.
var Usual = Daemon{Check: true, Renew: Renew{Days: 3, At: "04:30"}, LogSize: 50, StopTime: 10, Networks: []Network{}, Pids: 2048, Data: Data, Keep: 10, Build: true}

// Network is one that the owner made.
type Network struct {
	Name     string `toml:"name" json:"name"`
	Driver   string `toml:"driver" json:"driver"`                     // "bridge", "macvlan" or "ipvlan"
	Parent   string `toml:"parent,omitempty" json:"parent,omitempty"` // the server's connection, for the last two
	Subnet   string `toml:"subnet,omitempty" json:"subnet,omitempty"`
	Gateway  string `toml:"gateway,omitempty" json:"gateway,omitempty"`
	Range    string `toml:"range,omitempty" json:"range,omitempty"` // from which addresses are given out
	Internal bool   `toml:"internal,omitempty" json:"internal,omitempty"`
}

func (n Network) Valid() error {
	if !names.MatchString(n.Name) || slices.Contains([]string{"bridge", "host", "none", "default"}, n.Name) {
		return fmt.Errorf("%q can't be a network's name", n.Name)
	}
	if !slices.Contains([]string{"bridge", "macvlan", "ipvlan"}, n.Driver) {
		return fmt.Errorf("a network is a bridge, macvlan or ipvlan, not %q", n.Driver)
	}
	if n.Driver != "bridge" && (n.Parent == "" || n.Subnet == "") {
		return fmt.Errorf("the network %s needs one of the server's connections, and the addresses that are used there", n.Name)
	}
	if n.Driver == "bridge" && n.Parent != "" {
		return fmt.Errorf("the network %s is a bridge, so it can't have one of the server's connections", n.Name)
	}
	if n.Subnet == "" && (n.Gateway != "" || n.Range != "") {
		return fmt.Errorf("say which addresses the network %s has", n.Name)
	}
	if n.Subnet != "" {
		s, err := netip.ParsePrefix(n.Subnet)
		if err != nil {
			return fmt.Errorf("%q isn't a range of addresses such as 192.168.1.0/24", n.Subnet)
		}
		if n.Gateway != "" {
			if g, err := netip.ParseAddr(n.Gateway); err != nil || !s.Contains(g) {
				return fmt.Errorf("the gateway %q isn't in %s", n.Gateway, n.Subnet)
			}
		}
		if n.Range != "" {
			if r, err := netip.ParsePrefix(n.Range); err != nil || !s.Contains(r.Addr()) || r.Bits() < s.Bits() {
				return fmt.Errorf("the range %q isn't in %s", n.Range, n.Subnet)
			}
		}
	}
	return nil
}

func (n Network) body() map[string]any {
	b := map[string]any{"Name": n.Name, "Driver": n.Driver, "Internal": n.Internal, "CheckDuplicate": true, "Labels": map[string]string{ours: "network"}}
	if n.Subnet != "" {
		b["IPAM"] = map[string]any{"Driver": "default", "Config": []Range{{n.Subnet, n.Gateway, n.Range}}}
	}
	if n.Parent != "" {
		b["Options"] = map[string]string{"parent": n.Parent}
	}
	return b
}

// notPool are the folders below /mnt that are never a pool of their own.
var notPool = regexp.MustCompile(`^(disk[0-9]*|disks|user|user0|parity[0-9]*|remotes|rootshare|addons|flash|boot)$`)

func (s Daemon) Valid() error {
	if s.Enabled && s.Pool == "" {
		return errors.New("Docker keeps its files in the system folder, which isn't on an open pool yet. Choose its pool on the page System folder")
	}
	if s.Pool != "" && (!names.MatchString(s.Pool) || s.Pool == "user") {
		return fmt.Errorf("%q can't be a pool", s.Pool)
	}
	if s.LogSize < 1 || s.LogSize > 10000 {
		return errors.New("a container's log can have from 1 to 10000 MB")
	}
	if s.StopTime < 1 || s.StopTime > 600 {
		return errors.New("containers get from 1 to 600 seconds to end")
	}
	if !limit(s.Pids) {
		return errPids
	}
	if s.Keep < 0 || s.Keep > 50 {
		return errors.New("up to 50 earlier versions of a Compose file can be kept")
	}
	if d := s.Data; d != "" && (!within(d, "/mnt") || strings.Count(d, "/") < 2 || strings.Count(d, "/") == 2 && notPool.MatchString(path.Base(d)) || filepath.Clean(d) != d || strings.ContainsAny(d, "\x00\n\"'$:") || banned(d) != nil) {
		return fmt.Errorf("%q can't be the place for the programs' own files. Choose a share, a folder in one such as /mnt/user/appdata, or a pool", d)
	}
	if err := s.Renew.Valid(); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, n := range s.Networks {
		if err := n.Valid(); err != nil {
			return err
		}
		if seen[n.Name] {
			return fmt.Errorf("the network %s is in it twice", n.Name)
		}
		seen[n.Name] = true
	}
	return nil
}

// Host does what needs the running system.
type Host interface {
	// Ready asks the storage service whether a folder below /mnt can be used.
	Ready(path string) (ok bool, why string)
	// Up starts Docker with its files on a pool. Down ends it, with everything in it.
	Up(s Daemon) error
	Down() error
	// Running also names this run of Docker. After a restart it has another name.
	Running() (up bool, run string)
	// Folder makes a missing folder for a container.
	Folder(path string) error
	Zone() string
	// Compose runs Docker's own program for a group of containers.
	// Look checks a Compose file without the rights of root, so that it can't name files of the
	// system which nobody may read.
	Look(ctx context.Context, name, dir string) error
	Compose(ctx context.Context, dir string, say func(string), args ...string) (string, error)
	// Lans are the server's connections at home.
	Lans() []Lan
	// Reach makes a way between the server and containers that have an address of their own.
	// What was there before and isn't named is removed.
	Reach(ways []Way) error
	// Reached says whether the ways are there as Reach makes them now: also after the server
	// got its address later, or anything else removed them.
	Reached(ways []Way) bool
	// Files reads some small files of a folder below /mnt, without following links.
	Files(dir string, names []string) (map[string]string, error)
	// Moving says whether Docker's files are elsewhere than in the system folder on the pool
	// to: on the pool from, or where an earlier version kept them. Carry takes them there
	// while Docker doesn't run, and Drop deletes what was left once it runs there.
	Moving(from, to string) bool
	Carry(ctx context.Context, from, to string) (Leftover, error)
	Drop(Leftover) error
}

// Manager looks after everything with Docker.
type Manager struct {
	Dir     string // with the descriptions, such as /etc/arknas/docker
	Run     string // a folder that is empty after a restart of the server
	Persist func() error
	Host    Host
	Engine  *Engine
	Tasks   *task.Runner
	Log     func(string)
	Safe    bool // nothing starts by itself this time
	// Shipped is the picture that came with an entry of the list. part is a container of a group.
	Shipped func(from, part string) []byte
	Home    func() []string // the server's addresses at home, for name servers
	// Driver says whether the driver for Nvidia cards is installed but not loaded yet.
	Driver func() bool
	// NoCard says that the computer has no Nvidia card. Containers that need one aren't started.
	NoCard func() bool
	// System is the system folder, such as /mnt/data/system, or "" while it isn't known.
	// Docker's files follow it to its pool.
	System func() string
	// Every is how long to wait before asking for updates again. 0 is never.
	Every func() time.Duration
	// Probe asks in the network of a connection whether a device answers to an address.
	Probe func(ctx context.Context, parent string, ip netip.Addr) (bool, error)
	// Pool says why a name isn't that of a known pool which is open now, or nil.
	Pool func(name string) error

	mu       sync.Mutex
	set      Daemon
	apps     map[string]App
	stacks   map[string]Stack
	broken   []string // files that can't be read
	live     live
	state    string               // "off", "held", "waiting", "starting", "running" or "failed"
	why      string               // for waiting and failed
	held     map[string]int       // folders that are being closed
	tries    map[string]*tried    // what doesn't start
	waits    map[string]string    // what waits for its files
	asked    map[string]bool      // containers that somebody ended on purpose
	mine     map[string]time.Time // containers that we ended, and when
	binds    map[string]used      // folders of a group, by the content of its file
	updates  map[string]update    // by image
	found    map[string]found     // by image: since when there is a newer one
	renewed  time.Time            // up to here the updates by themselves are done
	aside    map[string]bool      // units that somebody holds, such as during their backup
	asideFor map[string]string    // why, if not for a backup
	onces    map[string]bool      // containers of setup steps that run now
	making   map[string]int       // units that are being made or updated
	last     string               // the last problem that was logged
	fresh    map[string]bool      // groups that weren't started since Docker began
	act      sync.Mutex           // starting and stopping
	pause    time.Time            // nothing else is started before this
	homeAt   string               // the server's addresses at home that the name servers have
	after    string               // because this container was started, and the next ones need it
	abort    context.CancelFunc   // ends what a regular look at everything does just now
	wake     chan bool
	run      string             // the run of Docker that was looked at last
	quit     map[string]bool    // apps that were ended by somebody, or by Docker because it ended itself
	icons    map[string]bool    // pictures that somebody chose, by the name of the container
	pictures map[string]Picture // where they were the last time that somebody looked
	guesses  map[string]guessed // pages of containers that weren't said, by ID, address and port
	guessing map[string]bool

	spaceMu    sync.Mutex // for what Docker added up last
	spaceU     usage
	spaceAt    time.Time
	spaceErr   error
	spaceOver  chan struct{} // while it's added up
	spaceBegan time.Time     // that one
	spaceAsked time.Time     // the last change
	spaceStale bool          // something changed since
	spaceAgain bool          // the one that runs is too old already

	said     map[string][]string // what Docker's program said about a group the last time
	reached  string              // the ways that were made, so that they're only made anew after a change
	lookedAt time.Time           // when they were looked at the last time
	reachWhy string              // why they couldn't be made the last time, said once
	gone     map[string]Gone     // what was removed, by the name of its file

	loading sync.Mutex // for the next two
	loads   map[string]Load
	loaded  time.Time
}

// live outlasts a restart of this service, but not of the server.
type live struct {
	Begun  bool     `json:"begun"`  // in a safe start: somebody wants Docker
	Booted bool     `json:"booted"` // what starts with the server was taken into want
	Want   []string `json:"want"`   // what should run: the names of apps, and "stack:" with those of groups
	Others []string `json:"others"` // other containers that we ended because their files went away
}

type tried struct {
	n    int
	next time.Time
	err  string
	ran  time.Time
}

// update is what is known of the newest version of an image. An answer that didn't come
// leaves what was known before.
type update struct {
	Digest  string    `json:"digest"`
	Checked time.Time `json:"checked"` // when the last answer came
	Error   string    `json:"error,omitempty"`
	Tried   time.Time `json:"tried,omitzero"`  // when it was asked the last time
	Fails   int       `json:"fails,omitempty"` // since the last answer
}

// The same container gets these names while it's replaced.
const (
	newer = ".arknas-new"
	older = ".arknas-old"
)

const group = "stack:"

// Load reads the settings and descriptions. One with a mistake doesn't keep the others from
// being used.
func (m *Manager) Load() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.set, m.apps, m.stacks, m.broken, m.state = Usual, map[string]App{}, map[string]Stack{}, nil, "off"
	m.held, m.tries, m.waits, m.asked, m.updates = map[string]int{}, map[string]*tried{}, map[string]string{}, map[string]bool{}, map[string]update{}
	m.mine, m.binds, m.quit = map[string]time.Time{}, map[string]used{}, map[string]bool{}
	m.wake = make(chan bool, 1)
	bad := func(f string, err error) { m.broken = append(m.broken, fmt.Sprintf("%s can't be used: %v", f, err)) }
	if b, err := os.ReadFile(m.file()); err == nil {
		x := Usual
		if _, err = toml.Decode(string(b), &x); err == nil {
			err = x.Valid()
		}
		if err != nil {
			bad("docker.toml", err)
		} else {
			m.set = x
		}
	} else if !os.IsNotExist(err) {
		bad("docker.toml", err)
	}
	if m.set.Networks == nil {
		m.set.Networks = []Network{}
	}
	fs, _ := filepath.Glob(filepath.Join(m.Dir, "apps", "*.toml"))
	for _, f := range fs {
		var a App
		_, err := toml.DecodeFile(f, &a)
		if err == nil {
			err = a.Valid()
		}
		if err == nil && a.Name+".toml" != filepath.Base(f) {
			err = fmt.Errorf("it's about %s", a.Name)
		}
		if err != nil {
			bad(filepath.Base(f), err)
			continue
		}
		m.apps[a.Name] = a
	}
	m.loadStacks(bad)
	m.loadFound()
	m.loadGone()
	m.loadIcons()
	if b, err := os.ReadFile(m.liveFile()); err == nil {
		json.Unmarshal(b, &m.live)
	}
	if b, err := os.ReadFile(filepath.Join(m.Run, "docker-updates")); err == nil {
		json.Unmarshal(b, &m.updates)
	}
	m.knownAgain()
}

func (m *Manager) file() string     { return filepath.Join(m.Dir, "docker.toml") }
func (m *Manager) liveFile() string { return filepath.Join(m.Run, "docker") }

// keep remembers what should run. The caller holds mu.
func (m *Manager) keep() {
	b, _ := json.Marshal(m.live)
	write(m.liveFile(), b)
}

func write(f string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(f+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(f+".new", f)
}

// store writes one file of the settings, or removes it if b is nil. If it can't be saved on
// the boot stick, the old one comes back.
func (m *Manager) store(f string, b []byte) error {
	old, had := os.ReadFile(f)
	put := func(b []byte, is bool) error {
		if !is {
			if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
				return err
			}
			return nil
		}
		return write(f, b)
	}
	if err := put(b, b != nil); err != nil {
		return err
	}
	if err := m.Persist(); err != nil {
		return errors.Join(err, put(old, had == nil))
	}
	return nil
}

func (m *Manager) wants(n string, yes bool) {
	has := slices.Contains(m.live.Want, n)
	if yes && !has {
		m.live.Want = append(m.live.Want, n)
	} else if !yes && has {
		m.live.Want = slices.DeleteFunc(m.live.Want, func(w string) bool { return w == n })
	} else {
		return
	}
	m.keep()
}

// Nudge looks at everything now, and not only after a few seconds.
func (m *Manager) Nudge() {
	select {
	case m.wake <- true:
	default:
	}
}

// Settings are the present ones.
func (m *Manager) Settings() Daemon {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.set
}

// SetSettings takes other ones into use.
func (m *Manager) SetSettings(s Daemon) error {
	if s.Networks == nil {
		s.Networks = []Network{}
	}
	if s.Data = strings.TrimSuffix(strings.TrimSpace(s.Data), "/"); s.Data == "" {
		s.Data = Data
	}
	if s.Renew.At == "" {
		s.Renew.At = Usual.Renew.At
	}
	if p := m.systemPool(); p != "" && s.Copy == "" { // its files are in the system folder
		s.Pool = p
	}
	if err := s.Valid(); err != nil {
		return err
	}
	if old := m.Settings(); s.Data != old.Data && strings.Count(s.Data, "/") == 2 { // a pool's top folder
		if m.Pool == nil {
			return fmt.Errorf("%s can't be checked", s.Data)
		}
		if err := m.Pool(path.Base(s.Data)); err != nil {
			return fmt.Errorf("%s can't be the place for the programs' own files: %w", s.Data, err)
		}
	}
	m.act.Lock()
	defer m.act.Unlock()
	old := m.Settings()
	b, err := toml.Marshal(s)
	if err == nil {
		err = m.store(m.file(), b)
	}
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.set = s
	m.mu.Unlock()
	if up, _ := m.Host.Running(); up && (!s.Enabled || s.Pool != old.Pool || s.Copy != old.Copy || s.LogSize != old.LogSize || s.StopTime != old.StopTime) {
		err = m.down(context.Background())
	} else if up {
		err = m.nets(context.Background(), old.Networks)
		if s.Pids != old.Pids {
			err = errors.Join(err, m.limits(context.Background(), ""))
		}
	}
	m.Nudge()
	return err
}

// nets makes Docker's networks like ours. A changed one is made anew, which only works
// while nobody is in it.
func (m *Manager) nets(ctx context.Context, before []Network) error {
	have, err := m.Engine.Nets(ctx)
	if err != nil {
		return err
	}
	want := m.Settings().Networks
	var bad []error
	for _, o := range before {
		i := slices.IndexFunc(want, func(n Network) bool { return n.Name == o.Name })
		there := slices.IndexFunc(have, func(h Net) bool { return h.Name == o.Name && h.Labels[ours] != "" })
		if there >= 0 && (i < 0 || want[i] != o) {
			if err := m.Engine.DropNet(ctx, o.Name); err != nil {
				bad = append(bad, fmt.Errorf("the network %s is still used: %w", o.Name, err))
				continue
			}
			have = slices.Delete(have, there, there+1)
		}
	}
	for _, n := range want {
		if !slices.ContainsFunc(have, func(h Net) bool { return h.Name == n.Name }) {
			if err := m.Engine.NewNet(ctx, n.body()); err != nil {
				bad = append(bad, fmt.Errorf("the network %s can't be made: %w", n.Name, err))
			}
		}
	}
	return errors.Join(bad...)
}

// Work looks after everything until ctx ends.
func (m *Manager) Work(ctx context.Context) {
	go func() {
		for ctx.Err() == nil {
			if up, _ := m.Host.Running(); up {
				m.Engine.Events(ctx, m.heard)
			}
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
			}
		}
	}()
	for t := time.NewTicker(3 * time.Second); ctx.Err() == nil; {
		if err := m.Tick(ctx); err != nil && ctx.Err() == nil {
			m.say(err.Error())
		} else {
			m.mu.Lock()
			m.last = ""
			m.mu.Unlock()
		}
		select {
		case <-ctx.Done():
		case <-t.C:
		case <-m.wake:
		}
	}
}

func (m *Manager) say(s string) {
	m.mu.Lock()
	again := s == m.last
	m.last = s
	m.mu.Unlock()
	if !again && m.Log != nil {
		m.Log("Docker: " + s)
	}
}

// heard notices when somebody starts or stops a container without us, with Docker's own
// program. Then we don't work against that.
func (m *Manager) heard(h Happened) {
	n := h.Actor.Attributes["name"]
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.apps[n]; !ok || h.Actor.Attributes[ours] != n {
		return
	}
	if h.Action == "start" {
		delete(m.mine, n)
	} else if time.Since(m.mine[n]) < 20*time.Minute {
		return
	}
	switch h.Action {
	case "kill": // also what "docker stop" does first
		m.asked[n] = true
	case "start":
		delete(m.asked, n)
		delete(m.quit, n)
		m.wants(n, true)
	case "die":
		if m.asked[n] {
			m.quit[n] = true // whether somebody wanted it is known a moment later
		}
	}
}

// blocked says why a pool can't be used now, or "".
func (m *Manager) ready(path string) (ok bool, why string) {
	m.mu.Lock()
	for d := range m.held {
		if within(path, d) {
			m.mu.Unlock()
			return false, "its storage is being closed"
		}
	}
	m.mu.Unlock()
	ok, why = m.Host.Ready(path)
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

// systemPool is the pool of the system folder, or "" if it isn't known or not on a pool.
func (m *Manager) systemPool() string {
	if m.System == nil {
		return ""
	}
	p, ok := strings.CutPrefix(m.System(), "/mnt/")
	if !ok {
		return ""
	}
	p, ok = strings.CutSuffix(p, "/system")
	if !ok || strings.Contains(p, "/") || notPool.MatchString(p) {
		return ""
	}
	return p
}

func (m *Manager) leftFile() string { return filepath.Join(m.Dir, "carried.json") }

// toSystem takes Docker's files to the system folder when it's on another pool, or when they're
// where an earlier version kept them. Docker stops for that. With Unraid's file it waits.
func (m *Manager) toSystem(ctx context.Context, s Daemon, up bool) (Daemon, bool, error) {
	to := m.systemPool()
	if to == "" || s.Copy != "" || s.Pool == "" {
		return s, up, nil
	}
	if m.Host.Moving(s.Pool, to) {
		if t := m.tries["carry"]; t != nil && time.Now().Before(t.next) {
			m.be("failed", t.err)
			return Daemon{}, up, nil
		}
		if ok, why := m.ready("/mnt/" + to); !ok {
			m.be("waiting", "The pool "+to+" is needed: "+why)
			return Daemon{}, up, nil
		}
		if up {
			m.say("it stops while its files are moved to the system folder on " + to)
			if err := m.down(ctx); err != nil {
				return s, up, err
			}
			up = false
		}
		m.be("moving", "its files are moved to the system folder on "+to+". That can take a while")
		left, err := m.Host.Carry(ctx, s.Pool, to)
		if err != nil {
			t := cmp.Or(m.tries["carry"], &tried{})
			t.n++
			t.err, t.next = "its files can't be moved to the system folder: "+err.Error(), time.Now().Add(time.Minute<<min(t.n, 6))
			m.tries["carry"] = t
			m.be("failed", t.err)
			return Daemon{}, up, err
		}
		delete(m.tries, "carry")
		if left.Kept != "" {
			m.say("its images are kept another way on " + to + ", so they're loaded again, and the containers made anew. Its old files stay in " + left.Kept + ", with images that were made on this server, until you delete them")
			left.Kept = ""
		}
		if left != (Leftover{}) {
			b, _ := json.Marshal(left)
			if err := write(m.leftFile(), b); err != nil {
				return s, up, err
			}
		}
		m.say("its files are now in the system folder on " + to)
	}
	if s.Pool != to {
		if up { // it ran on the other pool
			if err := m.down(ctx); err != nil {
				return s, up, err
			}
			up = false
		}
		s.Pool = to
		b, err := toml.Marshal(s)
		if err == nil {
			err = m.store(m.file(), b)
		}
		if err != nil {
			return s, up, err
		}
		m.mu.Lock()
		m.set = s
		m.mu.Unlock()
	}
	return s, up, nil
}

// dropLeft deletes what stayed where Docker's files were, now that it runs at their new place.
func (m *Manager) dropLeft() {
	b, err := os.ReadFile(m.leftFile())
	if err != nil {
		return
	}
	var left Leftover
	if json.Unmarshal(b, &left) != nil {
		os.Remove(m.leftFile())
		return
	}
	if err := m.Host.Drop(left); err != nil {
		m.say("what was left where its files were can't be deleted: " + err.Error())
		return
	}
	os.Remove(m.leftFile())
	m.say("what was left where its files were is deleted")
}

// Tick makes everything as it should be.
func (m *Manager) Tick(ctx context.Context) error {
	m.act.Lock()
	defer m.act.Unlock()
	s := m.Settings()
	up, run := m.Host.Running()
	if up {
		m.noticed(run, false)
	}
	if !s.Enabled {
		if up {
			return m.down(ctx)
		}
		m.be("off", "")
		return nil
	}
	m.mu.Lock()
	hold := m.Safe && !m.live.Begun && !up
	m.mu.Unlock()
	if hold { // Docker itself starts some containers again, so it has to wait too
		m.be("held", "the server was started in safe mode")
		return nil
	}
	var moved error
	if s, up, moved = m.toSystem(ctx, s, up); moved != nil || s.Pool == "" {
		return moved
	}
	ok, why := m.ready("/mnt/" + s.Pool)
	what := "The pool " + s.Pool
	if ok && s.Copy != "" { // it may be on another one
		what = "Unraid's file with the images"
		ok, why = m.ready(filepath.Dir(s.Copy))
	}
	if !ok {
		if up {
			m.say("it ends, because " + why)
			if err := m.down(ctx); err != nil {
				return err
			}
		}
		m.be("waiting", what+" is needed: "+why)
		return nil
	}
	if !up {
		m.be("starting", "")
		if t := m.tries[""]; t != nil && time.Now().Before(t.next) { // it didn't work a moment ago
			m.be("failed", t.err)
			return nil
		}
		if err := m.Host.Up(s); err != nil {
			t := cmp.Or(m.tries[""], &tried{})
			t.n++
			t.err, t.next = err.Error(), time.Now().Add(time.Second<<min(t.n+2, 9))
			m.tries[""] = t
			m.be("failed", err.Error())
			return err
		}
		delete(m.tries, "")
		_, run = m.Host.Running()
		m.noticed(run, true)
	}
	if err := m.Engine.Ping(ctx); err != nil {
		if !up {
			m.be("failed", err.Error())
		}
		return err
	}
	m.mu.Lock()
	first := m.state != "running"
	m.mu.Unlock()
	if first {
		m.dropLeft()
		if err := m.mend(ctx); err != nil {
			return err
		}
		if err := m.nets(ctx, nil); err != nil {
			m.say(err.Error())
		}
		if err := m.limits(ctx, ""); err != nil {
			m.say(err.Error())
		}
		m.mu.Lock()
		if !m.live.Booted {
			m.live.Booted = true
			for n, a := range m.apps {
				if a.Start && !m.Safe {
					m.wants(n, true)
				}
			}
			for n, x := range m.stacks {
				if x.Start && !m.Safe {
					m.wants(group+n, true)
				}
			}
			m.keep()
		}
		m.state, m.why, m.tries = "running", "", map[string]*tried{}
		m.mu.Unlock()
	}
	return m.follow(ctx)
}

// noticed decides about the apps that were ended without us. Docker tells the same story when
// somebody stops one and when it ends itself, with everything in it. But only the first is
// somebody's wish. began is whether we have just started Docker.
func (m *Manager) noticed(run string, began bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if began || m.run != "" && run != m.run {
		m.tries = map[string]*tried{} // nothing that ended with Docker has failed
		m.fresh = map[string]bool{}
		for n := range m.stacks {
			m.fresh[group+n] = true
		}
	} else {
		for n := range m.quit {
			m.wants(n, false)
		}
	}
	m.run = run
	clear(m.quit)
}

// mend cleans up after a replacement that was interrupted.
func (m *Manager) mend(ctx context.Context) error {
	bs, err := m.Engine.Boxes(ctx)
	if err != nil {
		return err
	}
	for _, b := range bs {
		if b.Labels[ours] != "" {
			if err := m.settle(ctx, strings.TrimSuffix(strings.TrimSuffix(b.Name(), newer), older)); err != nil {
				return err
			}
		}
	}
	return nil
}

// settle leaves exactly one container of an app: the new one if it had taken the name
// already, and otherwise the old one.
func (m *Manager) settle(ctx context.Context, name string) error {
	there := func(n string) (bool, error) {
		_, err := m.Engine.Inspect(ctx, n)
		if Missing(err) {
			return false, nil
		}
		return err == nil, err
	}
	if n, err := there(name + newer); err != nil {
		return err
	} else if n {
		if err := m.Engine.Remove(ctx, name+newer, true); err != nil {
			return err
		}
	}
	o, err := there(name + older)
	if err != nil || !o {
		return err
	}
	n, err := there(name)
	if err != nil {
		return err
	}
	if n {
		return m.Engine.Remove(ctx, name+older, true)
	}
	return m.Engine.Rename(ctx, name+older, name)
}

// follow starts what should run and can, in its order, and ends what lost its files.
func (m *Manager) follow(ctx context.Context) error {
	bs, err := m.Engine.Boxes(ctx)
	if err != nil {
		return err
	}
	m.leftOnce(ctx, bs)
	m.rebind(ctx, bs)
	if err := m.reach(bs); err != nil {
		m.say(err.Error())
	}
	by := map[string]Box{}
	for _, b := range bs {
		by[b.Name()] = b
	}
	for _, b := range bs { // also those that aren't ours
		if b.State != "running" && b.State != "paused" && b.State != "restarting" {
			continue
		}
		for _, f := range sources(b) {
			if ok, why := m.ready(f); !ok {
				m.say(fmt.Sprintf("%s ends, because %s can't be used: %s", b.Name(), f, why))
				if err := m.drop(ctx, b); err != nil {
					return err
				}
				break
			}
		}
	}
	m.mu.Lock()
	if s := by[m.after].State; s != "running" && s != "restarting" { // it ended, so nobody waits for it
		m.pause = time.Time{}
	}
	others := slices.Clone(m.live.Others)
	type one struct {
		name        string
		order, wait int
	}
	var list []one
	for _, n := range m.live.Want {
		if m.quit[n] {
			continue
		}
		if g, ok := strings.CutPrefix(n, group); ok {
			if x, ok := m.stacks[g]; ok {
				list = append(list, one{n, x.Order, 0})
			}
		} else if a, ok := m.apps[n]; ok {
			list = append(list, one{n, a.Order, a.Wait})
		}
	}
	m.waits = map[string]string{}
	m.mu.Unlock()
	slices.SortFunc(list, func(a, b one) int { return cmp.Or(cmp.Compare(a.order, b.order), cmp.Compare(a.name, b.name)) })
	for _, id := range others {
		i := slices.IndexFunc(bs, func(b Box) bool { return b.ID == id })
		if i >= 0 {
			m.mu.Lock()
			held := m.aside[m.unit(bs[i])]
			m.mu.Unlock()
			if held {
				continue
			}
		}
		back := i >= 0
		if back {
			for _, f := range sources(bs[i]) {
				if ok, _ := m.ready(f); !ok {
					back = false
				}
			}
			if !back {
				continue
			}
			if err := m.Engine.Start(ctx, id); err != nil {
				m.say(fmt.Sprintf("%s doesn't start again: %v", bs[i].Name(), err))
			}
		}
		m.mu.Lock()
		m.live.Others = slices.DeleteFunc(m.live.Others, func(o string) bool { return o == id })
		m.keep()
		m.mu.Unlock()
	}
	for _, x := range list {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		m.mu.Lock()
		if m.aside[x.name] {
			m.waits[x.name] = m.asideWhy(x.name)
			m.mu.Unlock()
			continue
		}
		wait := time.Until(m.pause)
		if b := by[x.name]; wait > 0 && b.State != "running" && b.State != "paused" && b.State != "restarting" {
			m.waits[x.name] = fmt.Sprintf("it's started in %d seconds, after the one before it", int(wait.Seconds())+1)
		}
		m.mu.Unlock()
		if wait > 0 {
			continue
		}
		if _, busy := m.Tasks.Busy(x.name); busy {
			continue // it's being replaced
		}
		var began bool
		var err error
		if g, ok := strings.CutPrefix(x.name, group); ok {
			began, err = m.follow1(ctx, x.name, func() (bool, error) { return m.stackUp(ctx, g, bs) })
		} else {
			began, err = m.follow1(ctx, x.name, func() (bool, error) { return m.appUp(ctx, x.name, by[x.name]) })
		}
		if err != nil {
			m.say(err.Error())
		}
		if began && x.wait > 0 {
			m.mu.Lock()
			m.after = x.name
			m.pause = time.Now().Add(time.Duration(x.wait) * time.Second) // nobody waits here, because storage may have to be closed
			m.mu.Unlock()
		}
	}
	return nil
}

// follow1 starts one thing, and waits longer each time if that fails.
func (m *Manager) follow1(ctx context.Context, name string, up func() (bool, error)) (bool, error) {
	now := time.Now()
	m.mu.Lock()
	t := m.tries[name]
	m.mu.Unlock()
	if t != nil && now.Before(t.next) {
		return false, nil
	}
	began, err := up()
	m.mu.Lock()
	defer m.mu.Unlock()
	if t == nil {
		t = &tried{}
	}
	if !began && err == nil { // it runs, or waits for its files
		if t.n > 0 && now.Sub(t.ran) > 10*time.Minute {
			delete(m.tries, name)
		}
		return false, nil
	}
	t.n++
	t.ran, t.err = now, ""
	t.next = now.Add(time.Second << min(t.n, 9)) // up to 8 minutes
	if err != nil {
		t.err = err.Error()
		err = fmt.Errorf("%s can't be started: %w", strings.TrimPrefix(name, group), err)
	}
	m.tries[name] = t
	return began, err
}

// sources lists the folders below /mnt that a container uses.
func sources(b Box) (out []string) {
	for _, x := range b.Mounts {
		if x.Type == "bind" && within(x.Source, "/mnt") {
			out = append(out, x.Source)
		}
	}
	return out
}

// drop ends a container because its files go away, and remembers to start it again.
func (m *Manager) drop(ctx context.Context, b Box) error {
	name := b.Name()
	m.mu.Lock()
	_, app := m.apps[name]
	app = app && b.Labels[ours] == name
	if !app && !slices.Contains(m.live.Others, b.ID) {
		m.live.Others = append(m.live.Others, b.ID)
		m.keep()
	}
	if g := b.Labels[project]; g != "" {
		delete(m.tries, group+g) // it didn't end by itself, so the group is started again
	}
	m.mu.Unlock()
	if b.State == "paused" {
		m.Engine.Unpause(ctx, b.ID)
	}
	if err := m.stop(ctx, name, b.ID); err != nil && !Missing(err) {
		return fmt.Errorf("%s can't be ended: %w", name, err)
	}
	if app {
		m.mu.Lock()
		m.wants(name, true) // whatever the end looked like
		delete(m.tries, name)
		m.mu.Unlock()
	}
	return nil
}

// stop ends a container ourselves.
func (m *Manager) stop(ctx context.Context, name, id string) error {
	m.mu.Lock()
	m.mine[name] = time.Now()
	delete(m.asked, name)
	wait := m.wait(name)
	m.mu.Unlock()
	return m.Engine.Stop(ctx, id, wait)
}

// wait is how long something gets to end. The caller holds mu.
func (m *Manager) wait(name string) int { return cmp.Or(m.apps[name].StopTime, m.set.StopTime, 10) }

// down ends Docker and everything in it.
func (m *Manager) down(ctx context.Context) error {
	if bs, err := m.Engine.Boxes(ctx); err == nil {
		var all sync.WaitGroup
		for _, b := range bs {
			if b.State != "running" && b.State != "paused" || b.Labels[ours] == "" && b.Labels[project] == "" {
				continue // Docker ends the others itself, and starts them again if they want that
			}
			all.Add(1)
			go func() {
				defer all.Done()
				if b.State == "paused" {
					m.Engine.Unpause(ctx, b.ID)
				}
				if b.Labels[ours] != "" {
					m.stop(ctx, b.Name(), b.ID)
				}
			}()
		}
		all.Wait()
	}
	m.be("waiting", "")
	if err := m.reach(nil); err != nil {
		m.say(err.Error())
	}
	return m.Host.Down()
}

// Leave lets go of a disk or pool, so that it can be unmounted. folders are all places at
// which its files can be seen. What it returns is called when that has been tried.
func (m *Manager) Leave(ctx context.Context, folders []string) (done func(), err error) {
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
	m.mu.Lock()
	if m.abort != nil { // a group is being started, which can take long if an image is loaded
		m.abort()
	}
	m.mu.Unlock()
	m.act.Lock()
	defer m.act.Unlock()
	if up, _ := m.Host.Running(); !up {
		return done, nil
	}
	s := m.Settings()
	if p := "/mnt/" + s.Pool; slices.Contains(folders, p) || s.Copy != "" && slices.ContainsFunc(folders, func(f string) bool { return within(Below(s.Copy), f) }) {
		if err := m.down(ctx); err != nil {
			done()
			return nil, err
		}
		return done, nil
	}
	bs, err := m.Engine.Boxes(ctx)
	var all sync.WaitGroup
	bad := make([]error, len(bs))
	for i, b := range bs {
		if b.State != "running" && b.State != "paused" && b.State != "restarting" {
			continue
		}
		if slices.ContainsFunc(sources(b), func(s string) bool {
			return slices.ContainsFunc(folders, func(f string) bool { return within(s, f) || within(f, s) })
		}) {
			all.Add(1)
			go func() { defer all.Done(); bad[i] = m.drop(ctx, b) }()
		}
	}
	all.Wait()
	if err = errors.Join(append(bad, err)...); err != nil {
		done()
		return nil, err
	}
	return done, nil
}

// appUp starts an app if it doesn't run. It says whether it was started.
func (m *Manager) appUp(ctx context.Context, name string, b Box) (bool, error) {
	if b.State == "running" || b.State == "paused" || b.State == "restarting" {
		return false, nil
	}
	m.mu.Lock()
	a, ok := m.apps[name]
	t := m.tries[name]
	asked := m.asked[name]
	delete(m.asked, name)
	m.mu.Unlock()
	if !ok {
		return false, nil
	}
	if b.ID == "" { // Docker's storage is new, or the description came from a backup
		if why := m.places(a.Uses()); why != "" {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.waits[name] = why
			return false, nil
		}
		_, err := m.Tasks.Add("docker app", name, "", Job{Name: name})
		return false, err
	}
	if b.State == "exited" && t != nil && !asked { // it ran since we started it
		i, err := m.Engine.Inspect(ctx, b.ID)
		if err != nil {
			return false, err
		}
		if a.Restart == "never" || a.Restart == "crash" && i.State.ExitCode == 0 {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.wants(name, false)
			if i.State.ExitCode != 0 {
				t.err = fmt.Sprintf("it ended with the error %d", i.State.ExitCode)
			}
			return false, nil
		}
	}
	if why := m.places(a.Uses()); why != "" {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.waits[name] = why
		return false, nil
	}
	if m.cardless(ctx, name, b.ID, t) {
		return false, nil
	}
	if m.Driver != nil && m.Driver() { // the server has just started
		if i, err := m.Engine.Inspect(ctx, b.ID); err == nil && len(wants(i.Config.Env, i.HostConfig.Runtime, i.HostConfig.DeviceRequests)) > 0 {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.waits[name] = "it waits for the driver of the graphics card"
			return false, nil
		}
	}
	return true, m.Engine.Start(ctx, b.ID)
}

// places makes missing folders, and says which can't be used now.
func (m *Manager) places(folders []string) string {
	for _, f := range folders {
		if ok, why := m.ready(f); !ok {
			return f + " can't be used: " + why
		}
	}
	for _, f := range folders {
		if _, err := os.Stat(f); os.IsNotExist(err) {
			if err := m.Host.Folder(f); err != nil {
				return f + " can't be made: " + err.Error()
			}
		}
	}
	return ""
}

// Job is what a task about an app has to do.
type Job struct {
	Name   string `json:"name"`
	Was    string `json:"was,omitempty"`    // its name before
	Update bool   `json:"update,omitempty"` // load the image again
	Start  bool   `json:"start,omitempty"`  // also if it didn't run
	Anew   bool   `json:"anew,omitempty"`   // also if nothing is different
}

// Make makes an app's container as its description says. The old one is only removed when
// the new one runs.
func (m *Manager) Make(ctx context.Context, j Job, step task.Step) error {
	if err := m.up(); err != nil {
		return err
	}
	was := cmp.Or(j.Was, j.Name)
	leave, err := m.enter(ctx, was, step)
	if err != nil {
		return err
	}
	defer leave()
	for _, n := range []string{was, j.Name} {
		if err := m.settle(ctx, n); err != nil {
			return err
		}
	}
	m.mu.Lock()
	a, ok := m.apps[j.Name]
	want := j.Start || slices.Contains(m.live.Want, was) || slices.Contains(m.live.Want, j.Name)
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("there is no app %s any more", j.Name)
	}
	spec, err := a.spec()
	if err != nil {
		return err
	}
	if m.Home != nil {
		spec.nameServer(m.Home())
	}
	if n := int64(m.Settings().Pids); n > 0 && spec.HostConfig.PidsLimit == nil {
		spec.HostConfig.PidsLimit = &n
	}
	if !slices.ContainsFunc(spec.Env, func(e string) bool { return strings.HasPrefix(e, "TZ=") }) {
		spec.Env = append(spec.Env, "TZ="+m.Host.Zone())
	}
	img, err := m.Engine.Image(ctx, a.Image)
	if err == nil && j.Update {
		if err := m.homemade(ctx, []string{a.Image}); err != nil {
			return err
		}
	}
	if Missing(err) || err == nil && j.Update {
		step("Loading "+a.Image, 0, 0)
		if err := m.Engine.Pull(ctx, a.Image, step); err != nil {
			return fmt.Errorf("%s can't be loaded: %w", a.Image, err)
		}
		img, err = m.Engine.Image(ctx, a.Image)
	}
	if err != nil {
		return err
	}
	old, err := m.Engine.Inspect(ctx, was)
	if err != nil && !Missing(err) {
		return err
	}
	had := err == nil
	if had && old.Config.Labels[ours] == "" {
		return fmt.Errorf("there is a container %s already that wasn't made here. Remove it first, or choose another name", was)
	}
	if j.Was != "" && j.Was != j.Name {
		if _, err := m.Engine.Inspect(ctx, j.Name); err == nil {
			if !had { // it was renamed before an interruption
				was, old, had = j.Name, Inner{}, true
				if old, err = m.Engine.Inspect(ctx, j.Name); err != nil {
					return err
				}
			} else {
				return fmt.Errorf("there is a container %s already", j.Name)
			}
		}
	}
	keep := func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if was != j.Name {
			m.wants(was, false)
		}
		m.wants(j.Name, want)
		delete(m.tries, j.Name)
		delete(m.asked, j.Name)
	}
	if had && !j.Anew && was == j.Name && old.Image == img.ID && old.Config.Labels[content] == a.Version() {
		keep()
		m.Nudge()
		return nil
	}
	if why := m.places(a.Uses()); why != "" { // Docker makes no container whose folders are missing
		if had || !want {
			return errors.New(why)
		}
		keep() // the first time, it simply waits
		return nil
	}
	step("Making the container", 0, 0)
	id, err := m.Engine.Create(ctx, j.Name+newer, spec)
	if err != nil {
		return err
	}
	undo := func(err error) error { // also if the task was cancelled
		c, end := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer end()
		return errors.Join(err, m.Engine.Remove(c, id, true))
	}
	for _, l := range a.Links {
		if err := m.Engine.Join(ctx, l.Network, id, l.Address); err != nil {
			return undo(err)
		}
	}
	m.act.Lock()
	defer m.act.Unlock()
	if !want {
		if had {
			if err := m.Engine.Remove(ctx, old.ID, true); err != nil {
				return undo(err)
			}
		}
		if err := m.Engine.Rename(ctx, id, j.Name); err != nil {
			return undo(err)
		}
		keep()
		m.tidy(ctx, old.Image, img.ID)
		m.through(j.Name, had)
		return nil
	}
	if why := m.places(a.Uses()); why != "" { // it may have changed since then
		return undo(errors.New(why))
	}
	if m.NoCard != nil && m.NoCard() && needsCard(spec.Env, spec.HostConfig.Runtime, spec.HostConfig.DeviceRequests, spec.HostConfig.Devices) {
		return undo(errors.New(noCard))
	}
	// From here on it's done quickly, and nobody can interrupt it but a power cut.
	c, end := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Minute)
	defer end()
	ran := had && old.State.Running
	if had {
		step("Replacing the old container", 0, 0)
		if ran {
			if err := m.stop(c, was, old.ID); err != nil {
				return undo(err)
			}
		}
		if err := m.Engine.Rename(c, old.ID, j.Name+older); err != nil {
			return undo(err)
		}
	}
	back := func(err error) error {
		err = undo(err)
		if had {
			err = errors.Join(err, m.Engine.Rename(c, old.ID, was))
			if ran {
				err = errors.Join(err, m.Engine.Start(c, old.ID))
			}
		}
		return err
	}
	if err := m.Engine.Rename(c, id, j.Name); err != nil {
		return back(err)
	}
	if err := m.Engine.Start(c, id); err != nil {
		if !had { // one can see it, and what is wrong
			keep()
			m.mu.Lock()
			m.wants(j.Name, false)
			m.mu.Unlock()
			return err
		}
		return back(fmt.Errorf("the new container doesn't start, so the old one is used again: %w", err))
	}
	keep()
	m.mu.Lock()
	m.tries[j.Name] = &tried{n: 1, ran: time.Now()}
	m.mu.Unlock()
	if had {
		if err := m.Engine.Remove(c, old.ID, true); err != nil {
			return err
		}
		m.tidy(c, old.Image, img.ID)
	}
	m.through(j.Name, had)
	return nil
}

// through makes the containers anew that use the network of this one. Docker ties them to the
// one that was replaced, and not to its name.
func (m *Manager) through(name string, had bool) {
	if !had {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for n, a := range m.apps {
		if a.Network == "container:"+name && n != name {
			m.Tasks.Add("docker app", n, "", Job{Name: n, Anew: true})
		}
	}
}

// tidy removes an image that was replaced, if nobody uses it.
func (m *Manager) tidy(ctx context.Context, old, now string) {
	if old == "" || old == now {
		return
	}
	if i, err := m.Engine.Image(ctx, old); err == nil && len(i.RepoTags) == 0 {
		m.Engine.DropImage(ctx, old) // Docker refuses if it's used
	}
}

func (m *Manager) up() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch m.state {
	case "running":
		return nil
	case "off":
		return errors.New("Docker is switched off in its settings")
	case "held":
		return errors.New("Docker waits, because the server was started in safe mode. Start Docker first")
	case "failed":
		return errors.New("Docker doesn't run: " + m.why)
	}
	return errors.New("Docker isn't ready yet. " + m.why)
}

// Begin starts Docker in safe mode. Containers that are started by hand run as usual.
func (m *Manager) Begin() {
	m.mu.Lock()
	m.live.Begun = true
	m.keep()
	m.mu.Unlock()
	m.Nudge()
}

// PluginLabel marks the container of a plugin.
const PluginLabel = "org.arknas.plugin"

// WebLabel and IconLabel say where the page and picture of a container in a Compose file are.
// Labels of Unraid that say the same are understood too.
const (
	WebLabel  = "org.arknas.webui"
	IconLabel = "org.arknas.icon"
)

// State says whether Docker runs.
func (m *Manager) State() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

// App returns a description.
func (m *Manager) App(name string) (App, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.apps[name]
	return a.hide(), ok
}

// Unhidden is a description with its secret values, for the server's own use; it's never
// shown.
func (m *Manager) Unhidden(name string) (App, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.apps[name]
	a.Vars = slices.Clone(a.Vars)
	return a, ok
}

// SetApp saves a description, and makes the container like that. was is its name until now,
// or "" for a new one.
func (m *Manager) SetApp(was string, a App, by string) (task.Task, error) {
	a.clean()
	var t task.Task
	m.mu.Lock()
	old, had := m.apps[was]
	_, taken := m.apps[a.Name]
	m.mu.Unlock()
	a.unhide(old)
	if err := a.Valid(); err != nil {
		return t, err
	}
	if strings.HasSuffix(a.Name, newer) || strings.HasSuffix(a.Name, older) {
		return t, fmt.Errorf("%q can't be a container's name", a.Name)
	}
	if was != "" && !had {
		return t, fmt.Errorf("there is no app %s", was)
	}
	if taken && a.Name != was {
		return t, fmt.Errorf("there is an app %s already", a.Name)
	}
	if was == "" && m.up() == nil {
		if b, err := m.Engine.Inspect(context.Background(), a.Name); err == nil && b.Config.Labels[ours] == "" {
			return t, fmt.Errorf("there is a container %s already that wasn't made here. Remove it first, or choose another name", a.Name)
		}
	}
	b, err := toml.Marshal(a)
	if err != nil {
		return t, err
	}
	if err := m.store(m.appFile(a.Name), b); err != nil {
		return t, err
	}
	if err := m.moveIcon(was, a.Name); err != nil {
		return t, err
	}
	m.mu.Lock()
	m.apps[a.Name] = a
	if was != "" && was != a.Name {
		delete(m.apps, was)
	}
	m.mu.Unlock()
	if was == "" { // it's back
		if err := m.Forget(a.Name, false); err != nil {
			return t, err
		}
	}
	if was != "" && was != a.Name {
		if err := m.store(m.appFile(was), nil); err != nil {
			return t, err
		}
	}
	if m.up() != nil { // it's made when Docker runs
		m.mu.Lock()
		if was == "" {
			m.wants(a.Name, true)
		}
		m.mu.Unlock()
		return t, nil
	}
	return m.Tasks.Add("docker app", a.Name, by, Job{Name: a.Name, Was: was, Start: was == ""})
}

func (m *Manager) appFile(name string) string { return filepath.Join(m.Dir, "apps", name+".toml") }

// Do starts, stops, restarts, pauses, resumes, updates or removes a container.
func (m *Manager) Do(ctx context.Context, name, what, by string) (t task.Task, err error) {
	if err := m.up(); err != nil && what != "remove" {
		return t, err
	}
	m.mu.Lock()
	a, app := m.apps[name]
	if m.Safe && a.Labels[PluginLabel] != "" && slices.Contains([]string{"start", "restart", "resume"}, what) {
		m.mu.Unlock()
		return t, errors.New("plugins don't run in safe mode")
	}
	up, held, why, once := m.state == "running", m.aside[name], m.asideWhy(name), m.onces[name+"-setup"]
	m.mu.Unlock()
	if held && once {
		return t, fmt.Errorf("%s: %s. Try again when it's done", name, why)
	}
	if held && what != "stop" && what != "update" {
		return t, errAside
	}
	if x, busy := m.Tasks.Busy(name); busy && what != "stop" {
		return x, fmt.Errorf("%s is being changed right now", name)
	}
	if what == "update" {
		if !app {
			return t, fmt.Errorf("%s wasn't made here, so it can't be updated here", name)
		}
		return m.Tasks.Add("docker app", name, by, Job{Name: name, Update: true})
	}
	m.act.Lock()
	defer m.act.Unlock()
	var b Inner
	if up {
		b, err = m.Engine.Inspect(ctx, name)
		if err != nil && !(app && Missing(err)) {
			return t, err
		}
		if err != nil && what == "start" {
			return m.Tasks.Add("docker app", name, by, Job{Name: name, Start: true})
		}
		if b.Config.Labels[ours] != name {
			app = app && b.ID == ""
		}
	}
	want := func(yes bool) {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.tries, name)
		delete(m.waits, name)
		if app {
			m.wants(name, yes)
		}
		m.live.Others = slices.DeleteFunc(m.live.Others, func(o string) bool { return o == b.ID })
		m.keep()
	}
	begin := func() error {
		if app {
			if why := m.places(a.Uses()); why != "" {
				return errors.New(why)
			}
		}
		if err := m.Engine.Start(ctx, name); err != nil {
			return err
		}
		want(true)
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.asked, name)
		m.tries[name] = &tried{n: 1, ran: time.Now()}
		return nil
	}
	switch what {
	case "start":
		return t, begin()
	case "stop":
		want(false)
		if b.State.Paused {
			m.Engine.Unpause(ctx, name)
		}
		return t, m.stop(ctx, name, name)
	case "restart":
		if err := m.stop(ctx, name, name); err != nil {
			return t, err
		}
		return t, begin()
	case "pause":
		return t, m.Engine.Pause(ctx, name)
	case "resume":
		return t, m.Engine.Unpause(ctx, name)
	case "remove":
		if !up && !app {
			return t, m.up()
		}
		want(false)
		if up && b.ID != "" {
			if b.State.Paused {
				m.Engine.Unpause(ctx, name)
			}
			if b.State.Running {
				if err := m.stop(ctx, name, name); err != nil {
					return t, err
				}
			}
			if err := m.Engine.Remove(ctx, name, true); err != nil {
				return t, err
			}
			m.tidy(ctx, b.Image, "")
		}
		if app {
			if err := m.store(m.appFile(name), nil); err != nil {
				return t, err
			}
			m.mu.Lock()
			delete(m.apps, name)
			m.mu.Unlock()
			if a.Labels[PluginLabel] == "" {
				return t, m.bury(Gone{Name: name, App: &a})
			}
		}
		return t, nil
	}
	return t, fmt.Errorf("%q isn't possible", what)
}

// Check asks whether there are newer images.
func (m *Manager) Check(ctx context.Context, step task.Step) error {
	if err := m.up(); err != nil {
		return err
	}
	bs, err := m.Engine.Boxes(ctx)
	if err != nil {
		return err
	}
	refs := map[string]bool{}
	m.mu.Lock()
	for _, a := range m.apps {
		refs[a.Image] = true
	}
	m.mu.Unlock()
	for _, b := range bs {
		if b.Labels[project] != "" && !strings.HasPrefix(b.Image, "sha256:") {
			refs[b.Image] = true
		}
	}
	// What was made on this server is nowhere else, and its name is nobody's business.
	if is, err := m.Engine.Images(ctx); err == nil {
		for _, i := range is {
			for _, n := range i.RepoTags {
				if len(i.RepoDigests) == 0 {
					delete(refs, n)
					delete(refs, strings.TrimSuffix(n, ":latest"))
				}
			}
		}
	}
	m.online(ctx, refs, step)
	for i, r := range slices.Sorted(maps.Keys(refs)) {
		step("Asking about "+r, int64(i), int64(len(refs)))
		now := time.Now()
		d, err := m.Engine.Newest(ctx, r)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		m.mu.Lock()
		u := m.updates[r]
		if u.Tried = now; err != nil {
			u.Error, u.Fails = err.Error(), u.Fails+1
		} else {
			u = update{Digest: d, Checked: now, Tried: now}
		}
		m.updates[r] = u
		b, _ := json.Marshal(m.updates)
		m.mu.Unlock()
		write(filepath.Join(m.Run, "docker-updates"), b)
	}
	// What is the present version was found at some time too, which does no harm.
	return m.remember(func(f map[string]found) (change bool) {
		for r, u := range m.updates {
			at := u.Checked.UTC().Truncate(time.Second)
			if refs[r] && u.Digest != "" && f[r].Digest != u.Digest {
				f[r], change = found{Digest: u.Digest, Since: at, Checked: at}, true
			} else if x, ok := f[r]; ok && refs[r] && u.Error == "" && !x.Checked.Equal(at) {
				x.Checked, f[r], change = at, x, true // once a day
			}
		}
		for r := range f {
			if !refs[r] {
				delete(f, r)
				change = true
			}
		}
		return change
	})
}

// Due reports whether it's time to ask for updates again.
func (m *Manager) Due() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	every := 24 * time.Hour
	if m.Every != nil {
		every = m.Every()
	}
	if every == 0 || !m.set.Check || m.state != "running" || len(m.apps)+len(m.stacks) == 0 {
		return false
	}
	// An answer that didn't come is asked again soon: after 15 minutes, then longer each time,
	// up to the usual wait.
	for _, u := range m.updates {
		if u.Error != "" && !u.Tried.IsZero() && time.Since(u.Tried) >= min(every, 15*time.Minute<<min(max(u.Fails-1, 0), 5)) {
			return true
		}
	}
	for _, a := range m.apps {
		if u, ok := m.updates[a.Image]; ok && time.Since(cmp.Or(u.Tried, u.Checked)) < every {
			return false
		}
	}
	for _, u := range m.updates {
		if time.Since(cmp.Or(u.Tried, u.Checked)) < every {
			return false
		}
	}
	return true
}

// lookUp finds a name in the network. Tests replace it.
var lookUp = func(ctx context.Context, host string) error {
	_, err := net.DefaultResolver.LookupHost(ctx, host)
	return err
}

// online waits up to 3 minutes until the names of where images come from can be found, as
// they can't right after the server started.
func (m *Manager) online(ctx context.Context, refs map[string]bool, step task.Step) {
	host := "registry-1.docker.io"
	for r := range refs {
		if h, _, ok := strings.Cut(r, "/"); ok && strings.ContainsAny(h, ".:") && h != "docker.io" {
			host, _, _ = strings.Cut(h, ":")
			break
		}
	}
	for end := time.Now().Add(3 * time.Minute); ; {
		c, stop := context.WithTimeout(ctx, 5*time.Second)
		err := lookUp(c, host)
		stop()
		if err == nil || ctx.Err() != nil || time.Now().After(end) {
			return
		}
		step("Waiting for the network", 0, 0)
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
		}
	}
}
