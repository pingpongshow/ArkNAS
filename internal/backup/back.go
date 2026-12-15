package backup

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// VersionSeen is one that something can be brought back from.
type VersionSeen struct {
	Name    string    `json:"name"`
	Made    time.Time `json:"made"`
	Drive   string    `json:"drive,omitempty"` // its serial number
	On      string    `json:"on,omitempty"`    // and name
	Files   int64     `json:"files,omitempty"`
	Bytes   int64     `json:"bytes,omitempty"`
	Copied  int64     `json:"copied_bytes,omitempty"`
	Units   []Unit    `json:"units"`
	Notes   int       `json:"notes,omitempty"`
	Damaged int       `json:"damaged,omitempty"`
	Proved  time.Time `json:"proved,omitzero"`
}

// Versions are all of a job.
type Versions struct {
	Job    string        `json:"job"`
	List   []VersionSeen `json:"versions"`       // the newest first
	Away   []string      `json:"away,omitempty"` // drives that aren't connected
	Search bool          `json:"search"`         // names can be searched
}

// Item is something in a version.
type Item struct {
	Name  string    `json:"name"`
	Kind  string    `json:"kind"` // "folder", "file", "link" or "other"
	Bytes int64     `json:"bytes,omitempty"`
	Time  time.Time `json:"time,omitzero"`
}

// Items are what is in a folder of a version.
type Items struct {
	Path string `json:"path"`
	List []Item `json:"items"`
	More int    `json:"more,omitempty"`
}

// Found is a file that a search found, and the versions that have it.
type Found struct {
	Path  string   `json:"path"`
	In    []string `json:"in"` // the newest first. With several drives "version@serial"
	Drive string   `json:"drive,omitempty"`
}

// Wish is what is to be brought back.
type Wish struct {
	Version string   `json:"version"`
	Drive   string   `json:"drive,omitempty"`
	Paths   []string `json:"paths"` // such as "Photos/2024". None is everything
	// The folder into which it goes, or none: to its old place.
	To      string `json:"to,omitempty"`
	Replace bool   `json:"replace,omitempty"` // files that are different there
}

const mostItems = 5000

// around prepares what both reading and bringing back need.
func (m *Manager) around(id string) (*work, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.set.job(id)
	if j == nil {
		return nil, errors.New("this job isn't there any more")
	}
	if m.held > 0 {
		return nil, errLeft
	}
	return &work{m: m, job: *j, place: *m.set.place(j.Place), set: *m.set.set(j.Set), rules: m.set.Rules, run: &Run{}}, nil
}

// Versions lists those that can be reached now.
func (m *Manager) Versions(ctx context.Context, id string) (*Versions, error) {
	w, err := m.around(id)
	if err != nil {
		return nil, err
	}
	out := &Versions{Job: id, List: []VersionSeen{}, Search: w.place.local() || w.place.Kind == "pool" || w.place.Kind == "cloud"}
	switch w.place.Kind {
	case "server":
		out.List, err = w.serverVersions(ctx)
	case "cloud":
		out.List, err = w.cloudVersions(ctx)
	case "pool":
		out.List, err = w.poolVersions(ctx)
	default:
		m.mu.Lock()
		for _, d := range w.place.Drives {
			if !m.plugged[d.Serial] {
				out.Away = append(out.Away, d.Name)
			}
		}
		m.mu.Unlock()
		if w.place.Kind == "folder" {
			if why := m.Host.Ready(w.place.Path); why != "" {
				return nil, errors.New(why)
			}
		}
		err = w.each(ctx, func(dir, drive string) error {
			all, err := versions(dir)
			if err != nil {
				return err
			}
			serial := ""
			if i := slices.IndexFunc(w.place.Drives, func(d Drive) bool { return d.Name == drive }); i >= 0 {
				serial = w.place.Drives[i].Serial
			}
			for _, n := range all {
				v, err := ReadVersion(filepath.Join(dir, n))
				if err != nil {
					continue
				}
				t, _ := when(n)
				x := VersionSeen{Name: n, Made: t, Drive: serial, On: drive, Files: v.Files, Bytes: v.Bytes, Copied: v.Moved, Units: v.Units, Notes: len(v.Notes) + v.More, Damaged: len(v.Damaged), Proved: v.Proved}
				if x.Units == nil {
					x.Units = []Unit{}
				}
				out.List = append(out.List, x)
			}
			return nil
		})
		if errors.Is(err, errAway) {
			err = nil
		}
	}
	slices.SortStableFunc(out.List, func(a, b VersionSeen) int { return strings.Compare(b.Name, a.Name) })
	return out, err
}

// clean checks a path in a version. "" is the version itself.
func cleanPath(p string) (string, error) {
	p = strings.Trim(p, "/")
	if p == "" {
		return "", nil
	}
	if path.Clean(p) != p || p == ".." || strings.HasPrefix(p, "../") || strings.ContainsRune(p, 0) {
		return "", errors.New("this isn't a place in the backup")
	}
	return p, nil
}

// in finds the folder of a version, and lets f use it.
func (w *work) in(ctx context.Context, version, serial string, f func(dir string) error) error {
	if _, err := when(version); err != nil {
		return errors.New("there is no such version")
	}
	name, found := "", w.place.Kind == "folder"
	for _, d := range w.place.Drives {
		if d.Serial == serial || serial == "" && w.place.Kind == "drive" {
			name, found = d.Name, true
		}
	}
	if !found {
		return errors.New("this drive isn't part of the destination")
	}
	some := false
	err := w.each(ctx, func(dir, drive string) error {
		if drive != name {
			return nil
		}
		some = true
		at := filepath.Join(dir, version)
		if s, err := os.Lstat(at); err != nil || !s.IsDir() {
			return errors.New("this version isn't there any more")
		}
		return f(at)
	})
	if err == nil && !some {
		return errAway
	}
	return err
}

// inside finds something in a version, without following links.
func inside(dir, p string) (string, os.FileInfo, error) {
	at := dir
	var s os.FileInfo
	var err error
	for _, part := range append([]string{""}, strings.Split(p, "/")...) {
		at = filepath.Join(at, part)
		if s, err = os.Lstat(at); err != nil {
			return "", nil, errors.New("this isn't in the version")
		}
		if at != filepath.Join(dir, p) && !s.IsDir() {
			return "", nil, errors.New("this isn't in the version")
		}
	}
	return at, s, nil
}

// Browse lists a folder in a version.
func (m *Manager) Browse(ctx context.Context, id, version, serial, p string) (out *Items, err error) {
	w, err := m.around(id)
	if err != nil {
		return nil, err
	}
	if p, err = cleanPath(p); err != nil {
		return nil, err
	}
	out = &Items{Path: p, List: []Item{}}
	switch w.place.Kind {
	case "server":
		out.List, err = w.serverList(ctx, version, p)
	case "cloud":
		out.List, err = w.cloudList(ctx, version, p)
	case "pool":
		out.List, err = w.poolList(ctx, version, p)
	default:
		err = w.in(ctx, version, serial, func(dir string) (err error) {
			at, s, err := inside(dir, p)
			if err != nil {
				return err
			}
			if !s.IsDir() {
				return errors.New("this isn't a folder")
			}
			out.List, err = listItems(at, p == "")
			return err
		})
	}
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out.List, func(a, b Item) int {
		if (a.Kind == "folder") != (b.Kind == "folder") {
			return map[bool]int{true: -1, false: 1}[a.Kind == "folder"]
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	if n := len(out.List) - mostItems; n > 0 {
		out.List, out.More = out.List[:mostItems], n
	}
	return out, nil
}

func listItems(at string, top bool) ([]Item, error) {
	es, err := os.ReadDir(at)
	if err != nil {
		return nil, err
	}
	out := []Item{}
	for _, e := range es {
		if top && (strings.HasPrefix(e.Name(), "arknas-") || e.Name() == "BACKUP-MANIFEST.json") {
			continue
		}
		i, err := e.Info()
		if err != nil {
			continue
		}
		x := Item{Name: e.Name(), Kind: "file", Bytes: i.Size(), Time: i.ModTime().UTC()}
		switch {
		case i.IsDir():
			x.Kind, x.Bytes = "folder", 0
		case i.Mode()&os.ModeSymlink != 0:
			x.Kind = "link"
		case !i.Mode().IsRegular():
			x.Kind = "other"
		}
		out = append(out, x)
	}
	return out, nil
}

// Find looks for files by a part of their name, in all versions that can be reached.
func (m *Manager) Find(ctx context.Context, id, text string) (out []Found, more bool, err error) {
	w, err := m.around(id)
	if err != nil {
		return nil, false, err
	}
	text = strings.ToLower(strings.TrimSpace(text))
	if len(text) < 2 {
		return nil, false, errors.New("type at least two characters")
	}
	switch w.place.Kind {
	case "pool":
		return w.poolFind(ctx, text)
	case "cloud":
		return w.cloudFind(ctx, text)
	}
	at := map[string]int{}
	err = w.each(ctx, func(dir, drive string) error {
		serial := ""
		for _, d := range w.place.Drives {
			if d.Name == drive {
				serial = d.Serial
			}
		}
		all, err := versions(dir)
		if err != nil {
			return err
		}
		for _, v := range slices.Backward(all) {
			err := paths(ctx, filepath.Join(dir, v, listFile), func(p string) {
				if !strings.Contains(strings.ToLower(path.Base(p)), text) {
					return
				}
				key := serial + "\x00" + p
				i, ok := at[key]
				if !ok {
					if len(out) >= 300 {
						more = true
						return
					}
					i = len(out)
					at[key] = i
					out = append(out, Found{Path: p, Drive: serial})
				}
				out[i].In = append(out[i].In, v)
			})
			if err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		return nil
	})
	if out == nil {
		out = []Found{}
	}
	return out, more, err
}

// paths reads the list of a version.
func paths(ctx context.Context, file string, each func(string)) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
	if err != nil {
		return err
	}
	s := bufio.NewScanner(z)
	s.Buffer(make([]byte, 64<<10), 1<<20)
	for n := 0; s.Scan(); n++ {
		if n%4096 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		l := s.Text()
		odd := strings.HasPrefix(l, "\\")
		l = strings.TrimPrefix(l, "\\")
		if len(l) < 67 {
			continue
		}
		p := l[66:]
		if odd {
			p = strings.NewReplacer("\\\\", "\\", "\\n", "\n", "\\r", "\r").Replace(p)
		}
		each(p)
	}
	return s.Err()
}

// Fetch lets f read one file of a version.
func (m *Manager) Fetch(ctx context.Context, id, version, serial, p string, f func(name string, t time.Time, r io.ReadSeeker) error) error {
	w, err := m.around(id)
	if err != nil {
		return err
	}
	if p, err = cleanPath(p); err != nil {
		return err
	}
	switch w.place.Kind {
	case "pool":
		return w.poolFetch(ctx, version, p, f)
	case "cloud":
		return w.cloudFetch(ctx, version, p, f)
	}
	if !w.place.local() {
		return errors.New("bring it back into a folder first")
	}
	return w.in(ctx, version, serial, func(dir string) error {
		at, s, err := inside(dir, p)
		if err != nil {
			return err
		}
		if !s.Mode().IsRegular() {
			return errors.New("this isn't a file")
		}
		r, err := os.Open(at)
		if err != nil {
			return err
		}
		defer r.Close()
		return f(s.Name(), s.ModTime(), r)
	})
}

// goes says where a part of a version belongs.
func goes(x Wish, units []Unit, p string) (string, error) {
	// The names come from the backup, which somebody else may have changed.
	if p != "" && !filepath.IsLocal(p) {
		return "", fmt.Errorf("%q can't be a name in a backup", p)
	}
	if x.To != "" {
		return filepath.Join(x.To, p), nil
	}
	best := Unit{}
	for _, u := range units {
		if (p == u.Name || strings.HasPrefix(p, u.Name+"/")) && len(u.Name) >= len(best.Name) {
			best = u
		}
	}
	if best.Name == "" || !strings.HasPrefix(best.Of, "/mnt/") {
		return "", fmt.Errorf("%s has no old place here. Choose a folder for it", p)
	}
	if err := validFolder(best.Of); err != nil {
		return "", fmt.Errorf("the backup says that %s belongs to %q, which can't be. Choose a folder for it", p, best.Of)
	}
	return best.Of + strings.TrimPrefix(p, best.Name), nil
}

// Restore brings something back. It goes on when the page is closed.
func (m *Manager) Restore(ctx context.Context, id string, x Wish) error {
	w, err := m.around(id)
	if err != nil {
		return err
	}
	for i := range x.Paths {
		if x.Paths[i], err = cleanPath(x.Paths[i]); err != nil {
			return err
		}
	}
	if _, err := when(x.Version); err != nil {
		return errors.New("there is no such version")
	}
	if x.To != "" {
		x.To = strings.TrimRight(x.To, "/")
		if err := validFolder(x.To); err != nil {
			return err
		}
		if why := m.Host.Ready(x.To); why != "" {
			return errors.New(why)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.runs[id] != nil {
		return errors.New("this job is running. Wait for its end, or stop it")
	}
	c, stop := context.WithCancelCause(context.WithoutCancel(ctx))
	g := &going{job: id, place: w.place.ID, stop: stop, over: make(chan struct{}), what: "back", now: Now{Phase: "begins", Began: m.Now()}}
	m.runs[id] = g
	w.g, w.run = g, &Run{ID: newID(func(id string) bool { return slices.ContainsFunc(m.st.Runs, func(r Run) bool { return r.ID == id }) }), Job: id, Name: w.job.Name, Why: "hand", Began: m.Now().UTC(), Version: x.Version, Back: true}
	go func() {
		err := w.back(c, x)
		if err != nil && c.Err() != nil {
			err = context.Cause(c)
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		defer m.poke()
		r := w.run
		if r.Ended, r.State = m.Now().UTC(), "done"; err != nil {
			r.State, r.Error = "failed", err.Error()
			if errors.Is(err, errStopped) || waits(err) {
				r.State = "stopped"
			}
		} else {
			m.kept(id).Tried = true
		}
		m.st.Runs = append(m.st.Runs, *r)
		delete(m.runs, id)
		stop(nil)
		close(g.over)
		m.keepState()
		if m.Told != nil && (m.set.Rules.Tell == "all" || m.set.Rules.Tell == "problems" && (err != nil || len(r.Notes) > 0)) && !errors.Is(err, errStopped) {
			e := Event{Key: "backup back " + r.ID, Title: "Files of “" + r.Name + "” were brought back", Text: fmt.Sprintf("%d files", r.Files)}
			if err != nil {
				e.Title, e.Text, e.Bad = "Files of “"+r.Name+"” weren't brought back", err.Error(), true
			} else if len(r.Notes) > 0 {
				e.Bad, e.Text = true, strings.Join(r.Notes[:min(3, len(r.Notes))], ". ")
			}
			go m.Told(e)
		}
	}()
	return nil
}

func (w *work) back(ctx context.Context, x Wish) error {
	w.phase("brings it back")
	switch w.place.Kind {
	case "server":
		return w.serverBack(ctx, x)
	case "cloud":
		return w.cloudBack(ctx, x)
	case "pool":
		return w.poolBack(ctx, x)
	}
	return w.in(ctx, x.Version, x.Drive, func(dir string) error {
		v, err := ReadVersion(dir)
		if err != nil {
			return err
		}
		return w.bring(ctx, dir, v, x)
	})
}

// bring copies from a folder here that has a version.
func (w *work) bring(ctx context.Context, dir string, v *Version, x Wish) error {
	units := v.Units
	if len(units) == 0 { // the plugin for Unraid made it
		for _, i := range w.set.Items {
			units = append(units, Unit{Name: UnitName(i), Of: i})
		}
	}
	list := x.Paths
	if len(list) == 0 || slices.Contains(list, "") {
		list = nil
		items, err := listItems(dir, true)
		if err != nil {
			return err
		}
		for _, i := range items {
			// Units may be deeper, such as pool/work.
			deep := false
			for _, u := range units {
				if strings.HasPrefix(u.Name, i.Name+"/") && !slices.ContainsFunc(units, func(u Unit) bool { return u.Name == i.Name }) {
					deep = true
					list = append(list, u.Name)
				}
			}
			if !deep {
				list = append(list, i.Name)
			}
		}
	}
	var s Step
	for _, p := range list {
		from, _, err := inside(dir, p)
		if err != nil {
			return err
		}
		to, err := goes(x, units, p)
		if err != nil {
			return err
		}
		if why := w.m.Host.Ready(to); why != "" {
			return errors.New(why)
		}
		if err := straight(filepath.Dir(to)); err != nil {
			return err
		}
		b := &Back{From: from, To: to, Replace: x.Replace, Links: v.Links || v.Began.IsZero(), Step: func(n Step) {
			n.Files, n.Bytes, n.Moved = n.Files+s.Files, n.Bytes+s.Bytes, n.Moved+s.Moved
			w.step(n)
		}}
		r, err := b.Bring(ctx)
		s.Files += r.Files + r.Same + r.Left
		s.Moved += r.Bytes
		w.run.Files += r.Files + r.Same + r.Left
		w.run.Copied += r.Files
		w.run.Moved += r.Bytes
		w.run.Bytes += r.Bytes
		for _, n := range r.Notes {
			w.note(n)
		}
		if r.Left > 0 {
			w.note(fmt.Sprintf("%d files in %s are different now and were left as they are", r.Left, to))
		}
		if err != nil {
			if errors.Is(err, ErrFull) {
				return errors.New("there is no room left for what is brought back")
			}
			return err
		}
	}
	return nil
}

// straight refuses a place that is reached through a link, which could lead anywhere.
func straight(dir string) error {
	at := ""
	for _, part := range strings.Split(strings.TrimPrefix(dir, "/"), "/") {
		at += "/" + part
		s, err := os.Lstat(at)
		if os.IsNotExist(err) {
			return nil
		} else if err != nil {
			return err
		}
		if s.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s is a link to another place, so nothing is brought back through it", at)
		}
		if !s.IsDir() {
			return fmt.Errorf("%s isn't a folder any more", at)
		}
	}
	return nil
}

// Covers says for folders whether a job takes them along, and when they were complete last.
func (m *Manager) Covers(dirs []string) map[string]Cover {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]Cover{}
	for _, d := range dirs {
		c := Cover{Jobs: []string{}}
		for _, j := range m.set.Jobs {
			if !slices.ContainsFunc(m.set.set(j.Set).Items, func(x string) bool { return d == x || strings.HasPrefix(d, x+"/") }) {
				if slices.ContainsFunc(m.set.set(j.Set).Items, func(x string) bool { return strings.HasPrefix(x, d+"/") }) {
					c.Part = true
				}
				continue
			}
			if !j.On {
				c.Off = true
				continue
			}
			c.Jobs = append(c.Jobs, j.Name)
			if g := m.kept(j.ID).Good; g.After(c.Last) {
				c.Last = g
			}
		}
		out[d] = c
	}
	return out
}

// Cover says whether a folder is backed up.
type Cover struct {
	Jobs []string  `json:"jobs"`
	Last time.Time `json:"last,omitzero"`
	Part bool      `json:"part,omitempty"` // only something in it
	Off  bool      `json:"off,omitempty"`  // only by a job that is switched off
}
