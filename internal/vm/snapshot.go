package vm

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// A snapshot of a machine is a copy of its virtual disks, its description, and the memory of
// its firmware and security chip. On XFS, btrfs and ZFS such a copy takes no time, and at
// first no room: both files share their data until one of them is changed. It works with
// every kind of virtual disk, and going back gives exactly the former one.

// Snapshot is one of them.
type Snapshot struct {
	Name    string    `json:"name"`
	Comment string    `json:"comment,omitempty"`
	Made    time.Time `json:"made"`
	Ran     bool      `json:"ran"`                   // the machine was running, so it's as after a power cut
	Calm    bool      `json:"calm"`                  // but its system had written everything before
	Bytes   int64     `json:"bytes"`                 // what is in the disks
	Alone   int64     `json:"alone_bytes,omitempty"` // only here, so it would be free without it
	Copied  bool      `json:"copied,omitempty"`      // it shares nothing, and needs all its room
	Disks   []Kept    `json:"disks"`
	Text    string    `json:"text,omitempty"` // the description. It isn't shown in lists
}

// Kept is a copy of a disk.
type Kept struct {
	File string `json:"file"` // as in the description
	Real string `json:"real"` // where it was, without the view of all shares
	Copy string `json:"copy"`
	Size int64  `json:"size_bytes"`
}

// Snapshots is what the page shows.
type Snapshots struct {
	List  []Snapshot `json:"snapshots"`
	Busy  string     `json:"busy,omitempty"`  // what is being done
	Wrong string     `json:"error,omitempty"` // why the last one didn't work
}

// Files does with disks what needs the running system. All paths are below /mnt, and no link
// on the way is followed, because others can write in shares.
type Files interface {
	// Real is where a file is, if it was given in the view of all shares, and its size.
	Real(file string) (real string, size int64, err error)
	// Clone makes a copy that shares its data, or a whole one if that's allowed. It takes the
	// place of what was there only when it's complete.
	Clone(ctx context.Context, from, to string, whole bool) (copied bool, err error)
	// Alone is how much isn't shared with another file. It's -1 if nobody knows.
	Alone(file string) int64
	Drop(dir string) error
	// Move lets a file take the place of another one in the same folder. Without a name it's removed.
	Move(file, name string) error
}

// ErrWhole says that a disk can't be copied without using all its room again.
var ErrWhole = errors.New("this filesystem can't make copies that share their data")

var snapName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _.+-]{0,59}$`)

func (m *Manager) snapHome(id string) string {
	return filepath.Join(cmp.Or(m.Keep, HomeOf(m.Settings().Pool)), "snapshots", id)
}

// topOf is the folder where a disk or pool is mounted.
func topOf(p string) string {
	f := strings.Split(p, "/") // "", "mnt", "disk1", …
	n := 3
	if len(f) > 3 && f[2] == "disks" {
		n = 4
	}
	return strings.Join(f[:min(n, len(f))], "/")
}

type busy struct {
	what string
	stop context.CancelFunc
}

// Snapshots lists those of a machine, the newest first.
func (m *Manager) Snapshots(id string) (Snapshots, error) {
	out := Snapshots{List: []Snapshot{}}
	if _, ok := m.Text(id); !ok {
		return out, errors.New("there is no such machine")
	}
	m.mu.Lock()
	if b := m.snap[id]; b != nil {
		out.Busy = b.what
	}
	out.Wrong = m.snapErr[id]
	m.mu.Unlock()
	for _, s := range m.snapshots(id) {
		s.Text = ""
		s.Alone = 0
		for _, d := range s.Disks {
			if n := m.Files.Alone(d.Copy); n >= 0 {
				s.Alone += n
			} else {
				s.Alone = -1
				break
			}
		}
		out.List = append(out.List, s)
	}
	return out, nil
}

func (m *Manager) snapshots(id string) (out []Snapshot) {
	fs, _ := filepath.Glob(filepath.Join(m.snapHome(id), "*", "snapshot.json"))
	for _, f := range fs {
		var s Snapshot
		if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &s) == nil && s.Name == filepath.Base(filepath.Dir(f)) {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b Snapshot) int { return b.Made.Compare(a.Made) })
	return out
}

// start does something with snapshots in the background. Those who ask wait a little, because
// most of it is done at once.
func (m *Manager) startSnap(id, what string, do func(ctx context.Context) error) error {
	ctx, stop := context.WithCancel(context.Background())
	m.mu.Lock()
	if m.snap == nil {
		m.snap, m.snapErr = map[string]*busy{}, map[string]string{}
	}
	if m.snap[id] != nil {
		m.mu.Unlock()
		stop()
		return errors.New("something else is being done with this machine or its snapshots. Wait until that has ended")
	}
	m.snap[id] = &busy{what, stop}
	delete(m.snapErr, id)
	m.mu.Unlock()
	done := make(chan error, 1)
	go func() {
		defer stop()
		m.act.Lock()
		err := ctx.Err()
		if err == nil {
			err = do(ctx)
		}
		m.act.Unlock()
		if ctx.Err() != nil {
			err = errors.New("it was stopped, because the storage was closed")
		}
		m.mu.Lock()
		delete(m.snap, id)
		if err != nil {
			m.snapErr[id] = err.Error()
		}
		m.mu.Unlock()
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			m.mu.Lock()
			delete(m.snapErr, id) // it's said now
			m.mu.Unlock()
		}
		return err
	case <-time.After(m.patience()):
		return nil
	}
}

func (m *Manager) patience() time.Duration { return cmp.Or(m.Patience, 15*time.Second) }

// stopSnaps ends copying, so that storage can be closed.
func (m *Manager) stopSnaps() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, b := range m.snap {
		b.stop()
	}
}

func (m *Manager) stateOf(id string) (string, error) {
	ds, err := m.Engine.List()
	if err != nil {
		return "", err
	}
	for _, d := range ds {
		if d.ID == id {
			return d.State, nil
		}
	}
	return "stopped", nil
}

// TakeSnapshot makes one. Without whole it's refused if a disk has to be copied completely.
func (m *Manager) TakeSnapshot(id, name, comment string, whole bool) error {
	if !snapName.MatchString(name) || len(comment) > 500 {
		return errors.New("the name can have up to 60 letters, digits, spaces and . _ - +")
	}
	t, ok := m.Text(id)
	if !ok {
		return errors.New("there is no such machine")
	}
	if err := m.up(); err != nil {
		return err
	}
	if why := m.places(t); why != "" {
		return errors.New(why)
	}
	if m.Saved(id) { // its disks alone would be as after a power cut
		return errSaved
	}
	return m.startSnap(id, "making “"+name+"”", func(ctx context.Context) error { return m.takeSnap(ctx, id, name, comment, whole) })
}

func (m *Manager) takeSnap(ctx context.Context, id, name, comment string, whole bool) (err error) {
	home := filepath.Join(m.snapHome(id), name)
	if _, err := os.Stat(home); err == nil {
		return fmt.Errorf("there is a snapshot %s already", name)
	}
	t, _ := m.Text(id)
	x, err := Read(t)
	if err != nil {
		return err
	}
	s := Snapshot{Name: name, Comment: comment, Made: time.Now().UTC().Truncate(time.Second), Text: t, Disks: []Kept{}}
	for i, d := range x.Disks {
		if d.Kind != "disk" || d.File == "" {
			continue
		}
		if !strings.HasPrefix(d.File, "/mnt/") {
			return fmt.Errorf("the machine uses the drive %s itself. Only virtual disks can have snapshots", d.File)
		}
		real, size, err := m.Files.Real(d.File)
		if err != nil {
			return err
		}
		to := filepath.Join(topOf(real), ".arknas-vms/snapshots", id, name, fmt.Sprintf("disk%d.img", i+1))
		s.Disks = append(s.Disks, Kept{d.File, real, to, size})
		s.Bytes += size
	}
	if len(s.Disks) == 0 {
		return errors.New("the machine has no virtual disk")
	}
	state, err := m.stateOf(id)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			m.dropSnap(home, s)
		}
	}()
	if s.Ran = state != "stopped"; s.Ran {
		// Its disks have to be from the same moment.
		if q, ok := m.Engine.(interface {
			Quiet(id string, yes bool) error
		}); ok && state == "running" && q.Quiet(id, true) == nil {
			s.Calm = true
			defer q.Quiet(id, false)
		}
		if state == "running" {
			if err := m.Engine.Do(id, "pause"); err != nil {
				return err
			}
			defer func() { err = errors.Join(err, m.Engine.Do(id, "resume")) }()
		}
	}
	for _, d := range s.Disks {
		copied, e := m.Files.Clone(ctx, d.Real, d.Copy, whole && !s.Ran)
		if errors.Is(e, ErrWhole) && s.Ran {
			return fmt.Errorf("%w. Switch the machine off, and make a complete copy", ErrWhole)
		} else if e != nil {
			return e
		}
		s.Copied = s.Copied || copied
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	for from, to := range m.chipsOf(id, t, home) {
		if b, err := m.Host.Noted(from); err == nil {
			if err := os.WriteFile(to, b, 0o600); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	f := filepath.Join(home, "snapshot.json")
	if err := os.WriteFile(f+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(f+".new", f)
}

// chipsOf are the files with the memory of a machine's firmware and security chip, and where
// a snapshot keeps them.
func (m *Manager) chipsOf(id, text, home string) map[string]string {
	out := map[string]string{filepath.Join(HomeOf(m.Settings().Pool), "tpm", id, "tpm2", "tpm2-00.permall"): filepath.Join(home, "tpm")}
	if n, err := parse(text); err == nil {
		if v := n.find("os/nvram").val(); v != "" && within(v, HomeOf(m.Settings().Pool)) && clean(v) {
			out[v] = filepath.Join(home, "nvram")
		}
	}
	return out
}

func (m *Manager) findSnap(id, name string) (Snapshot, error) {
	for _, s := range m.snapshots(id) {
		if s.Name == name {
			return s, nil
		}
	}
	return Snapshot{}, fmt.Errorf("there is no snapshot %q", name)
}

func (m *Manager) dropSnap(home string, s Snapshot) error {
	var bad error
	for _, d := range s.Disks {
		dir := filepath.Dir(d.Copy)
		if !strings.HasSuffix(filepath.Dir(filepath.Dir(dir)), "/.arknas-vms/snapshots") || !clean(dir) {
			continue // somebody changed the list
		}
		bad = errors.Join(bad, m.Files.Drop(dir))
	}
	return errors.Join(bad, os.RemoveAll(home))
}

// DropSnapshot removes one. The machine stays as it is.
func (m *Manager) DropSnapshot(id, name string) error {
	s, err := m.findSnap(id, name)
	if err != nil {
		return err
	}
	return m.startSnap(id, "removing “"+name+"”", func(context.Context) error {
		// If a disk isn't there now, its copy would stay for ever.
		for _, d := range s.Disks {
			if ok, why := m.ready(topOf(d.Copy)); !ok {
				return fmt.Errorf("%s can't be used: %s", topOf(d.Copy), why)
			}
		}
		return m.dropSnap(filepath.Join(m.snapHome(id), name), s)
	})
}

// BackTo makes a machine as it was: its disks, its description and its chips.
func (m *Manager) BackTo(id, name string) error {
	s, err := m.findSnap(id, name)
	if err != nil {
		return err
	}
	if err := m.up(); err != nil {
		return err
	}
	return m.startSnap(id, "going back to “"+name+"”", func(ctx context.Context) error {
		if state, err := m.stateOf(id); err != nil {
			return err
		} else if state != "stopped" {
			return errors.New("the machine has to be off")
		}
		if m.Saved(id) { // what it has in its memory belongs to the present disks
			return errSaved
		}
		x, err := Read(s.Text)
		if err != nil {
			return err
		}
		if m.Free != nil {
			if err := m.Free(x); err != nil {
				return err
			}
		}
		for _, d := range s.Disks {
			if ok, why := m.ready(topOf(d.Copy)); !ok {
				return fmt.Errorf("%s can't be used: %s", topOf(d.Copy), why)
			}
			if _, _, err := m.Files.Real(d.Copy); err != nil {
				return err
			}
		}
		// All of it is made beside the present disks first. Only then each one takes its place.
		type pair struct{ from, to string }
		var all []pair
		undo := func() {
			for _, p := range all {
				m.Files.Move(p.from, "")
			}
		}
		for _, d := range s.Disks {
			to := d.Real
			if now, _, err := m.Files.Real(d.File); err == nil {
				to = now // the mover may have brought it elsewhere
			}
			part := filepath.Join(filepath.Dir(to), ".arknas-back-"+filepath.Base(to))
			all = append(all, pair{part, to})
			if _, err := m.Files.Clone(ctx, d.Copy, part, true); err != nil {
				undo()
				return err
			}
		}
		n, err := parse(s.Text)
		if err != nil {
			undo()
			return err
		}
		if _, err := m.takeNow(n); err != nil {
			undo()
			return err
		}
		for _, p := range all {
			if err := m.Files.Move(p.from, filepath.Base(p.to)); err != nil {
				return err
			}
		}
		home := filepath.Join(m.snapHome(id), name)
		for to, from := range m.chipsOf(id, s.Text, home) {
			b, err := os.ReadFile(from)
			if os.IsNotExist(err) {
				continue
			} else if err != nil {
				return err
			}
			if err := m.Host.Note(filepath.Dir(to), filepath.Base(to), func([]byte) ([]byte, error) { return b, nil }, ""); err != nil {
				return err
			}
		}
		return nil
	})
}
