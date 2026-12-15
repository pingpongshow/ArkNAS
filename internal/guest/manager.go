package guest

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/luks"
	"arrayinspect/internal/share"
)

// Host is what the manager needs from the system.
type Host interface {
	// Scan lists the drives that belong to nothing, with what is on them. It only reads those
	// that it hasn't seen before.
	Scan() ([]Drive, error)
	Open(drive string, p Part, dir string, write bool) error
	// Prepare erases a drive, and makes one filesystem on it. With a key it's encrypted.
	Prepare(drive, label string, key luks.Secret) error
	// Close ends it. If now is false and somebody uses it, it's refused.
	Close(dir string, now bool) error
	// Here says where everything is open: the folder, and by which device.
	Here() map[string]string
	Plugged(dir string) bool // the drive is still the one that was opened there
	Writable(dir string) bool
	Wrote(dir string) bool // it was opened for changes, also if it can't be changed any more
	Room(dir string) uint64
	Leaving(dir string) (done func()) // containers and others let go of it
}

// Manager opens and closes.
type Manager struct {
	File    string // "/etc/arknas/guests.toml"
	Mnt     string // "/mnt"
	Host    Host
	Persist func() error
	Log     func(string)
	Now     func() time.Time
	Taken   func() []string // names of shares that people have

	change sync.Mutex // one change at a time, which can take long
	mu     sync.Mutex
	s      saved
	fault  error
	tried  map[string]bool   // was opened by itself since it was plugged in, or somebody closed it
	why    map[string]string // what is wrong, by folder
	lost   map[string]string // what was unplugged without being closed
}

func (m *Manager) dir(kind, name string) string { return filepath.Join(m.Mnt, kind, name) }

// Load reads what is known.
func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Now == nil {
		m.Now = time.Now
	}
	m.tried, m.why, m.lost = map[string]bool{}, map[string]string{}, map[string]string{}
	var s saved
	if _, err := toml.DecodeFile(m.File, &s); err != nil && !os.IsNotExist(err) {
		m.fault = fmt.Errorf("what is known about other drives can't be read: %w", err)
		return m.fault
	}
	m.s, m.fault = s, nil
	return nil
}

func (m *Manager) save(s saved) error {
	if m.fault != nil {
		return m.fault
	}
	b, err := toml.Marshal(s)
	if err != nil {
		return err
	}
	old, had := os.ReadFile(m.File)
	put := func(b []byte) error {
		if err := os.WriteFile(m.File+".new", b, 0o600); err != nil {
			return err
		}
		return os.Rename(m.File+".new", m.File)
	}
	if err = put(b); err == nil {
		err = m.Persist()
	}
	if err != nil {
		if had == nil {
			return errors.Join(err, put(old))
		}
		return errors.Join(err, os.Remove(m.File))
	}
	m.s = s
	return nil
}

func (m *Manager) clone() saved { return saved{slices.Clone(m.s.Drives)} }

// look lists the drives, each part with its settings, or with those that it would get.
func (m *Manager) look() ([]Drive, error) {
	ds, err := m.Host.Scan()
	if err != nil {
		return nil, err
	}
	here := m.Host.Here()
	m.mu.Lock()
	defer m.mu.Unlock()
	var names []string
	for _, k := range m.s.Drives {
		names = append(names, k.Name)
	}
	for i := range ds {
		ds[i].Parts = slices.Clone(ds[i].Parts)
		for j := range ds[i].Parts {
			p := &ds[i].Parts[j]
			if n := slices.IndexFunc(m.s.Drives, func(k Known) bool { return k.ID == p.ID }); n >= 0 {
				p.Known = m.s.Drives[n]
			} else {
				n := tidy(p.Label)
				if n == "" {
					n = tidy(ds[i].Model)
				}
				if n == "" {
					n = "drive"
				}
				p.Known = Known{ID: p.ID, Name: free(n, names), SMB: share.Usual("x").SMB}
				names = append(names, p.Known.Name)
			}
			for at, dev := range here {
				if dev == p.Device && filepath.Dir(at) == filepath.Join(m.Mnt, Drives) {
					p.At, p.Write, p.Used = at, m.Host.Writable(at), m.Host.Room(at)
				}
			}
		}
	}
	return ds, nil
}

// View shows everything. It wakes no drive that was seen before.
func (m *Manager) View() (View, error) {
	ds, err := m.look()
	v := View{Drives: append([]Drive{}, ds...), Problems: []string{}}
	m.mu.Lock()
	defer m.mu.Unlock()
	for d, w := range m.why {
		if filepath.Base(filepath.Dir(d)) == Drives {
			v.Problems = append(v.Problems, filepath.Base(d)+": "+w)
		}
	}
	for _, w := range m.lost {
		v.Problems = append(v.Problems, w)
	}
	if m.fault != nil {
		v.Problems = append(v.Problems, m.fault.Error())
	}
	slices.Sort(v.Problems)
	return v, err
}

func (m *Manager) find(id string) (Drive, Part, error) {
	ds, err := m.look()
	if err != nil {
		return Drive{}, Part{}, err
	}
	var d Drive
	var p Part
	n := 0
	for _, x := range ds {
		for _, y := range x.Parts {
			if y.ID == id && id != "" {
				d, p = x, y
				n++
			}
		}
	}
	switch n {
	case 0:
		return d, p, refuse("this drive isn't plugged in")
	case 1:
		return d, p, nil
	}
	return d, p, refuse("two drives that are plugged in have the same number. They are copies of each other, or parts of one pool. Unplug one of them, or import the pool on the page Main")
}

// SetDrive changes what is remembered about a drive.
func (m *Manager) SetDrive(id string, k Known) error {
	m.change.Lock()
	defer m.change.Unlock()
	_, p, err := m.find(id)
	if err != nil {
		return err
	}
	k.ID, k.Name = id, strings.TrimSpace(k.Name)
	if err := k.valid(); err != nil {
		return err
	}
	if p.At != "" && k.Name != filepath.Base(p.At) {
		return refuse("close the drive before you change its name")
	}
	if k.Write && p.Only != "" {
		return refuse("it can only be read. %s", p.Only)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.clone()
	if slices.ContainsFunc(s.Drives, func(o Known) bool { return o.ID != id && strings.EqualFold(o.Name, k.Name) }) {
		return refuse("another drive has this name already, perhaps one that isn't plugged in")
	}
	if k.SMB.Export != "no" && m.Taken != nil && slices.ContainsFunc(m.Taken(), func(n string) bool { return strings.EqualFold(n, k.Name) }) {
		return refuse("there is already a share with this name. Give the drive another one")
	}
	if i := slices.IndexFunc(s.Drives, func(o Known) bool { return o.ID == id }); i >= 0 {
		s.Drives[i] = k
	} else {
		s.Drives = append(s.Drives, k)
	}
	return m.save(s)
}

// Forget drops what is remembered about a drive.
func (m *Manager) Forget(id string) error {
	m.change.Lock()
	defer m.change.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.clone()
	s.Drives = slices.DeleteFunc(s.Drives, func(k Known) bool { return k.ID == id })
	return m.save(s)
}

// Open opens a drive. sure says that somebody has read what could happen if it's changed. An
// encrypted one needs its key.
func (m *Manager) Open(id string, write, sure bool, key luks.Secret) error {
	m.change.Lock()
	defer m.change.Unlock()
	return m.open(id, write, sure, key)
}

// Prepare erases a whole drive for backups. agreed is its model, which somebody typed.
func (m *Manager) Prepare(serial, agreed, label string, key luks.Secret) error {
	m.change.Lock()
	defer m.change.Unlock()
	ds, err := m.look()
	if err != nil {
		return err
	}
	ds = slices.DeleteFunc(ds, func(d Drive) bool { return d.Serial != serial || serial == "" })
	if len(ds) != 1 {
		return refuse("there has to be exactly one drive with this serial number")
	}
	d := ds[0]
	if strings.TrimSpace(agreed) != strings.TrimSpace(d.Model) {
		return refuse("type the model of the drive as it's written, to agree that everything on it is erased")
	}
	if l := len(label); l == 0 || l > 12 || strings.ContainsFunc(label, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
	}) {
		return refuse("the name on the drive needs 1 to 12 letters, digits and hyphens")
	}
	for _, p := range d.Parts {
		if p.At != "" {
			return refuse("the drive is open. Close it first")
		}
		if p.FS == "zfs" {
			return refuse("the drive belongs to a pool. Remove the pool first, if you don't need it any more")
		}
	}
	return m.Host.Prepare(d.Device, label, key)
}

func (m *Manager) open(id string, write, sure bool, key luks.Secret) error {
	d, p, err := m.find(id)
	if err != nil {
		return err
	}
	if p.Locked && len(key) > 0 {
		p.Why, p.key = "", key
	}
	switch {
	case p.Why != "":
		return refuse("%s", p.Why)
	case p.At != "" && p.Write == write:
		return nil
	case p.At != "":
		return refuse("it's open already. Close it first")
	case write && p.Only != "":
		return refuse("it can only be read. %s", p.Only)
	case write && p.Risk != "" && !sure:
		return refuse("%s", p.Risk)
	}
	dir := m.dir(Drives, p.Known.Name)
	if dev, ok := m.Host.Here()[dir]; ok {
		return refuse("another drive (%s) is open in this place", dev)
	}
	err = m.Host.Open(d.Device, p, dir, write)
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.lost, dir)
	if delete(m.why, dir); err != nil {
		m.why[dir] = err.Error()
	}
	m.tried[id] = true
	return err
}

// Close closes a drive, so that it can be unplugged.
func (m *Manager) Close(id string) error {
	m.change.Lock()
	defer m.change.Unlock()
	_, p, err := m.find(id)
	if err != nil {
		return err
	}
	if p.At == "" {
		return nil
	}
	m.mu.Lock()
	m.tried[id] = true // it doesn't come back until it's plugged in again
	m.mu.Unlock()
	return m.shut(p.At)
}

func (m *Manager) shut(dir string) error {
	done := m.Host.Leaving(dir)
	defer done()
	return m.Host.Close(dir, false)
}

// Standing says whether programs may use a folder of ours.
func (m *Manager) Standing(name string) (why string) {
	dir := m.dir(Drives, name)
	if _, ok := m.Host.Here()[dir]; name == "" || !ok {
		return "this drive isn't open"
	} else if !m.Host.Plugged(dir) {
		return "this drive was unplugged"
	}
	return ""
}

// Served are the drives that people may use over the network, with their folders.
func (m *Manager) Served() (out []share.Share, where map[string]string) {
	where = map[string]string{}
	here := m.Host.Here()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range m.s.Drives {
		dir := m.dir(Drives, k.Name)
		if _, ok := here[dir]; !ok || k.SMB.Export == "no" || k.SMB.Export == "" || !m.Host.Plugged(dir) {
			continue
		}
		if m.Taken != nil && slices.ContainsFunc(m.Taken(), func(n string) bool { return strings.EqualFold(n, k.Name) }) {
			continue // a share with this name was made later
		}
		s := share.Usual(k.Name)
		s.Comment, s.SMB = "A drive that can be unplugged", k.SMB
		out = append(out, s)
		where[k.Name] = dir
	}
	return out, where
}

// Boot goes on with what was open when the daemon ended, so it isn't opened by itself again
// after somebody has closed it.
func (m *Manager) Boot(first bool) {
	ds, err := m.look()
	if err != nil || first {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range ds {
		for _, p := range d.Parts {
			m.tried[p.ID] = true
		}
	}
}

// Tick opens what was plugged in, and cleans up after what was pulled out.
func (m *Manager) Tick() (news []string) {
	if !m.change.TryLock() {
		return nil
	}
	defer m.change.Unlock()
	say := func(f string, a ...any) { news = append(news, fmt.Sprintf(f, a...)) }
	for dir := range m.Host.Here() {
		if filepath.Dir(dir) != filepath.Join(m.Mnt, Drives) || m.Host.Plugged(dir) {
			continue
		}
		done := m.Host.Leaving(dir)
		wrote := m.Host.Wrote(dir)
		if err := m.Host.Close(dir, true); err != nil {
			say("%s can't be cleaned up: %v", dir, err)
		}
		done()
		t := filepath.Base(dir) + " was unplugged while it was open"
		if wrote {
			t += ". The newest changes may be missing on it"
		}
		say("%s", t)
		m.mu.Lock()
		m.lost[dir] = t
		m.mu.Unlock()
	}
	ds, err := m.look()
	if err != nil {
		return append(news, err.Error())
	}
	seen := map[string]bool{}
	for _, d := range ds {
		for _, p := range d.Parts {
			seen[p.ID] = true
			m.mu.Lock()
			due := p.Known.Auto && !m.tried[p.ID] && p.At == "" && p.Why == ""
			m.mu.Unlock()
			if !due {
				continue
			}
			// Nobody is there to read about a risk, but somebody has when it was switched on.
			if err := m.open(p.ID, p.Known.Write, true, nil); err != nil {
				m.mu.Lock()
				m.tried[p.ID] = true
				m.mu.Unlock()
				say("%s can't be opened: %v", p.Known.Name, err)
			} else {
				say("%s was plugged in and opened", p.Known.Name)
			}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id := range m.tried {
		if !strings.HasPrefix(id, "/") && !seen[id] {
			delete(m.tried, id) // the next time it's plugged in is another time
		}
	}
	return news
}

// End closes everything, when the server is switched off.
func (m *Manager) End() error {
	m.change.Lock()
	defer m.change.Unlock()
	var bad []error
	for dir := range m.Host.Here() {
		m.Host.Leaving(dir) // and what used it doesn't start again
		err := m.Host.Close(dir, false)
		if err != nil {
			err = m.Host.Close(dir, true)
		}
		if err != nil {
			bad = append(bad, fmt.Errorf("%s: %w", dir, err))
		}
	}
	return errors.Join(bad...)
}
