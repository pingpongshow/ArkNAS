package pool

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"arrayinspect/internal/luks"
)

const (
	CmdKey    Command = "pool key"
	CmdHeader Command = "pool header restore"
)

// vaults are the encrypted drives of a pool.
func (p *Pool) vaults() (out []Device) {
	for _, d := range p.Devices {
		if d.Vault {
			out = append(out, d)
		}
	}
	return out
}

// planKey gives every drive of a pool a new key. The old one goes only when each drive
// has been opened with the new one, so a power cut never leaves a drive that neither opens.
func (m *Manager) planKey(a Args) (*draft, error) {
	p, err := m.named(CmdKey, a)
	if err != nil {
		return nil, err
	}
	no := func(f string, x ...any) (*draft, error) {
		return nil, &Refused{CmdKey, p.Name + ": " + fmt.Sprintf(f, x...)}
	}
	ds := p.vaults()
	switch {
	case len(ds) == 0:
		return no("it isn't encrypted")
	case len(a.Key) == 0 || len(a.NewKey) == 0:
		return no("give both the present key and the new one. The present key is needed, and a new key")
	case bytes.Equal(a.Key, a.NewKey):
		return no("the new key is the same as the old one")
	case len(a.NewKey) < 8:
		return no("the new key is too short. Use at least 8 characters")
	case len(p.Missing) > 0:
		return no("%s is missing, and would keep the old key", strings.Join(p.Missing, " and "))
	case len(p.Problems) > 0:
		return no("%s", p.Problems[0])
	case m.changing(p.Name) != nil:
		return no("wait for the end of the work on it")
	}
	var todo, old []Device
	for _, d := range ds {
		e1, e2 := m.h.Opens(d, a.NewKey), m.h.Opens(d, a.Key)
		for _, e := range []error{e1, e2} {
			if e != nil && !errors.Is(e, luks.ErrKey) {
				return nil, e
			}
		}
		if e1 != nil && e2 != nil {
			return no("neither key opens %s", d.ID)
		}
		if e1 != nil {
			todo = append(todo, d)
		}
		if e2 == nil {
			old = append(old, d)
		}
	}
	if len(old) == 0 {
		return no("every drive opens with the new key already")
	}
	from, to := slices.Clone(a.Key), slices.Clone(a.NewKey)
	list := func(ds []Device) string {
		var out []string
		for _, d := range ds {
			out = append(out, d.ID)
		}
		return strings.Join(out, " and ")
	}
	try := func() error {
		for _, d := range ds {
			if err := m.h.Opens(d, to); err != nil {
				return fmt.Errorf("%s: %w. The old key still works", d.ID, err)
			}
		}
		return nil
	}
	d := &draft{erases: []string{"The old key. Once this is done it no longer opens this pool"}, risks: []string{
		"If this is cut short, some drives open with both keys. Nothing is lost, and the same command finishes it",
		"Every earlier backup of a header still opens its drive with the old key. Back up the headers again afterwards, and destroy the old backups"}}
	if m.Learn != nil {
		d.steps = append(d.steps, step{"Give the new key to the other ways to unlock, if there are any", func() error { return m.Learn(to) }})
	}
	if len(todo) > 0 {
		d.steps = append(d.steps, step{"Add the new key to " + list(todo), func() error {
			for _, d := range todo {
				if err := m.h.AddKey(d, from, to); err != nil {
					return fmt.Errorf("%s: %w", d.ID, err)
				}
			}
			return nil
		}})
	}
	d.steps = append(d.steps, step{"Try the new key on every drive", try}, step{"Remove the old key from " + list(old), func() error {
		if err := try(); err != nil { // never the last one
			return err
		}
		for _, d := range old {
			if err := m.h.DropKey(d, from); err != nil {
				return fmt.Errorf("%s: %w", d.ID, err)
			}
		}
		return nil
	}})
	return d, nil
}

// Header is a backup of the header of an encrypted drive, named by its ID or number.
func (m *Manager) Header(q string) ([]byte, error) {
	if !m.take() {
		return nil, ErrBusy
	}
	defer m.change.Unlock()
	if err := m.look(); err != nil {
		return nil, err
	}
	for _, p := range m.pools {
		for _, d := range p.vaults() {
			if q != "" && (d.ID == q || strings.HasSuffix(strings.ToLower(d.ID), "_"+strings.ToLower(q))) {
				return m.h.Header(d)
			}
		}
	}
	return nil, &Refused{CmdHeader, "no encrypted drive of a pool has the number " + q}
}

// planHeader brings a header back from a backup, if that demonstrably opens the drive.
func (m *Manager) planHeader(a Args) (*draft, error) {
	p, err := m.named(CmdHeader, a)
	if err != nil {
		return nil, err
	}
	no := func(f string, x ...any) (*draft, error) {
		return nil, &Refused{CmdHeader, p.Name + ": " + fmt.Sprintf(f, x...)}
	}
	id := ""
	for _, s := range m.entry(p.Name).Drives {
		if s.ID == a.Old || a.Old != "" && strings.HasSuffix(strings.ToLower(s.ID), "_"+strings.ToLower(a.Old)) {
			id = s.ID
		}
	}
	switch {
	case m.h.Where(p) != "":
		return no("close it first")
	case id == "":
		return no("say which of its drives")
	case a.From == "" || len(a.From) > 500:
		return no("say which file holds the backup of the header")
	case len(a.Key) == 0:
		return no("the key is needed that the drive had when the backup was made")
	}
	i, err := os.Stat(a.From)
	if err != nil {
		return no("%v", err)
	}
	if !i.Mode().IsRegular() || i.Size() > 64<<20 {
		return no("that file isn't a backup of a header")
	}
	b, err := os.ReadFile(a.From)
	if err != nil {
		return no("%v", err)
	}
	fs, put, err := m.h.PutHeader(id, b, a.Key)
	switch {
	case errors.Is(err, luks.ErrKey):
		return no("that key doesn't open the backup")
	case err != nil:
		return nil, err
	case fs == "":
		return no("with that header, nothing readable appears on %s. It belongs to another drive, or the drive was encrypted anew since", id)
	}
	return &draft{erases: []string{"The present header of " + id}, risks: []string{"The drive then opens with the keys it had when the backup was made, and no others"},
		steps: []step{{fmt.Sprintf("Write the header from the backup to %s. It was tried first, and there is %s inside", id, fs), put}}}, nil
}
