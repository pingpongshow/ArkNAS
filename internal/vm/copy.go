package vm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// beside is where the copy of a disk is put: in a folder of the new machine, next to that of
// the old one.
func beside(file, name string) string {
	up := filepath.Dir(filepath.Dir(file))
	if strings.Count(up, "/") < 3 { // the disk is directly in a share or on a pool
		up = filepath.Dir(file)
	}
	return filepath.Join(up, name, filepath.Base(file))
}

// Copy makes a second machine from one that is off. It gets a number and network addresses of
// its own. Its disks share their data with the first one's, if the filesystem can do that.
// Otherwise it's refused without whole.
func (m *Manager) Copy(id, name string, whole bool) error {
	if !goodName.MatchString(name) || strings.HasSuffix(name, " ") {
		return errors.New("a machine's name has up to 63 letters, digits, spaces and . _ - + ( )")
	}
	t, ok := m.Text(id)
	if !ok {
		return errors.New("there is no such machine")
	}
	if err := m.up(); err != nil {
		return err
	}
	if slices.Contains(m.Names(), name) {
		return fmt.Errorf("there is a machine %s already", name)
	}
	if m.runs(id) {
		return errors.New("the machine has to be off")
	}
	if m.Saved(id) {
		return errSaved
	}
	if why := m.places(t); why != "" {
		return errors.New(why)
	}
	n, err := parse(t)
	if err != nil {
		return err
	}
	x, err := read(n)
	if err != nil {
		return err
	}
	for _, d := range x.Disks {
		if d.Kind == "disk" && strings.HasPrefix(d.File, "/dev/") {
			return fmt.Errorf("the machine uses the drive %s itself. Only virtual disks can be copied", d.File)
		}
	}
	return m.startSnap(id, "copying it to “"+name+"”", func(ctx context.Context) (err error) {
		var made []string
		defer func() {
			if err != nil {
				for _, f := range made {
					m.Files.Move(f, "")
				}
			}
		}()
		for _, d := range n.find("devices").all("disk") {
			s := d.find("source")
			if d.get("device") == "cdrom" || !ourDisk(d) || s.get("file") == "" {
				continue
			}
			file := s.get("file")
			real, _, err := m.Files.Real(file)
			if err != nil {
				return err
			}
			to, seen := beside(real, name), beside(file, name)
			if _, _, err := m.Files.Real(seen); err == nil || slices.Contains(made, to) {
				return fmt.Errorf("%s is there already", seen)
			}
			if _, err := m.Files.Clone(ctx, real, to, whole); err != nil {
				return err
			}
			made = append(made, to)
			s.set("file", seen)
			d.without("backingStore")
		}
		home, now := HomeOf(m.Settings().Pool), newID()
		n.find("name").say(name)
		n.need("uuid").say(now)
		n.without("genid")
		for _, i := range n.find("devices").all("interface") {
			if a := i.find("mac"); a != nil {
				a.set("address", newMAC())
			}
		}
		n.need("metadata/"+meta).set("xmlns:arknas", metaURI).set("os", x.OS).set("start", "no")
		note := func(from, dir, file string) error {
			b, err := m.Host.Noted(from)
			if os.IsNotExist(err) {
				return nil // it never ran
			} else if err != nil {
				return err
			}
			return m.Host.Note(dir, file, func([]byte) ([]byte, error) { return b, nil }, "")
		}
		if v := n.find("os/nvram"); v.val() != "" {
			to := now + "_VARS.fd"
			if strings.Contains(filepath.Base(v.val()), "secure") {
				to = now + "_VARS.secure.fd"
			}
			if err := note(v.val(), filepath.Join(home, "nvram"), to); err != nil {
				return err
			}
			v.say(filepath.Join(home, "nvram", to))
		}
		if x.TPM {
			if err := note(filepath.Join(home, "tpm", id, "tpm2", "tpm2-00.permall"), filepath.Join(home, "tpm", now, "tpm2"), "tpm2-00.permall"); err != nil {
				return err
			}
		}
		_, err = m.takeNow(n)
		return err
	})
}

// Template is a machine's settings under a name, as a beginning for others.
type Template struct {
	Name    string  `json:"name"`
	Machine Machine `json:"machine"`
}

func (m *Manager) templates() string { return filepath.Join(m.Dir, "templates") }

// Templates lists them.
func (m *Manager) Templates() []Template {
	out := []Template{}
	fs, _ := filepath.Glob(filepath.Join(m.templates(), "*.json"))
	for _, f := range fs {
		x := Template{Name: strings.TrimSuffix(filepath.Base(f), ".json")}
		if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &x.Machine) == nil {
			out = append(out, x)
		}
	}
	return out
}

// Template keeps the settings of a machine. What belongs only to this one isn't in it: its
// number, addresses, files and devices. Its disks are there with their sizes.
func (m *Manager) Template(id, name string) error {
	if !goodName.MatchString(name) || strings.HasSuffix(name, " ") {
		return errors.New("a template's name has up to 63 letters, digits, spaces and . _ - + ( )")
	}
	t, ok := m.Text(id)
	if !ok {
		return errors.New("there is no such machine")
	}
	x, err := Read(t)
	if err != nil {
		return err
	}
	x.ID, x.Name, x.Start, x.Order, x.Wait, x.Pinned, x.PCI, x.USB, x.USBMust, x.ROMs, x.Own = "", "", false, 0, 0, "", []string{}, []string{}, nil, nil, nil
	if f := strings.Split(x.Chipset, "-"); len(f) == 3 { // a new one gets the newest version
		x.Chipset = map[string]string{"q35": "q35", "i440fx": "pc"}[f[1]]
	}
	disks := x.Disks
	x.Disks = []Disk{}
	for _, d := range disks {
		if d.Kind == "disk" {
			if !strings.HasPrefix(d.File, "/mnt/") {
				continue
			}
			d.New = int(max(1, (space(d).Bytes+gib-1)/gib))
		}
		d.File, d.Target, d.Serial = "", "", ""
		x.Disks = append(x.Disks, d)
	}
	for i := range x.Links {
		x.Links[i].MAC = ""
	}
	b, err := json.MarshalIndent(x, "", "  ")
	if err != nil {
		return err
	}
	return m.store(filepath.Join(m.templates(), name+".json"), b)
}

// DropTemplate removes one. Machines that were made with it stay.
func (m *Manager) DropTemplate(name string) error {
	if !slices.ContainsFunc(m.Templates(), func(t Template) bool { return t.Name == name }) {
		return errors.New("there is no such template")
	}
	return m.store(filepath.Join(m.templates(), name+".json"), nil)
}

// Allowed says whether a file may be read for a machine.
func Allowed(file string) error {
	if !clean(file) || !strings.HasPrefix(file, "/mnt/") {
		return fmt.Errorf("the file %q has to be below /mnt", file)
	}
	return banned(file)
}

// Image says what a disk file is.
func (m *Manager) Image(ctx context.Context, file string) (Image, error) {
	if err := Allowed(file); err != nil {
		return Image{}, err
	}
	if ok, why := m.ready(file); !ok {
		return Image{}, fmt.Errorf("%s can't be used: %s", file, why)
	}
	if m.Store == nil {
		return Image{}, errors.New("this isn't possible here")
	}
	return m.Store.Look(ctx, file)
}

// Import makes a machine whose first disk is a copy of one that is there, in any format that
// is usual for virtual machines. The original stays as it is.
func (m *Manager) Import(ctx context.Context, x Machine, from string, step func(text string, done, total int64)) error {
	if m.Store == nil {
		return errors.New("this isn't possible here")
	}
	i := slices.IndexFunc(x.Disks, func(d Disk) bool { return d.Kind == "disk" })
	if i < 0 || x.Disks[i].File == "" || x.ID != "" {
		return errors.New("a new machine with a virtual disk is needed for this")
	}
	if err := x.Valid(); err != nil {
		return err
	}
	if slices.Contains(m.Names(), x.Name) {
		return fmt.Errorf("there is a machine %s already", x.Name)
	}
	if err := Allowed(from); err != nil {
		return err
	}
	d := &x.Disks[i]
	for _, f := range []string{from, d.File} {
		if ok, why := m.ready(f); !ok {
			return fmt.Errorf("%s can't be used: %s", f, why)
		}
	}
	if m.Store.There(d.File) {
		return fmt.Errorf("%s is there already", d.File)
	}
	step("looking at "+filepath.Base(from), 0, 0)
	img, err := m.Store.Look(ctx, from)
	if err != nil {
		return err
	}
	if err := m.Store.Convert(ctx, img, d.File, d.Format, func(done, total int64) { step("copying "+filepath.Base(from), done, total) }); err != nil {
		return err
	}
	if now, err := m.Store.Look(ctx, d.File); err == nil && int64(d.New)*gib > now.Bytes {
		if err := m.Store.Grow(d.File, d.Format, d.New); err != nil {
			m.Store.Drop(d.File)
			return err
		}
	}
	d.New = 0
	if _, err := m.Set(x); err != nil {
		m.Store.Drop(d.File)
		return err
	}
	return nil
}
