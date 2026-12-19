package share

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"arrayinspect/internal/placement"
)

// Disk is a mounted disk of the array.
type Disk struct {
	Slot int
	Dir  string
}

// Pool is an open pool. Below MinFree bytes it gets nothing new.
type Pool struct {
	Name, Dir string
	MinFree   int64
}

// Storage is what can be used now.
type Storage struct {
	Array bool // it's started, and its disks are mounted
	Laid  bool // there is an array, started or not
	Disks []Disk
	Pools []Pool
}

// Host does what needs the running system.
type Host interface {
	// Show makes everything in the folders visible at one place, with these rules for new
	// files. It may be called at any time, changes what is different, and does nothing else.
	// Without folders there is nothing to show.
	Show(dirs []string, rules string) error
	Free(dir string) (size, free int64, err error)
	// Make makes a share's folder, for everyone to use.
	Make(dir string) error
	Remove(dir string) error // an empty one
	Rename(dir, to string) error
	Where() string // the place
}

// Care is for all shares together.
type Care struct {
	Include []string `toml:"include_disks" json:"include_disks"` // the array's disks that shares may use; empty means all
	Exclude []string `toml:"exclude_disks" json:"exclude_disks"`
	// Empty are disks that get no new files now, usually because they're emptied to take them out.
	Empty []string `toml:"being_emptied,omitempty" json:"being_emptied"`
	// New is what the page for a new share begins with.
	New New `toml:"new_share" json:"new_share"`
}

// New are usual values for a new share.
type New struct {
	Primary     string `toml:"primary,omitempty" json:"primary"`           // "" for the array if there is one, or else the first pool
	Secondary   string `toml:"secondary,omitempty" json:"secondary"`       // "" for none. The mover takes files there
	MinimumFree string `toml:"minimum_free,omitempty" json:"minimum_free"` // "" for none
	Security    string `toml:"security,omitempty" json:"security"`         // "" or "private", "secure" or "public"
	Hidden      bool   `toml:"hidden,omitempty" json:"hidden"`             // it isn't listed in the network
}

// Valid checks them.
func (n New) Valid() error {
	place := func(p string, more ...string) bool {
		pool, ok := strings.CutPrefix(p, "pool:")
		return p == "" || p == "array" || ok && pool != "" && !strings.ContainsAny(pool, "/ \n") || slices.Contains(more, p)
	}
	switch {
	case !place(n.Primary):
		return fmt.Errorf("%q isn't a place for new shares", n.Primary)
	case !place(n.Secondary, "none"):
		return fmt.Errorf("%q isn't a second place for new shares", n.Secondary)
	case n.Secondary != "" && n.Secondary != "none" && n.Secondary == n.Primary:
		return errors.New("the second place of new shares has to be another one")
	case !slices.Contains([]string{"", "private", "secure", "public"}, n.Security):
		return fmt.Errorf("%q isn't a kind of access", n.Security)
	}
	if n.MinimumFree != "" {
		_, err := Size(n.MinimumFree)
		return err
	}
	return nil
}

func (c Care) set() (s placement.DiskSet, err error) {
	var e1, e2 error
	s.Include, e1 = slots(c.Include)
	s.Exclude, e2 = slots(c.Exclude)
	empty, e3 := slots(c.Empty)
	s.Exclude = append(s.Exclude, empty...)
	return s, errors.Join(e1, e2, e3)
}

func (c Care) Valid() error {
	_, err := c.set()
	return errors.Join(err, c.New.Valid())
}

// Refused is an answer that says why something isn't done.
type Refused struct{ Why string }

func (r *Refused) Error() string { return r.Why }

func no(f string, a ...any) error { return &Refused{fmt.Sprintf(f, a...)} }

// Manager keeps the shares.
type Manager struct {
	Dir     string // of the files
	Persist func() error
	Storage func() Storage
	Host    Host
	// Moving reports whether files of shares are being moved. It may be nil.
	Moving func() bool

	change sync.Mutex // held while settings or shares change
	mu     sync.Mutex // guards the rest, and is held while Show runs
	shares map[string]Share
	faults []string // files that can't be used
	care   placement.DiskSet
	first  string         // where new shares go first, if that is set
	gone   map[string]int // folders that are being unmounted
	ended  bool           // the server is being switched off
	turn   int            // goes up whenever gone changes

	sizing   sync.Mutex // guards what follows
	sizes    map[string]Room
	waiting  []string
	counting bool
	giveUp   bool
}

// Load reads every share's file. One with a mistake doesn't keep the others from being used.
func (m *Manager) Load() {
	shares, faults := map[string]Share{}, []string{}
	files, _ := filepath.Glob(filepath.Join(m.Dir, "*.toml"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		var s Share
		if err == nil {
			s, err = decode(b)
		}
		if err == nil && fileName(s.Name) != filepath.Base(f) {
			err = fmt.Errorf("it's about the share %q, so it has to be called %s", s.Name, fileName(s.Name))
		}
		if err != nil {
			faults = append(faults, fmt.Sprintf("%s: %v", filepath.Base(f), err))
			continue
		}
		shares[s.Name] = s
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.shares, m.faults = shares, faults
}

// SetCare takes settings that Valid has accepted.
func (m *Manager) SetCare(c Care) {
	s, err := c.set()
	if err != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.care, m.first = s, c.New.Primary
}

// Sync shows what is there now. It's cheap if nothing has changed.
func (m *Manager) Sync() error {
	for {
		m.mu.Lock()
		turn := m.turn
		m.mu.Unlock()
		st := m.Storage() // not while the lock is held, because whoever answers may be waiting for it
		m.mu.Lock()
		if m.turn != turn {
			m.mu.Unlock()
			continue
		}
		defer m.mu.Unlock()
		return m.show(st)
	}
}

// End takes the shares away because the server is being switched off.
func (m *Manager) End() error {
	m.mu.Lock()
	m.ended = true
	m.turn++
	m.mu.Unlock()
	return m.Sync()
}

func (m *Manager) show(st Storage) error {
	if m.ended {
		return m.Host.Show(nil, "")
	}
	var dirs []string
	var pools []placement.Pool
	var slots []int
	// Pools first: if a file is there twice, the one that was written last counts.
	slices.SortFunc(st.Pools, func(a, b Pool) int { return strings.Compare(a.Name, b.Name) })
	for _, p := range st.Pools {
		if m.gone[p.Dir] == 0 {
			dirs = append(dirs, p.Dir)
		}
		pools = append(pools, placement.Pool{Name: p.Name, MinFree: p.MinFree})
	}
	slices.SortFunc(st.Disks, func(a, b Disk) int { return a.Slot - b.Slot })
	for _, d := range st.Disks {
		slots = append(slots, d.Slot)
		if m.gone[d.Dir] == 0 {
			dirs = append(dirs, d.Dir)
		}
	}
	rules, known := map[string]placement.Share{}, map[string]bool{}
	for _, p := range pools {
		known[p.Name] = true
	}
	for n, s := range m.shares {
		r, err := s.Place.rule()
		if err != nil {
			return err // Load and Set accept only valid ones
		}
		for _, w := range []string{r.First, r.Then} { // a pool that isn't open gets no files
			if w != "" && w != placement.Nowhere && !known[w] {
				known[w] = true
				pools = append(pools, placement.Pool{Name: w})
			}
		}
		rules[n] = r
	}
	rest, _ := unset("", st, m.first).Place.rule() // the lock is held
	return m.Host.Show(dirs, placement.Rules(slots, m.care, pools, rules, rest))
}

// Leave lets go of a disk or pool, so that it can be unmounted. Call what it returns when
// that has been tried.
func (m *Manager) Leave(dir string) (done func()) {
	step := func(n int) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.gone == nil {
			m.gone = map[string]int{}
		}
		if m.gone[dir] += n; m.gone[dir] == 0 {
			delete(m.gone, dir)
		}
		m.turn++
	}
	step(1)
	m.Sync() // if this fails, unmounting fails too, and says why
	return func() { step(-1) }
}

// Seen is a share as people see it.
type Seen struct {
	Share
	Set    bool     `json:"set"`    // it has settings of its own
	Exists bool     `json:"exists"` // its folder is there
	On     []string `json:"on"`     // the pools and disks that have it
	Ready  bool     `json:"ready"`  // what it needs can be used
	Why    string   `json:"why,omitempty"`
	Free   int64    `json:"free_bytes"` // where its new files can go, also what others may use
	Size   *Room    `json:"size,omitempty"`
	// System says that it is the server's own folder, which isn't shared on the network.
	System bool `json:"system,omitempty"`
}

// System is the share where the server keeps what it adds to itself, such as drivers.
const System = "system"

func hidden(name string) bool { return strings.HasPrefix(name, ".") || name == "lost+found" }

// List finds every share: those with settings, and every folder on a pool or disk.
func (m *Manager) List() ([]Seen, []string, error) {
	st := m.Storage()
	m.mu.Lock()
	shares, faults, care := maps.Clone(m.shares), slices.Clone(m.faults), m.care
	m.mu.Unlock()
	m.sizing.Lock()
	sizes := maps.Clone(m.sizes)
	m.sizing.Unlock()
	on := map[string][]string{}
	read := func(dir, name string) error {
		es, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range es {
			if e.IsDir() && !hidden(e.Name()) {
				on[e.Name()] = append(on[e.Name()], name)
			}
		}
		return nil
	}
	for _, p := range st.Pools {
		if err := read(p.Dir, p.Name); err != nil {
			faults = append(faults, err.Error())
		}
	}
	for _, d := range st.Disks {
		if err := read(d.Dir, fmt.Sprintf("disk%d", d.Slot)); err != nil {
			faults = append(faults, err.Error())
		}
	}
	names := map[string]bool{}
	for n := range shares {
		names[n] = true
	}
	for n := range on {
		names[n] = true
	}
	out := []Seen{}
	for _, n := range slices.SortedFunc(maps.Keys(names), func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }) {
		s, set := shares[n]
		if !set {
			s = m.unset(n, st)
		}
		if s.Place.Include == nil {
			s.Place.Include = []string{}
		}
		if s.Place.Exclude == nil {
			s.Place.Exclude = []string{}
		}
		x := Seen{Share: s, Set: set, Exists: len(on[n]) > 0, On: append([]string{}, on[n]...), System: n == System}
		if z, ok := sizes[n]; ok {
			if z.On == nil {
				z.On = []Part{}
			}
			x.Size = &z
		}
		x.Free = m.room(s, st, care)
		x.Why = lacks(s, st)
		x.Ready = x.Why == "" && x.Exists
		if x.Why == "" && !x.Exists {
			x.Why = "it has no folder yet"
		}
		out = append(out, x)
	}
	return out, faults, nil
}

// lacks says what isn't there of the storage that a share needs.
func lacks(s Share, st Storage) string {
	for _, w := range []string{s.Place.Primary, s.Place.Secondary} {
		n, is := pool(w)
		if is && !slices.ContainsFunc(st.Pools, func(p Pool) bool { return p.Name == n }) {
			return "the pool " + n + " isn't open"
		}
		if w == "array" && !st.Array {
			return "the array isn't started"
		}
	}
	return ""
}

// unset is how a folder without settings of its own is used: like a new share. Its files go
// to the array if there is one, and else to the first pool.
func (m *Manager) unset(name string, st Storage) Share {
	m.mu.Lock()
	first := m.first
	m.mu.Unlock()
	return unset(name, st, first)
}

func unset(name string, st Storage, first string) Share {
	s := Usual(name)
	switch {
	case first != "":
		s.Place.Primary = first
	case !st.Laid && !st.Array && len(st.Pools) > 0:
		s.Place.Primary = "pool:" + slices.MinFunc(st.Pools, func(a, b Pool) int { return strings.Compare(a.Name, b.Name) }).Name
	}
	return s
}

// Standing says whether programs may use a share now. It never wakes a disk.
func (m *Manager) Standing(name string) (known bool, why string) {
	st := m.Storage()
	m.mu.Lock()
	s, ok := m.shares[name]
	m.mu.Unlock()
	if !ok {
		return false, ""
	}
	return true, lacks(s, st)
}

// Set changes a share, or makes a new one.
func (m *Manager) Set(s Share) error {
	if err := s.Valid(); err != nil {
		return no("%v", err)
	}
	m.change.Lock()
	defer m.change.Unlock()
	st := m.Storage()
	m.mu.Lock()
	_, had := m.shares[s.Name]
	var twin string
	for n := range m.shares {
		if n != s.Name && strings.EqualFold(n, s.Name) {
			twin = n
		}
	}
	m.mu.Unlock()
	if twin != "" {
		return no("there is a share %q already. Windows can't tell them apart", twin)
	}
	if s.Name == System && (s.SMB.Export != "no" || s.NFS.Export != "no") {
		return no("the share %s has the server's own drivers, so it isn't shared on the network", System)
	}
	if slices.ContainsFunc(st.Pools, func(p Pool) bool { return strings.EqualFold(p.Name, s.Name) }) {
		return no("%q is the name of a pool", s.Name)
	}
	for _, w := range []string{s.Place.Primary, s.Place.Secondary} {
		if n, is := pool(w); is && !had && !slices.ContainsFunc(st.Pools, func(p Pool) bool { return p.Name == n }) {
			return no("there is no open pool %s", n)
		}
	}
	if err := m.store(s); err != nil {
		return err
	}
	if err := m.folder(s, st); err != nil {
		return errors.Join(err, m.Sync())
	}
	return m.Sync()
}

// SetAll changes several shares that are there already: all of them, or none if one of the
// settings can't be used.
func (m *Manager) SetAll(shares []Share) error {
	m.change.Lock()
	defer m.change.Unlock()
	return m.setAll(shares)
}

func (m *Manager) setAll(shares []Share) error {
	st, seen := m.Storage(), map[string]bool{}
	for _, s := range shares {
		if err := s.Valid(); err != nil {
			return no("%s: %v", s.Name, err)
		}
		m.mu.Lock()
		old, had := m.shares[s.Name]
		m.mu.Unlock()
		if seen[s.Name] || !had && (hidden(s.Name) || len(places(st, s.Name)) == 0) {
			return no("there is no share %q, or it's named twice", s.Name)
		}
		seen[s.Name] = true
		for _, w := range []string{s.Place.Primary, s.Place.Secondary} {
			if n, is := pool(w); is && w != old.Place.Primary && w != old.Place.Secondary && !slices.ContainsFunc(st.Pools, func(p Pool) bool { return p.Name == n }) {
				return no("%s: there is no open pool %s", s.Name, n)
			}
		}
	}
	if len(shares) == 0 {
		return nil
	}
	if err := m.store(shares...); err != nil {
		return err
	}
	return m.Sync()
}

// Allow says what one person may do in some shares: "no", "read" or "write". The rest of
// their settings stays, and either all of it counts or nothing.
func (m *Manager) Allow(user string, may map[string]string) error {
	m.change.Lock()
	defer m.change.Unlock()
	var all []Share
	for _, n := range slices.Sorted(maps.Keys(may)) {
		m.mu.Lock()
		s, had := m.shares[n]
		m.mu.Unlock()
		if !had {
			s = m.unset(n, m.Storage())
		}
		is := func(x string) bool { return x == user }
		w, r := slices.DeleteFunc(slices.Clone(s.SMB.Write), is), slices.DeleteFunc(slices.Clone(s.SMB.Read), is)
		switch may[n] {
		case "write":
			w = append(w, user)
		case "read":
			r = append(r, user)
		case "no":
		default:
			return no("%s: %q isn't a right. There are no, read and write", n, may[n])
		}
		s.SMB.Write, s.SMB.Read = w, r
		all = append(all, s)
	}
	return m.setAll(all)
}

// Empty reports whether a share has nothing in it. It stops at the first file or folder.
func (m *Manager) Empty(name string) (bool, error) {
	at := places(m.Storage(), name)
	if hidden(name) || strings.Contains(name, "/") {
		at = nil
	}
	for _, d := range at {
		f, err := os.Open(d)
		if err != nil {
			return false, err
		}
		es, err := f.Readdirnames(1)
		f.Close()
		if len(es) > 0 {
			return false, nil
		} else if err != nil && err != io.EOF {
			return false, err
		}
	}
	return true, nil
}

// folder makes a share's folder where its first file would go, if it's nowhere yet.
func (m *Manager) folder(s Share, st Storage) error {
	a := placement.Array{}
	m.mu.Lock()
	a.Global = m.care
	m.mu.Unlock()
	var ps []placement.Pool
	dirs := map[string]string{}
	for _, d := range st.Disks {
		if is(d.Dir, s.Name) {
			return nil
		}
		size, free, err := m.Host.Free(d.Dir)
		if err != nil {
			return err
		}
		a.Disks = append(a.Disks, placement.Disk{Slot: d.Slot, Size: size, Free: free})
		dirs[fmt.Sprintf("disk%d", d.Slot)] = d.Dir
	}
	for _, p := range st.Pools {
		if is(p.Dir, s.Name) {
			return nil
		}
		_, free, err := m.Host.Free(p.Dir)
		if err != nil {
			return err
		}
		ps = append(ps, placement.Pool{Name: p.Name, Free: free, MinFree: p.MinFree})
		dirs[p.Name] = p.Dir
	}
	if lacks(s, st) != "" { // it gets its folder later
		return nil
	}
	r, err := s.Place.rule()
	if err != nil {
		return err
	}
	c, err := placement.Place(a, ps, r, s.Name)
	if err != nil {
		return no("the settings are saved, but its folder can't be made: %v", err)
	}
	at := c.Pool
	if at == "" {
		at = fmt.Sprintf("disk%d", c.Slot)
	}
	return m.Host.Make(filepath.Join(dirs[at], s.Name))
}

func is(dir, name string) bool { _, err := os.Lstat(filepath.Join(dir, name)); return err == nil }

// store writes the files of some shares, and takes them into use.
func (m *Manager) store(shares ...Share) (err error) {
	if err := os.MkdirAll(m.Dir, 0o755); err != nil {
		return err
	}
	var undo []func() error
	defer func() {
		for _, u := range undo {
			if err != nil {
				err = errors.Join(err, u())
			}
		}
	}()
	for _, s := range shares {
		b, err := encode(s)
		if err != nil {
			return err
		}
		f := filepath.Join(m.Dir, fileName(s.Name))
		old, had := os.ReadFile(f)
		undo = append(undo, func() error {
			if had == nil {
				return replace(f, old)
			}
			return os.Remove(f)
		})
		if err := replace(f, b); err != nil {
			return err
		}
	}
	if err := m.Persist(); err != nil { // they wouldn't be there after a restart
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.shares == nil {
		m.shares = map[string]Share{}
	}
	for _, s := range shares {
		m.shares[s.Name] = s
	}
	return nil
}

func replace(f string, b []byte) error {
	if err := os.WriteFile(f+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(f+".new", f)
}

// forget removes a share's file.
func (m *Manager) forget(name string) error {
	f := filepath.Join(m.Dir, fileName(name))
	old, err := os.ReadFile(f)
	if os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if err := os.Remove(f); err != nil {
		return err
	}
	if err := m.Persist(); err != nil {
		return errors.Join(err, replace(f, old))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.shares, name)
	return nil
}

// places lists a share's folders on the pools and disks.
func places(st Storage, name string) (out []string) {
	for _, p := range st.Pools {
		if is(p.Dir, name) {
			out = append(out, filepath.Join(p.Dir, name))
		}
	}
	for _, d := range st.Disks {
		if is(d.Dir, name) {
			out = append(out, filepath.Join(d.Dir, name))
		}
	}
	return out
}

// Remove removes an empty share. It never deletes a file.
func (m *Manager) Remove(name string) error {
	m.change.Lock()
	defer m.change.Unlock()
	if m.Moving != nil && m.Moving() {
		return no("the mover is running. Stop it first, or wait for its end")
	}
	st := m.Storage()
	m.mu.Lock()
	s, set := m.shares[name]
	m.mu.Unlock()
	if why := lacks(s, st); set && why != "" {
		return no("%s. It may hold files of this share", why)
	}
	at := places(st, name)
	if !set && (len(at) == 0 || hidden(name) || strings.Contains(name, "/")) {
		return no("there is no share %q", name)
	}
	for _, d := range at {
		es, err := os.ReadDir(d)
		if err != nil {
			return err
		}
		if len(es) > 0 {
			return no("%s isn't empty. Delete or move its files first", d)
		}
	}
	for _, d := range at {
		if err := m.Host.Remove(d); err != nil { // only an empty one can be removed
			return err
		}
	}
	return errors.Join(m.forget(name), m.Sync())
}

// Rename gives a share another name, with all its files.
func (m *Manager) Rename(name, to string) error {
	if err := named(to); err != nil {
		return no("%v", err)
	}
	if name == System {
		return no("the share %s has the server's own drivers, so it keeps its name", System)
	}
	if m.Moving != nil && m.Moving() {
		return no("the mover is running. Stop it first, or wait for its end")
	}
	m.change.Lock()
	defer m.change.Unlock()
	st := m.Storage()
	m.mu.Lock()
	s, set := m.shares[name]
	twin := false
	for n := range m.shares {
		twin = twin || n != name && strings.EqualFold(n, to)
	}
	m.mu.Unlock()
	at := places(st, name)
	if why := lacks(s, st); set && why != "" {
		return no("%s. It may hold files of this share", why)
	}
	if !set && len(at) == 0 || hidden(name) || strings.Contains(name, "/") {
		return no("there is no share %q", name)
	}
	if twin || len(places(st, to)) > 0 || slices.ContainsFunc(st.Pools, func(p Pool) bool { return strings.EqualFold(p.Name, to) }) {
		return no("the name %q is in use", to)
	}
	if !set {
		s = m.unset(name, st)
	}
	s.Name = to
	if err := m.store(s); err != nil { // first, so that new files already follow the same rules
		return err
	}
	for i, d := range at {
		if err := m.Host.Rename(d, filepath.Join(filepath.Dir(d), to)); err != nil {
			for _, d := range at[:i] {
				err = errors.Join(err, m.Host.Rename(filepath.Join(filepath.Dir(d), to), d))
			}
			if fileName(name) == fileName(to) {
				s.Name = name
				err = errors.Join(err, m.store(s))
				m.mu.Lock()
				delete(m.shares, to)
				m.mu.Unlock()
			} else {
				err = errors.Join(err, m.forget(to))
			}
			return errors.Join(err, m.Sync())
		}
	}
	if fileName(name) == fileName(to) { // only capitals differ, and the file was replaced
		m.mu.Lock()
		delete(m.shares, name)
		m.mu.Unlock()
		return m.Sync()
	}
	return errors.Join(m.forget(name), m.Sync())
}

// Import takes over shares from an Unraid system. It leaves shares alone that have
// settings already.
func (m *Manager) Import(o *Offer) (notes []string, err error) {
	m.change.Lock()
	defer m.change.Unlock()
	var take []Share
	for _, s := range o.Shares {
		m.mu.Lock()
		_, had := m.shares[s.Name]
		m.mu.Unlock()
		if had {
			notes = append(notes, s.Name+": it has settings already, which stay as they are")
			continue
		}
		take = append(take, s)
		if why := lacks(s, m.Storage()); why != "" {
			notes = append(notes, s.Name+": "+why)
		}
	}
	if len(take) == 0 {
		return notes, nil
	}
	if err := m.store(take...); err != nil {
		return notes, err
	}
	for _, s := range take { // on drives of that Unraid system they're there already
		if err := m.folder(s, m.Storage()); err != nil {
			notes = append(notes, s.Name+": "+err.Error())
		}
	}
	return notes, m.Sync()
}

// Settings is every share that has settings of its own.
func (m *Manager) Settings() []Share {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := slices.Collect(maps.Values(m.shares))
	slices.SortFunc(out, func(a, b Share) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// Served is the shares that other computers may use now: they want to be, and everything
// they need is there.
func (m *Manager) Served() (out []Share) {
	st := m.Storage()
	for _, s := range m.Settings() {
		if s.SMB.Export == "no" && s.NFS.Export == "no" || s.Name == System || lacks(s, st) != "" {
			continue
		}
		there := slices.ContainsFunc(st.Pools, func(p Pool) bool { return is(p.Dir, s.Name) }) ||
			slices.ContainsFunc(st.Disks, func(d Disk) bool { return is(d.Dir, s.Name) })
		if there {
			out = append(out, s)
		}
	}
	return out
}

// Forget takes a user out of the settings of all shares.
func (m *Manager) Forget(user string) error {
	m.change.Lock()
	defer m.change.Unlock()
	var changed []Share
	for _, s := range m.Settings() {
		is := func(n string) bool { return n == user }
		if slices.ContainsFunc(s.SMB.Write, is) || slices.ContainsFunc(s.SMB.Read, is) {
			s.SMB.Write, s.SMB.Read = slices.DeleteFunc(slices.Clone(s.SMB.Write), is), slices.DeleteFunc(slices.Clone(s.SMB.Read), is)
			changed = append(changed, s)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return m.store(changed...)
}
