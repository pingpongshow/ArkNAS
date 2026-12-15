package zfs

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
)

// These belong to datasets and travel with their pool. Other systems ignore them.
const (
	hide   = "arknas:hidden"
	remind = "arknas:remind"
	copied = "arknas:backup" // the job whose copy it is. All in it have it too
)

// Choices hold for all datasets.
type Choices struct {
	Begin string `toml:"names_begin" json:"names_begin"` // of snapshots made by hand without a name
	Days  int    `toml:"remind_days" json:"remind_days"` // without a snapshot, until a dataset gets a sign; 0 is never
}

var usual = Choices{Days: 30}

func days(n int) error {
	if n < 0 || n > 3650 {
		return errors.New("it can be from 1 to 3650 days, or never")
	}
	return nil
}

func (c Choices) Valid() error {
	if c.Begin != "" && (len(c.Begin) > 40 || part(c.Begin+"x") != nil) {
		return errors.New("the beginning can have up to 40 letters from a to z, digits, spaces and the characters _ . : -")
	}
	if strings.HasPrefix(c.Begin, auto) {
		return errors.New("names with \"" + auto + "\" are for the schedule, which removes them later")
	}
	return days(c.Days)
}

// alone is how many days a dataset has been without a snapshot, or 0 if that's fine.
func (c Choices) alone(d Dataset, last, here, now time.Time) int {
	most := c.Days
	if d.Remind != nil {
		most = *d.Remind
	}
	// One that only holds others has nothing to lose.
	if most == 0 || d.System || d.Hidden || d.Own < 1<<20 {
		return 0
	}
	if last.Before(here) {
		last = here
	}
	if n := int(now.Sub(last) / (24 * time.Hour)); n > most {
		return n
	}
	return 0
}

// Choices are the present ones.
func (m *Manager) Choices() Choices {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.like
}

// Choose takes other ones.
func (m *Manager) Choose(c Choices) error {
	if err := c.Valid(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	was := m.like
	m.like = c
	if err := m.save(); err != nil {
		m.like = was
		return err
	}
	return nil
}

// Hide leaves a dataset and all in it out of the list, or shows it again.
func (m *Manager) Hide(ctx context.Context, name string, hidden bool) error {
	return m.property(ctx, name, func(d Dataset) bool { return d.Hidden == hidden }, hide, map[bool]string{true: "on", false: "off"}[hidden], !hidden)
}

// Remind says after how many days without a snapshot a dataset gets a sign, if that differs
// from the others. -1 is as for all.
func (m *Manager) Remind(ctx context.Context, name string, n int) error {
	if n != -1 {
		if err := days(n); err != nil {
			return err
		}
	}
	return m.property(ctx, name, func(d Dataset) bool { return n < 0 || d.Remind != nil && *d.Remind == n }, remind, strconv.Itoa(n), n < 0)
}

// property sets one, or takes it away if that's enough.
func (m *Manager) property(ctx context.Context, name string, fine func(Dataset) bool, key, value string, away bool) error {
	m.work.Lock()
	defer m.work.Unlock()
	if _, err := m.find(ctx, name); err != nil {
		return err
	}
	if away {
		if _, err := m.Run(ctx, "zfs", "inherit", key, name); err != nil {
			return err
		}
		if d, err := m.find(ctx, name); err != nil || fine(d) {
			return err
		}
	}
	_, err := m.Run(ctx, "zfs", "set", key+"="+value, name)
	return err
}
