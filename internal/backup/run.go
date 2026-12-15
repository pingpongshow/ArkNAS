package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"time"
)

// errAway means that the drive was pulled out, or another server went away. It goes on when it's back.
var errAway = errors.New("the drive was disconnected")

// work is one run of a job.
type work struct {
	m     *Manager
	job   Job
	place Place
	set   Set
	rules Rules
	g     *going
	run   *Run
	sure  bool
	undo  []func()
}

func (w *work) phase(s string) { w.m.step(w.g, func(n *Now) { n.Phase, n.File = s, "" }) }

func (w *work) note(s string) {
	if len(w.run.Notes) < mostNotes {
		w.run.Notes = append(w.run.Notes, s)
	}
}

// caught turns a fault of ArkNAS itself into a run that failed, so that one backup can't take
// the whole management down.
func caught(err *error) {
	if r := recover(); r != nil {
		log.Printf("a fault in a backup: %v\n%s", r, debug.Stack())
		*err = errors.New("there was a fault in ArkNAS itself. The log says where")
	}
}

func (w *work) do(ctx context.Context) {
	err := func() (err error) {
		defer func() {
			for _, f := range slices.Backward(w.undo) {
				f()
			}
		}()
		defer caught(&err)
		units, err := w.units(ctx)
		if err != nil {
			return err
		}
		switch w.place.Kind {
		case "folder":
			return w.copyTo(ctx, w.place.Path, units)
		case "drive", "drives":
			return w.drives(ctx, units)
		case "pool":
			return w.send(ctx)
		case "server":
			return w.toServer(ctx, units)
		case "cloud":
			return w.toCloud(ctx, units)
		}
		return errors.New("this kind of destination isn't known")
	}()
	if err != nil && ctx.Err() != nil {
		err = context.Cause(ctx)
	}
	w.m.over(w.g, w.run, err)
}

// units finds out where everything is read: in a snapshot, if there can be one.
func (w *work) units(ctx context.Context) (out []Unit, err error) {
	if w.place.Kind == "pool" {
		return nil, nil
	}
	w.phase("looks at what is to be copied")
	for i, x := range w.set.Items {
		u := Unit{Name: UnitName(x), From: x, Of: x}
		if strings.HasPrefix(x, "arknas:") {
			dir := filepath.Join(w.m.Temp, w.run.ID, fmt.Sprint(i))
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return nil, err
			}
			w.undo = append(w.undo, func() { os.RemoveAll(filepath.Join(w.m.Temp, w.run.ID)) })
			w.phase(map[string]string{OwnSettings: "collects the server's settings", OwnContainers: "backs up the containers"}[x])
			from, notes, err := w.m.Host.Own(ctx, x, dir, func(s Step) { w.step(s) })
			if err != nil {
				return nil, err
			}
			for _, n := range notes {
				w.note(n)
			}
			u.From = from
		} else {
			if why := w.m.Host.Ready(x); why != "" {
				return nil, fmt.Errorf("%s can't be read: %s", x, why)
			}
			if w.rules.Freeze {
				from, within, done, err := w.m.Host.Freeze(ctx, x, w.run.ID)
				if err != nil {
					w.note(fmt.Sprintf("%s was copied while it was in use, as no snapshot could be made: %v", x, err))
				} else if from != "" {
					u.From, u.Within = from, within
				}
				if done != nil {
					w.undo = append(w.undo, done)
				}
			}
		}
		out = append(out, u)
	}
	return out, nil
}

func (w *work) step(s Step) {
	w.m.step(w.g, func(n *Now) { n.File, n.Files, n.Bytes, n.Moved = s.What, s.Files, s.Bytes, s.Moved })
}

// mark is the file that says whose folder it is. Nothing is ever removed below a folder without.
type mark struct {
	Job  string    `json:"job"`
	Name string    `json:"name"`
	Made time.Time `json:"made"`
}

// own makes sure that a folder belongs to a job.
func own(dir string, j *Job, now time.Time) error {
	if s, err := os.Lstat(dir); os.IsNotExist(err) {
		if err := os.Mkdir(dir, 0o700); err != nil {
			return target2(err)
		}
	} else if err != nil {
		return err
	} else if !s.IsDir() {
		return fmt.Errorf("%s isn't a folder", dir)
	}
	b, err := os.ReadFile(filepath.Join(dir, markFile))
	if err == nil {
		var x mark
		if json.Unmarshal(b, &x) == nil && x.Job != "" {
			if x.Job != j.ID {
				return fmt.Errorf("%s belongs to another backup (%s), so nothing is written there", dir, x.Name)
			}
			return nil
		} else if !strings.HasSuffix(dir, "-"+j.ID) { // a folder with the job's number was made by us
			return fmt.Errorf("the mark in %s can't be read, so nobody knows which backup it belongs to, and nothing is written there", dir)
		}
		// The drive was pulled out just when the folder was made.
		return setMark(dir, j, now)
	} else if !os.IsNotExist(err) {
		return err
	}
	es, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range es {
		_, bad := when(e.Name())
		fine := e.Name() == markFile+".new" || j.Taken && (bad == nil || slices.Contains([]string{working, "latest", "BACKUP-MANIFEST.json"}, e.Name()))
		if !fine {
			return fmt.Errorf("%s has something in it that isn't from this backup, so nothing is written there", dir)
		}
	}
	return setMark(dir, j, now)
}

// setMark is complete or not there, also if the drive is pulled out meanwhile.
func setMark(dir string, j *Job, now time.Time) error {
	b, _ := json.MarshalIndent(mark{j.ID, j.Name, now.UTC()}, "", "  ")
	p := filepath.Join(dir, markFile)
	f, err := os.OpenFile(p+".new", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return target2(err)
	}
	_, err = f.Write(b)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return target2(err)
	}
	if err := os.Rename(p+".new", p); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

func target2(err error) error {
	if err != nil && strings.Contains(err.Error(), "no space left") {
		return ErrFull
	}
	return err
}

// copyTo makes a version below a folder here.
func (w *work) copyTo(ctx context.Context, base string, units []Unit) error {
	if err := os.MkdirAll(base, 0o700); err != nil {
		return target2(err)
	}
	if err := Fits(base); err != nil {
		return err
	}
	dir := filepath.Join(base, w.job.Dir())
	if err := own(dir, &w.job, w.m.Now()); err != nil {
		return err
	}
	w.phase("removes what was left over")
	if err := leftover(ctx, dir); err != nil {
		return err
	}
	all, err := versions(dir)
	if err != nil {
		return err
	}
	c := &Copying{Dir: dir, Units: units, Leave: w.set.Leave, Avoid: w.m.avoid(base), Step: w.step}
	var was *Version
	if n := len(all); n > 0 {
		c.Prev = all[n-1]
		if was, err = ReadVersion(filepath.Join(dir, c.Prev)); err != nil {
			return err
		}
		w.m.step(w.g, func(n *Now) { n.OfAll = was.Bytes })
	}
	if !w.sure {
		if err := empty(units, was); err != nil {
			return err
		}
	}
	c.Full = func() bool {
		if !w.job.Room {
			return false
		}
		// What the rule doesn't need any more goes first, then the oldest. Two always stay.
		list := spare(w.job.Keep, all)
		if len(list) == 0 && len(all) > 2 {
			list = all[:1]
		}
		if len(list) == 0 || len(all) <= 2 || remove(ctx, dir, list[0]) != nil {
			return false
		}
		w.note("The version of " + human(list[0]) + " was removed to make room")
		all = slices.DeleteFunc(all, func(s string) bool { return s == list[0] })
		return true
	}
	w.phase("copies")
	v, err := c.Make(ctx, free(dir, w.m.Now()), w.m.Now)
	if errors.Is(err, ErrFull) && !w.job.Room {
		return errors.New("there is no room left at the destination. Keep fewer versions, or allow this job to remove the oldest ones when it's full")
	}
	if err != nil {
		return err
	}
	w.add(v)
	if !w.sure && was != nil {
		if a := brake(was, v, int64(w.rules.Brake)); a != nil {
			return a
		}
	}
	w.phase("removes versions that aren't needed any more")
	for _, n := range spare(w.job.Keep, append(all, v.Name)) {
		if err := remove(ctx, dir, n); err != nil {
			w.note(fmt.Sprintf("the version of %s can't be removed: %v", human(n), err))
		}
	}
	if !w.rules.Reread {
		return nil
	}
	w.phase("reads a part of it again")
	w.m.mu.Lock()
	k := w.m.kept(w.job.ID)
	turn := k.Turn
	k.Turn++
	w.m.mu.Unlock()
	p, err := Prove(ctx, filepath.Join(dir, v.Name), turn, 50, 10*time.Minute, nil)
	if err != nil {
		return nil // the version is complete. Reading again is for another time
	}
	return w.proved(dir, v, p, false)
}

// proved remembers what reading again has shown.
func (w *work) proved(dir string, v *Version, p Proof, whole bool) error {
	for _, d := range p.Damaged {
		if !slices.Contains(v.Damaged, d) {
			v.Damaged = append(v.Damaged, d)
		}
	}
	if whole {
		v.Proved = w.m.Now().UTC()
	}
	if len(p.Damaged) > 0 || whole {
		if err := writeInfo(filepath.Join(dir, v.Name), v); err != nil {
			return err
		}
	}
	w.m.mu.Lock()
	defer w.m.mu.Unlock()
	k := w.m.kept(w.job.ID)
	k.Proof = &Proven{At: w.m.Now().UTC(), Version: v.Name, Whole: whole, Proof: p}
	if n := len(p.Damaged); n > 0 {
		w.note(fmt.Sprintf("%d copies aren't the same any more as when they were made, such as %s. The next run copies them again. Look at the health of this drive", n, p.Damaged[0]))
	}
	return nil
}

func (w *work) add(v *Version) {
	r := w.run
	r.Version = v.Name
	r.Files += v.Files
	r.Bytes += v.Bytes
	r.Copied += v.Copied
	r.Moved += v.Moved
	for _, n := range v.Notes {
		w.note(n)
	}
	if v.More > 0 {
		w.note(fmt.Sprintf("and %d more", v.More))
	}
}

func human(name string) string {
	t, err := when(name)
	if err != nil {
		return name
	}
	return t.Format("2006-01-02 15:04")
}

// free is a name for a version that isn't there yet.
func free(dir string, t time.Time) string {
	for {
		n := t.Format(nameForm)
		if _, err := os.Lstat(filepath.Join(dir, n)); os.IsNotExist(err) {
			return n
		}
		t = t.Add(time.Second)
	}
}

// empty asks before anything is done if a folder that had files has nothing in it now. Mostly
// its drive isn't there.
func empty(units []Unit, was *Version) error {
	if was == nil {
		return nil
	}
	for _, u := range units {
		i := slices.IndexFunc(was.Units, func(x Unit) bool { return x.Name == u.Name })
		if i < 0 || was.Units[i].Files == 0 || strings.HasPrefix(u.Of, "arknas:") {
			continue
		}
		es, err := os.ReadDir(u.From)
		if err != nil {
			return fmt.Errorf("%s can't be read: %w", u.Of, err)
		}
		if len(es) == 0 {
			return &Asks{Text: fmt.Sprintf("%s is empty now. Last time it had %d files. Is that right?", u.Of, was.Units[i].Files)}
		}
	}
	return nil
}

// brake compares a version with the one before. If much is gone or different, old versions stay
// until somebody has looked at it: they may be the only good copies.
func brake(was, v *Version, most int64) *Asks {
	var why []string
	for _, u := range v.Units {
		i := slices.IndexFunc(was.Units, func(x Unit) bool { return x.Name == u.Name && x.Flat == u.Flat })
		if i < 0 || strings.HasPrefix(u.Of, "arknas:") {
			continue
		}
		n := was.Units[i].Files
		switch {
		case n > 0 && u.Files == 0:
			why = append(why, fmt.Sprintf("%s had %d files, and has none now", u.Of, n))
		case n >= 20 && u.Gone*100 > n*most:
			why = append(why, fmt.Sprintf("of the %d files in %s, %d are gone", n, u.Of, u.Gone))
		case n >= 20 && u.Changed*100 > n*most:
			why = append(why, fmt.Sprintf("of the %d files in %s, %d have changed", n, u.Of, u.Changed))
		}
	}
	if why == nil {
		return nil
	}
	return &Asks{Text: capital(strings.Join(why, ", ")) + " since the last backup. Is that right? If you don't know why, look for the cause first: a virus that encrypts files looks like this", Version: v.Name}
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// remove deletes a version. It loses its name first, so that a half of it is never taken for one.
func remove(ctx context.Context, dir, name string) error {
	if _, err := os.Stat(filepath.Join(dir, markFile)); err != nil {
		return errors.New("the folder has no sign of this backup any more")
	}
	if _, err := when(name); err != nil {
		return err
	}
	gone := filepath.Join(dir, removing+"-"+name)
	if err := os.Rename(filepath.Join(dir, name), gone); err != nil {
		return err
	}
	return tear(ctx, gone)
}

// leftover goes on with deleting.
func leftover(ctx context.Context, dir string) error {
	es, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range es {
		if strings.HasPrefix(e.Name(), removing+"-") {
			if err := tear(ctx, filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func tear(ctx context.Context, p string) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	es, err := os.ReadDir(p)
	if os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	for _, e := range es {
		at := filepath.Join(p, e.Name())
		if e.IsDir() {
			err = tear(ctx, at)
		} else {
			err = os.Remove(at)
		}
		if err != nil {
			return err
		}
	}
	return os.Remove(p)
}

// avoid are the folders of all destinations here. A backup is never part of a backup by accident.
func (m *Manager) avoid(base string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []string{base}
	for _, j := range m.set.Jobs {
		if p := m.set.place(j.Place); p != nil && p.Kind == "folder" {
			out = append(out, filepath.Join(p.Path, j.Dir()))
		}
	}
	return out
}

// --- Drives that are connected from time to time ---

// use opens a drive, or uses it as it's open. The returned function must be called at the end.
func (m *Manager) use(g *going, serial string) (string, func(), error) {
	dir, mine, err := m.Host.Open(serial, m.driveKey(serial))
	if err != nil {
		return "", nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if mine {
		m.opened[serial] = m.Now()
	}
	m.using[serial]++
	if g != nil {
		if g.dirs == nil {
			g.dirs = map[string]int{}
		}
		g.dirs[dir]++
	}
	return dir, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if g != nil {
			if g.dirs[dir]--; g.dirs[dir] == 0 {
				delete(g.dirs, dir)
			}
		}
		if m.using[serial]--; !m.opened[serial].IsZero() {
			m.opened[serial] = m.Now()
		}
	}, nil
}

// closeIdle closes drives that we opened and nobody uses any more. m.mu is locked.
func (m *Manager) closeIdle(now time.Time) {
	for s, at := range m.opened {
		if !m.plugged[s] {
			delete(m.opened, s)
		} else if m.using[s] == 0 && m.set.Rules.Close && now.Sub(at) > 10*time.Minute {
			delete(m.opened, s)
			go m.Host.Close(s)
		}
	}
}

// done closes a drive right after a backup, so that it can be unplugged.
func (m *Manager) done(serial string) {
	m.mu.Lock()
	_, mine := m.opened[serial]
	shut := mine && m.using[serial] == 0 && m.set.Rules.Close
	if shut {
		delete(m.opened, serial)
	}
	m.mu.Unlock()
	if shut {
		if err := m.Host.Close(serial); err != nil {
			m.mu.Lock()
			m.opened[serial] = m.Now()
			m.mu.Unlock()
		}
	}
}

func (w *work) drives(ctx context.Context, units []Unit) error {
	on := map[string][]Unit{}
	if w.place.Kind == "drives" {
		w.phase("works out what goes to which drive")
		var err error
		if on, err = w.assign(ctx, units); err != nil {
			return err
		}
	} else {
		on[w.place.Drives[0].Serial] = units
	}
	w.m.mu.Lock()
	var here, away []Drive
	for _, d := range w.place.Drives {
		if len(on[d.Serial]) == 0 {
			continue
		} else if w.m.plugged[d.Serial] {
			here = append(here, d)
		} else {
			away = append(away, d)
		}
	}
	w.m.mu.Unlock()
	if len(here) == 0 {
		return errAway
	}
	for _, d := range here {
		w.m.step(w.g, func(n *Now) { *n = Now{Phase: "opens the drive", Drive: d.Name, Began: n.Began} })
		dir, end, err := w.m.use(w.g, d.Serial)
		if err != nil {
			return fmt.Errorf("the drive %s can't be opened: %w", d.Name, err)
		}
		err = w.copyTo(ctx, filepath.Join(dir, w.place.base()), on[d.Serial])
		end()
		if err != nil && ctx.Err() == nil && w.gone(d.Serial) {
			err = errAway
		}
		w.m.done(d.Serial)
		if err != nil {
			return err
		}
		if w.g.what == "seed" {
			continue
		}
		w.m.mu.Lock()
		k := w.m.kept(w.job.ID)
		if k.Drives == nil {
			k.Drives = map[string]time.Time{}
		}
		k.Drives[d.Serial] = w.m.Now().UTC()
		w.m.keepState()
		w.m.mu.Unlock()
	}
	if len(away) > 0 {
		w.m.mu.Lock()
		k := w.m.kept(w.job.ID)
		w.run.part = true
		w.run.oldest = w.m.Now()
		var names []string
		for _, d := range away {
			names = append(names, d.Name)
			if t := k.Drives[d.Serial]; t.Before(w.run.oldest) {
				w.run.oldest = t
			}
		}
		w.m.mu.Unlock()
		w.note("not connected: " + strings.Join(names, ", ") + ". Connect it, and run this job again for its part")
	}
	return nil
}

// gone says whether a drive was pulled out.
func (w *work) gone(serial string) bool {
	for range 5 { // it may take a moment until that is known
		ds, err := w.m.Host.Plugged()
		if err == nil && !slices.ContainsFunc(ds, func(d Plugged) bool { return d.Serial == serial }) {
			w.m.mu.Lock()
			delete(w.m.plugged, serial)
			w.m.mu.Unlock()
			return true
		}
		time.Sleep(time.Second)
	}
	return false
}

// Spread says what is on which drive of a set.
type Spread struct {
	Drives  []OnDrive `json:"drives"`
	Over    []string  `json:"over,omitempty"`    // fits on none
	Unknown []string  `json:"unknown,omitempty"` // wasn't measured yet
}

// OnDrive is one drive of it.
type OnDrive struct {
	Drive
	Here  bool      `json:"here"`
	Plan  int64     `json:"planned_bytes"`
	Units []string  `json:"units"`
	Last  time.Time `json:"last,omitzero"`
}

// part of a drive that is used. Filesystems need some room for themselves, and versions too.
const usable = 92

// assign spreads units over drives. Those that have a place keep it as long as they fit there.
func assign(drives []Drive, sizes map[string]int64, where map[string]string) (now map[string]string, over []string) {
	now = map[string]string{}
	left := map[string]int64{}
	for _, d := range drives {
		left[d.Serial] = d.Bytes / 100 * usable
	}
	order := make([]string, 0, len(sizes))
	for u := range sizes {
		order = append(order, u)
	}
	slices.SortFunc(order, func(a, b string) int { // the largest first
		if d := sizes[b] - sizes[a]; d != 0 {
			return map[bool]int{true: 1, false: -1}[d > 0]
		}
		return strings.Compare(a, b)
	})
	var rest []string
	for _, u := range order {
		if l, ok := left[where[u]]; ok && sizes[u] <= l {
			now[u] = where[u]
			left[where[u]] -= sizes[u]
		} else {
			rest = append(rest, u)
		}
	}
	for _, u := range rest {
		best := ""
		for _, d := range drives {
			if left[d.Serial] >= sizes[u] && (best == "" || left[d.Serial] > left[best]) {
				best = d.Serial
			}
		}
		if best == "" {
			over = append(over, u)
			continue
		}
		now[u] = best
		left[best] -= sizes[u]
	}
	return now, over
}

const flat = "#files" // the files of a folder whose folders are units of their own

// assign measures what isn't known, divides what is too large for any drive, and spreads it.
func (w *work) assign(ctx context.Context, units []Unit) (map[string][]Unit, error) {
	var most int64
	for _, d := range w.place.Drives {
		most = max(most, d.Bytes/100*usable)
	}
	w.m.mu.Lock()
	where := w.m.st.Where[w.place.ID]
	w.m.mu.Unlock()
	sizes, all := map[string]int64{}, map[string]Unit{}
	measure := func(u Unit, dir string) (int64, error) {
		if ctx.Err() != nil {
			return 0, context.Cause(ctx)
		}
		files, n, err := weigh(ctx, dir)
		if err != nil {
			return 0, err
		}
		n += files * 4096 // what small files need more
		if strings.HasPrefix(u.Of, "/") {
			w.m.mu.Lock()
			w.m.st.Sizes[u.Of] = Size{files, n, w.m.Now().UTC()}
			w.m.mu.Unlock()
		}
		return n, nil
	}
	var take func(u Unit, depth int) error
	take = func(u Unit, depth int) error {
		n, err := measure(u, u.From)
		if err != nil {
			return err
		}
		apart := false
		for k := range where {
			apart = apart || strings.HasPrefix(k, u.Name+"/") || k == u.Name+flat
		}
		if n <= most && !apart || depth == 3 {
			sizes[u.Name], all[u.Name] = n, u
			return nil
		}
		es, err := os.ReadDir(u.From)
		if err != nil {
			return err
		}
		f := u
		f.Flat = true
		var own int64
		for _, e := range es {
			if e.IsDir() {
				if leaves(w.set.Leave, e.Name(), true) || e.Name() == ".zfs" || strings.HasPrefix(e.Name(), ".arknas-") {
					continue
				}
				c := Unit{Name: u.Name + "/" + e.Name(), Of: u.Of + "/" + e.Name(), From: filepath.Join(u.From, e.Name())}
				if at := u.Within[e.Name()]; at != "" {
					c.From = at
				}
				for k, v := range u.Within {
					if r, ok := strings.CutPrefix(k, e.Name()+"/"); ok {
						if c.Within == nil {
							c.Within = map[string]string{}
						}
						c.Within[r] = v
					}
				}
				if err := take(c, depth+1); err != nil {
					return err
				}
			} else if i, err := e.Info(); err == nil {
				own += i.Size()
			}
		}
		sizes[u.Name+flat], all[u.Name+flat] = own, f
		return nil
	}
	for _, u := range units {
		if err := take(u, 0); err != nil {
			return nil, err
		}
	}
	// Units of other jobs on the same drives keep their places and need their room.
	w.m.mu.Lock()
	defer w.m.mu.Unlock()
	mine := w.job.ID + ":"
	was, weights := map[string]string{}, map[string]int64{}
	for k, v := range where {
		if strings.HasPrefix(k, mine) {
			was[strings.TrimPrefix(k, mine)] = v
		}
	}
	for _, j := range w.m.set.Jobs {
		if j.Place == w.place.ID && j.ID != w.job.ID {
			for _, x := range w.m.set.set(j.Set).Items {
				weights[x] = w.m.st.Sizes[x].Bytes
			}
		}
	}
	drives := slices.Clone(w.place.Drives)
	for k, v := range where {
		if i := slices.IndexFunc(drives, func(d Drive) bool { return d.Serial == v }); i >= 0 && !strings.HasPrefix(k, mine) {
			_, u, _ := strings.Cut(k, ":")
			drives[i].Bytes -= weights["/mnt/user/"+u] + weights["/mnt/"+u]
		}
	}
	now, over := assign(drives, sizes, was)
	if len(over) > 0 {
		return nil, fmt.Errorf("the drives don't have enough room for %s. Add a drive to the set", strings.ReplaceAll(strings.Join(over, ", "), flat, ""))
	}
	next := map[string]string{}
	for k, v := range where {
		if !strings.HasPrefix(k, mine) {
			next[k] = v
		}
	}
	out := map[string][]Unit{}
	for u, d := range now {
		next[mine+u] = d
		out[d] = append(out[d], all[u])
	}
	for _, l := range out {
		slices.SortFunc(l, func(a, b Unit) int { return strings.Compare(a.Name, b.Name) })
	}
	w.m.st.Where[w.place.ID] = next
	w.m.keepState()
	return out, nil
}

// spread shows how a set of drives is used. m.mu is locked.
func (m *Manager) spread(p *Place) *Spread {
	s := &Spread{}
	where := m.st.Where[p.ID]
	for _, d := range p.Drives {
		o := OnDrive{Drive: d, Here: m.plugged[d.Serial], Units: []string{}}
		for k, at := range where {
			if at != d.Serial {
				continue
			}
			_, u, _ := strings.Cut(k, ":")
			o.Units = append(o.Units, strings.TrimSuffix(u, flat))
			o.Plan += max(m.st.Sizes["/mnt/user/"+u].Bytes, m.st.Sizes["/mnt/"+u].Bytes)
		}
		for _, j := range m.set.Jobs {
			if j.Place == p.ID {
				if t := m.kept(j.ID).Drives[d.Serial]; t.After(o.Last) {
					o.Last = t
				}
			}
		}
		slices.Sort(o.Units)
		s.Drives = append(s.Drives, o)
	}
	for _, j := range m.set.Jobs {
		if j.Place != p.ID {
			continue
		}
		for _, x := range m.set.set(j.Set).Items {
			if strings.HasPrefix(x, "/") && m.st.Sizes[x].At.IsZero() {
				s.Unknown = append(s.Unknown, x)
			}
		}
	}
	return s
}

// --- Reading again ---

func (m *Manager) prove(ctx context.Context, j Job, p Place, g *going, whole bool) {
	r := &Run{ID: "p" + j.ID, Job: j.ID, Name: j.Name}
	m.mu.Lock()
	set, rules := *m.set.set(j.Set), m.set.Rules
	m.mu.Unlock()
	set.Leave = append(slices.Clone(rules.Leave), set.Leave...)
	w := &work{m: m, job: j, place: p, set: set, rules: rules, g: g, run: r}
	res := Proven{At: m.Now().UTC(), Whole: whole}
	defer func() {
		for _, f := range slices.Backward(w.undo) {
			f()
		}
	}()
	err := func() (err error) {
		defer caught(&err)
		switch p.Kind {
		case "server":
			res.Proof, res.Version, err = w.checkServer(ctx)
		case "cloud":
			res.Proof, res.Version, err = w.checkCloud(ctx)
		case "pool":
			res.Proof, res.Version, err = w.checkPool(ctx)
		default:
			err = w.each(ctx, w.readAll(ctx, &res))
		}
		return err
	}()
	m.proveEnd(ctx, j, g, res, err)
}

// readAll compares the newest version of a folder with its checksums.
func (w *work) readAll(ctx context.Context, res *Proven) func(dir, drive string) error {
	m, g := w.m, w.g
	return func(dir, drive string) error {
		all, err := versions(dir)
		if err != nil || len(all) == 0 {
			return err
		}
		v, err := ReadVersion(filepath.Join(dir, all[len(all)-1]))
		if err != nil {
			return err
		}
		m.step(g, func(n *Now) { n.Phase, n.Drive, n.OfAll = "reads it again and compares", drive, v.Bytes })
		x, err := Prove(ctx, filepath.Join(dir, v.Name), 0, 1, 0, w.step)
		if err != nil {
			return err
		}
		res.Version = v.Name
		res.Files += x.Files
		res.Bytes += x.Bytes
		res.Without += x.Without
		res.Damaged = append(res.Damaged, x.Damaged...)
		return w.proved(dir, v, x, true)
	}
}

func (m *Manager) proveEnd(ctx context.Context, j Job, g *going, res Proven, err error) {
	if err != nil && ctx.Err() != nil {
		err = context.Cause(ctx)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	defer m.poke()
	k := m.kept(j.ID)
	if !waits(err) {
		k.Wants = false
		if err != nil {
			res.Error = err.Error()
		}
		if !errors.Is(err, errStopped) {
			k.Proof = &res
		}
	}
	delete(m.runs, j.ID)
	g.stop(nil)
	close(g.over)
	m.keepState()
	if n := len(res.Damaged); n > 0 && m.Told != nil && m.set.Rules.Tell != "none" {
		go m.Told(Event{Key: "backup damaged " + j.ID + res.At.Format("20060102"), Title: "Copies in the backup “" + j.Name + "” are damaged", Text: fmt.Sprintf("%d files aren't the same any more as when they were copied, such as %s", n, res.Damaged[0]), Do: "The next run copies them again. Look at the health of this drive", Bad: true})
	}
}

// each goes through the job's folders that can be reached now.
func (w *work) each(ctx context.Context, f func(dir, drive string) error) error {
	switch w.place.Kind {
	case "folder":
		return f(filepath.Join(w.place.Path, w.job.Dir()), "")
	case "drive", "drives":
		some := false
		for _, d := range w.place.Drives {
			w.m.mu.Lock()
			here := w.m.plugged[d.Serial]
			w.m.mu.Unlock()
			if !here {
				continue
			}
			some = true
			dir, end, err := w.m.use(w.g, d.Serial)
			if err != nil {
				return err
			}
			err = f(filepath.Join(dir, w.place.base(), w.job.Dir()), d.Name)
			end()
			if err != nil {
				return err
			}
		}
		if !some {
			return errAway
		}
		return nil
	}
	return errors.New("this isn't possible with this kind of destination")
}
