package docker

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/task"
)

// Renew is when containers are updated without anybody asking for it.
type Renew struct {
	On   bool   `toml:"on" json:"on"`     // all that don't say otherwise
	Days int    `toml:"days" json:"days"` // a new version is only taken when it has been known for so long
	At   string `toml:"at" json:"at"`     // such as "04:30"
}

// What an app or a group says about this itself.
var renewals = []string{"", "yes", "no"}

func (r Renew) Valid() error {
	if _, err := time.Parse("15:04", r.At); err != nil {
		return fmt.Errorf("%q isn't a time such as 04:30", r.At)
	}
	if r.Days < 0 || r.Days > 90 {
		return errors.New("a new version can wait for 0 to 90 days")
	}
	return nil
}

// found is when a new version was seen first. It's kept on the stick, because it has to
// outlast a restart.
type found struct {
	Digest string    `json:"digest"`
	Since  time.Time `json:"since"`
	Tries  int       `json:"tries,omitempty"` // how often it was taken, and didn't work
	// Checked is when it was asked the last time, and the answer came. With it, a newer version
	// is still known after a restart.
	Checked time.Time `json:"checked,omitzero"`
}

const most = 3 // then it's left to somebody

func (m *Manager) foundFile() string { return filepath.Join(m.Dir, "found.json") }

func (m *Manager) loadFound() {
	m.found = map[string]found{}
	if b, err := os.ReadFile(m.foundFile()); err == nil {
		json.Unmarshal(b, &m.found)
	}
}

// knownAgain takes what was found before a restart, where nothing newer is known. The caller
// holds mu.
func (m *Manager) knownAgain() {
	for r, f := range m.found {
		if _, ok := m.updates[r]; !ok && f.Digest != "" {
			m.updates[r] = update{Digest: f.Digest, Checked: cmp.Or(f.Checked, f.Since)}
		}
	}
}

// remember keeps when versions were found, without those of images that nobody uses.
func (m *Manager) remember(change func(map[string]found) bool) error {
	m.mu.Lock()
	ok := change(m.found)
	b, err := json.Marshal(m.found)
	m.mu.Unlock()
	if !ok || err != nil {
		return err
	}
	return m.store(m.foundFile(), b)
}

// due1 is one app or group for which there is a newer version.
type due1 struct {
	name   string // "stack:" for a group
	images []string
}

// due lists what may be updated now.
func (m *Manager) due(v View, now time.Time) (out []due1) {
	m.mu.Lock()
	defer m.mu.Unlock()
	may := func(own string) bool { return own == "yes" || own != "no" && m.set.Renew.On }
	old := func(image string) bool {
		f := m.found[image]
		return f.Digest != "" && f.Digest == m.updates[image].Digest && f.Tries < most && now.Sub(f.Since) >= time.Duration(m.set.Renew.Days)*24*time.Hour
	}
	groups := map[string]int{}
	for _, a := range v.Apps {
		if !a.Update || a.State == "waiting" || a.State == "missing" {
			continue
		}
		if x, ok := m.stacks[a.Stack]; ok {
			if !may(x.Renew) {
				continue
			}
			i, ok := groups[a.Stack]
			if !ok {
				i = len(out)
				groups[a.Stack] = i
				out = append(out, due1{name: group + a.Stack})
			}
			out[i].images = append(out[i].images, a.Image)
		} else if a.App && may(m.apps[a.Name].Renew) && old(a.Image) {
			out = append(out, due1{a.Name, []string{a.Image}})
		}
	}
	// All of a group are loaded at once, so each has to be old enough.
	return slices.DeleteFunc(out, func(x due1) bool { return slices.ContainsFunc(x.images, func(i string) bool { return !old(i) }) })
}

// RenewNow reports whether it's time for that. It's asked several times a minute.
func (m *Manager) RenewNow(now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	from := m.renewed
	m.renewed = now
	if m.state != "running" || m.set.Copy != "" || from.IsZero() || now.Before(from) {
		return false // in a trial, nothing may change that Unraid's older versions couldn't read
	}
	at, err := time.Parse("15:04", m.set.Renew.At)
	if err != nil || !m.renews() {
		return false
	}
	t := time.Date(now.Year(), now.Month(), now.Day(), at.Hour(), at.Minute(), 0, 0, now.Location())
	return from.Before(t) && !now.Before(t)
}

// renews says whether any container is updated by itself. m.mu is locked.
func (m *Manager) renews() bool {
	some := m.set.Renew.On
	for _, a := range m.apps {
		some = some || a.Renew == "yes"
	}
	for _, x := range m.stacks {
		some = some || x.Renew == "yes"
	}
	return some
}

// Renewing says whether containers are updated by themselves, and when it's time for that next.
// Without any container there is no need for it.
func (m *Manager) Renewing(now time.Time) (on, needed bool, next time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	at, err := time.Parse("15:04", m.set.Renew.At)
	if on = err == nil && m.renews(); on {
		if next = time.Date(now.Year(), now.Month(), now.Day(), at.Hour(), at.Minute(), 0, 0, now.Location()); !next.After(now) {
			next = next.AddDate(0, 0, 1)
		}
	}
	return on, len(m.apps)+len(m.stacks) > 0, next
}

// RenewAll looks for new versions and takes those that are due. It says what was updated, and
// what didn't work.
func (m *Manager) RenewAll(ctx context.Context, step task.Step) (done, bad []string, err error) {
	if err := m.Check(ctx, step); err != nil {
		return nil, nil, err
	}
	v, err := m.Look(ctx, "")
	if err != nil {
		return nil, nil, err
	}
	l := m.due(v, time.Now())
	for i, x := range l {
		title := strings.TrimPrefix(x.name, group)
		step("Updating "+title, int64(i), int64(len(l)))
		var t task.Task
		if g, ok := strings.CutPrefix(x.name, group); ok {
			t, err = m.DoStack(g, "update", "schedule")
		} else {
			t, err = m.Tasks.Add("docker app", x.name, "schedule", Job{Name: x.name, Update: true})
		}
		if err == nil {
			t, err = m.ended(ctx, t)
		}
		if ctx.Err() != nil {
			return done, bad, ctx.Err()
		}
		if err == nil && t.State == task.Failed {
			err = errors.New(t.Error)
		}
		if err == nil {
			if t.State == task.Done {
				done = append(done, title)
			}
			continue
		}
		bad = append(bad, title+": "+err.Error())
		err = m.remember(func(f map[string]found) bool {
			for _, i := range x.images {
				y := f[i]
				y.Tries++
				f[i] = y
			}
			return true
		})
		if err != nil {
			return done, bad, err
		}
	}
	return done, bad, nil
}

// ended waits for a task.
func (m *Manager) ended(ctx context.Context, t task.Task) (task.Task, error) {
	for {
		x, ok := m.Tasks.Get(t.ID)
		if !ok {
			return t, nil
		}
		if x.State != task.Waiting && x.State != task.Running {
			return x, nil
		}
		select {
		case <-ctx.Done():
			return x, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func tomlOf(a App) (string, error) {
	b, err := toml.Marshal(a)
	return string(b), err
}

func appFrom(s string) (a App, err error) {
	if _, err = toml.Decode(s, &a); err == nil {
		err = a.Valid()
	}
	return a, err
}
