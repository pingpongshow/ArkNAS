package files

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Start begins work in the background, after what was asked for before.
func (m *Manager) Start(o Order) (*Job, error) {
	if len(o.From) == 0 || len(o.From) > 10000 {
		return nil, errors.New("choose what it's about")
	}
	if o.What == "unpack" && len(o.From) != 1 && len(o.Only) > 0 {
		return nil, errors.New("choose one archive")
	}
	for _, n := range o.Only {
		if strings.ContainsRune(n, 0) || len(n) > 4096 {
			return nil, errors.New("this isn't a name in the archive")
		}
	}
	if o.What == "pack" && packEnd(o.Name) == "" {
		return nil, errors.New("an archive can be made as .zip, .7z, .tar, .tar.gz, .tar.xz or .tar.zst")
	}
	carries := o.What == "copy" || o.What == "move" || o.What == "unpack"
	places := carries || o.What == "pack"
	var want *chosen
	if o.What == "rights" {
		var err error
		if want, err = o.Rights.read(); err != nil {
			return nil, err
		}
	}
	if o.Name != "" || o.What == "pack" {
		if err := validName(o.Name); err != nil {
			return nil, err
		}
	}
	var from []string
	for _, p := range o.From {
		in, err := m.Clean(p)
		if err != nil {
			return nil, err
		}
		if in == "" {
			return nil, errors.New("choose what it's about")
		}
		switch o.What {
		case "move", "remove":
			if err := m.loose(in); err != nil {
				return nil, err
			}
		case "copy", "pack", "unpack", "rights":
			if _, rest := parts(in); len(rest) == 0 {
				return nil, errors.New("this is a whole disk or pool")
			}
			if o.What == "unpack" && !IsArchive(in) {
				return nil, fmt.Errorf("%s isn't an archive that can be unpacked", path.Base(in))
			}
		case "count", "twins":
		case "look", "repair":
			if share := m.share(in); share == "" {
				return nil, errors.New("choose shares or folders in them")
			} else if slices.Contains([]string{"appdata", "system", "domains"}, share) {
				return nil, fmt.Errorf("the programs in %s need the owners and rights that they chose themselves", share)
			}
		default:
			return nil, fmt.Errorf("%q isn't known", o.What)
		}
		if !slices.Contains(from, in) {
			from = append(from, in)
		}
	}
	if o.What == "twins" {
		for _, in := range from {
			if many(in) {
				return nil, errors.New("open the shares, a disk or a pool first. Everything would be found twice here")
			}
			if m.all(in) != m.all(from[0]) {
				return nil, errors.New("one of these is in the shares, and another one on a disk. The same files would be seen twice. Use the same view for all")
			}
		}
	}
	to := ""
	if places {
		var err error
		if to, err = m.Clean(o.To); err == nil {
			err = m.inside(to)
		}
		if err != nil {
			return nil, err
		}
		kinds := []string{"skip", "replace", "both"}
		for _, c := range o.Each {
			if !slices.Contains(kinds, c) {
				return nil, errors.New("say what happens with files that are there already")
			}
		}
		if carries && !slices.Contains(kinds, o.Clash) {
			return nil, errors.New("say what happens with files that are there already")
		}
		for _, in := range from {
			if o.What == "pack" || o.What == "unpack" {
				continue
			}
			if to == in || strings.HasPrefix(to, in+"/") {
				return nil, fmt.Errorf("%s can't go into itself", path.Base(in))
			}
			if o.What == "move" && path.Dir(in) == to {
				return nil, fmt.Errorf("%s is there already", path.Base(in))
			}
			// The same file can be seen twice: in its share, and on its disk. Writing it over
			// itself would leave nothing of it.
			if a, b := m.share(in), m.share(to); a == b && a != "" && m.all(in) != m.all(to) {
				return nil, fmt.Errorf("one of these folders is the share %s, and the other one is a part of it on a disk. Files would be written over themselves. Use the same view for both", a)
			}
		}
		d, err := m.folder(to)
		if err != nil {
			return nil, err
		}
		d.Close()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.left > 0 {
		return nil, errLeft
	}
	m.next++
	j := &Job{ID: strconv.Itoa(m.next), What: o.What, From: from, To: to, Clash: o.Clash, State: "waiting", Problems: []string{}, each: o.Each, name: o.Name, rights: want, only: o.Only, inside: o.Inside, least: max(1, o.Least)}
	m.add(j)
	return m.shown(j), nil
}

// add puts a job in the list. mu has to be held.
func (m *Manager) add(j *Job) {
	if j.What != "count" && j.What != "look" && j.What != "twins" {
		for _, x := range m.jobs {
			x.stale = true // what was moved may be changed by it
		}
	}
	m.jobs = append(m.jobs, j)
	for i := 0; len(m.jobs) > remember && i < len(m.jobs); {
		if m.jobs[i].Ended.IsZero() {
			i++
		} else {
			m.jobs = slices.Delete(m.jobs, i, i+1)
		}
	}
	go m.work()
}

// share is the name of the share that a path is in, also on a single disk.
func (m *Manager) share(in string) string {
	if former(in) {
		return "" // a former state, and no second view of the same files
	}
	if place, rest := parts(in); len(place) == 1 && len(rest) > 0 {
		return rest[0]
	}
	return ""
}

func (m *Manager) all(in string) bool { return in == m.Shares || strings.HasPrefix(in, m.Shares+"/") }

// shown is a copy for others, with whole paths. mu has to be held.
func (m *Manager) shown(j *Job) *Job {
	x := *j
	x.From, x.Problems, x.Twins = slices.Clone(j.From), slices.Clone(j.Problems), slices.Clone(j.Twins)
	x.Undo = len(j.moved) > 0 && !j.Ended.IsZero() && !j.stale
	for i := range x.From {
		x.From[i] = path.Join(m.Root, x.From[i])
	}
	if x.To != "" {
		x.To = path.Join(m.Root, x.To)
	}
	return &x
}

// Jobs lists the work, the newest first.
func (m *Manager) Jobs() []Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Job{}
	for i := len(m.jobs) - 1; i >= 0; i-- {
		out = append(out, *m.shown(m.jobs[i]))
	}
	return out
}

// Stop ends one. What was copied completely stays.
func (m *Manager) Stop(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if j.ID == id && j.Ended.IsZero() {
			if j.stop != nil {
				j.stop(errStop)
			} else {
				j.State, j.Ended = "stopped", time.Now()
			}
			return nil
		}
	}
	return errors.New("this isn't running")
}

// Busy says whether something is being done, such as before the server is restarted.
func (m *Manager) Busy() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.ContainsFunc(m.jobs, func(j *Job) bool { return j.Ended.IsZero() })
}

// work does all jobs that wait, one after the other.
func (m *Manager) work() {
	m.mu.Lock()
	if m.active {
		m.mu.Unlock()
		return
	}
	m.active = true
	for {
		i := slices.IndexFunc(m.jobs, func(j *Job) bool { return j.State == "waiting" })
		if i < 0 || m.left > 0 {
			m.active = false
			m.mu.Unlock()
			return
		}
		j := m.jobs[i]
		m.mu.Unlock()
		ctx, done, err := m.begin(context.Background(), slices.DeleteFunc(append(slices.Clone(j.From), j.To), func(p string) bool { return p == "" })...)
		if err != nil { // storage is being stopped. It waits for the end of that
			m.mu.Lock()
			m.active = false
			m.mu.Unlock()
			return
		}
		ctx, stop := context.WithCancelCause(ctx)
		m.mu.Lock()
		j.stop, j.State, j.Began = stop, "running", time.Now()
		m.mu.Unlock()
		r := &run{m: m, j: j, ctx: ctx}
		err = r.do()
		stop(nil)
		done()
		m.mu.Lock()
		j.State, j.Ended, j.Now, j.stop = "done", time.Now(), "", nil
		if err != nil {
			j.State, j.Why = "stopped", err.Error()
		}
		if j.Bad > 0 || err != nil {
			m.Log(fmt.Sprintf("files: %s of %d things: %s, %d didn't work", j.What, len(j.From), j.State, j.Bad))
		}
	}
}

type run struct {
	m    *Manager
	j    *Job
	ctx  context.Context
	seen int
}

func (r *run) note(f func(*Job)) { r.m.mu.Lock(); f(r.j); r.m.mu.Unlock() }

func (r *run) over() error {
	if r.ctx.Err() != nil {
		return context.Cause(r.ctx)
	}
	return nil
}

// bad remembers what didn't work, and the work goes on. No room is the end of it.
func (r *run) bad(rel string, err error) error {
	if e := r.over(); e != nil {
		return e
	}
	full := errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT)
	err = say(err)
	r.note(func(j *Job) {
		if j.Bad++; len(j.Problems) < 50 {
			j.Problems = append(j.Problems, rel+": "+err.Error())
		}
	})
	if full {
		return err
	}
	return nil
}

func (r *run) do() error {
	switch r.j.What {
	case "pack":
		return r.pack()
	case "unpack":
		return r.unpack()
	case "twins":
		return r.twins()
	}
	count := r.j.What != "look" // it counts itself
	if count {
		for _, in := range r.j.From {
			d, err := r.parent(in)
			if err != nil {
				if err := r.bad(in, err); err != nil {
					return err
				}
				continue
			}
			err = r.count(d, path.Base(in))
			d.Close()
			if err != nil {
				return err
			}
		}
		if r.j.What == "count" {
			r.note(func(j *Job) { j.Files, j.Bytes = j.All, j.AllBytes })
			return nil
		}
	}
	for _, in := range r.j.From {
		if err := r.one(in); err != nil {
			return err
		}
	}
	return nil
}

func (r *run) count(d *os.File, name string) error {
	if err := r.over(); err != nil {
		return err
	}
	s, err := lstat(d, name)
	if err != nil {
		return nil
	}
	r.note(func(j *Job) {
		j.All++
		if s.kind() == "file" {
			j.AllBytes += s.Size
		}
	})
	if s.kind() != "folder" {
		return nil
	}
	f, err := at(int(d.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return nil
	}
	defer f.Close()
	return each(f, func(n string) error { return r.count(f, n) })
}

// each goes through a folder. All names are read first, because the folder may change.
func each(d *os.File, f func(string) error) error {
	names, err := d.Readdirnames(-1)
	if err != nil {
		return err
	}
	slices.Sort(names)
	for _, n := range names {
		if err := f(n); err != nil {
			return err
		}
	}
	return nil
}

func (r *run) one(in string) error {
	d, err := r.parent(in)
	if err != nil {
		return r.bad(in, err)
	}
	defer d.Close()
	name := path.Base(in)
	switch r.j.What {
	case "remove":
		_, err := r.remove(d, name, name)
		return err
	case "look", "repair":
		return r.repair(d, name, name)
	case "rights":
		return r.rights(d, name, name)
	}
	to, err := r.m.folder(r.j.To)
	if err != nil {
		return err
	}
	defer to.Close()
	into := name
	if n := r.j.names[in]; n != "" {
		into = n
	}
	if path.Dir(in) == r.j.To { // a copy next to the original
		into = another(to, name)
	}
	// What is moved whole to a name that is free can be put back.
	whole := false
	if r.j.What == "move" {
		if old, err := lstat(to, into); err != nil {
			whole = true
		} else if s, err := lstat(d, name); err == nil && cmp.Or(r.j.each[into], r.j.Clash) == "both" && !(s.kind() == "folder" && old.kind() == "folder") {
			into, whole = another(to, into), true
		}
	}
	all, err := r.carry(d, to, name, into, into)
	if whole && all && err == nil && r.j.Undoes == "" {
		r.note(func(j *Job) {
			if j.moved == nil {
				j.moved = map[string]string{}
			}
			j.moved[path.Join(r.j.To, into)] = in
		})
	}
	return err
}

// Back puts back what a job moved, if nothing else was moved since. It may begin several jobs:
// one for each folder from which things were moved.
func (m *Manager) Back(id string) ([]Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.left > 0 {
		return nil, errLeft
	}
	var j *Job
	for _, x := range m.jobs {
		if x.ID == id {
			j = x
		}
	}
	if j == nil || len(j.moved) == 0 || j.Ended.IsZero() || j.stale {
		return nil, errors.New("this can't be put back any more")
	}
	for _, x := range m.jobs {
		x.stale = true
	}
	folders := map[string]*Job{}
	var order []string
	for now, was := range j.moved {
		up := path.Dir(was)
		b := folders[up]
		if b == nil {
			m.next++
			b = &Job{ID: strconv.Itoa(m.next), What: "move", To: up, Clash: "both", State: "waiting", Problems: []string{}, Undoes: j.ID, names: map[string]string{}, least: 1}
			folders[up] = b
			order = append(order, up)
		}
		b.From = append(b.From, now)
		b.names[now] = path.Base(was)
	}
	j.moved = nil
	slices.Sort(order)
	out := []Job{}
	for _, up := range order {
		b := folders[up]
		slices.Sort(b.From)
		m.jobs = append(m.jobs, b)
		out = append(out, *m.shown(b))
	}
	go m.work()
	return out, nil
}

// parent opens the folder that something is in.
func (r *run) parent(in string) (*os.File, error) {
	if !r.m.mounted(in) {
		return nil, errors.New("this disk or pool isn't open")
	}
	if up := path.Dir(in); up != "." {
		return r.m.folder(up)
	}
	return r.m.get("", unix.O_RDONLY)
}

func (r *run) step(rel string, bytes int64) {
	r.note(func(j *Job) { j.Files, j.Bytes, j.Now = j.Files+1, j.Bytes+bytes, rel })
}

// remove says whether all of it is gone.
func (r *run) remove(d *os.File, name, rel string) (bool, error) {
	if err := r.over(); err != nil {
		return false, err
	}
	s, err := lstat(d, name)
	if err != nil {
		return true, nil
	}
	flag := 0
	if s.kind() == "folder" {
		f, err := at(int(d.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY)
		if err != nil {
			return false, r.bad(rel, err)
		}
		gone := true
		err = each(f, func(n string) error {
			ok, err := r.remove(f, n, rel+"/"+n)
			gone = gone && ok
			return err
		})
		f.Close()
		if err != nil || !gone {
			return false, err
		}
		flag = unix.AT_REMOVEDIR
	}
	if err := unix.Unlinkat(int(d.Fd()), name, flag); err != nil {
		return false, r.bad(rel, err)
	}
	r.step(rel, s.Size*int64(b2i(s.kind() == "file")))
	return true, nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// repair gives everything the owner and rights that files in shares have. "look" only counts.
func (r *run) repair(d *os.File, name, rel string) error {
	if err := r.over(); err != nil {
		return err
	}
	s, err := lstat(d, name)
	if err != nil {
		return nil
	}
	k := s.kind()
	if k == "folder" || k == "file" {
		flags := unix.O_RDONLY | unix.O_NONBLOCK
		want := uint32(0o666)
		if s.Mode&0o100 != 0 { // what can be run stays so
			want = 0o777
		}
		if k == "folder" {
			flags |= unix.O_DIRECTORY
			want = 0o777
		}
		wrong := s.Uid != nobody || s.Gid != users || s.Mode&0o7777 != want
		if wrong || k == "folder" {
			f, err := at(int(d.Fd()), name, flags)
			if err != nil {
				return r.bad(rel, err)
			}
			defer f.Close()
			if wrong && r.j.What == "repair" {
				if err := unix.Fchown(int(f.Fd()), nobody, users); err != nil {
					return r.bad(rel, err)
				}
				if err := unix.Fchmod(int(f.Fd()), want); err != nil {
					return r.bad(rel, err)
				}
			}
			if wrong {
				r.note(func(j *Job) { j.Changed++ })
			}
			if k == "folder" {
				if err := each(f, func(n string) error { return r.repair(f, n, rel+"/"+n) }); err != nil {
					return err
				}
			}
		}
	}
	r.step(rel, 0)
	return nil
}

// carry copies or moves something. It says whether all of it is at its new place.
func (r *run) carry(d, to *os.File, name, into, rel string) (all bool, err error) {
	if err := r.over(); err != nil {
		return false, err
	}
	s, err := lstat(d, name)
	if err != nil {
		return false, r.bad(rel, err)
	}
	k, move := s.kind(), r.j.What == "move"
	old, missing := lstat(to, into)
	there := missing == nil
	clash := cmp.Or(r.j.each[rel], r.j.Clash)
	if there && old.Dev == s.Dev && old.Ino == s.Ino {
		return false, r.bad(rel, errors.New("this is the same file"))
	}
	if there && !(k == "folder" && old.kind() == "folder") {
		switch {
		case clash == "both":
			into, there = another(to, into), false
		case clash == "replace" && k != "folder" && old.kind() != "folder":
		case clash == "replace":
			return false, r.bad(rel, errors.New("a file can't take the place of a folder, or the other way round"))
		default:
			size, n := int64(0), int64(1)
			if k == "file" {
				size = s.Size
			}
			r.note(func(j *Job) { j.Skipped++; j.Files += n; j.Bytes += size; j.Now = rel })
			return false, nil
		}
	}
	if move && (!there || k != "folder") && r.stays(d, name, k) {
		// On the same disk it only gets another place.
		n := int64(1)
		size := s.Size * int64(b2i(k == "file"))
		if k == "folder" {
			n, size = r.weigh(d, name)
		}
		if err := unix.Renameat(int(d.Fd()), name, int(to.Fd()), into); err == nil {
			r.note(func(j *Job) { j.Files, j.Bytes, j.Now = j.Files+n, j.Bytes+size, rel })
			return true, nil
		}
	}
	switch k {
	case "folder":
		return r.folder(d, to, name, into, rel, s, there)
	case "file":
		err = r.file(d, to, name, into, s)
	case "link":
		err = link(d, to, name, into, s)
	default:
		return false, r.bad(rel, errors.New("this is neither a file nor a folder, so it was left out"))
	}
	if err != nil {
		return false, r.bad(rel, err)
	}
	if move {
		if err := unix.Unlinkat(int(d.Fd()), name, 0); err != nil {
			return false, r.bad(rel, err)
		}
	}
	r.note(func(j *Job) { j.Files, j.Now = j.Files+1, rel })
	return true, nil
}

// stays says whether something may keep its disk when it moves. Between two user shares it's only
// renamed, so it would remain on a disk or pool where the other share has no place.
func (r *run) stays(d *os.File, name, kind string) bool {
	to := r.m.share(r.j.To)
	if !r.m.all(r.j.To) || to == "" {
		return true
	}
	for _, in := range r.j.From {
		if r.m.all(in) && r.m.share(in) != to {
			if kind == "folder" {
				return false // it can be on several disks. So each file in it is looked at
			}
			b := make([]byte, 4096)
			n, err := unix.Lgetxattr(fmt.Sprintf("/proc/self/fd/%d/%s", d.Fd(), name), "user.mergerfs.basepath", b)
			if err != nil || n <= 0 {
				return false
			}
			s, err := os.Stat(path.Join(r.m.Root, path.Base(string(b[:n])), to))
			return err == nil && s.IsDir()
		}
	}
	return true
}

// weigh counts what a folder has, for the progress.
func (r *run) weigh(d *os.File, name string) (n, size int64) {
	s, err := lstat(d, name)
	if err != nil {
		return 0, 0
	}
	if s.kind() == "file" {
		size = s.Size
	}
	n = 1
	if s.kind() == "folder" {
		if f, err := at(int(d.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY); err == nil {
			each(f, func(x string) error {
				a, b := r.weigh(f, x)
				n, size = n+a, size+b
				return r.over()
			})
			f.Close()
		}
	}
	return n, size
}

func (r *run) folder(d, to *os.File, name, into, rel string, s stat, there bool) (bool, error) {
	from, err := at(int(d.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return false, r.bad(rel, err)
	}
	defer from.Close()
	if !there {
		if err := mkdir(to, into, int(s.Uid), int(s.Gid), s.Mode&0o7777); err != nil {
			return false, r.bad(rel, err)
		}
	}
	f, err := at(int(to.Fd()), into, unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return false, r.bad(rel, err)
	}
	defer f.Close()
	if x, err := fstat(f); err == nil && x.Ino == s.Ino && x.Dev == s.Dev {
		return false, r.bad(rel, errors.New("it can't go into itself"))
	}
	all := true
	err = each(from, func(n string) error {
		ok, err := r.carry(from, f, n, n, rel+"/"+n)
		all = all && ok
		return err
	})
	if err != nil {
		return false, err
	}
	if !there {
		tags(f, from)
		when(to, into, s)
	}
	if r.j.What == "move" && all {
		f.Sync()
		if err := unix.Unlinkat(int(d.Fd()), name, unix.AT_REMOVEDIR); err != nil {
			return false, r.bad(rel, err)
		}
	}
	r.note(func(j *Job) { j.Files, j.Now = j.Files+1, rel })
	return all, nil
}

func link(d, to *os.File, name, into string, s stat) error {
	b := make([]byte, 4097)
	n, err := unix.Readlinkat(int(d.Fd()), name, b)
	if err != nil {
		return err
	}
	tmp := partName()
	if err := unix.Symlinkat(string(b[:n]), int(to.Fd()), tmp); err != nil {
		return err
	}
	unix.Fchownat(int(to.Fd()), tmp, int(s.Uid), int(s.Gid), unix.AT_SYMLINK_NOFOLLOW)
	if err := unix.Renameat(int(to.Fd()), tmp, int(to.Fd()), into); err != nil {
		unix.Unlinkat(int(to.Fd()), tmp, 0)
		return err
	}
	return nil
}

func partName() string { return ".arknas-part-" + strings.ToLower(rand.Text()[:12]) }

// part makes a file that is still being written.
func part(d *os.File) (*os.File, string, error) {
	n := partName()
	fd, err := unix.Openat(int(d.Fd()), n, unix.O_CREAT|unix.O_EXCL|unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, "", err
	}
	return os.NewFile(uintptr(fd), n), n, nil
}

// file copies one. It gets its name only when all of it is written, so that there is always
// the whole old one or the whole new one. The original of a move is removed after that.
func (r *run) file(d, to *os.File, name, into string, s stat) (err error) {
	from, err := at(int(d.Fd()), name, unix.O_RDONLY|unix.O_NONBLOCK)
	if err != nil {
		return err
	}
	defer from.Close()
	if s, err = fstat(from); err != nil {
		return err
	}
	if s.kind() != "file" {
		return errors.New("it was changed just now")
	}
	t, tmp, err := part(to)
	if err != nil {
		return err
	}
	var did int64
	defer func() {
		t.Close()
		if err != nil {
			unix.Unlinkat(int(to.Fd()), tmp, 0)
			r.note(func(j *Job) { j.Bytes -= did })
		}
	}()
	more := func(n int64) error {
		did += n
		r.note(func(j *Job) { j.Bytes += n })
		return r.over()
	}
	r.note(func(j *Job) { j.Now = into })
	if clone(t, from) {
		err = more(s.Size)
	} else {
		err = data(t, from, s.Size, more)
	}
	if err != nil {
		return err
	}
	if x, err := fstat(from); err != nil || x.Size != s.Size || !x.Time.Equal(s.Time) {
		return errors.New("it was changed while it was copied. Try it again")
	}
	tags(t, from)
	t.Chown(int(s.Uid), int(s.Gid))
	if err = unix.Fchmod(int(t.Fd()), s.Mode&0o7777); err != nil && !errors.Is(err, unix.EPERM) {
		return err
	}
	when(to, tmp, s)
	if err = t.Sync(); err != nil {
		return err
	}
	if err = unix.Renameat(int(to.Fd()), tmp, int(to.Fd()), into); err != nil {
		return err
	}
	if r.j.What == "move" { // the name has to be there for sure, too. Some filesystems can't say it
		if e := to.Sync(); e != nil && !errors.Is(e, unix.EINVAL) && !errors.Is(e, unix.ENOTSUP) && !errors.Is(e, unix.ENOSYS) {
			return e
		}
	}
	return nil
}

// data copies what is in a file. Parts without data, as in pictures of disks, stay so.
func data(to, from *os.File, size int64, more func(int64) error) error {
	const piece = 8 << 20
	// What shows the shares doesn't say where holes are. But a file with holes uses less
	// room than it's long, and then nothing is written where there are only zeros.
	var u unix.Stat_t
	thin := unix.Fstat(int(from.Fd()), &u) == nil && int64(u.Blocks)*512 < size
	for at := int64(0); at < size; {
		start, err := unix.Seek(int(from.Fd()), at, seekData)
		end := size
		switch {
		case errors.Is(err, unix.ENXIO): // only a hole until the end
			start = size
		case err != nil: // this filesystem doesn't know holes
			start = at
		default:
			if e, err := unix.Seek(int(from.Fd()), start, seekHole); err == nil {
				end = min(e, size)
			}
		}
		if start > at {
			if err := more(start - at); err != nil {
				return err
			}
		}
		if start >= size {
			break
		}
		if _, err := from.Seek(start, io.SeekStart); err != nil {
			return err
		}
		if _, err := to.Seek(start, io.SeekStart); err != nil {
			return err
		}
		for start < end {
			var n int64
			var err error
			if thin {
				n, err = sparse(to, from, min(piece, end-start))
			} else {
				n, err = io.CopyN(to, from, min(piece, end-start))
			}
			start += n
			if e := more(n); e != nil {
				return e
			}
			if err != nil {
				if err == io.EOF {
					return errors.New("it became shorter while it was copied. Try it again")
				}
				return err
			}
		}
		at = end
	}
	return to.Truncate(size)
}

var zeros [128 << 10]byte

// sparse copies n bytes, and leaves out parts that are only zeros.
func sparse(to, from *os.File, n int64) (done int64, err error) {
	b := make([]byte, len(zeros))
	for done < n {
		k, err := io.ReadFull(from, b[:min(int64(len(b)), n-done)])
		if bytes.Equal(b[:k], zeros[:k]) {
			_, e := to.Seek(int64(k), io.SeekCurrent)
			err = cmp.Or(e, err)
		} else if _, e := to.Write(b[:k]); e != nil {
			return done, e
		}
		done += int64(k)
		if err == io.ErrUnexpectedEOF {
			err = io.EOF
		}
		if err != nil {
			return done, err
		}
	}
	return done, nil
}

func when(d *os.File, name string, s stat) {
	t := unix.NsecToTimespec(s.Time.UnixNano())
	unix.UtimesNanoAt(int(d.Fd()), name, []unix.Timespec{t, t}, unix.AT_SYMLINK_NOFOLLOW)
}

// tags copies additional attributes, such as the colours that a Mac gives files. Not every
// filesystem has them.
func tags(to, from *os.File) {
	b := make([]byte, 64<<10)
	n, err := unix.Flistxattr(int(from.Fd()), b)
	if err != nil || n <= 0 {
		return
	}
	for _, k := range strings.Split(strings.TrimSuffix(string(b[:n]), "\x00"), "\x00") {
		if k == "" || strings.HasPrefix(k, "user.mergerfs.") || strings.HasPrefix(k, "security.") || strings.HasPrefix(k, "trusted.") {
			continue
		}
		v := make([]byte, 64<<10)
		if n, err := unix.Fgetxattr(int(from.Fd()), k, v); err == nil {
			unix.Fsetxattr(int(to.Fd()), k, v[:n], 0)
		}
	}
}
