package files

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"

	"golang.org/x/sys/unix"
)

// Rights say who may do what. What is empty stays as it is.
type Rights struct {
	Owner  string `json:"owner,omitempty"`
	Group  string `json:"group,omitempty"`
	Own    string `json:"own,omitempty"`  // what the owner may do: "write" (and read), "read" or "none"
	Ours   string `json:"ours,omitempty"` // the group
	Others string `json:"others,omitempty"`
	Inside bool   `json:"inside,omitempty"` // also everything in folders
}

// chosen is the same with numbers. -1 stays as it is.
type chosen struct {
	uid, gid int
	may      [3]int // for the owner, the group and others: 6, 4 or 0
	inside   bool
}

// Names are the owners and groups that can be chosen.
type Names struct {
	Owners []string `json:"owners"`
	Groups []string `json:"groups"`
}

// Names lists those that people have made, and the few that files on storage usually have.
func (m *Manager) Names() Names {
	list := func(all map[uint32]string) []string {
		ids := []uint32{}
		for n := range all {
			if n == 0 || n == nobody || n == users || n >= 1000 && n < 60000 {
				ids = append(ids, n)
			}
		}
		slices.Sort(ids)
		out := []string{}
		for _, n := range ids {
			out = append(out, all[n])
		}
		return out
	}
	return Names{list(people("/etc/passwd")), list(people("/etc/group"))}
}

func number(file, name string) (int, error) {
	if name == "" {
		return -1, nil
	}
	for n, x := range people(file) {
		if x == name {
			return int(n), nil
		}
	}
	if n, err := strconv.ParseUint(name, 10, 31); err == nil {
		return int(n), nil
	}
	return 0, fmt.Errorf("there is no %q", name)
}

func (x *Rights) read() (*chosen, error) {
	if x == nil {
		return nil, errors.New("say what the rights should be")
	}
	c := &chosen{inside: x.Inside}
	var err, e2 error
	c.uid, err = number("/etc/passwd", x.Owner)
	c.gid, e2 = number("/etc/group", x.Group)
	if err = errors.Join(err, e2); err != nil {
		return nil, err
	}
	some := c.uid >= 0 || c.gid >= 0
	for i, s := range []string{x.Own, x.Ours, x.Others} {
		n, ok := map[string]int{"": -1, "write": 6, "read": 4, "none": 0}[s]
		if !ok {
			return nil, fmt.Errorf("%q isn't known", s)
		}
		c.may[i] = n
		some = some || n >= 0
	}
	if !some {
		return nil, errors.New("say what the rights should be")
	}
	return c, nil
}

// mode is what something gets. Folders that may be read can be opened, and what can be run stays so.
func (c *chosen) mode(old uint32, folder bool) uint32 {
	out := old & 0o777
	if folder {
		out = old & 0o7777
	}
	for i, n := range c.may {
		if n < 0 {
			continue
		}
		shift := uint(6 - 3*i)
		if n >= 4 && (folder || old&0o111 != 0) {
			n++
		}
		out = out&^(7<<shift) | uint32(n)<<shift
	}
	return out
}

func (r *run) rights(d *os.File, name, rel string) error {
	if err := r.over(); err != nil {
		return err
	}
	s, err := lstat(d, name)
	if err != nil {
		return nil
	}
	k, c := s.kind(), r.j.rights
	if k == "folder" || k == "file" {
		flags := unix.O_RDONLY | unix.O_NONBLOCK
		if k == "folder" {
			flags |= unix.O_DIRECTORY
		}
		f, err := at(int(d.Fd()), name, flags)
		if err != nil {
			return r.bad(rel, err)
		}
		defer f.Close()
		uid, gid, mode := int(s.Uid), int(s.Gid), c.mode(s.Mode, k == "folder")
		if c.uid >= 0 {
			uid = c.uid
		}
		if c.gid >= 0 {
			gid = c.gid
		}
		changed := false
		if uid != int(s.Uid) || gid != int(s.Gid) {
			if err := unix.Fchown(int(f.Fd()), uid, gid); err != nil {
				return r.bad(rel, err)
			}
			changed = true
		}
		if changed || mode != s.Mode&0o7777 {
			if err := unix.Fchmod(int(f.Fd()), mode); err != nil {
				return r.bad(rel, err)
			}
			changed = true
		}
		if changed {
			r.note(func(j *Job) { j.Changed++ })
		}
		if k == "folder" && c.inside {
			if err := each(f, func(n string) error { return r.rights(f, n, rel+"/"+n) }); err != nil {
				return err
			}
		}
	}
	r.step(rel, 0)
	return nil
}
