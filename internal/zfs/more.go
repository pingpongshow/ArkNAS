package zfs

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Use is something that knows a folder by its name.
type Use struct {
	Who    string // such as "the container web"
	Folder string
	Runs   bool // it can have files open at any time
}

func within(p, dir string) bool { return p == dir || strings.HasPrefix(p, dir+"/") }

// places are all names of a folder of a pool: its own one, and the one in the shares.
func (m *Manager) places(where string) []string {
	out := []string{where}
	if in, ok := strings.CutPrefix(where, m.Root+"/"); ok {
		if _, rest, ok := strings.Cut(in, "/"); ok {
			out = append(out, m.Root+"/user/"+rest)
		}
	}
	return out
}

func some(list []string) string {
	slices.Sort(list)
	list = slices.Compact(list)
	if n := len(list); n > 3 {
		return strings.Join(list[:3], ", ") + fmt.Sprintf(" and %d more", n-3)
	}
	return strings.Join(list, ", ")
}

// named refuses to change the name of a folder that something else knows by it.
func (m *Manager) named(ctx context.Context, d Dataset) error {
	ps := []string{"/dev/zvol/" + d.Name, "/dev/" + d.Name}
	if !d.Volume {
		ps = m.places(cmp.Or(d.Where, filepath.Join(m.Root, d.Name)))
	}
	us, err := m.Uses(ctx)
	if err != nil {
		return err
	}
	var who []string
	for _, u := range us {
		if slices.ContainsFunc(ps, func(p string) bool { return within(u.Folder, p) }) {
			who = append(who, u.Who)
		}
	}
	if len(who) > 0 {
		return fmt.Errorf("it's used under this name by %s. Change it there first", some(who))
	}
	return nil
}

// quiet refuses if somebody has files open in it.
func (m *Manager) quiet(where string) error {
	var open []string
	for _, p := range m.places(where) {
		open = append(open, m.Files(p, false, "")...)
	}
	if len(open) > 0 {
		return fmt.Errorf("files in it are open: %s. Close them first", some(open))
	}
	return nil
}

// converting refuses what can't be done while a folder in it becomes a dataset.
func (m *Manager) converting(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.now != "" && (within(m.now, name) || within(name, m.now)) {
		return fmt.Errorf("the folder %s is being turned into a dataset. Wait until that has ended", m.now)
	}
	return nil
}

// Rename gives a dataset another name in the same place. Its schedule goes with it.
func (m *Manager) Rename(ctx context.Context, name, to string) error {
	m.work.Lock()
	defer m.work.Unlock()
	d, err := m.own(ctx, name)
	if err != nil {
		return err
	}
	switch at := strings.LastIndex(name, "/"); {
	case at < 0:
		return errors.New("this is the whole pool")
	case !d.Volume && strings.Count(name, "/") == 1:
		return fmt.Errorf("this is a part of the share %s. Give the share another name on its own page", name[at+1:])
	case to == name[at+1:]:
		return nil
	}
	if err := errors.Join(part(to), m.converting(name)); err != nil {
		return err
	}
	if err := m.named(ctx, d); err != nil {
		return err
	}
	if d.Where != "" {
		if _, err := os.Lstat(filepath.Join(filepath.Dir(d.Where), to)); err == nil {
			return fmt.Errorf("there is already something with the name %s. Choose another one", to)
		}
		if err := m.quiet(d.Where); err != nil {
			return err
		}
	}
	now := name[:strings.LastIndex(name, "/")+1] + to
	if _, err := m.Run(ctx, "zfs", "rename", name, now); err != nil {
		if strings.Contains(err.Error(), "already exists") {
			return fmt.Errorf("there is already something with the name %s. Choose another one", to)
		}
		return busy(err)
	}
	if d.Where != "" {
		os.Remove(d.Where) // the empty folder, if it's still there
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	moved := false
	for n, r := range m.rules {
		if within(n, name) {
			delete(m.rules, n)
			m.rules[now+n[len(name):]] = r
			moved = true
		}
	}
	if !moved {
		return nil
	}
	return m.save()
}

// tag marks the snapshots that are protected here.
const tag = "arknas"

// Hold protects snapshots from being removed, or ends that.
func (m *Manager) Hold(ctx context.Context, names []string, hold bool) error {
	m.work.Lock()
	defer m.work.Unlock()
	for _, s := range names {
		d, n, err := split(s)
		if err != nil {
			return err
		}
		set, err := m.own(ctx, d)
		if err != nil {
			return err
		}
		all, err := m.snapshots(ctx, set)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(all, func(x Snapshot) bool { return x.Name == s })
		if i < 0 {
			return fmt.Errorf("there is no snapshot %s", n)
		}
		if err := m.theirs(all, s); err != nil {
			return err
		}
		if all[i].Held == hold {
			continue
		}
		if hold {
			if _, err := m.Run(ctx, "zfs", "hold", tag, s); err != nil {
				return err
			}
			continue
		}
		out, err := m.Run(ctx, "zfs", "holds", "-H", s)
		if err != nil {
			return err
		}
		for _, l := range strings.Split(out, "\n") {
			if f := strings.Split(l, "\t"); len(f) > 1 {
				if _, err := m.Run(ctx, "zfs", "release", f[1], s); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Clone makes a dataset from a snapshot. At first it needs no room of its own.
func (m *Manager) Clone(ctx context.Context, snapshot, in, name string) error {
	m.work.Lock()
	defer m.work.Unlock()
	from, _, err := split(snapshot)
	if err != nil {
		return err
	}
	if _, err := m.find(ctx, from); err != nil {
		return err
	}
	d, err := m.own(ctx, in)
	if err != nil {
		return err
	}
	if err := part(name); err != nil {
		return err
	}
	if a, _, _ := strings.Cut(from, "/"); a != strings.Split(in, "/")[0] {
		return errors.New("a copy that needs no room of its own has to be on the same pool")
	}
	if _, err := m.free(d, name); err != nil {
		return err
	}
	_, err = m.Run(ctx, "zfs", "clone", snapshot, in+"/"+name)
	return err
}

// Promote makes a dataset independent from the one whose snapshot it was made from. The
// snapshots until then become its own, and the other one depends on them.
func (m *Manager) Promote(ctx context.Context, name string) error {
	m.work.Lock()
	defer m.work.Unlock()
	d, err := m.own(ctx, name)
	if err != nil {
		return err
	}
	if d.Origin == "" {
		return errors.New("it doesn't depend on another one")
	}
	if _, err := m.Run(ctx, "zfs", "promote", name); err != nil {
		if strings.Contains(err.Error(), "conflict") {
			return errors.New("both have snapshots with the same name. Remove those of this one that aren't needed first")
		}
		return err
	}
	return nil
}

// below are a dataset and all in it that are opened with the same key, the outer ones first.
func (m *Manager) below(ctx context.Context, d Dataset) ([]Dataset, error) {
	all, err := m.Look(ctx)
	if err != nil {
		return nil, err
	}
	var out []Dataset
	for _, x := range all {
		if within(x.Name, d.Name) && x.Root == d.Root {
			out = append(out, x)
		}
	}
	slices.SortFunc(out, func(a, b Dataset) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// Lock closes an encrypted dataset, and forgets its key.
func (m *Manager) Lock(ctx context.Context, name string) error {
	m.work.Lock()
	defer m.work.Unlock()
	d, err := m.own(ctx, name)
	if err != nil {
		return err
	}
	switch {
	case !d.Encrypted:
		return errors.New("it isn't encrypted, so it can't be locked")
	case d.Root != d.Name:
		return fmt.Errorf("it's opened together with %s. Lock that one", d.Root)
	case d.Locked:
		return nil
	case !d.Volume && strings.Count(name, "/") <= 1:
		return errors.New("a whole share can't be locked, because it would seem to be empty, and new files would land outside of it")
	}
	if err := m.converting(name); err != nil {
		return err
	}
	if err := m.named(ctx, d); err != nil {
		return err
	}
	if d.Where != "" {
		if err := m.quiet(d.Where); err != nil {
			return err
		}
	}
	sets, err := m.below(ctx, d)
	if err != nil {
		return err
	}
	// Datasets in it that have a key of their own are in the way, but they aren't closed
	// without a word.
	all, err := m.Look(ctx)
	if err != nil {
		return err
	}
	for _, x := range all {
		if within(x.Name, name) && x.Where != "" && x.Root != d.Root {
			return fmt.Errorf("%s is in it, with a password of its own. Lock that one first", x.Name)
		}
	}
	var shut []Dataset
	back := func(err error) error {
		for _, x := range slices.Backward(shut) {
			if _, e := m.Run(context.WithoutCancel(ctx), "zfs", "mount", x.Name); e != nil {
				err = errors.Join(err, e)
			}
		}
		return busy(err)
	}
	for _, x := range slices.Backward(sets) {
		if x.Where == "" {
			continue
		}
		if _, err := m.Run(ctx, "zfs", "unmount", x.Name); err != nil {
			return back(err)
		}
		shut = append(shut, x)
	}
	if _, err := m.Run(ctx, "zfs", "unload-key", name); err != nil {
		return back(err)
	}
	for _, x := range shut { // nothing can land in the empty folders by mistake
		os.Remove(x.Where)
	}
	return nil
}

// ErrKey says that a password isn't the right one.
var ErrKey = errors.New("this isn't the right password")

// Unlock opens an encrypted dataset. The key isn't kept anywhere but in ZFS itself.
func (m *Manager) Unlock(ctx context.Context, name string, key []byte) error {
	m.work.Lock()
	defer m.work.Unlock()
	d, err := m.own(ctx, name)
	if err != nil {
		return err
	}
	switch {
	case !d.Locked:
		return nil
	case d.Root != d.Name:
		return fmt.Errorf("it's opened together with %s. Unlock that one", d.Root)
	case d.Form == "raw" && len(key) != 32:
		return errors.New("its key is a file with exactly 32 bytes")
	case len(key) == 0 || len(key) > 512 || d.Form != "raw" && strings.ContainsAny(string(key), "\r\n\x00"):
		return ErrKey
	}
	pool, _, _ := strings.Cut(name, "/")
	out, err := m.Run(ctx, "zfs", "list", "-H", "-r", "-t", "filesystem", "-o", "name,encryptionroot,canmount,mountpoint", name)
	if err != nil {
		return err
	}
	var sets [][2]string
	for _, l := range strings.Split(out, "\n") {
		f := strings.SplitN(l, "\t", 4)
		if len(f) != 4 || f[1] != name || f[2] != "on" || !within(f[3], filepath.Join(m.Root, pool)) {
			continue
		}
		// What was written there while it was locked would be hidden below it.
		if es, err := os.ReadDir(f[3]); err == nil && len(es) > 0 {
			return fmt.Errorf("there are files in the folder %s, in its place. Move them away first, because nobody would see them any more", f[3])
		}
		sets = append(sets, [2]string{f[0], f[3]})
	}
	slices.SortFunc(sets, func(a, b [2]string) int { return strings.Compare(a[1], b[1]) })
	if _, err := m.Keyed(ctx, key, "zfs", "load-key", name); err != nil {
		if s := strings.ToLower(err.Error()); strings.Contains(s, "incorrect key") || strings.Contains(s, "passphrase too") || strings.Contains(s, "invalid") {
			return ErrKey
		}
		return err
	}
	for _, x := range sets {
		if _, err := m.Run(ctx, "zfs", "mount", x[0]); err != nil {
			return err
		}
	}
	return nil
}
