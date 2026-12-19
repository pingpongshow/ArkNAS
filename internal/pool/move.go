package pool

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/luks"
	"arrayinspect/internal/match"
)

// A pool with one XFS drive moves to another drive by copying. Btrfs and ZFS pools change
// their drives while they are used; see planReplace.
//
// The move has two parts. First every file is copied while the pool is used as always. Then,
// when it suits the owner, "pool move" once more switches it over: what uses the pool lets go,
// the pool is closed, what changed meanwhile is copied from the old drive read-only, and the
// pool opens from the new drive with the same name and folder. The old drive is never
// written. Until the settings name the new drive, the pool is the old one.
const (
	CmdMove     Command = "pool move"
	CmdMoveStop Command = "pool move --stop"
)

// moveReady is the stage of a move whose files are all copied, and that waits for the switch.
const moveReady = "copied"

// How long the switch waits for programs to let go of the pool, and how often it tries.
var (
	moveWait  = 3 * time.Minute
	movePause = 5 * time.Second
)

func (c *Change) moves() bool { return c != nil && c.What == "move" }

// Moving says how far a move is: "copying", "copied", or "" if there is none.
func (s Status) Moving() string {
	switch {
	case !s.Change.moves():
		return ""
	case s.Change.Stage == moveReady:
		return "copied"
	}
	return "copying"
}

func (m *Manager) planMove(a Args) (*draft, error) {
	p, err := m.named(CmdMove, a)
	if err != nil {
		return nil, err
	}
	no := func(f string, x ...any) (*draft, error) {
		return nil, &Refused{CmdMove, p.Name + ": " + fmt.Sprintf(f, x...)}
	}
	if c := m.changing(p.Name); c.moves() {
		if c.Stage != moveReady {
			return no("its files are being copied to %s. Switch it over once that has ended", c.New[0])
		}
		return m.planSwitch(p, c, a)
	}
	p, v, err := m.steady(CmdMove, a)
	if err != nil {
		return nil, err
	}
	switch p.FS {
	case "btrfs", "zfs":
		return no("%s changes its drives while it's used. Replace its drive instead", p.FS)
	case "xfs":
	default:
		return no("%s can't be moved here", p.FS)
	}
	ds := p.data()
	if len(ds) != 1 {
		return no("it should have one drive, but has %d", len(ds))
	}
	old := ds[0]
	if old.Boot {
		return no("%s also holds a system to start from, which would be missing afterwards", old.ID)
	}
	if len(a.Disks) != 1 {
		return no("say which drive it moves to")
	}
	d := &draft{}
	bs, err := m.blanks(CmdMove, a, d)
	if err != nil {
		return nil, err
	}
	b := bs[0]
	if b.ID == old.ID {
		return no("%s is its drive already", b.ID)
	}
	if need := v.Used + v.Used/20 + 1<<30; uint64(b.Bytes) < need { // and some room to spare
		return no("%s has room for %s, but %s are used", b.Serial, size(uint64(b.Bytes)), size(v.Used))
	}
	if err := m.sameKey(CmdMove, p, a, d); err != nil {
		return nil, err
	}
	c := &Change{What: "move", Old: old.ID, New: []string{b.ID}, Profile: p.Profile}
	d.estimate = time.Duration(v.Used/150e6) * time.Second
	d.risks = append(d.risks,
		"The pool can be used while its files are copied. Then \"Move to a new drive\" switches it over, when it suits you: programs that keep files there stop for a few minutes",
		"The old drive isn't changed. It stays as it is until you remove or erase it",
		oldStick)
	if b.Bytes < old.Bytes {
		d.risks = append(d.risks, fmt.Sprintf("The new drive is smaller: afterwards the pool has about %s", size(uint64(b.Bytes))))
	}
	q := *p
	var fresh Device
	d.steps = append(d.steps,
		step{"Erase " + b.ID, func() error {
			m.working(q.Name)
			x, err := m.h.Erase(b, d.key)
			if err != nil {
				return errors.Join(err, m.h.Lock(&Pool{Devices: []Device{x}}))
			}
			fresh = x
			return nil
		}},
		step{"Make an XFS filesystem on it", func() error {
			if err := m.h.Make(&Pool{Name: q.Name, FS: "xfs", Vault: q.Vault, Devices: []Device{fresh}}); err != nil {
				return errors.Join(err, m.h.Lock(&Pool{Devices: []Device{fresh}}))
			}
			return nil
		}},
		step{"Copy every file of " + q.Name + " to it. The pool can be used meanwhile", func() error {
			c.Began = m.Now().UTC().Truncate(time.Second)
			if err := m.setChange(q.Name, c); err != nil {
				return errors.Join(err, m.h.Lock(&Pool{Devices: []Device{fresh}}))
			}
			if err := m.h.Begin(&q, c); err != nil {
				return errors.Join(err, m.dropMove(&q, c, ""))
			}
			return nil
		}})
	return d, nil
}

// planSwitch ends a move whose files are copied.
func (m *Manager) planSwitch(p *Pool, c *Change, a Args) (*draft, error) {
	no := func(f string, x ...any) (*draft, error) {
		return nil, &Refused{CmdMove, p.Name + ": " + fmt.Sprintf(f, x...)}
	}
	if m.h.Where(p) == "" {
		return no("open it first")
	}
	d := &draft{}
	if err := m.sameKey(CmdMove, p, a, d); err != nil {
		return nil, err
	}
	d.risks = append(d.risks,
		"Containers and shares that use it stop for a few minutes, and start again by themselves. Shut down virtual machines with disks there first",
		"If something goes wrong before the end, the pool opens again from the old drive",
		"The old drive isn't changed. Remove it or erase it once everything works")
	q, cc := *p, *c
	d.steps = append(d.steps,
		step{"Stop what uses /mnt/" + q.Name + ", and close it", func() error { return m.closeFor(&q) }},
		step{"Copy what changed since, from the old drive, which is only read", func() error {
			if err := m.lastPass(&q, &cc, d.key); err != nil {
				return errors.Join(err, m.backOn(&q, d.key))
			}
			return nil
		}},
		step{fmt.Sprintf("Open %s from %s at /mnt/%s", q.Name, cc.New[0], q.Name), func() error { return m.switchTo(&q, &cc, d.key) }})
	return d, nil
}

func (m *Manager) planMoveStop(a Args) (*draft, error) {
	p, err := m.named(CmdMoveStop, a)
	if err != nil {
		return nil, err
	}
	c := m.changing(p.Name)
	if !c.moves() {
		return nil, &Refused{CmdMoveStop, p.Name + " isn't being moved"}
	}
	q, cc := *p, *c
	return &draft{risks: []string{"The pool stays on " + cc.Old + ". What was copied to " + cc.New[0] + " is of no use then"},
		steps: []step{{"Stop the move of " + q.Name + " to " + cc.New[0], func() error {
			m.working(q.Name)
			return m.dropMove(&q, &cc, "")
		}}}}, nil
}

// moveOn looks after the copying. m.change is held.
func (m *Manager) moveOn(p *Pool, c Change) (string, error) {
	if c.Stage == moveReady {
		m.mu.Lock()
		m.progress[p.Name] = Progress{State: Done, Percent: 100}
		m.mu.Unlock()
		return "", nil
	}
	g, err := m.h.Progress(p, &c)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	m.progress[p.Name] = g
	m.mu.Unlock()
	switch g.State {
	case Running:
		return "", nil
	case Waiting: // after a restart: what is there already isn't copied again
		x, err := m.newDevice(&c)
		switch {
		case err != nil:
			return "", err
		case x == nil:
			return c.String() + " was given up", m.dropMove(p, &c, "the new drive isn't there any more")
		case x.Vault && x.Info.Type == "luks":
			return c.String() + " was given up", m.dropMove(p, &c, "the server was restarted, and the new drive is locked. Begin again")
		}
		if c.Tries++; c.Tries > maxTries {
			return c.String() + " was given up", m.dropMove(p, &c, "it was started again several times, and never reached its end")
		}
		if err := m.setChange(p.Name, &c); err != nil {
			return "", err
		}
		return "", m.h.Begin(p, &c)
	case Failed, Never:
		why := g.Why
		if why == "" {
			why = "it ended early"
		}
		return c.String() + " failed: " + why, m.dropMove(p, &c, why)
	}
	c.Stage, c.Tries = moveReady, 0
	if err := m.setChange(p.Name, &c); err != nil {
		return "", err
	}
	return "every file is copied to " + c.New[0] + ". Switch it over under Tools, Move to a new drive, when it suits you", nil
}

// dropMove ends a move without the switch. The pool stays on its old drive.
func (m *Manager) dropMove(p *Pool, c *Change, why string) error {
	if err := m.h.Unmove(p, c); err != nil {
		return err
	}
	return m.abandon(p, c, why)
}

// closeFor closes a pool as soon as nothing uses it any more. Meanwhile it's "being closed",
// so containers and shares let go of it.
func (m *Manager) closeFor(p *Pool) error {
	m.working(p.Name)
	end := m.Now().Add(moveWait)
	for {
		err := m.h.Shut(p)
		if err == nil {
			m.hold(p.Name, nil)
			return nil
		}
		if !m.Now().Before(end) {
			return fmt.Errorf("%w. Stop it, and switch over again", err)
		}
		time.Sleep(movePause)
	}
}

// lastPass copies what changed since the copying, from the closed pool read-only.
func (m *Manager) lastPass(p *Pool, c *Change, key luks.Secret) error {
	x, err := m.newDevice(c)
	if err != nil {
		return err
	}
	if x == nil {
		return fmt.Errorf("%s isn't there any more", c.New[0])
	}
	if x.Vault && x.Info.Type == "luks" {
		if err := m.h.Unlock(&Pool{Devices: []Device{*x}}, key, false); err != nil {
			return err
		}
	}
	if p.Vault {
		if err := m.h.Unlock(p, key, true); err != nil {
			return err
		}
	}
	v, err := m.h.Peek(p, false)
	if err != nil {
		return errors.Join(err, m.h.Lock(p))
	}
	err = m.h.Finish(p, c, v.Root)
	return errors.Join(err, m.h.Close(p), m.h.Lock(p))
}

// backOn opens a pool again on its old drive, after a switch that didn't work.
func (m *Manager) backOn(p *Pool, key luks.Secret) error {
	if m.h.Where(p) != "" {
		return nil
	}
	return m.reopen(p.Name, key)
}

// switchTo makes the settings name the new drive, and opens the pool from it. If that can't
// be opened, the settings name the old one again, and that is opened.
func (m *Manager) switchTo(p *Pool, c *Change, key luks.Secret) error {
	x, err := m.newDevice(c)
	if err != nil || x == nil || x.Info.UUID == "" || x.Info.Type != "xfs" {
		return errors.Join(fmt.Errorf("the filesystem on %s can't be read", c.New[0]), err, m.backOn(p, key))
	}
	var before Saved
	err = m.store(func(ss []Saved) []Saved {
		for i := range ss {
			if ss[i].Name == p.Name {
				before = ss[i]
				ss[i].Drives, ss[i].UUID, ss[i].Change, ss[i].Trimmed = []SavedDrive{{ID: c.New[0]}}, x.Info.UUID, nil, time.Time{}
			}
		}
		return ss
	})
	if err != nil {
		return errors.Join(err, m.backOn(p, key))
	}
	err = m.look()
	q := m.get(p.Name)
	if err == nil && (q == nil || len(q.Problems) > 0) {
		err = fmt.Errorf("the new drive isn't seen as the pool: %v", q.problems())
	}
	if err == nil {
		err = m.open(q, false, true)
	}
	if err == nil {
		m.say(p.Name, "")
		m.mu.Lock()
		delete(m.progress, p.Name)
		m.mu.Unlock()
		return nil
	}
	back := m.store(func(ss []Saved) []Saved {
		for i := range ss {
			if ss[i].Name == p.Name {
				ss[i] = before
			}
		}
		return ss
	})
	if back == nil {
		back = m.look()
	}
	if back == nil {
		back = m.backOn(p, key)
	}
	return errors.Join(err, back)
}

// newDevice is what is on the drive that a move goes to, or nil if it isn't connected.
func (m *Manager) newDevice(c *Change) (*Device, error) {
	ds, end, err := m.h.Drives()
	if err != nil {
		return nil, err
	}
	defer end()
	for _, d := range ds {
		if len(d.On) > 0 && len(match.Find(c.New[0], []*disk.Disk{d.Disk})) > 0 {
			x := d.On[0]
			x.ID = c.New[0]
			return &x, nil
		}
	}
	return nil, nil
}

// moved leaves out the drive that a pool is being copied to. It isn't a pool of its own.
func moved(ss []Saved, ps []Pool) []Pool {
	return slices.DeleteFunc(ps, func(p Pool) bool {
		return !p.Listed && slices.ContainsFunc(ss, func(s Saved) bool {
			return s.Change.moves() && slices.ContainsFunc(p.Devices, func(d Device) bool { return slices.Contains(s.Change.New, d.ID) })
		})
	})
}
