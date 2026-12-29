package zfs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"arrayinspect/internal/mover"
)

// A folder becomes a dataset in such a way that one complete copy is in its place at any
// moment, also if the power fails:
//
//  1. A new dataset gets a hidden name next to the folder and the mark "new". ZFS doesn't
//     mount it by itself, and nobody sees it. Everything is copied into it, and compared.
//  2. When nothing was changed any more, it gets the folder's name. That does nothing yet.
//  3. With one change of its properties, ZFS is to mount it from now on, and the mark says
//     since when changes of the old folder may be missing in it. This is the moment at which
//     the dataset covers the folder, also after a start of the server, and under Unraid.
//  4. What was written to the old folder in the last moment is brought over, the old files
//     are removed, and then the mark.
//
// Whatever is found with the mark "new" was never seen by anyone and can go. What has a time
// in the mark goes on with the fourth step.
const (
	mark   = "arknas:folder"
	hidden = ".arknas-new-"
)

func fresh(name string) bool { return strings.HasPrefix(name[strings.LastIndex(name, "/")+1:], hidden) }

// Folder is one that could become a dataset.
type Folder struct {
	Name string `json:"name"`
	Why  string `json:"why,omitempty"` // why not
}

// Folders lists the folders directly in a dataset.
func (m *Manager) Folders(ctx context.Context, dataset string) ([]Folder, error) {
	d, err := m.find(ctx, dataset)
	if err != nil {
		return nil, err
	}
	if d.Where == "" || d.Where != filepath.Join(m.Root, d.Name) {
		return nil, fmt.Errorf("%s has no folder that could be read", dataset)
	}
	es, err := os.ReadDir(d.Where)
	if err != nil {
		return nil, err
	}
	out := []Folder{}
	for _, e := range es {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || other(d.Where, e.Name()) {
			continue
		}
		f := Folder{Name: e.Name()}
		if err := m.suits(d, e.Name()); err != nil {
			f.Why = err.Error()
		}
		out = append(out, f)
	}
	return out, nil
}

// other reports whether a folder is on another filesystem, so it's a dataset already.
func other(dir, name string) bool {
	var a, b syscall.Stat_t
	return syscall.Stat(dir, &a) == nil && syscall.Lstat(filepath.Join(dir, name), &b) == nil && a.Dev != b.Dev
}

func (m *Manager) suits(d Dataset, name string) error {
	if err := part(name); err != nil {
		return fmt.Errorf("a dataset can't have this name: %w", err)
	}
	if len(d.Name)+len(name)+30 > 200 {
		return errors.New("the name is too long")
	}
	if !strings.Contains(d.Name, "/") && strings.HasPrefix(name, "arknas") {
		return errors.New("it belongs to the system")
	}
	return nil
}

// resting refuses if a running program could see the folder under its old self.
func (m *Manager) resting(ctx context.Context, where string) error {
	us, err := m.Uses(ctx)
	if err != nil {
		return err
	}
	var who []string
	for _, u := range us {
		if u.Runs && slices.ContainsFunc(m.places(where), func(p string) bool { return within(u.Folder, p) || within(p, u.Folder) }) {
			who = append(who, u.Who)
		}
	}
	if len(who) > 0 {
		return fmt.Errorf("it's in use by %s. Stop that first", some(who))
	}
	return nil
}

var errHeld = errors.New("storage is being closed")

// begin lets only one folder be worked on, and lets Leave end that.
func (m *Manager) begin(ctx context.Context, name string) (context.Context, func(), error) {
	m.conv.Lock()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.held > 0 {
		m.conv.Unlock()
		return nil, nil, errHeld
	}
	ctx, end := context.WithCancel(ctx)
	m.now, m.end = name, end
	return ctx, func() {
		end()
		m.mu.Lock()
		m.now, m.end = "", nil
		m.mu.Unlock()
		m.conv.Unlock()
	}, nil
}

// Leave ends what is being done, because storage is being closed. Nothing begins until the
// returned function is called.
func (m *Manager) Leave() (func(), error) {
	m.mu.Lock()
	m.held++
	if m.end != nil {
		m.end()
	}
	m.mu.Unlock()
	back := func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.held--
	}
	for end := time.Now().Add(time.Minute); ; time.Sleep(100 * time.Millisecond) {
		if m.conv.TryLock() {
			m.conv.Unlock()
			return back, nil
		}
		if time.Now().After(end) {
			back()
			return nil, errors.New("a folder is being turned into a dataset, and it doesn't end")
		}
	}
}

// Convert turns a folder into a dataset with the same name and contents.
func (m *Manager) Convert(ctx context.Context, dataset, folder string, step func(text string, done, total int64)) error {
	name := dataset + "/" + folder
	if err := good(name); err != nil {
		return err
	}
	pool, _, _ := strings.Cut(dataset, "/")
	done, err := m.tidy(ctx, []string{pool}) // it may have been interrupted
	if err != nil {
		return err
	}
	if slices.Contains(done, name) {
		return nil
	}
	ctx, over, err := m.begin(ctx, name)
	if err != nil {
		return err
	}
	defer over()
	d, err := m.own(ctx, dataset)
	if err != nil {
		return err
	}
	from := filepath.Join(d.Where, folder)
	if d.Where == "" || d.Where != filepath.Join(m.Root, d.Name) {
		return fmt.Errorf("%s has no folder that could be read", dataset)
	}
	if err := m.suits(d, folder); err != nil {
		return err
	}
	if s, err := os.Lstat(from); err != nil {
		return fmt.Errorf("there is no folder %s in %s", folder, dataset)
	} else if !s.IsDir() {
		return fmt.Errorf("%s isn't a folder", folder)
	}
	if other(d.Where, folder) {
		return fmt.Errorf("%s is a dataset already", folder)
	}
	if err := m.resting(ctx, from); err != nil {
		return err
	}
	if err := m.quiet(from); err != nil {
		return err
	}
	step("Calculating its size", 0, 0)
	_, size, err := mover.Weigh(ctx, from)
	if err != nil {
		return err
	}
	if need := uint64(size) + uint64(size)/20 + 64<<20; need > d.Free {
		return fmt.Errorf("there isn't enough room: everything in it has to be there twice for a while, which needs %s, and %s are free", room(need), room(d.Free))
	}

	set, at := dataset+"/"+hidden+strconv.FormatInt(time.Now().Unix(), 36), filepath.Join(m.Temp, "new")
	if err := os.MkdirAll(at, 0o700); err != nil {
		return err
	}
	if _, err := m.Run(ctx, "zfs", "create", "-o", "canmount=noauto", "-o", "mountpoint="+at, "-o", "overlay=on", "-o", mark+"=new", set); err != nil {
		return err
	}
	last, seen := time.Time{}, false // seen: the dataset is in the folder's place
	defer func() {
		if !seen {
			if err := m.discard(context.WithoutCancel(ctx), set); err != nil {
				m.Log(fmt.Sprintf("what was copied of %s can't be removed: %v", name, err))
			}
		}
	}()
	if _, err := m.Run(ctx, "zfs", "mount", set); err != nil {
		return err
	}
	var copied int64
	step("Copying and comparing", 0, size)
	for turn, waited, ready := 0, 0, false; ; turn++ {
		// The time of a file comes from a clock that is some thousandths of a second behind.
		began := time.Now().Add(-20 * time.Millisecond)
		n, err := mover.Copy(ctx, from, at, last, func(b int64) { copied += b; step("Copying and comparing", min(copied, size), size) })
		if err != nil {
			return err
		}
		last = began
		open := m.writers(from)
		if n == 0 && len(open) == 0 {
			if ready {
				break
			}
			// What takes long is done before the last look, which is right after it.
			step("Putting the dataset in the folder's place", size, size)
			if err := m.prepare(ctx, set, name, from, at); err != nil {
				set = cmpName(m, ctx, set, name)
				return err
			}
			set, ready = name, true
			continue
		}
		if n == 0 {
			waited++
		}
		if waited > 30 {
			return fmt.Errorf("files in it are being written: %s. Try again when that has ended", some(open))
		}
		if turn > 200 {
			return errors.New("files in it are changed all the time. Stop what does that, and try again")
		}
		if turn > 0 {
			step("Waiting until nothing is written", size, size)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(2 * time.Second):
			}
		}
	}
	if err := m.swap(ctx, name, from, at, last); err != nil {
		return err
	}
	seen = true
	placed := time.Now()
	step("Removing the old files", size, size)
	if err := m.settle(ctx, name, from, last, placed); err != nil {
		// The folder is a dataset now. The rest is done later.
		m.unsettled.Store(true)
		m.Log(fmt.Sprintf("the old files of %s are still there, and take room. They are removed later: %v", name, err))
	}
	return nil
}

func room(n uint64) string {
	if n < 10_000_000_000 {
		return fmt.Sprintf("%d MB", n/1_000_000)
	}
	return fmt.Sprintf("%d GB", n/1_000_000_000)
}

// cmpName says under which of both names a dataset is found after a failure.
func cmpName(m *Manager, ctx context.Context, a, b string) string {
	if _, err := m.Run(context.WithoutCancel(ctx), "zfs", "list", "-H", "-o", "name", a); err == nil {
		return a
	}
	return b
}

func (m *Manager) writers(from string) (open []string) {
	for _, p := range m.places(from) {
		open = append(open, m.Files(p, true, "")...)
	}
	return open
}

// discard removes a copy that nobody saw.
func (m *Manager) discard(ctx context.Context, set string) error {
	out, err := m.Run(ctx, "zfs", "get", "-Hp", "-o", "value", mark+",canmount", set)
	if err != nil {
		return err
	}
	f := strings.Fields(out)
	if len(f) != 2 || f[0] != "new" || f[1] != "noauto" {
		return fmt.Errorf("%s isn't an unused copy", set)
	}
	if at := m.Mounted(set); at != "" {
		if _, err := m.Run(ctx, "umount", "-f", at); err != nil {
			return err
		}
	}
	_, err = m.Run(ctx, "zfs", "destroy", "-r", set)
	return err
}

// prepare gives the copy the folder's name. It isn't in its place yet, and as long as the
// mark says "new", it won't be after a start either.
func (m *Manager) prepare(ctx context.Context, set, name, from, at string) error {
	m.work.Lock()
	defer m.work.Unlock()
	ctx = context.WithoutCancel(ctx) // this takes only a moment
	if err := m.resting(ctx, from); err != nil {
		return err
	}
	for _, a := range [][]string{
		{"unmount", set},
		{"inherit", "mountpoint", set},
		{"rename", set, name},
	} {
		if _, err := m.Run(ctx, "zfs", a...); err != nil {
			return err
		}
	}
	_, err := m.Run(ctx, "mount", "-t", "zfs", "-o", "zfsutil", name, at)
	return err
}

// swap puts the copy in the folder's place.
func (m *Manager) swap(ctx context.Context, name, from, at string, last time.Time) error {
	m.work.Lock()
	defer m.work.Unlock()
	ctx = context.WithoutCancel(ctx)
	if _, err := m.Run(ctx, "zfs", "set", mark+"="+strconv.FormatInt(last.UnixNano(), 10), "canmount=on", name); err != nil {
		return err
	}
	// That took some tenths of a second. What was written meanwhile is brought along now.
	var err error
	if n := m.Mounted(name); n == at {
		if _, err = mover.Copy(ctx, from, at, last, nil); err == nil {
			_, err = m.Run(ctx, "umount", at)
		}
	}
	if err == nil {
		err = m.cover(ctx, name)
	}
	if err != nil {
		// As before. Nobody has written anything to the copy.
		_, e := m.Run(ctx, "zfs", "set", mark+"=new", "canmount=noauto", name)
		return errors.Join(err, e)
	}
	return nil
}

// cover mounts a dataset over the old folder, if that isn't done yet.
func (m *Manager) cover(ctx context.Context, name string) error {
	if m.Mounted(name) == filepath.Join(m.Root, name) {
		return nil
	}
	_, err := m.Run(ctx, "zfs", "mount", "-O", name)
	return err
}

// settle brings late changes over, and removes the old files below the dataset.
func (m *Manager) settle(ctx context.Context, name, from string, since, placed time.Time) error {
	under := filepath.Join(m.Temp, "under")
	if err := os.MkdirAll(under, 0o700); err != nil {
		return err
	}
	// Seen through another mount of the outer dataset alone, the old folder isn't covered.
	if _, err := m.Run(ctx, "mount", "--bind", filepath.Dir(from), under); err != nil {
		return err
	}
	defer func() {
		if _, err := m.Run(context.WithoutCancel(ctx), "umount", under); err != nil {
			m.Log(fmt.Sprint("after a folder became a dataset: ", err))
		}
	}()
	old := filepath.Join(under, filepath.Base(from))
	var a, b syscall.Stat_t
	if err := errors.Join(syscall.Lstat(old, &a), syscall.Lstat(from, &b)); err != nil {
		return err
	} else if a.Dev == b.Dev {
		return errors.New("the dataset isn't in the folder's place")
	}
	for i := 0; ; i++ { // who still writes to an old file has a moment to end
		open := m.Files(from, true, old)
		if len(open) == 0 {
			break
		}
		if i == 30 {
			return fmt.Errorf("somebody still writes to %s", some(open))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	brought, err := mover.Settle(ctx, old, from, since, placed)
	if len(brought) > 0 {
		m.Log(fmt.Sprintf("%s: written in the last moment, and brought over: %s", name, some(brought)))
	}
	if err != nil {
		return err
	}
	for _, p := range []string{"overlay", mark} {
		if _, err := m.Run(ctx, "zfs", "inherit", p, name); err != nil {
			return err
		}
	}
	return nil
}

// tidy goes on with what was interrupted, and returns the datasets that are finished now.
func (m *Manager) tidy(ctx context.Context, pools []string) (done []string, err error) {
	if len(pools) == 0 {
		return nil, nil
	}
	open, err := m.Look(ctx)
	if err != nil {
		return nil, err
	}
	pools = slices.DeleteFunc(slices.Clone(pools), func(p string) bool {
		return !slices.ContainsFunc(open, func(d Dataset) bool { return d.Name == p })
	})
	if len(pools) == 0 {
		return nil, nil
	}
	ctx, over, err := m.begin(ctx, "")
	if errors.Is(err, errHeld) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	defer over()
	out, err := m.Run(ctx, "zfs", append([]string{"get", "-H", "-r", "-t", "filesystem", "-s", "local", "-o", "name,value", mark}, pools...)...)
	if err != nil {
		return nil, err
	}
	m.unsettled.Store(false)
	for _, l := range strings.Split(out, "\n") {
		name, v, ok := strings.Cut(l, "\t")
		if !ok {
			continue
		}
		var e error
		if v == "new" {
			e = m.discard(ctx, name)
		} else if n, bad := strconv.ParseInt(v, 10, 64); bad != nil {
			continue
		} else {
			m.mu.Lock()
			m.now = name
			m.mu.Unlock()
			if e = m.cover(ctx, name); e == nil {
				e = m.settle(ctx, name, filepath.Join(m.Root, name), time.Unix(0, n), time.Unix(0, n))
			}
			done = append(done, name) // it's a dataset, even if old files are left
		}
		if e != nil {
			m.unsettled.Store(true)
			err = errors.Join(err, fmt.Errorf("%s: %w", name, e))
		}
	}
	return done, err
}
