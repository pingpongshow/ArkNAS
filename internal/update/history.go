package update

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// FailedFile is in the folder of settings. A version on trial writes there why it gave up,
// because its log is gone when the former one runs again.
const FailedFile = "update-failed.json"

// Failure is why a version gave up.
type Failure struct {
	Build int64     `json:"build"`
	Why   string    `json:"why"`
	At    time.Time `json:"at"`
}

// Past is something that happened with the versions on this server.
type Past struct {
	At      time.Time `json:"at"`
	What    string    `json:"what"` // "first", "update", "back" or "failed"
	Version string    `json:"version"`
	Build   int64     `json:"build"`
	From    string    `json:"from,omitempty"` // the version before
	Why     string    `json:"why,omitempty"`  // of a failure
}

// book is what is kept in the file.
type book struct {
	Past    []Past    `json:"past"`
	Restart time.Time `json:"restart,omitzero"`
}

func (m *Manager) read() (b book) {
	if t, err := os.ReadFile(m.Book); err == nil {
		json.Unmarshal(t, &b)
	}
	return b
}

func (m *Manager) write(b book) error {
	if len(b.Past) > 50 {
		b.Past = b.Past[len(b.Past)-50:]
	}
	t, _ := json.MarshalIndent(b, "", " ")
	tmp := filepath.Join(filepath.Dir(m.Book), ".tmp-updates")
	if err := os.WriteFile(tmp, append(t, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, m.Book); err != nil {
		return err
	}
	if m.Persist != nil {
		return m.Persist()
	}
	return nil
}

func (m *Manager) failure(build int64) string {
	var f Failure
	if b, err := os.ReadFile(filepath.Join(filepath.Dir(m.Book), FailedFile)); err == nil && json.Unmarshal(b, &f) == nil && f.Build == build {
		return f.Why
	}
	return ""
}

// Note writes down which version runs. It's called now and then, and does something once after
// each start, as soon as it's known whether the version works.
func (m *Manager) Note(ctx context.Context) {
	m.mu.Lock()
	if m.noted || m.Book == "" || m.busy != "" || m.now().Sub(m.asked) < 30*time.Second {
		m.mu.Unlock()
		return
	}
	m.asked = m.now()
	m.mu.Unlock()
	c, err := m.copies(ctx)
	if err != nil || c.Trial && !c.Confirmed {
		return
	}
	if m.Works != nil {
		defer m.Works(c.Running.Build)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.noted = true
	b, at := m.read(), m.now().UTC().Truncate(time.Second)
	was := len(b.Past)
	runs := slices.DeleteFunc(slices.Clone(b.Past), func(p Past) bool { return p.What == "failed" })
	switch {
	case len(runs) == 0:
		b.Past = append(b.Past, Past{At: at, What: "first", Version: c.Running.Version, Build: c.Running.Build})
	case runs[len(runs)-1].Build != c.Running.Build:
		l, what := runs[len(runs)-1], "update"
		if l.Build > c.Running.Build {
			what = "back"
		}
		b.Past = append(b.Past, Past{At: at, What: what, Version: c.Running.Version, Build: c.Running.Build, From: l.Version})
	}
	if c.Failed && c.Other != nil && !slices.ContainsFunc(b.Past, func(p Past) bool { return p.What == "failed" && p.Build == c.Other.Build }) {
		b.Past = append(b.Past, Past{At: at, What: "failed", Version: c.Other.Version, Build: c.Other.Build, Why: m.failure(c.Other.Build)})
	}
	if len(b.Past) != was {
		if err := m.write(b); err != nil {
			log.Printf("the history of versions can't be written: %v", err)
		}
	}
}

// more adds what is known from the file to a view. m.mu isn't held.
func (m *Manager) more(v *View) {
	v.Past = []Past{}
	if m.Book == "" {
		return
	}
	b := m.read()
	for _, p := range slices.Backward(b.Past) {
		if v.Since.IsZero() && p.What != "failed" && p.Build == v.Running.Build {
			v.Since = p.At
		}
		if len(v.Past) < 10 {
			v.Past = append(v.Past, p)
		}
	}
	if v.Next {
		v.Restart = b.Restart
	}
	if v.Failed && v.Other != nil {
		v.Reason = m.failure(v.Other.Build)
	}
}

// Plan restarts the server at a time, so that the other version starts. The zero time is never.
func (m *Manager) Plan(ctx context.Context, at time.Time) error {
	if !at.IsZero() {
		if at.Before(m.now()) || at.After(m.now().Add(8*24*time.Hour)) {
			return errors.New("choose a time within the next week")
		}
		c, err := m.copies(ctx)
		if err != nil {
			return err
		}
		if !c.Next {
			return errors.New("no other version waits for a restart")
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	b := m.read()
	b.Restart = at.UTC()
	return m.write(b)
}

// Ripe says whether the planned time has come: "now", "late" when nothing happened for two
// hours, and "" otherwise.
func (m *Manager) Ripe(now time.Time) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Book == "" || m.busy != "" {
		return ""
	}
	at := m.read().Restart
	switch {
	case at.IsZero() || now.Before(at):
		return ""
	case now.Sub(at) > 2*time.Hour:
		return "late"
	}
	return "now"
}

// keep puts the present settings beside the version that isn't running. Who goes back to this
// one later can have them again as they were.
func (m *Manager) keep(ctx context.Context) {
	if m.Settings == nil {
		return
	}
	b, err := m.Settings()
	if err == nil {
		_, err = m.Run(ctx, bytes.NewReader(b), "update", "keep")
	}
	if err != nil {
		log.Printf("the settings weren't kept beside the update: %v", err)
	}
}

// Kept are the settings as they were before the present version was started the first time.
func (m *Manager) Kept(ctx context.Context) ([]byte, error) {
	b, err := m.Run(ctx, nil, "update", "kept")
	if err == nil && len(b) == 0 {
		err = errors.New("no settings from before the update are there")
	}
	return b, err
}
