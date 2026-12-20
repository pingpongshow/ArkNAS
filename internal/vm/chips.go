package vm

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
)

// What a machine's firmware noted, and the memory of its security chip, are on a pool. Without
// the latter nobody can open a disk that Windows has encrypted. So a backup of the settings
// has them too. After it was restored they wait in the settings, until their machine starts.

// Chips is the folder where they wait, below that of the descriptions.
const Chips = "chips"

const most = 4 << 20 // of one of them. The usual ones have half a megabyte at most

// chip are a machine's two files: where they are, and what they're called in a backup.
func (m *Manager) chip(id string) map[string][2]string {
	t, _ := m.Text(id)
	n, err := parse(t)
	s := m.Settings()
	if err != nil || s.Pool == "" {
		return nil
	}
	x, err := read(n)
	if err != nil {
		return nil
	}
	out := map[string][2]string{}
	if v := n.find("os/nvram").val(); v != "" && within(v, HomeOf(s.Pool)) && clean(v) {
		out[id+".vars.gz"] = [2]string{filepath.Dir(v), filepath.Base(v)}
	}
	if x.TPM {
		out[id+".tpm.gz"] = [2]string{filepath.Join(HomeOf(s.Pool), "tpm", id, "tpm2"), "tpm2-00.permall"}
	}
	return out
}

// Backup are these files of all machines, compressed. What can't be read now, because its pool
// is closed, is returned as names of machines.
func (m *Manager) Backup() (files map[string][]byte, without []string) {
	files = map[string][]byte{}
	m.mu.Lock()
	all := m.sorted()
	m.mu.Unlock()
	for _, x := range all {
		for name, at := range m.chip(x.ID) {
			b, err := m.Host.Noted(filepath.Join(at[0], at[1]))
			if open, _ := m.Host.Ready(HomeOf(m.Settings().Pool)); os.IsNotExist(err) && open {
				continue // it never ran
			}
			if err != nil || len(b) > most {
				if len(without) == 0 || without[len(without)-1] != x.Name {
					without = append(without, x.Name)
				}
				continue
			}
			var z bytes.Buffer
			w := gzip.NewWriter(&z)
			w.Write(b)
			w.Close()
			files[name] = z.Bytes()
		}
	}
	return files, without
}

// recall puts back what came with a backup, if the pool doesn't have it. What is there is
// newer, and is never replaced.
func (m *Manager) recall(id string) error {
	did := false
	for name, at := range m.chip(id) {
		f := filepath.Join(m.Dir, Chips, name)
		b, err := os.ReadFile(f)
		if os.IsNotExist(err) {
			continue
		} else if err != nil {
			return err
		}
		if _, err := m.Host.Noted(filepath.Join(at[0], at[1])); os.IsNotExist(err) {
			r, err := gzip.NewReader(bytes.NewReader(b))
			if err != nil {
				return err
			}
			if b, err = io.ReadAll(io.LimitReader(r, most)); err != nil {
				return err
			}
			if err := m.Host.Note(at[0], at[1], func([]byte) ([]byte, error) { return b, nil }, ""); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if err := os.Remove(f); err != nil {
			return err
		}
		did = true
	}
	if !did {
		return nil
	}
	os.Remove(filepath.Join(m.Dir, Chips)) // if it's empty now
	return m.Persist()
}

// Names are all machines' names.
func (m *Manager) Names() (out []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.sorted() {
		out = append(out, x.Name)
	}
	return out
}
