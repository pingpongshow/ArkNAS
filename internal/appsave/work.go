package appsave

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/docker"
	"arrayinspect/internal/task"
)

// Tar packs and unpacks folders.
type Tar interface {
	// Pack writes a folder or file to another file. note says what wasn't perfect.
	Pack(ctx context.Context, from, to string, skip []string, moved func(int64)) (bytes int64, sum, note string, err error)
	// Check reads a file once more.
	Check(ctx context.Context, file, sum string) error
	// Unpack writes into an empty folder.
	Unpack(ctx context.Context, file, sum, into string, moved func(int64)) error
}

// errLeft ends a backup because its storage is being closed.
var errLeft = errors.New("its storage was closed")

// begin makes sure that only one thing is done at a time, and that it can be ended.
func (m *Manager) begin(ctx context.Context) (context.Context, func(), error) {
	if !m.busy.TryLock() {
		return nil, nil, errors.New("a backup is being made or brought back already")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.held > 0 {
		m.busy.Unlock()
		return nil, nil, errors.New("storage is being closed")
	}
	c, stop := context.WithCancelCause(ctx)
	over := make(chan struct{})
	m.stop, m.over = stop, over
	return c, func() {
		m.mu.Lock()
		m.stop, m.over = nil, nil
		m.mu.Unlock()
		stop(nil)
		close(over)
		m.busy.Unlock()
	}, nil
}

// In says whether backups are kept, or folders of containers are, in one of these folders.
func (m *Manager) In(folders []string) bool {
	s := m.Settings()
	return slices.ContainsFunc(append([]string{s.To}, s.Also...), func(a string) bool {
		return a != "" && slices.ContainsFunc(folders, func(f string) bool { return within(a, f) })
	})
}

// Leave ends what is being done, because storage is being closed. Nothing begins until the
// returned function is called.
func (m *Manager) Leave() (func(), error) {
	m.mu.Lock()
	m.held++
	stop, over := m.stop, m.over
	m.mu.Unlock()
	back := func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.held--
	}
	if stop != nil {
		stop(errLeft)
		select {
		case <-over:
		case <-time.After(30 * time.Second):
			back()
			return nil, errors.New("a backup of containers is being made, and it doesn't end")
		}
	}
	return back, nil
}

// bunch is what has to be stopped at the same time.
type bunch struct {
	units []docker.Unit
	parts []string
}

// bunches puts units together that share a folder or a network, or belong together, such as
// an app and its database, and gives each folder to exactly one of them. They are stopped
// before any of their folders is saved, and started again together.
func bunches(s Settings, us []docker.Unit) (out []bunch) {
	home := map[string]int{} // number of the bunch, by unit
	all := make([]*bunch, len(us))
	takes := make([][]string, len(us))
	for i, u := range us {
		all[i], home[u.Name] = &bunch{units: []docker.Unit{u}}, i
		if x := s.takes(u); x.In {
			for _, f := range x.Folders {
				if f.In {
					takes[i] = append(takes[i], f.Path)
				}
			}
		}
	}
	join := func(a, b string) {
		i, j := home[a], home[b]
		if i == j {
			return
		}
		for _, u := range all[j].units {
			home[u.Name] = i
		}
		all[i].units = append(all[i].units, all[j].units...)
		all[j] = nil
	}
	for i, u := range us {
		for _, t := range slices.Concat(u.Through, u.With) {
			if _, ok := home[t]; ok {
				join(t, u.Name)
			}
		}
		// A container that writes to a folder has to be stopped, also if it isn't backed up itself.
		for _, f := range takes[i] {
			for _, o := range us {
				if o.Name != u.Name && slices.ContainsFunc(o.Folders, func(g string) bool {
					return within(everywhere(f), everywhere(g)) && s.inside(g) || within(everywhere(g), everywhere(f))
				}) {
					join(u.Name, o.Name)
				}
			}
		}
	}
	for i, u := range us {
		b := all[home[u.Name]]
		b.parts = append(b.parts, takes[i]...)
	}
	for _, b := range all {
		if b == nil {
			continue
		}
		slices.Sort(b.parts)
		var few []string
		for _, f := range b.parts { // what is below another one is in that already
			if !slices.ContainsFunc(few, func(g string) bool { return within(everywhere(f), everywhere(g)) }) {
				few = append(few, f)
			}
		}
		b.parts = few
		if slices.ContainsFunc(b.units, func(u docker.Unit) bool { return s.takes(u).In }) {
			out = append(out, *b)
		}
	}
	return out
}

var odd = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)

// Make makes a backup.
func (m *Manager) Make(ctx context.Context, plan bool, step task.Step) (err error) {
	r := Last{Began: m.Now(), Plan: plan}
	defer func() {
		r.Ended = m.Now()
		if err != nil {
			r.Error = err.Error()
		}
		m.mu.Lock()
		m.last = &r
		m.mu.Unlock()
		if m.Told != nil && ctx.Err() == nil { // otherwise somebody ended it, or it goes on later
			m.Told(r)
		}
	}()
	c, end, err := m.begin(ctx)
	if err != nil {
		return err
	}
	defer end()
	r.ID, r.Notes, err = m.make(c, step)
	if errors.Is(context.Cause(c), errLeft) {
		return errLeft
	}
	return err
}

func (m *Manager) make(ctx context.Context, step task.Step) (id string, notes []string, err error) {
	s := m.Settings()
	if s.To == "" {
		return "", nil, errors.New("choose a folder for the backups first")
	}
	if err := m.Boxes.Ready(s.To); err != nil {
		return "", nil, err
	}
	us, err := m.Boxes.Units(ctx)
	if err != nil {
		return "", nil, err
	}
	bs := bunches(s, us)
	if len(bs) == 0 && !s.Server {
		return "", nil, errors.New("there is nothing to back up")
	}
	if err := straight(s.To); err != nil {
		return "", nil, err
	}
	if err := os.MkdirAll(s.To, 0o700); err != nil {
		return "", nil, err
	}
	sweep(s.To)
	now := m.Now()
	b := Backup{ID: now.Format("2006-01-02_150405"), Made: now.UTC().Truncate(time.Second), Version: format, Units: []Saved{}, Parts: []Part{}}
	dir := filepath.Join(s.To, b.ID+unready)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", nil, err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(dir)
		}
	}()
	total := 0
	for _, x := range bs {
		total += len(x.parts)
	}
	for _, x := range bs {
		var names, stops []string
		for _, u := range x.units {
			names = append(names, u.Title)
			if u.Runs && !slices.Contains(s.Run, u.Name) && len(x.parts) > 0 {
				stops = append(stops, u.Name)
			}
		}
		title, from := strings.Join(names, ", "), len(b.Parts)
		work := func() error {
			step("Stopping "+title, int64(len(b.Parts)), int64(total))
			release, err := m.Boxes.Hold(ctx, stops)
			if err != nil {
				return err
			}
			defer release()
			for _, f := range x.parts {
				n := len(b.Parts)
				p := Part{Path: f, File: fmt.Sprintf("%03d-%.60s.tar.zst", n+1, strings.Trim(odd.ReplaceAllString(path.Base(f), "_"), "_")+"_")}
				p.File = strings.Replace(p.File, "_.tar", ".tar", 1)
				if !parts.MatchString(p.File) {
					p.File = fmt.Sprintf("%03d-folder.tar.zst", n+1)
				}
				if err := m.Boxes.Ready(f); err != nil {
					return err
				}
				if err := straight(f); err != nil {
					return err
				}
				if i, err := os.Lstat(f); os.IsNotExist(err) {
					notes = append(notes, f+" isn't there, so it's not in the backup")
					continue
				} else if err == nil && i.Mode()&os.ModeSymlink != 0 {
					notes = append(notes, f+" is a link, and only the link is in the backup")
				}
				note := ""
				last := time.Time{}
				p.Bytes, p.Sum, note, err = m.Tar.Pack(ctx, f, filepath.Join(dir, p.File), s.Skip, func(d int64) {
					if time.Since(last) > 500*time.Millisecond {
						last = time.Now()
						step(fmt.Sprintf("Saving %s (%d MB so far)", f, d/1e6), int64(n), int64(total))
					}
				})
				if err != nil {
					return fmt.Errorf("%s can't be saved: %w", f, err)
				}
				if note != "" {
					notes = append(notes, f+": "+note)
				}
				b.Parts = append(b.Parts, p)
				b.Bytes += p.Bytes
			}
			return nil
		}
		if len(x.parts) > 0 {
			if err := work(); err != nil {
				return "", notes, err
			}
		}
		for _, u := range x.units {
			if !s.takes(u).In {
				continue
			}
			v := Saved{Name: u.Name, Title: u.Title, Files: m.Boxes.Files(u.Name), Parts: []int{}}
			for i := from; i < len(b.Parts); i++ {
				if slices.ContainsFunc(u.Folders, func(f string) bool { return within(everywhere(f), everywhere(b.Parts[i].Path)) }) {
					v.Parts = append(v.Parts, i)
				}
			}
			b.Units = append(b.Units, v)
		}
	}
	if s.Server && m.Server != nil {
		step("Saving the server's settings", int64(total), int64(total))
		n, c, err := m.Server()
		if err == nil {
			b.Server, b.Bytes = filepath.Base(n), b.Bytes+int64(len(c))
			err = put(filepath.Join(dir, b.Server), c)
		}
		if err != nil {
			return "", notes, fmt.Errorf("the server's settings can't be saved: %w", err)
		}
	}
	// The containers run again. Now everything is read once more, because a copy that can't be
	// read is none.
	for i, p := range b.Parts {
		step("Checking "+p.Path, int64(i), int64(len(b.Parts)))
		if err := m.Tar.Check(ctx, filepath.Join(dir, p.File), p.Sum); err != nil {
			return "", notes, fmt.Errorf("the copy of %s isn't as it was written: %w", p.Path, err)
		}
	}
	b.Notes = notes
	j, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return "", notes, err
	}
	if err := put(filepath.Join(dir, index), j); err != nil {
		return "", notes, err
	}
	if err := ctx.Err(); err != nil {
		return "", notes, err
	}
	if err := os.Rename(dir, filepath.Join(s.To, b.ID)); err != nil {
		return "", notes, err
	}
	// Only now is there a new good one, so an old one can go.
	if l, e := list(s.To); e == nil {
		for _, o := range l[min(len(l), s.Keep):] {
			if e := os.RemoveAll(filepath.Join(s.To, o.ID)); e != nil {
				notes = append(notes, "the old backup "+o.ID+" can't be removed: "+e.Error())
			}
		}
	}
	return b.ID, notes, nil
}

// sweep removes what an interruption left behind.
func sweep(to string) {
	ds, _ := os.ReadDir(to)
	for _, d := range ds {
		if n, ok := strings.CutSuffix(d.Name(), unready); ok && ids.MatchString(n) && d.IsDir() {
			os.RemoveAll(filepath.Join(to, d.Name()))
		}
	}
}

func put(f string, b []byte) error {
	o, err := os.OpenFile(f, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = o.Write(b)
	return errors.Join(err, o.Sync(), o.Close())
}

// straight refuses a folder that a link leads to from elsewhere. Containers can make links in
// their folders, and we could be led to the system's own files by one.
func straight(p string) error {
	for d := path.Dir(p); d != "/" && d != "/mnt"; d = path.Dir(d) {
		if i, err := os.Lstat(d); err == nil && i.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s is a link, so %s isn't used", d, p)
		}
	}
	return nil
}

// Remove deletes a backup.
func (m *Manager) Remove(id string) error {
	if !m.busy.TryLock() {
		return errors.New("a backup is being made or brought back right now")
	}
	defer m.busy.Unlock()
	to := m.Settings().To
	if to == "" || !ids.MatchString(id) {
		return errors.New("there is no such backup")
	}
	if err := m.Boxes.Ready(to); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(to, id, index)); err != nil {
		return errors.New("there is no such backup")
	}
	// Without this file it isn't one any more, also if the rest takes long or is interrupted.
	dead := filepath.Join(to, id+unready)
	if err := os.Rename(filepath.Join(to, id), dead); err != nil {
		return err
	}
	return os.RemoveAll(dead)
}

// Wish says what is brought back.
type Wish struct {
	ID   string `json:"id"`
	Unit string `json:"unit"`
	By   string `json:"by,omitempty"`
}

// Restore puts the folders of one container or group back. What is there now is put aside,
// next to it, and stays until somebody removes it.
func (m *Manager) Restore(ctx context.Context, w Wish, step task.Step) error {
	c, end, err := m.begin(ctx)
	if err != nil {
		return err
	}
	defer end()
	err = m.restore(c, w, step)
	if errors.Is(context.Cause(c), errLeft) {
		return errLeft
	}
	return err
}

func (m *Manager) restore(ctx context.Context, w Wish, step task.Step) error {
	s := m.Settings()
	if err := m.Boxes.Ready(s.To); err != nil {
		return err
	}
	b, err := read(s.To, w.ID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(b.Units, func(u Saved) bool { return u.Name == w.Unit })
	if i < 0 {
		return errors.New("it isn't in this backup")
	}
	u := b.Units[i]
	us, err := m.Boxes.Units(ctx)
	if err != nil {
		return err
	}
	// First everything is unpacked next to its place, while the containers still run.
	type place struct{ path, ready, old string }
	var ps []place
	mark := ".arknas-" + b.ID
	defer func() {
		for _, p := range ps {
			os.RemoveAll(p.ready)
		}
	}()
	for k, n := range u.Parts {
		x := b.Parts[n]
		if err := m.Boxes.Ready(x.Path); err != nil {
			return err
		}
		if err := straight(x.Path); err != nil {
			return err
		}
		dir := path.Dir(x.Path)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		p := place{x.Path, path.Join(dir, mark+"-"+fmt.Sprint(n)), x.Path + ".before-" + m.Now().Format("2006-01-02_150405")}
		os.RemoveAll(p.ready)
		if err := os.Mkdir(p.ready, 0o700); err != nil {
			return err
		}
		ps = append(ps, p)
		last := time.Time{}
		if err := m.Tar.Unpack(ctx, filepath.Join(s.To, b.ID, x.File), x.Sum, p.ready, func(d int64) {
			if time.Since(last) > 500*time.Millisecond {
				last = time.Now()
				step(fmt.Sprintf("Unpacking %s (%d MB so far)", x.Path, d/1e6), int64(k), int64(len(u.Parts)))
			}
		}); err != nil {
			return fmt.Errorf("%s can't be unpacked: %w. Nothing was changed", x.Path, err)
		}
		if _, err := os.Lstat(path.Join(p.ready, path.Base(x.Path))); err != nil {
			return fmt.Errorf("%s isn't in its file. Nothing was changed", x.Path)
		}
	}
	// Everybody who uses one of these folders has to let go of it.
	var stops []string
	for _, o := range us {
		if o.Runs && (o.Name == u.Name || slices.ContainsFunc(o.Folders, func(f string) bool {
			return slices.ContainsFunc(ps, func(p place) bool {
				return within(everywhere(f), everywhere(p.path)) || within(everywhere(p.path), everywhere(f))
			})
		})) {
			stops = append(stops, o.Name)
		}
	}
	for _, o := range us { // and those that use their network
		if o.Runs && !slices.Contains(stops, o.Name) && slices.ContainsFunc(o.Through, func(t string) bool { return slices.Contains(stops, t) }) {
			stops = append(stops, o.Name)
		}
	}
	step("Putting the folders in their place", 0, 0)
	release, err := m.Boxes.Hold(ctx, stops)
	if err != nil {
		return err
	}
	for k, p := range ps {
		_, e := os.Lstat(p.path)
		if e == nil {
			err = os.Rename(p.path, p.old)
		}
		if err == nil {
			err = os.Rename(path.Join(p.ready, path.Base(p.path)), p.path)
			if err != nil && e == nil {
				err = errors.Join(err, os.Rename(p.old, p.path))
			}
		}
		if err != nil { // the ones before it go back as well
			for _, q := range slices.Backward(ps[:k]) {
				os.Rename(q.path, path.Join(q.ready, path.Base(q.path)))
				if _, e := os.Lstat(q.old); e == nil {
					err = errors.Join(err, os.Rename(q.old, q.path))
				}
			}
			release()
			return err
		}
	}
	release()
	return m.Boxes.Again(context.WithoutCancel(ctx), u.Name, u.Files, w.By)
}
