// Package files lets administrators look at the files on storage, and copy, move, rename and
// remove them. Large work is done in the background, one after the other.
//
// It never follows links: everything is opened from the top, folder by folder, and then used
// through what was opened.
package files

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Folders is what somebody sees who only has to choose one.
type Folders struct {
	Path string   `json:"path"`
	Up   string   `json:"up,omitempty"` // the one around it, if it may be chosen from too
	Here []string `json:"here"`
	More int      `json:"more,omitempty"` // so many others aren't listed
}

// Entry is one thing in a folder.
type Entry struct {
	Name  string    `json:"name"`
	Kind  string    `json:"kind"` // "folder", "file", "link" or "other"
	Bytes int64     `json:"bytes"`
	Time  time.Time `json:"time"`
	Owner string    `json:"owner"`
	Group string    `json:"group"`
	Mode  string    `json:"mode"`            // such as "rwxr-x---"
	To    string    `json:"to,omitempty"`    // where a link leads
	On    string    `json:"on,omitempty"`    // the disk or pool that has it, in the view of all shares
	Share bool      `json:"share,omitempty"` // it's a share, or a whole disk
}

// View is a folder.
type View struct {
	Path    string  `json:"path"`
	Entries []Entry `json:"entries"`
	More    int     `json:"more,omitempty"` // so many others aren't listed
	Free    uint64  `json:"free_bytes,omitempty"`
}

// Job is work in the background.
type Job struct {
	ID       string    `json:"id"`
	What     string    `json:"what"` // "copy", "move", "remove", "count", "look", "repair", "rights", "pack", "unpack" or "twins"
	From     []string  `json:"from"`
	To       string    `json:"to,omitempty"`
	Clash    string    `json:"clash,omitempty"`
	State    string    `json:"state"` // "waiting", "running", "done" or "stopped"
	Why      string    `json:"why,omitempty"`
	Files    int64     `json:"files"`
	Bytes    int64     `json:"bytes"`
	All      int64     `json:"all_files"`
	AllBytes int64     `json:"all_bytes"`
	Now      string    `json:"now,omitempty"`
	Changed  int64     `json:"changed"` // how many have other owners or rights, for "look" and "repair"
	Skipped  int64     `json:"skipped"`
	Bad      int64     `json:"bad"` // how many didn't work
	Problems []string  `json:"problems"`
	Began    time.Time `json:"began,omitzero"`
	Ended    time.Time `json:"ended,omitzero"`
	// Twins are the files that are the same, found by "twins". The largest come first.
	Twins []Twin `json:"twins,omitempty"`
	// Undo says that what it moved can be put back, as long as nothing else was moved since.
	Undo bool `json:"undo,omitempty"`
	// Undoes is the job whose work this one puts back.
	Undoes string `json:"undoes,omitempty"`

	stop   context.CancelCauseFunc
	each   map[string]string
	name   string
	rights *chosen
	only   []string
	inside string
	least  int64
	// What was moved whole, and where it was: to put it back.
	moved map[string]string
	// The names that the things moved back get, for one that puts back.
	names map[string]string
	stale bool // other work began after it
}

// Twin is a file that is there more than once, with the same content.
type Twin struct {
	Bytes int64       `json:"bytes"`
	Paths []string    `json:"paths"`
	Times []time.Time `json:"times"`
}

// Order asks for work.
type Order struct {
	What  string   `json:"what"`
	From  []string `json:"from"`
	To    string   `json:"to,omitempty"`    // a folder
	Clash string   `json:"clash,omitempty"` // what to do with files that are there already: "skip", "replace" or "both"
	// Each says it for single ones, by the name below the folder “to”.
	Each map[string]string `json:"each,omitempty"`
	// Name is of the archive that "pack" makes, or of a folder that "unpack" makes first. Its end
	// says which kind of archive is made: .zip, .7z, .tar, .tar.gz, .tar.xz or .tar.zst.
	Name   string  `json:"name,omitempty"`
	Rights *Rights `json:"rights,omitempty"` // for "rights"
	// Only these are unpacked, with all that is in them. Inside is the folder in the archive that
	// they are in: it isn't made.
	Only   []string `json:"only,omitempty"`
	Inside string   `json:"inside,omitempty"`
	// For "twins": smaller files are left out. Empty ones always are.
	Least int64 `json:"least_bytes,omitempty"`
}

const (
	most     = 5000 // entries in a list
	remember = 60   // jobs that have ended
	nobody   = 99
	users    = 100
)

// Manager does it.
type Manager struct {
	Root string // "/mnt"
	// Shares is the folder in Root in which all shares are together.
	Shares string
	Log    func(string)

	mu     sync.Mutex
	jobs   []*Job
	next   int
	active bool
	open   map[int]use // what is in use now
	uses   int
	finds  []*find
	found  int
	small  thumbs
	left   int // storage is being stopped, so nothing new begins
}

type use struct {
	paths []string
	stop  context.CancelCauseFunc
	done  chan struct{}
}

var (
	errLeft  = errors.New("storage is being stopped")
	errStop  = errors.New("stopped")
	errLink  = errors.New("a part of this path is a link. Open the folder that it leads to")
	ErrThere = errors.New("there is already something with this name")
)

// say puts an error into words.
func say(err error) error {
	var e syscall.Errno
	if errors.As(err, &e) {
		switch e {
		case unix.ELOOP:
			return errLink
		case unix.ENOENT:
			return errors.New("it isn't there any more")
		case unix.ENOSPC, unix.EDQUOT:
			return errors.New("there is no room left")
		case unix.EROFS:
			return errors.New("it can only be read there")
		case unix.ENOTDIR:
			return errors.New("it isn't a folder")
		case unix.ENOTEMPTY, unix.EEXIST:
			return ErrThere
		case unix.ENAMETOOLONG:
			return errors.New("the name is too long")
		case unix.EINVAL:
			return errors.New("this filesystem doesn't allow it")
		}
	}
	return err
}

// Clean checks a path and gives it without Root. "" is Root itself.
func (m *Manager) Clean(p string) (string, error) {
	if strings.ContainsRune(p, 0) || len(p) > 4096 {
		return "", errors.New("this isn't a path")
	}
	p = path.Clean("/" + p)
	if p == m.Root {
		return "", nil
	}
	in, ok := strings.CutPrefix(p, m.Root+"/")
	if !ok {
		return "", fmt.Errorf("only what is below %s can be used", m.Root)
	}
	if _, rest := parts(in); len(rest) > 0 && strings.HasPrefix(rest[0], ".arknas") {
		return "", errors.New("this folder belongs to the system")
	}
	return in, nil
}

// parts splits a path into the place where a disk, pool or the shares are, and what is in it.
// Other drives are one folder further down.
func parts(in string) (place, rest []string) {
	if in == "" {
		return nil, nil
	}
	all := strings.Split(in, "/")
	n := 1
	if all[0] == "disks" {
		n = min(2, len(all))
	}
	return all[:n], all[n:]
}

// many says whether only places are in this folder, and no files.
func many(in string) bool { return in == "" || in == "disks" }

func validName(n string) error {
	if n == "" || n == "." || n == ".." || strings.ContainsAny(n, "/\x00") || len(n) > 255 {
		return fmt.Errorf("%q can't be a name", n)
	}
	return nil
}

// get opens a path from Clean.
func (m *Manager) get(in string, flags int) (*os.File, error) {
	r, err := os.Open(m.Root)
	if err != nil {
		return nil, err
	}
	if in == "" {
		return r, nil
	}
	defer r.Close()
	f, err := at(int(r.Fd()), in, flags|unix.O_NONBLOCK)
	if err != nil {
		return nil, say(err)
	}
	return f, nil
}

func (m *Manager) folder(in string) (*os.File, error) {
	f, err := m.get(in, unix.O_RDONLY|unix.O_DIRECTORY)
	if err == nil && !many(in) && !m.mounted(in) {
		f.Close()
		return nil, errors.New("this disk or pool isn't open")
	}
	return f, err
}

// mounted says whether the disk or pool of a path is there. Else the files would be in memory.
func (m *Manager) mounted(in string) bool {
	if loose {
		return true
	}
	place, _ := parts(in)
	var a, b unix.Stat_t
	return unix.Lstat(m.Root, &a) == nil && unix.Lstat(m.Root+"/"+path.Join(place...), &b) == nil && a.Dev != b.Dev
}

var loose bool // in tests nothing is mounted

type stat struct {
	Mode, Uid, Gid uint32
	Size           int64
	Dev, Ino       uint64
	Time           time.Time
}

func of(u *unix.Stat_t) stat {
	return stat{uint32(u.Mode), u.Uid, u.Gid, u.Size, uint64(u.Dev), u.Ino, time.Unix(u.Mtim.Unix())}
}

func (s stat) kind() string { return kind(s.Mode) }

// lstat looks at something in a folder, and at a link itself.
func lstat(d *os.File, name string) (stat, error) {
	var u unix.Stat_t
	err := unix.Fstatat(int(d.Fd()), name, &u, unix.AT_SYMLINK_NOFOLLOW)
	return of(&u), err
}

func fstat(f *os.File) (stat, error) {
	var u unix.Stat_t
	err := unix.Fstat(int(f.Fd()), &u)
	return of(&u), err
}

func kind(mode uint32) string {
	switch mode & unix.S_IFMT {
	case unix.S_IFDIR:
		return "folder"
	case unix.S_IFREG:
		return "file"
	case unix.S_IFLNK:
		return "link"
	}
	return "other"
}

// people gives numbers their names.
func people(file string) map[uint32]string {
	out := map[uint32]string{}
	b, _ := os.ReadFile(file)
	for l := range strings.Lines(string(b)) {
		if w := strings.SplitN(l, ":", 4); len(w) > 3 {
			if n, err := strconv.ParseUint(w[2], 10, 32); err == nil && out[uint32(n)] == "" {
				out[uint32(n)] = w[0]
			}
		}
	}
	return out
}

// Folders lists only the names of folders. Links aren't followed, so they aren't in the list.
func (m *Manager) Folders(ctx context.Context, p string) (*Folders, error) {
	in, err := m.Clean(p)
	if err != nil {
		return nil, err
	}
	_, done, err := m.begin(ctx, in)
	if err != nil {
		return nil, err
	}
	defer done()
	d, err := m.folder(in)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	es, err := d.ReadDir(-1) // the kind is in the list itself, so nothing else is read
	if err != nil {
		return nil, say(err)
	}
	v := &Folders{Path: path.Join(m.Root, in), Here: []string{}}
	if in != "" {
		v.Up = path.Dir(v.Path)
	}
	for _, e := range es {
		n := e.Name()
		if !e.IsDir() || many(in) && (strings.HasPrefix(n, ".") || !m.mounted(path.Join(in, n)) && !(in == "" && many(n) && m.some(n))) {
			continue
		}
		if _, rest := parts(in); len(rest) == 0 && strings.HasPrefix(n, ".arknas") {
			continue
		}
		v.Here = append(v.Here, n)
	}
	slices.SortFunc(v.Here, func(a, b string) int {
		return cmp.Or(strings.Compare(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
	})
	if n := len(v.Here) - 2000; n > 0 {
		v.Here, v.More = v.Here[:2000], n
	}
	return v, nil
}

// List shows a folder.
func (m *Manager) List(ctx context.Context, p string) (*View, error) {
	in, err := m.Clean(p)
	if err != nil {
		return nil, err
	}
	_, done, err := m.begin(ctx, in)
	if err != nil {
		return nil, err
	}
	defer done()
	d, err := m.folder(in)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	names, err := d.Readdirnames(-1)
	if err != nil {
		return nil, say(err)
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(strings.Compare(strings.ToLower(a), strings.ToLower(b)), strings.Compare(a, b))
	})
	v := &View{Path: path.Join(m.Root, in), Entries: []Entry{}}
	us, gs := people("/etc/passwd"), people("/etc/group")
	for _, n := range names {
		if many(in) && (strings.HasPrefix(n, ".") || !m.mounted(path.Join(in, n)) && !(in == "" && many(n) && m.some(n))) {
			continue
		}
		if _, rest := parts(in); len(rest) == 0 && strings.HasPrefix(n, ".arknas") {
			continue
		}
		if len(v.Entries) >= most {
			v.More++
			continue
		}
		s, err := lstat(d, n)
		if err != nil {
			continue // it was removed just now
		}
		e := entry(d, n, s, us, gs)
		e.Share = many(in) || in == m.Shares
		if e.Kind == "file" && (in == m.Shares || strings.HasPrefix(in, m.Shares+"/")) && len(names) <= 1000 {
			b := make([]byte, 4096)
			if k, err := unix.Lgetxattr(path.Join(m.Root, in, n), "user.mergerfs.basepath", b); err == nil && k > 0 {
				e.On = path.Base(string(b[:k]))
			}
		}
		v.Entries = append(v.Entries, e)
	}
	var f unix.Statfs_t
	if !many(in) && unix.Fstatfs(int(d.Fd()), &f) == nil {
		v.Free = uint64(f.Bavail) * uint64(f.Bsize)
	}
	return v, nil
}

func entry(d *os.File, n string, s stat, us, gs map[uint32]string) Entry {
	e := Entry{Name: n, Kind: s.kind(), Bytes: s.Size, Time: s.Time.UTC(), Owner: name(us, s.Uid), Group: name(gs, s.Gid), Mode: fs.FileMode(s.Mode & 0o777).String()[1:]}
	switch e.Kind {
	case "link":
		b := make([]byte, 4096)
		if k, err := unix.Readlinkat(int(d.Fd()), n, b); err == nil {
			e.To = string(b[:k])
		}
	case "folder":
		e.Bytes = 0
	}
	return e
}

func name(all map[uint32]string, id uint32) string {
	return cmp.Or(all[id], strconv.Itoa(int(id)))
}

// begin notes that paths are used, so that storage can be stopped. ctx ends when that happens.
func (m *Manager) begin(ctx context.Context, paths ...string) (context.Context, func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.left > 0 {
		return nil, nil, errLeft
	}
	ctx, stop := context.WithCancelCause(ctx)
	if m.open == nil {
		m.open = map[int]use{}
	}
	m.uses++
	id, u := m.uses, use{paths, stop, make(chan struct{})}
	m.open[id] = u
	return ctx, func() {
		stop(nil)
		m.mu.Lock()
		delete(m.open, id)
		m.mu.Unlock()
		close(u.done)
	}, nil
}

// Leave ends everything that uses some folders. Nothing new begins until what it returns is
// called.
func (m *Manager) Leave(folders []string) (func(), error) {
	hits := func(p string) bool {
		p = path.Join(m.Root, p)
		return p == m.Root || slices.ContainsFunc(folders, func(f string) bool {
			return p == f || strings.HasPrefix(p, f+"/") || strings.HasPrefix(f, p+"/")
		}) || strings.HasPrefix(p+"/", path.Join(m.Root, m.Shares)+"/") // it shows all of them
	}
	m.mu.Lock()
	m.left++
	var wait []chan struct{}
	for _, u := range m.open {
		if slices.ContainsFunc(u.paths, hits) {
			u.stop(errLeft)
			wait = append(wait, u.done)
		}
	}
	m.mu.Unlock()
	back := sync.OnceFunc(func() {
		m.mu.Lock()
		m.left--
		m.mu.Unlock()
		go m.work()
	})
	late := time.After(30 * time.Second)
	for _, c := range wait {
		select {
		case <-c:
		case <-late:
			back()
			return nil, errors.New("files are still being copied, and it doesn't end")
		}
	}
	return back, nil
}

// File is an open one, to be read.
type File struct {
	*os.File
	Size int64
	Time time.Time
	ctx  context.Context
	done func()
}

func (f *File) Read(b []byte) (int, error) {
	if f.ctx.Err() != nil {
		return 0, context.Cause(f.ctx)
	}
	return f.File.Read(b)
}

// Close lets go of it.
func (f *File) Close() error { err := f.File.Close(); f.done(); return err }

// Open opens a file.
func (m *Manager) Open(ctx context.Context, p string) (*File, error) {
	in, err := m.Clean(p)
	if err != nil {
		return nil, err
	}
	ctx, done, err := m.begin(ctx, in)
	if err != nil {
		return nil, err
	}
	f, err := m.get(in, unix.O_RDONLY)
	if err == nil {
		var i fs.FileInfo
		if i, err = f.Stat(); err == nil && !i.Mode().IsRegular() {
			err = errors.New("it isn't a file")
		}
		if err == nil {
			return &File{f, i.Size(), i.ModTime(), ctx, done}, nil
		}
		f.Close()
	}
	done()
	return nil, err
}

// MakeFolder makes a new one in the folder p.
func (m *Manager) MakeFolder(ctx context.Context, p, name string) error {
	in, err := m.Clean(p)
	if err == nil {
		err = errors.Join(validName(name), m.inside(in))
	}
	if err != nil {
		return err
	}
	_, done, err := m.begin(ctx, in)
	if err != nil {
		return err
	}
	defer done()
	d, err := m.folder(in)
	if err != nil {
		return err
	}
	defer d.Close()
	return say(mkdir(d, name, nobody, users, 0o777))
}

// some says whether one of the places in a folder is there.
func (m *Manager) some(in string) bool {
	all, _ := os.ReadDir(m.Root + "/" + in)
	return slices.ContainsFunc(all, func(e os.DirEntry) bool { return m.mounted(in + "/" + e.Name()) })
}

// inside refuses places where only shares and disks are.
func (m *Manager) inside(in string) error {
	if many(in) || in == "." {
		return errors.New("only disks and pools are here")
	}
	if in == m.Shares {
		return errors.New("only shares are here. Make them on the page Shares")
	}
	return nil
}

func mkdir(d *os.File, name string, uid, gid int, mode uint32) error {
	if err := unix.Mkdirat(int(d.Fd()), name, 0o700); err != nil {
		return err
	}
	f, err := at(int(d.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return err
	}
	defer f.Close()
	f.Chown(uid, gid) // not every filesystem has owners
	return f.Chmod(os.FileMode(mode))
}

// Rename gives a file or folder another name.
func (m *Manager) Rename(ctx context.Context, p, name string) error {
	in, err := m.Clean(p)
	if err == nil {
		err = errors.Join(validName(name), m.loose(in))
	}
	if err != nil {
		return err
	}
	_, done, err := m.begin(ctx, in)
	if err != nil {
		return err
	}
	defer done()
	d, err := m.folder(path.Dir(in))
	if err != nil {
		return err
	}
	defer d.Close()
	// On some filesystems, such as of Windows, a and A are the same.
	a, err := lstat(d, path.Base(in))
	if err != nil {
		return say(err)
	}
	if b, err := lstat(d, name); err == nil && (a.Ino != b.Ino || a.Dev != b.Dev) {
		return ErrThere
	}
	return say(unix.Renameat(int(d.Fd()), path.Base(in), int(d.Fd()), name))
}

// loose refuses to take away shares and disks.
func (m *Manager) loose(in string) error {
	if _, rest := parts(in); len(rest) == 0 {
		return errors.New("this is a whole disk or pool")
	}
	if path.Dir(in) == m.Shares {
		return errors.New("this is a share. Change or remove it on the page Shares")
	}
	return nil
}

// Put writes a file from r. It only takes its place when all of it is there.
func (m *Manager) Put(ctx context.Context, p, clash string, r io.Reader) (name string, err error) {
	in, err := m.Clean(p)
	if err == nil {
		err = errors.Join(m.inside(path.Dir(in)), validName(path.Base(in)))
	}
	if err != nil {
		return "", err
	}
	ctx, done, err := m.begin(ctx, in)
	if err != nil {
		return "", err
	}
	defer done()
	d, err := m.folder(path.Dir(in))
	if err != nil {
		return "", err
	}
	defer d.Close()
	name = path.Base(in)
	uid, gid, mode := uint32(nobody), uint32(users), uint32(0o666)
	if s, err := lstat(d, name); err == nil {
		switch {
		case clash == "both":
			name = another(d, name)
		case clash != "replace" || s.kind() != "file":
			return "", ErrThere
		default:
			uid, gid, mode = s.Uid, s.Gid, s.Mode&0o7777
		}
	}
	t, tmp, err := part(d)
	if err != nil {
		return "", say(err)
	}
	defer func() {
		t.Close()
		if err != nil {
			unix.Unlinkat(int(d.Fd()), tmp, 0)
		}
	}()
	b := make([]byte, 1<<20)
	for {
		n, e := r.Read(b)
		if n > 0 {
			if _, err = t.Write(b[:n]); err != nil {
				return "", say(err)
			}
		}
		if ctx.Err() != nil {
			return "", context.Cause(ctx)
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return "", fmt.Errorf("it didn't arrive completely: %w", e)
		}
	}
	t.Chown(int(uid), int(gid))
	if err = errors.Join(unix.Fchmod(int(t.Fd()), mode), t.Sync()); err != nil {
		return "", say(err)
	}
	return name, say(unix.Renameat(int(d.Fd()), tmp, int(d.Fd()), name))
}

// another finds a free name: "a (2).txt".
func another(d *os.File, name string) string {
	ext := path.Ext(name)
	if len(ext) == len(name) || len(ext) > 10 {
		ext = ""
	}
	base := strings.TrimSuffix(name, ext)
	for i := 2; ; i++ {
		n := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if _, err := lstat(d, n); err != nil {
			return n
		}
	}
}
