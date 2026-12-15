// Package spare knows which two drives belong together to start from. Both have all settings,
// and each one's settings say which of them ran last. So the newest ones can always be found,
// whichever drive the computer starts from.
package spare

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// File is in the folder of settings.
const File = "start-spare.json"

// Drive is one from which the server can start.
type Drive struct {
	ID   string    `json:"id"`
	Name string    `json:"name"`
	Seen time.Time `json:"seen,omitzero"` // when it last was the same as the other. It's written about once a day
}

// Pair is the boot drive and its spare.
type Pair struct {
	Epoch int    `json:"epoch"` // grows whenever another one of them runs the server
	Lead  string `json:"lead"`  // the one that ran last
	Main  Drive  `json:"main"`
	Spare Drive  `json:"spare"`
}

// Read gives what is in a folder of settings, and false if there is no spare.
func Read(dir string) (p Pair, ok bool) {
	b, err := os.ReadFile(filepath.Join(dir, File))
	return p, err == nil && json.Unmarshal(b, &p) == nil && p.Spare.ID != ""
}

// Write keeps it. Without a spare the file goes away.
func Write(dir string, p Pair) error {
	f := filepath.Join(dir, File)
	if p.Spare.ID == "" {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, ".tmp-spare")
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f)
}

// Of reads it from packed settings.
func Of(packed []byte) (p Pair, ok bool) {
	r := tar.NewReader(bytes.NewReader(packed))
	for {
		h, err := r.Next()
		if err != nil {
			return Pair{}, false
		}
		if strings.TrimPrefix(h.Name, "./") == File {
			b, err := io.ReadAll(io.LimitReader(r, 64<<10))
			return p, err == nil && json.Unmarshal(b, &p) == nil && p.Spare.ID != ""
		}
	}
}

// Other is the drive that belongs to the one with this number.
func (p Pair) Other(id string) Drive {
	if id == p.Spare.ID {
		return p.Main
	}
	return p.Spare
}

// Ran says that the server runs from this drive now. It gives false if that was known. A drive
// that isn't one of the two was made from the boot drive, and takes its place.
func (p *Pair) Ran(id, name string) bool {
	if id == p.Lead && (id == p.Main.ID || id == p.Spare.ID) {
		return false
	}
	if id != p.Main.ID && id != p.Spare.ID {
		p.Main = Drive{ID: id, Name: name}
	}
	p.Epoch++
	p.Lead = id
	return true
}

// Newer says whether the settings with q come after those with p.
func (p Pair) Newer(q Pair) bool { return q.Epoch > p.Epoch }

// State is what is known about the spare now.
type State struct {
	Name  string    `json:"name"`
	State string    `json:"state"` // "same", "absent", "failed", or "newer" if it has settings that this one lacks
	Why   string    `json:"why,omitempty"`
	Seen  time.Time `json:"seen,omitzero"`
	Takes bool      `json:"takes,omitempty"` // the server runs from the spare, and Name is the one that didn't start
}
