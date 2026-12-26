package pool

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/luks"
)

const (
	CmdEncrypt Command = "pool encrypt"
	CmdDecrypt Command = "pool decrypt"
)

// Stages of such a change. Until "run", nobody has used the filesystem since, so that
// everything can be brought back. See the package recrypt.
const (
	stageCopy  = "copy"  // the start of every drive is being copied to its end
	stageTurn  = "turn"  // and is being replaced now
	stageRun   = "run"   // the contents are moving; this can be cut short and goes on
	stageRenew = "renew" // ZFS only: a drive has left the pool, to be encrypted or not from now on
	stageFill  = "fill"  // and ZFS fills it again
	stageClear = "clear" // all drives are encrypted, and old data is still in the free space of some
)

// recrypts reports whether a change adds encryption or takes it away.
func (c *Change) recrypts() bool { return c != nil && (c.What == "encrypt" || c.What == "decrypt") }

// begun reports whether the filesystem may have been used since the change began, so that
// it can only go forward.
func (c *Change) begun() bool { return c.Stage != stageCopy && c.Stage != stageTurn }

// scrubLife is how old a clean scrub may be before something as deep as this.
const scrubLife = 30 * 24 * time.Hour

func (m *Manager) planEncrypt(a Args) (*draft, error) { return m.planRecrypt(CmdEncrypt, "encrypt", a) }
func (m *Manager) planDecrypt(a Args) (*draft, error) { return m.planRecrypt(CmdDecrypt, "decrypt", a) }

func (m *Manager) planRecrypt(cmd Command, what string, a Args) (*draft, error) {
	if p := m.get(a.Name); p != nil {
		if c := m.changing(p.Name); c.recrypts() && c.What == what && c.begun() {
			if len(a.Key) == 0 {
				return nil, &Refused{cmd, p.Name + ": its key is needed to go on"}
			}
			return m.planResume(cmd, p, a)
		}
	}
	p, _, err := m.steady(cmd, a)
	if err != nil {
		return nil, err
	}
	no := func(f string, x ...any) (*draft, error) {
		return nil, &Refused{cmd, p.Name + ": " + fmt.Sprintf(f, x...)}
	}
	encrypt := what == "encrypt"
	vaults := len(p.vaults())
	switch {
	case p.FS != "btrfs" && p.FS != "xfs" && p.FS != "zfs":
		return no("that isn't possible with %s", p.FS)
	case len(p.Problems) > 0:
		return no("%s", p.Problems[0])
	case len(p.Missing) > 0 || p.Degraded:
		return no("%s is missing. Every drive is needed for this", strings.Join(p.Missing, " and "))
	case encrypt && vaults == len(p.Devices):
		return no("it's encrypted already")
	case !encrypt && vaults == 0:
		return no("it isn't encrypted")
	case len(a.Key) == 0 && encrypt:
		return no("a key is needed")
	case len(a.Key) == 0:
		return no("its key is needed")
	case encrypt && len(a.Key) < 8:
		return no("the key is too short. Use at least 8 characters")
	}
	if c := m.condition(p.Name); c.Grade != Fine {
		return no("not while something is wrong with it: %s", c.Text)
	}
	if p.FS != "xfs" {
		if s := m.lastScrub(p); s == nil || s.Outcome != "finished" || m.Now().Sub(s.Ended) > scrubLife {
			return no("its last complete scrub must be less than 30 days old. Use \"pool scrub\" first")
		} else if s.Lost > 0 {
			return no("the last scrub found damaged files. Restore or delete them, and scrub it again")
		}
	}
	for _, d := range p.vaults() {
		if err := m.h.Opens(d, a.Key); err != nil {
			return no("%s: %v", d.ID, err)
		}
	}
	d := &draft{key: slices.Clone(a.Key)}
	var bytes int64
	for _, x := range p.Devices {
		bytes += x.Bytes
	}
	d.risks = append(d.risks, "Have a backup of everything that you can't replace, as before any change of this kind")
	if encrypt {
		d.risks = append(d.risks, "Without the key, nobody can ever read this pool again. Keep a copy of it somewhere else",
			"Afterwards, back up the header of every drive. Without it, its files are lost")
	} else {
		d.risks = append(d.risks, "Afterwards, whoever has one of the drives can read its files")
	}
	d.risks = append(d.risks, "It goes on after a restart, as soon as the pool is open again",
		"Don't use the drives in another system before it has ended. Unraid's settings have to say afterwards whether the pool is encrypted")
	if encrypt && m.Learn != nil {
		to := d.key
		d.steps = append(d.steps, step{"Give the key to the other ways to unlock, if there are any", func() error { return m.Learn(to) }})
	}
	if p.FS == "zfs" {
		return m.planRenew(cmd, what, p, d, bytes)
	}
	d.estimate = time.Duration(bytes/150e6) * time.Second
	d.risks = append(d.risks, "SSDs may keep old copies of what was there before, where only a laboratory finds them")
	q := *p
	c := &Change{What: what, Profile: p.Profile}
	d.steps = append(d.steps, []step{
		{"Make the filesystem 48 MB smaller, so that there is room for the headers", func() error {
			m.working(q.Name)
			if err := m.h.Shrink(&q); err != nil {
				return errors.Join(err, m.h.Grow(&q))
			}
			return nil
		}},
		{"Close the pool for about a minute, prepare " + strings.Join(devices(p.Devices), " and ") + ", and open it again. Programs must not use it then", func() error {
			return m.turn(&q, c, d.key)
		}},
		{map[bool]string{true: "Encrypt", false: "Take the encryption away from"}[encrypt] + " everything on it, one drive after another. The pool can be used meanwhile", func() error {
			p := m.get(q.Name)
			if p == nil {
				return errors.New("it can't be found any more")
			}
			return m.h.Work(p, c, d.key)
		}},
	}...)
	return d, nil
}

func devices(ds []Device) (out []string) {
	for _, d := range ds {
		out = append(out, d.ID)
	}
	return out
}

// turn puts the headers in place while the pool is closed.
func (m *Manager) turn(p *Pool, c *Change, key luks.Secret) (err error) {
	m.mu.Lock()
	m.shut[p.Name] = true // nobody has to give a key meanwhile
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.shut, p.Name)
		m.mu.Unlock()
	}()
	if err := m.h.Shut(p); err != nil {
		if m.h.Where(p) == "" {
			err = errors.Join(err, m.reopen(p.Name, key))
		}
		return errors.Join(err, m.h.Grow(p))
	}
	c.Began, c.Stage = m.Now().UTC().Truncate(time.Second), stageCopy
	err = m.setChange(p.Name, c)
	if err == nil {
		err = m.h.Save(p, c)
	}
	if err == nil {
		c.Stage = stageTurn
		err = m.setChange(p.Name, c)
	}
	if err == nil {
		err = m.h.Turn(p, c, key)
	}
	if err == nil {
		c.Stage = stageRun
		err = m.setChange(p.Name, c)
	}
	if err != nil { // back to how it was
		return errors.Join(err, m.mend(), m.reopen(p.Name, key), m.h.Grow(p))
	}
	return m.reopen(p.Name, key)
}

// reopen opens a pool that was closed for a moment.
func (m *Manager) reopen(name string, key luks.Secret) error {
	if err := m.look(); err != nil {
		return err
	}
	p := m.get(name)
	if p == nil {
		return errors.New("it can't be found any more")
	}
	if len(p.vaults()) > 0 {
		if err := m.h.Unlock(p, key, false); err != nil {
			return err
		}
		if err := m.look(); err != nil {
			return err
		}
		p = m.get(name)
	}
	if len(p.Problems) > 0 {
		return errors.Join(errors.New(p.Problems[0]), m.h.Lock(p))
	}
	if err := m.open(p, p.lacksOne(m.changing(name)), true); err != nil {
		return errors.Join(err, m.h.Lock(p))
	}
	return nil
}

// lacksOne reports whether a pool is only without the drive that is being encrypted or
// decrypted. It worked like that before, so it may be opened like that.
func (p *Pool) lacksOne(c *Change) bool {
	return c.recrypts() && p.FS == "zfs" && c.Old != "" && len(p.Problems) == 0 && len(p.Missing) < 2 &&
		!slices.ContainsFunc(p.Devices, func(d Device) bool { return d.ID == c.Old })
}

// mend undoes every change of encryption that was cut short before the pool was opened
// again. It comes before anything else is done with the drives.
func (m *Manager) mend() error {
	m.mu.Lock()
	ss := slices.Clone(m.saved)
	m.mu.Unlock()
	var bad []error
	for _, s := range ss {
		c := s.Change
		if !c.recrypts() || c.begun() {
			continue
		}
		var ids []string
		for _, d := range s.Drives {
			ids = append(ids, d.ID)
		}
		var err error
		if c.Stage == stageTurn { // before that, only free space was written to
			err = m.h.Undo(ids, c)
		}
		if err == nil {
			err = m.setChange(s.Name, nil)
		}
		if err != nil {
			bad = append(bad, fmt.Errorf("pool %s: %w", s.Name, err))
			continue
		}
		m.say(s.Name, c.String()+" was cut short before it really began. Everything is as it was")
	}
	return errors.Join(bad...)
}

// unmended stops a pool whose drives aren't in order yet.
func unmended(ss []Saved, ps []Pool) {
	for i := range ps {
		for _, s := range ss {
			if ps[i].Listed && s.Name == ps[i].Name && s.Change.recrypts() && !s.Change.begun() {
				ps[i].Problems = []string{s.Change.String() + " was cut short, and isn't undone yet. Connect all of its drives, and restart the server"}
			}
		}
	}
}

// planResume gives the key once more, after the daemon has lost it.
func (m *Manager) planResume(cmd Command, p *Pool, a Args) (*draft, error) {
	if m.h.Where(p) == "" {
		return nil, &Refused{cmd, p.Name + ": open it first, and then it goes on"}
	}
	m.mu.Lock()
	busy := m.progress[p.Name].State == Running || len(m.held[p.Name]) > 0
	m.mu.Unlock()
	if busy {
		return nil, &Refused{cmd, p.Name + ": that is being done already"}
	}
	for _, d := range p.vaults() {
		if err := m.h.Opens(d, a.Key); err != nil {
			return nil, &Refused{cmd, p.Name + ": " + d.ID + ": " + err.Error()}
		}
	}
	key := slices.Clone(a.Key)
	name := p.Name
	return &draft{key: key, steps: []step{{"Go on with what was begun", func() error {
		m.working(name)
		return m.goOn(name, key)
	}}}}, nil
}

// goOn continues a change of encryption of an open pool. Only now its key is known.
func (m *Manager) goOn(name string, key luks.Secret) error {
	c, p := m.changing(name), m.get(name)
	if !c.recrypts() || p == nil || m.h.Where(p) == "" {
		return nil
	}
	if p.FS == "zfs" {
		m.hold(name, key)
		return nil // Tick does the rest
	}
	return m.h.Work(p, c, key)
}

// hold keeps a key in memory while ZFS drives are encrypted one after another. nil forgets it.
func (m *Manager) hold(name string, key luks.Secret) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if old := m.held[name]; len(old) > 0 {
		old.Wipe()
	}
	delete(m.held, name)
	if len(key) > 0 {
		m.held[name] = slices.Clone(key)
	}
}

// turning goes on with a change of encryption. m.change must be held.
func (m *Manager) turning(p *Pool, c Change) (string, error) {
	if !c.begun() {
		return "", nil
	}
	g, err := m.h.Progress(p, &c)
	if err != nil {
		return "", err
	}
	if p.FS == "zfs" {
		return m.renewing(p, c, g)
	}
	m.mu.Lock()
	m.progress[p.Name] = g
	m.mu.Unlock()
	switch g.State {
	case Running:
		return "", nil
	case Waiting, Failed, Never: // never given up: there is no way back
		text := c.String() + " has stopped, and needs the key to go on. Use \"pool " + c.What + "\" again"
		if g.Why != "" {
			text += " (" + g.Why + ")"
		}
		m.say(p.Name, text)
		return "", nil
	}
	if c.What == "decrypt" {
		// The header at the end goes away while the pool is closed. That waits until nobody
		// uses it, or until it's closed anyway.
		if err := m.h.Shut(p); err != nil && m.h.Where(p) != "" {
			m.say(p.Name, "Its encryption is gone. That is finished as soon as no program uses the pool for a moment")
			return "", nil
		}
		// From here on it has to be opened again, even if something goes wrong in between.
		m.mu.Lock()
		m.away[p.Name] = true
		m.mu.Unlock()
		return m.conclude(p, c)
	}
	if err := m.recrypted(p.Name, true); err != nil {
		return "", err
	}
	m.say(p.Name, "")
	return c.String() + " has ended. Back up the headers of its drives now", nil
}

// conclude ends taking away the encryption of a pool that was closed for it. Every part
// of it can be repeated, and Tick does that until it succeeds.
func (m *Manager) conclude(p *Pool, c Change) (string, error) {
	fail := func(err error) (string, error) {
		m.say(p.Name, "Its encryption is gone, but the pool can't be opened again yet: "+err.Error())
		return "", nil
	}
	if err := m.h.Lock(p); err != nil {
		return fail(err)
	}
	if m.changing(p.Name) != nil {
		if err := m.finish(p.Name); err != nil {
			return fail(err)
		}
	}
	if err := m.reopen(p.Name, nil); err != nil {
		return fail(err)
	}
	m.mu.Lock()
	delete(m.away, p.Name)
	m.mu.Unlock()
	m.say(p.Name, "")
	return c.String() + " has ended", m.h.Grow(p)
}

// finish removes what is left on the drives of a closed pool whose encryption is gone.
func (m *Manager) finish(name string) error {
	if err := m.look(); err != nil {
		return err
	}
	p := m.get(name)
	if p == nil || len(p.vaults()) > 0 || len(p.Problems) > 0 {
		return fmt.Errorf("its drives aren't as expected: %s", strings.Join(p.problems(), "; "))
	}
	if err := m.h.Clean(p); err != nil {
		return err
	}
	if err := m.recrypted(name, false); err != nil {
		return err
	}
	m.say(name, "")
	return nil
}

func (m *Manager) filling(p *Pool, c *Change, key luks.Secret) error {
	err := m.h.Fill(p, c, key)
	if errors.Is(err, ErrKeyless) {
		m.say(p.Name, c.String()+" needs the key to go on. Use \"pool "+c.What+"\" again")
		return nil
	}
	return err
}

// keyless is in everything that is said when work waits for its key.
const keyless = "needs the key to go on"

// ErrKeyless means that something can't go on without a key.
var ErrKeyless = errors.New("the key is needed")

// recrypted notes that a change of encryption has ended.
func (m *Manager) recrypted(name string, vault bool) error {
	err := m.store(func(ss []Saved) []Saved {
		for i := range ss {
			if ss[i].Name == name {
				ss[i].Vault, ss[i].Change = vault, nil
			}
		}
		return ss
	})
	m.hold(name, nil)
	m.mu.Lock()
	delete(m.progress, name)
	m.mu.Unlock()
	return errors.Join(err, m.look())
}

// ---- ZFS can't be made smaller, so its drives leave one after another, and come back

func (m *Manager) planRenew(cmd Command, what string, p *Pool, d *draft, bytes int64) (*draft, error) {
	no := func(f string, x ...any) (*draft, error) {
		return nil, &Refused{cmd, p.Name + ": " + fmt.Sprintf(f, x...)}
	}
	if p.Profile == "" || slices.ContainsFunc(p.Devices, func(d Device) bool { return d.Info.ZFS == nil || len(d.Info.ZFS.Tree.Children) < 2 && d.Role == "" }) {
		return no("ZFS can do that only with a mirror or RAID-Z, because each drive has to leave for a while. Make a new pool on another drive, and copy the files")
	}
	for _, x := range p.Devices {
		if x.Role != "" {
			return no("it also has a drive for %s. That isn't possible here yet", x.Role)
		}
	}
	if what == "encrypt" {
		if err := m.h.Fit(p); err != nil {
			return no("%v", err)
		}
	}
	d.estimate = time.Duration(bytes/100e6) * time.Second
	d.risks = append(d.risks, "Each drive leaves the pool in turn. Until it's filled again, the pool survives one failed drive less than usual",
		"The key stays in memory until everything has ended. If the server is restarted before that, the key is needed again")
	rest := what == "encrypt" && slices.ContainsFunc(p.Devices, func(d Device) bool { return m.h.Rest(p, d.ID) })
	if rest {
		d.risks = append(d.risks, "Old data can still be read in the free space until the last step has ended. SSDs may keep some of it even then, where only a laboratory finds it")
	}
	name, key := p.Name, d.key
	c := &Change{What: what, Profile: p.Profile, Stage: stageRun}
	d.steps = append(d.steps, step{"Take one drive after another out of the pool, erase it, and let ZFS fill it again. The pool can be used meanwhile", func() error {
		m.working(name)
		c.Began = m.Now().UTC().Truncate(time.Second)
		if err := m.setChange(name, c); err != nil {
			return err
		}
		return m.goOn(name, key)
	}})
	if rest {
		d.steps = append(d.steps, step{"When all drives are encrypted: overwrite the free space, where old data still is", func() error { return nil }}) // renewing does it
	}
	return d, nil
}

// old notes that a drive is encrypted while old data stays in its free space. That is
// overwritten at the end, when the pool survives a failed drive again.
func (m *Manager) old(p *Pool, c *Change) {
	if c.What == "encrypt" && m.h.Rest(p, c.Old) && !slices.Contains(c.Clear, c.Old) {
		c.Clear = append(slices.Clone(c.Clear), c.Old)
	}
}

// clearing overwrites the free space of a pool whose drives are all encrypted. It needs no
// key, and ZFS goes on with it by itself when the pool is opened again.
func (m *Manager) clearing(p *Pool, c Change) (string, error) {
	const ended = "encrypting it has ended. Back up the headers of its drives now"
	if c.Stage != stageClear {
		c.Stage = stageClear
		if err := m.setChange(p.Name, &c); err != nil {
			return "", err
		}
		m.hold(p.Name, nil)
	}
	g, err := m.h.Clear(p, c.Clear)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	m.progress[p.Name] = g
	m.mu.Unlock()
	text := ended
	switch g.State {
	case Failed: // a broken drive has to be replaced, and that can't wait for this
		text += ". Its free space wasn't overwritten completely, so old data may still be readable there"
	case Done:
	default:
		return "", nil
	}
	if err := m.recrypted(p.Name, true); err != nil {
		return "", err
	}
	m.say(p.Name, "")
	return text, nil
}

// renewing is what Tick does for ZFS.
func (m *Manager) renewing(p *Pool, c Change, g Progress) (string, error) {
	if c.Stage == stageClear {
		return m.clearing(p, c)
	}
	want := c.What == "encrypt"
	done := 0
	for _, d := range p.Devices {
		if d.Vault == want && !(d.ID == c.Old && c.Stage != stageRun) {
			done++
		}
	}
	all := len(p.Devices)
	if !slices.ContainsFunc(p.Devices, func(d Device) bool { return d.ID == c.Old }) && c.Old != "" {
		all++
	}
	g.Percent = (done*100 + g.Percent) / max(all, 1)
	m.mu.Lock()
	key := m.held[p.Name]
	m.progress[p.Name] = g
	m.mu.Unlock()
	lacking := func() (string, error) {
		m.say(p.Name, c.String()+" needs the key to go on. Use \"pool "+c.What+"\" again")
		return "", nil
	}
	switch c.Stage {
	case stageRenew:
		switch g.State {
		case Running:
			return "", nil
		case Done:
			c.Stage = stageFill
			if err := m.setChange(p.Name, &c); err != nil {
				return "", err
			}
			return "", m.filling(p, &c, key)
		}
		if len(key) == 0 {
			return lacking()
		}
		n := len(c.Clear)
		if m.old(p, &c); len(c.Clear) > n { // begun by 1.2.1 or older
			if err := m.setChange(p.Name, &c); err != nil {
				return "", err
			}
		}
		return "", m.h.Renew(p, &c, key)
	case stageFill:
		switch g.State {
		case Running:
			return "", nil
		case Done:
			c.Stage, c.Old, c.New, c.Device = stageRun, "", nil, ""
			return "", errors.Join(m.setChange(p.Name, &c), m.look())
		case Failed:
			m.say(p.Name, fmt.Sprintf("%s can't go on, because %s doesn't work properly: %s. Look at its cable, and restart the server", c.String(), c.Old, g.Why))
			return "", nil
		}
		return "", m.filling(p, &c, key)
	}
	// The next one, but only while the pool is whole.
	i := slices.IndexFunc(p.Devices, func(d Device) bool { return d.Vault != want })
	if i < 0 && want && len(c.Clear) > 0 {
		return m.clearing(p, c)
	}
	if i < 0 {
		if err := m.recrypted(p.Name, want); err != nil {
			return "", err
		}
		m.say(p.Name, "")
		text := c.String() + " has ended"
		if want {
			text += ". Back up the headers of its drives now"
		}
		return text, nil
	}
	if cond := m.condition(p.Name); cond.Grade != Fine {
		m.say(p.Name, c.String()+" waits until the pool is in order again: "+cond.Text)
		return "", nil
	}
	if len(key) == 0 {
		return lacking()
	}
	d := p.Devices[i]
	n, err := m.h.Number(p, &d)
	if err != nil {
		return "", err
	}
	c.Old, c.New, c.Device, c.Stage = d.ID, []string{d.ID}, n, stageRenew
	m.old(p, &c)
	if err := m.setChange(p.Name, &c); err != nil {
		return "", err
	}
	m.say(p.Name, "")
	return "", m.h.Renew(p, &c, key)
}
