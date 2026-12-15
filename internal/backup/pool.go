package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"arrayinspect/internal/zfs"
)

// Datasets go to another pool by snapshots. ZFS sends only what was changed since the snapshot
// before, and checks everything it reads.
//
// Below the dataset that is the destination, each job has one of its own. A property says whose
// it is, and is passed on to all in it. Nothing without it is ever changed or removed. In it
// each dataset has the name that it has here, such as backups/Photos-ab12/tank/Photos. The
// copies are read-only and nowhere to be seen, so nobody changes them by accident.
//
// A version is complete when the job's dataset itself has the snapshot. It gets it last.
//
// In the source there are only two things of ours: the newest snapshot that was sent, and a
// bookmark of it. If somebody removes the snapshot, the bookmark is enough to go on.
const (
	ours    = "arknas:backup" // the job's number
	whence  = "arknas:of"     // the folder that a copy belongs to
	counted = "arknas:files"  // on a snapshot: about how many files it has
	sending = "arknas-send-"
)

// dataset is one of ZFS, in the source or at the destination.
type dataset struct {
	name, at  string // at is its folder, if it has one
	volume    bool
	encrypted bool
	locked    bool
	job       string // whose copy it is
}

// point is a snapshot or a bookmark.
type point struct {
	name  string // after the @ or #
	guid  string
	mark  bool // a bookmark
	bytes int64
	fresh int64 // written since the one before
	files int64
}

var tool = zfs.Tool // for the tests

func (j *Job) prefix() string { return sending + j.ID + "-" }

// made gives the version that a snapshot or bookmark of this job belongs to.
func (j *Job) made(name string) (string, bool) {
	n, ok := strings.CutPrefix(name, j.prefix())
	if _, err := when(n); !ok || err != nil {
		return "", false
	}
	return n, true
}

// poolTrace lets the tests end it at certain points.
var poolTrace = func(string) {}

// poolReady says why a pool can't be used now, or "". It's cheap.
func (m *Manager) poolReady(set string) string {
	p, _, _ := strings.Cut(set, "/")
	if !slices.Contains(zfs.Loaded(), p) {
		return "the pool " + p
	}
	return ""
}

// errPool waits like a drive that isn't connected.
type errPool string

func (e errPool) Error() string        { return "the pool " + string(e) + " isn't open" }
func (e errPool) Is(target error) bool { return target == errAway }

func absent(err error) bool { return err != nil && strings.Contains(err.Error(), "does not exist") }

func noRoom(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "out of space") || strings.Contains(s, "No space left") || strings.Contains(s, "quota exceeded") || strings.Contains(s, "disk quota")
}

// datasets lists one and all in it, or all that there are.
func datasets(ctx context.Context, in string) (out []dataset, err error) {
	a := []string{"list", "-Hp", "-r", "-t", "filesystem,volume", "-o", "name,type,encryption,keystatus,canmount,mountpoint," + ours}
	if in != "" {
		a = append(a, in)
	}
	s, err := tool(ctx, "zfs", a...)
	if err != nil {
		return nil, err
	}
	for _, l := range strings.Split(s, "\n") {
		f := strings.Split(l, "\t")
		if len(f) != 7 {
			continue
		}
		d := dataset{name: f[0], volume: f[1] == "volume", encrypted: f[2] != "off" && f[2] != "-", locked: f[3] == "unavailable"}
		if strings.HasPrefix(f[5], "/") && f[4] != "off" {
			d.at = f[5]
		}
		if f[6] != "-" {
			d.job = f[6]
		}
		out = append(out, d)
	}
	return out, nil
}

// skipped are datasets that are never part of a backup: Docker's layers, which are made again
// from its images, and folders that are just being turned into datasets.
func skipped(name string) bool {
	_, rest, _ := strings.Cut(name, "/")
	return rest == "arknas-docker" || strings.HasPrefix(rest, "arknas-docker/") || strings.HasPrefix(name[strings.LastIndex(name, "/")+1:], ".arknas-new-")
}

// suits finds the dataset of something in a set.
func suits(all []dataset, item string) (dataset, error) {
	at := item
	if r, ok := strings.CutPrefix(item, "/mnt/user/"); ok {
		name, rest, _ := strings.Cut(r, "/")
		var on []string
		es, _ := os.ReadDir("/mnt")
		for _, e := range es {
			if n := e.Name(); !slices.Contains([]string{"user", "user0", "disks", "remotes", "addons"}, n) {
				p := filepath.Join("/mnt", n, name)
				_, err := os.Lstat(p)
				// A locked one isn't there as a folder.
				if err == nil || slices.ContainsFunc(all, func(d dataset) bool { return d.at == p && d.job == "" }) {
					on = append(on, filepath.Join(p, rest))
				}
			}
		}
		if len(on) > 1 {
			return dataset{}, fmt.Errorf("%s is on several disks and pools, and only whole datasets can be sent by snapshots. Choose a folder as the destination for it", item)
		}
		if len(on) == 1 {
			at = on[0]
		}
	}
	for _, d := range all {
		if d.at == at && d.job == "" && !d.volume {
			return d, nil
		}
	}
	return dataset{}, fmt.Errorf("%s isn't a dataset of its own, and only whole datasets can be sent by snapshots. Make it one on the page ZFS, or choose a folder as the destination", item)
}

// Sendable says for each folder why it can't go to a pool by snapshots, or "".
func (m *Manager) Sendable(ctx context.Context, items []string) (map[string]string, error) {
	all, err := datasets(ctx, "")
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, x := range items {
		out[x] = ""
		if strings.HasPrefix(x, "arknas:") {
			out[x] = "this isn't a dataset. Choose a folder as the destination for it"
		} else if _, err := suits(all, x); err != nil {
			out[x] = err.Error()
		}
	}
	return out, nil
}

// copied is a dataset that is sent, and where to.
type copied struct {
	dataset
	to string
	of string // its folder here
}

// poolBase is the job's dataset at the destination.
func (w *work) poolBase() string { return w.place.Path + "/" + w.job.Dir() }

// poolUnits finds what is to be sent.
func (w *work) poolUnits(ctx context.Context) ([]copied, error) {
	all, err := datasets(ctx, "")
	if err != nil {
		return nil, err
	}
	var out []copied
	for _, x := range w.set.Items {
		top, err := suits(all, x)
		if err != nil {
			return nil, err
		}
		for _, d := range all {
			if d.name != top.name && !strings.HasPrefix(d.name, top.name+"/") || d.job != "" || skipped(d.name) || slices.ContainsFunc(out, func(c copied) bool { return c.name == d.name }) {
				continue
			}
			of := d.at
			if r, ok := strings.CutPrefix(d.at+"/", top.at+"/"); ok {
				of = strings.TrimSuffix(x+"/"+r, "/")
			}
			out = append(out, copied{d, w.poolBase() + "/" + d.name, of})
		}
	}
	slices.SortFunc(out, func(a, b copied) int { return strings.Compare(a.name, b.name) })
	return out, nil
}

// poolOwn makes the job's dataset, or looks whether the one that is there is its own.
func (w *work) poolOwn(ctx context.Context, create bool) (bool, error) {
	base := w.poolBase()
	if why := w.m.poolReady(base); why != "" {
		p, _, _ := strings.Cut(base, "/")
		return false, errPool(p)
	}
	s, err := tool(ctx, "zfs", "get", "-H", "-o", "value,source", ours, base)
	if err == nil {
		v, from, _ := strings.Cut(strings.TrimSpace(s), "\t")
		if v != w.job.ID || from != "local" {
			return false, fmt.Errorf("the dataset %s has no sign of this backup, so nothing is done there", base)
		}
		return true, nil
	} else if !absent(err) {
		return false, err
	}
	if !create {
		return false, nil
	}
	if s, err := tool(ctx, "zfs", "get", "-H", "-o", "value", ours, w.place.Path); absent(err) {
		return false, fmt.Errorf("there is no dataset %s", w.place.Path)
	} else if err != nil {
		return false, err
	} else if strings.TrimSpace(s) != "-" {
		return false, fmt.Errorf("%s is a copy that another backup made. Choose another dataset as the destination", w.place.Path)
	}
	_, err = tool(ctx, "zfs", "create", "-o", "canmount=off", "-o", "readonly=on", "-o", "com.sun:auto-snapshot=false", "-o", ours+"="+w.job.ID, base)
	if noRoom(err) {
		return false, ErrFull
	}
	return true, err
}

// points lists the snapshots of one dataset, the oldest first, and then its bookmarks.
func points(ctx context.Context, set string) (out []point, err error) {
	for _, kind := range []string{"snapshot", "bookmark"} {
		cols := "name,guid"
		if kind == "snapshot" {
			cols += ",referenced,written," + counted
		}
		s, err := tool(ctx, "zfs", "list", "-Hp", "-d", "1", "-t", kind, "-o", cols, "-s", "createtxg", set)
		if err != nil {
			return nil, err
		}
		for _, l := range strings.Split(s, "\n") {
			f := strings.Split(l, "\t")
			if len(f) < 2 {
				continue
			}
			p := point{name: f[0][strings.IndexAny(f[0], "@#")+1:], guid: f[1], mark: kind == "bookmark"}
			if len(f) == 5 {
				p.bytes, _ = strconv.ParseInt(f[2], 10, 64)
				p.fresh, _ = strconv.ParseInt(f[3], 10, 64)
				p.files, _ = strconv.ParseInt(f[4], 10, 64)
			}
			out = append(out, p)
		}
	}
	return out, nil
}

func named(ps []point, name string) *point {
	if i := slices.IndexFunc(ps, func(p point) bool { return p.name == name && !p.mark }); i >= 0 {
		return &ps[i]
	}
	return nil
}

// poolVersionNames are those that are complete, the oldest first.
func (w *work) poolVersionNames(ctx context.Context) ([]string, error) {
	ps, err := points(ctx, w.poolBase())
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range ps {
		if n, ok := w.job.made(p.name); ok && !p.mark {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out, nil
}

// send makes a version on another pool.
func (w *work) send(ctx context.Context) error {
	w.phase("looks at what is to be copied")
	if _, err := w.poolOwn(ctx, true); err != nil {
		return err
	}
	for again := 0; ; again++ {
		units, err := w.poolUnits(ctx)
		if err != nil {
			return err
		}
		done, err := w.poolVersionNames(ctx)
		if err != nil {
			return err
		}
		// A snapshot that isn't sent completely comes first. Much of it may be there already.
		name := ""
		for _, u := range units {
			ps, err := points(ctx, u.name)
			if err != nil {
				return err
			}
			for _, p := range ps {
				if n, ok := w.job.made(p.name); ok && !p.mark && n > name && !slices.Contains(done, n) && (len(done) == 0 || n > done[len(done)-1]) {
					name = n
				}
			}
		}
		old := name != ""
		if !old {
			t := w.m.Now()
			if len(done) > 0 { // the clock may have gone back
				if l, _ := when(done[len(done)-1]); !t.After(l.Add(time.Second)) {
					t = l.Add(time.Second)
				}
			}
			name = t.Format(nameForm)
			by := map[string][]string{}
			for _, u := range units {
				p, _, _ := strings.Cut(u.name, "/")
				by[p] = append(by[p], u.name+"@"+w.job.prefix()+name)
			}
			for _, l := range by { // all of a pool at the same moment
				if _, err := tool(ctx, "zfs", append([]string{"snapshot"}, l...)...); err != nil {
					return fmt.Errorf("the snapshot can't be made: %w", err)
				}
			}
		}
		poolTrace("snapshot")
		began := w.m.Now()
		if err := w.sendAll(ctx, units, name, done); err != nil {
			return err
		}
		if t, _ := when(name); !old || again > 0 || began.Sub(t) < 10*time.Minute {
			return nil
		}
		w.run.Files, w.run.Bytes = 0, 0 // what was changed since then is for a version of its own
	}
}

func (w *work) sendAll(ctx context.Context, units []copied, name string, done []string) error {
	snap := w.job.prefix() + name
	v := &Version{Name: name}
	var asks []string
	for _, u := range units {
		src, err := points(ctx, u.name)
		if err != nil {
			return err
		}
		from := named(src, snap)
		if from == nil {
			continue // it's newer than this version
		}
		w.m.step(w.g, func(n *Now) { n.Phase, n.File, n.OfAll, n.Moved = "copies", u.name, 0, 0 })
		for {
			err := w.sendOne(ctx, u, src, from)
			if err == nil {
				break
			}
			if !noRoom(err) {
				return err
			}
			if !w.job.Room || len(done) <= 2 {
				return errors.New("there is no room left in the pool of the destination. Keep fewer versions, or allow this job to remove the oldest ones when it's full")
			}
			old := append(spare(w.job.Keep, done), done[0])[0]
			if err := w.poolRemove(ctx, old); err != nil {
				return err
			}
			w.note("The version of " + human(old) + " was removed to make room")
			done = slices.DeleteFunc(done, func(s string) bool { return s == old })
		}
		poolTrace("sent")
		there, err := points(ctx, u.to)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(there, func(p point) bool { return p.name == snap && !p.mark })
		if i < 0 {
			return fmt.Errorf("the copy of %s didn't arrive", u.name)
		}
		x := there[i]
		if x.files = w.objects(ctx, u, snap); x.files > 0 {
			tool(ctx, "zfs", "set", fmt.Sprintf("%s=%d", counted, x.files), u.to+"@"+snap)
		}
		v.Files += x.files
		v.Bytes += x.bytes
		v.Units = append(v.Units, Unit{Name: u.name, Of: u.of, Files: x.files, Bytes: x.bytes})
		if i > 0 && !there[i-1].mark {
			if s := poolBrake(u.name, there[i-1], x, int64(w.rules.Brake)); s != "" {
				asks = append(asks, s)
			}
		}
	}
	if len(v.Units) == 0 {
		return errors.New("there is nothing to send")
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	w.phase("completes the version")
	if _, err := tool(ctx, "zfs", "snapshot", "-o", fmt.Sprintf("%s=%d", counted, v.Files), w.poolBase()+"@"+snap); err != nil && !strings.Contains(err.Error(), "already exists") {
		if noRoom(err) {
			return ErrFull
		}
		return err
	}
	poolTrace("complete")
	w.add(v)
	// From now on this one is what the next is compared with.
	for _, u := range units {
		if err := w.leaveBehind(ctx, u, snap); err != nil {
			w.note(fmt.Sprintf("an older snapshot of %s can't be removed yet: %v", u.name, err))
		}
	}
	poolTrace("left")
	if !w.sure && len(asks) > 0 {
		return &Asks{Text: capital(strings.Join(asks, ", ")) + " since the last backup. Is that right? If you don't know why, look for the cause first: a virus that encrypts files looks like this", Version: name}
	}
	w.phase("removes versions that aren't needed any more")
	all, err := w.poolVersionNames(ctx)
	if err != nil {
		return err
	}
	for _, n := range spare(w.job.Keep, all) {
		if err := w.poolRemove(ctx, n); err != nil {
			w.note(fmt.Sprintf("the version of %s can't be removed: %v", human(n), err))
		}
	}
	return nil
}

// poolBrake compares a snapshot with the one before. What is new doesn't count, only what
// was there and is different or gone.
func poolBrake(set string, was, now point, most int64) string {
	if was.files >= 20 && now.files > 0 && (was.files-now.files)*100 > was.files*most {
		return fmt.Sprintf("%s had about %d files, and has about %d now", set, was.files, now.files)
	}
	if changed := now.fresh - max(0, now.bytes-was.bytes); was.bytes >= 1<<20 && changed*100 > was.bytes*most {
		return fmt.Sprintf("of the %s in %s, %s were written anew", size(was.bytes), set, size(min(changed, was.bytes)))
	}
	if was.bytes >= 1<<20 && (was.bytes-now.bytes)*100 > was.bytes*most {
		return fmt.Sprintf("%s had %s, and has %s now", set, size(was.bytes), size(now.bytes))
	}
	return ""
}

func size(n int64) string {
	f, u := float64(n), []string{"bytes", "kB", "MB", "GB", "TB", "PB"}
	for len(u) > 1 && f >= 1000 {
		f, u = f/1000, u[1:]
	}
	if u[0] == "bytes" || f >= 100 {
		return fmt.Sprintf("%.0f %s", f, u[0])
	}
	return fmt.Sprintf("%.1f %s", f, u[0])
}

// leaveBehind keeps in the source only what the next run needs.
func (w *work) leaveBehind(ctx context.Context, u copied, snap string) error {
	ps, err := points(ctx, u.name)
	if err != nil || named(ps, snap) == nil {
		return err
	}
	if !slices.ContainsFunc(ps, func(p point) bool { return p.mark && p.name == snap }) {
		if _, err := tool(ctx, "zfs", "bookmark", u.name+"@"+snap, u.name+"#"+snap); err != nil {
			return err
		}
	}
	for _, p := range ps {
		if _, ok := w.job.made(p.name); p.name == snap || !ok {
			continue
		}
		sign := "@"
		if p.mark {
			sign = "#"
		}
		if _, e := tool(ctx, "zfs", "destroy", u.name+sign+p.name); e != nil && !absent(e) {
			err = errors.Join(err, e)
		}
	}
	return err
}

// sendOne brings one snapshot of one dataset to the destination. It goes on with what is
// there already.
func (w *work) sendOne(ctx context.Context, u copied, src []point, snap *point) error {
	for try := 0; ; try++ {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		s, err := tool(ctx, "zfs", "get", "-H", "-o", "property,value", ours+",receive_resume_token", u.to)
		if err != nil && !absent(err) {
			return err
		}
		there, token := err == nil, ""
		var have []point
		if there {
			p := map[string]string{}
			for _, l := range strings.Split(s, "\n") {
				k, v, _ := strings.Cut(l, "\t")
				p[k] = v
			}
			if p[ours] != w.job.ID {
				return fmt.Errorf("the dataset %s has no sign of this backup, so nothing is written there", u.to)
			}
			if t := p["receive_resume_token"]; t != "-" {
				token = t
			}
			if have, err = points(ctx, u.to); err != nil {
				return err
			}
			if x := named(have, snap.name); x != nil {
				if x.guid != snap.guid {
					return fmt.Errorf("the dataset %s has another snapshot with the name %s", u.to, snap.name)
				}
				return nil
			}
		}
		// A transfer that was interrupted goes on where it ended.
		if token != "" {
			err := w.pipe(ctx, []string{"send", "-t", token}, w.receive(u))
			if err == nil {
				continue
			}
			if ctx.Err() != nil || noRoom(err) {
				return err
			}
			if strings.Contains(err.Error(), "busy") && try < 10 {
				if err := rest(ctx, 2*time.Second); err != nil {
					return err
				}
				continue
			}
			if try > 10 {
				return err
			}
			// Its snapshot is gone, or what is there doesn't fit. Only that half is given up.
			if _, err := tool(ctx, "zfs", "receive", "-A", u.to); err != nil {
				return fmt.Errorf("the transfer of %s can't go on, and can't begin anew: %w", u.name, err)
			}
			continue
		}
		a := []string{"send"}
		if u.encrypted {
			a = append(a, "-w") // as it is on the disk: the destination never learns the key
		} else {
			a = append(a, "-L", "-c", "-e")
		}
		var last *point
		for i := range have {
			if !have[i].mark {
				last = &have[i]
			}
		}
		if last != nil {
			i := slices.IndexFunc(src, func(p point) bool { return p.guid == last.guid })
			if i < 0 {
				if _, ok := w.job.made(last.name); !ok {
					return fmt.Errorf("somebody made the snapshot %s in the copy %s, so nothing can be added to it. Remove this snapshot on the page ZFS", last.name, u.to)
				}
				return fmt.Errorf("%s and its copy have no snapshot in common any more, so nobody can say what has changed. The copy stays as it is. Make a new job, which sends everything again, or remove the dataset %s on the page ZFS if you don't need its versions", u.name, u.to)
			}
			sign := "@"
			if src[i].mark {
				sign = "#"
			}
			a = append(a, "-i", u.name+sign+src[i].name)
		} else if there {
			return fmt.Errorf("the dataset %s is there already without a version. Remove it on the page ZFS, or make a new job", u.to)
		} else if err := w.above(ctx, u.to); err != nil {
			return err
		}
		a = append(a, u.name+"@"+snap.name)
		if s, err := tool(ctx, "zfs", append([]string{"send", "-nP"}, a[1:]...)...); err == nil {
			for _, l := range strings.Split(s, "\n") {
				if v, ok := strings.CutPrefix(l, "size\t"); ok {
					n, _ := strconv.ParseInt(v, 10, 64)
					w.m.step(w.g, func(x *Now) { x.OfAll = n })
				}
			}
		}
		err = w.pipe(ctx, a, w.receive(u))
		if err != nil && ctx.Err() == nil && strings.Contains(err.Error(), "busy") && try < 10 {
			if err := rest(ctx, 2*time.Second); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if last == nil {
			if _, err := tool(ctx, "zfs", "set", whence+"="+u.of, u.to); err != nil {
				return err
			}
		}
	}
}

func rest(ctx context.Context, t time.Duration) error {
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-time.After(t):
		return nil
	}
}

func (w *work) receive(u copied) []string {
	a := []string{"receive", "-s", "-u", "-o", "readonly=on"}
	if u.volume {
		a = append(a, "-o", "volmode=none")
	} else {
		a = append(a, "-o", "canmount=noauto")
	}
	return append(a, u.to)
}

// above makes the datasets around a copy. They have nothing in them.
func (w *work) above(ctx context.Context, to string) error {
	base := w.poolBase()
	parts := strings.Split(strings.TrimPrefix(to, base+"/"), "/")
	for _, p := range parts[:len(parts)-1] {
		base += "/" + p
		if _, err := tool(ctx, "zfs", "list", "-H", "-o", "name", base); err == nil {
			continue
		} else if !absent(err) {
			return err
		}
		if _, err := tool(ctx, "zfs", "create", "-o", "canmount=off", base); err != nil {
			return err
		}
	}
	return nil
}

// pipe runs both sides. What goes through is counted here. If it ends early, the receiving
// side keeps what it has, so that the next try goes on from there.
func (w *work) pipe(ctx context.Context, from, to []string) error {
	s, r := exec.Command("zfs", from...), exec.Command("zfs", to...)
	var bad [2]strings.Builder
	for i, c := range []*exec.Cmd{s, r} {
		c.Env = append(os.Environ(), "LC_ALL=C")
		c.Stderr = &bad[i]
		group(c)
	}
	out, e1 := s.StdoutPipe()
	in, e2 := r.StdinPipe()
	if err := errors.Join(e1, e2, r.Start()); err != nil {
		return err
	}
	if err := s.Start(); err != nil {
		in.Close()
		r.Wait()
		return err
	}
	ends := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			end(s, syscall.SIGTERM)
			select { // the other one sees the end, and writes down what it got
			case <-ends:
			case <-time.After(60 * time.Second):
				end(s, syscall.SIGKILL)
				end(r, syscall.SIGKILL)
			}
		case <-ends:
		}
	}()
	var n atomic.Int64
	told := time.Now()
	buf := make([]byte, 1<<20)
	var lost error
	for {
		k, err := out.Read(buf)
		if k > 0 {
			if _, e := in.Write(buf[:k]); e != nil {
				lost = e
				end(s, syscall.SIGTERM)
				break
			}
			n.Add(int64(k))
			poolTrace("piece")
			if time.Since(told) > 500*time.Millisecond {
				told = time.Now()
				x := n.Load()
				w.m.step(w.g, func(y *Now) { y.Moved = x })
			}
		}
		if err != nil {
			break
		}
	}
	in.Close()
	e2 = r.Wait()
	e1 = s.Wait()
	close(ends)
	w.run.Moved += n.Load()
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	say := func(i int) string {
		t := strings.Join(strings.Fields(bad[i].String()), " ")
		return t[:min(len(t), 500)]
	}
	switch {
	case e2 != nil && say(1) != "" && (lost != nil || e1 == nil || !strings.Contains(say(1), "incomplete stream") && !strings.Contains(say(1), "contains partially-complete state")):
		return errors.New(say(1))
	case e1 != nil:
		return fmt.Errorf("%s: %s", "the source can't be read", say(0))
	case e2 != nil:
		return fmt.Errorf("zfs receive: %w", e2)
	}
	return nil
}

// poolRemove removes a version: first its sign, so that a half of it is never taken for one.
func (w *work) poolRemove(ctx context.Context, name string) error {
	if _, err := when(name); err != nil {
		return err
	}
	base, snap := w.poolBase(), w.job.prefix()+name
	all, err := datasets(ctx, base)
	if err != nil {
		return err
	}
	if _, err := tool(ctx, "zfs", "destroy", base+"@"+snap); err != nil && !absent(err) {
		return err
	}
	poolTrace("unsigned")
	var bad error
	for _, d := range slices.Backward(all) { // the inner ones first
		if d.name == base {
			continue
		}
		if d.job != w.job.ID {
			bad = errors.Join(bad, fmt.Errorf("%s has no sign of this backup any more", d.name))
			continue
		}
		ps, err := points(ctx, d.name)
		if err != nil {
			bad = errors.Join(bad, err)
			continue
		}
		if named(ps, snap) == nil {
			continue
		}
		if len(ps) == 1 {
			// Its last one: the dataset isn't in the source any more. This works only if nothing
			// else is in it.
			if ds, err := datasets(ctx, d.name); err == nil && len(ds) == 1 {
				if _, err := tool(ctx, "zfs", "destroy", d.name+"@"+snap); err == nil {
					_, err = tool(ctx, "zfs", "destroy", d.name)
					bad = errors.Join(bad, err)
					continue
				}
			}
			continue // what is in it still needs it
		}
		if _, err := tool(ctx, "zfs", "destroy", d.name+"@"+snap); err != nil {
			bad = errors.Join(bad, err)
		}
	}
	return bad
}

func (w *work) poolVersions(ctx context.Context) ([]VersionSeen, error) {
	if ok, err := w.poolOwn(ctx, false); err != nil || !ok {
		return []VersionSeen{}, err
	}
	names, err := w.poolVersionNames(ctx)
	if err != nil {
		return nil, err
	}
	base := w.poolBase()
	s, err := tool(ctx, "zfs", "list", "-Hp", "-r", "-t", "snapshot", "-o", "name,referenced,written,"+counted, base)
	if err != nil {
		return nil, err
	}
	of, err := w.places(ctx)
	if err != nil {
		return nil, err
	}
	by := map[string]*VersionSeen{}
	out := make([]VersionSeen, len(names))
	for i, n := range names {
		t, _ := when(n)
		out[i] = VersionSeen{Name: n, Made: t, Units: []Unit{}}
		by[n] = &out[i]
	}
	for _, l := range strings.Split(s, "\n") {
		f := strings.Split(l, "\t")
		if len(f) != 4 {
			continue
		}
		d, n, _ := strings.Cut(f[0], "@")
		v := by[strings.TrimPrefix(n, w.job.prefix())]
		if v == nil || d == base {
			continue
		}
		u := Unit{Name: strings.TrimPrefix(d, base+"/")}
		u.Of = of[u.Name]
		u.Bytes, _ = strconv.ParseInt(f[1], 10, 64)
		u.Files, _ = strconv.ParseInt(f[3], 10, 64)
		x, _ := strconv.ParseInt(f[2], 10, 64)
		v.Units = append(v.Units, u)
		v.Files += u.Files
		v.Bytes += u.Bytes
		v.Copied += x
	}
	return out, nil
}

// places says which folder each copy belongs to.
func (w *work) places(ctx context.Context) (map[string]string, error) {
	base := w.poolBase()
	s, err := tool(ctx, "zfs", "get", "-H", "-r", "-s", "local", "-t", "filesystem,volume", "-o", "name,value", whence, base)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, l := range strings.Split(s, "\n") {
		if n, v, ok := strings.Cut(l, "\t"); ok {
			out[strings.TrimPrefix(n, base+"/")] = v
		}
	}
	return out, nil
}

// UnlockCopy opens encrypted copies of a job with a key, until the server restarts or the pool
// is closed. They have the same key as their originals.
func (m *Manager) UnlockCopy(ctx context.Context, id string, key []byte) error {
	w, err := m.around(id)
	if err != nil {
		return err
	}
	if w.place.Kind != "pool" {
		return errors.New("this backup isn't on a pool")
	}
	if ok, err := w.poolOwn(ctx, false); err != nil || !ok {
		return errors.Join(err, errors.New("there is no copy yet"))
	}
	s, err := tool(ctx, "zfs", "list", "-H", "-r", "-t", "filesystem,volume", "-o", "name,encryptionroot,keystatus", w.poolBase())
	if err != nil {
		return err
	}
	some, done := false, false
	for _, l := range strings.Split(s, "\n") {
		f := strings.Split(l, "\t")
		if len(f) != 3 || f[0] != f[1] || f[2] != "unavailable" {
			continue
		}
		some = true
		// The key goes through its input, so it's in no list of programs.
		if _, err := zfs.Keyed(ctx, key, "zfs", "load-key", "-L", "prompt", f[0]); err == nil {
			done = true
		} else if l := strings.ToLower(err.Error()); !strings.Contains(l, "incorrect key") && !strings.Contains(l, "passphrase") && !strings.Contains(l, "invalid") && !strings.Contains(l, "too short") && !strings.Contains(l, "too long") {
			return err
		}
	}
	if some && !done {
		return zfs.ErrKey
	}
	return nil
}

var views atomic.Int64

// mounted shows a version as one tree for a moment, and takes it away again.
func (w *work) mounted(ctx context.Context, version string, f func(dir string, units []Unit) error) (err error) {
	if _, err := when(version); err != nil {
		return errors.New("there is no such version")
	}
	if ok, err := w.poolOwn(ctx, false); err != nil {
		return err
	} else if !ok {
		return errors.New("there is no such version")
	}
	names, err := w.poolVersionNames(ctx)
	if err != nil {
		return err
	}
	if !slices.Contains(names, version) {
		return errors.New("this version isn't there any more")
	}
	base, snap := w.poolBase(), w.job.prefix()+version
	all, err := datasets(ctx, base)
	if err != nil {
		return err
	}
	of, err := w.places(ctx)
	if err != nil {
		return err
	}
	s, err := tool(ctx, "zfs", "list", "-H", "-r", "-t", "snapshot", "-o", "name", base)
	if err != nil {
		return err
	}
	has := map[string]bool{}
	for _, l := range strings.Split(s, "\n") {
		if d, n, _ := strings.Cut(l, "@"); n == snap {
			has[d] = true
		}
	}
	w.m.unview()
	root := filepath.Join(w.m.Temp, fmt.Sprintf("view-%d-%d", os.Getpid(), views.Add(1)))
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	var on []string
	defer func() {
		for _, d := range slices.Backward(on) {
			away(d)
		}
		clearDirs(root)
	}()
	var units []Unit
	locked, some := "", false
	for _, d := range all {
		n := strings.TrimPrefix(d.name, base+"/")
		if d.name == base || !has[d.name] {
			continue
		}
		if d.volume {
			w.note(fmt.Sprintf("%s is a volume. Make a clone of its snapshot in %s on the page ZFS to use it", n, d.name))
			continue
		}
		if d.locked {
			locked = d.name
			w.note(n + " is locked, so it isn't shown")
			continue
		}
		at := filepath.Join(root, n)
		in := slices.ContainsFunc(units, func(u Unit) bool { return strings.HasPrefix(n, u.Name+"/") })
		if err := os.MkdirAll(at, 0o700); err != nil {
			// Its place in the dataset around it is missing.
			w.note(fmt.Sprintf("%s has no folder in what is around it. Look into %s on the page ZFS", n, d.name))
			continue
		}
		c := exec.CommandContext(ctx, "mount", "-t", "zfs", "-o", "ro", d.name+"@"+snap, at)
		if out, err := c.CombinedOutput(); err != nil {
			return fmt.Errorf("%s can't be opened: %s", n, strings.Join(strings.Fields(string(out)), " "))
		}
		on, some = append(on, at), true
		// What is part of another one needs no line of its own, if it was there too.
		if i := slices.IndexFunc(units, func(u Unit) bool { return strings.HasPrefix(n, u.Name+"/") }); in && of[n] == units[i].Of+strings.TrimPrefix(n, units[i].Name) {
			continue
		}
		units = append(units, Unit{Name: n, Of: of[n]})
	}
	if !some && locked != "" {
		return ErrCopyLocked
	}
	return f(root, units)
}

// ErrCopyLocked means that a key is needed to look into a copy.
var ErrCopyLocked = errors.New("this copy is encrypted like its original. Type the key or password of the original to look into it")

func away(dir string) {
	for range 10 {
		if exec.Command("umount", dir).Run() == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	exec.Command("umount", "-l", dir).Run()
}

// clearDirs removes empty folders only. Should something still be mounted there, it stays.
func clearDirs(dir string) {
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		if e.IsDir() {
			clearDirs(filepath.Join(dir, e.Name()))
		}
	}
	syscall.Rmdir(dir)
}

// unview takes away what a program that was killed has left.
func (m *Manager) unview() {
	es, _ := filepath.Glob(filepath.Join(m.Temp, "view-*"))
	if len(es) == 0 {
		return
	}
	b, _ := os.ReadFile("/proc/self/mounts")
	var on []string
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 2 && f[2] == "zfs" {
			on = append(on, strings.NewReplacer(`\040`, " ", `\134`, `\`).Replace(f[1]))
		}
	}
	for _, e := range es {
		if strings.HasPrefix(filepath.Base(e), fmt.Sprintf("view-%d-", os.Getpid())) {
			continue
		}
		for _, d := range slices.Backward(on) {
			if strings.HasPrefix(d, e+"/") {
				away(d)
			}
		}
		clearDirs(e)
	}
}

func (w *work) poolList(ctx context.Context, version, p string) (out []Item, err error) {
	err = w.mounted(ctx, version, func(dir string, _ []Unit) error {
		at, s, err := inside(dir, p)
		if err != nil {
			return err
		}
		if !s.IsDir() {
			return errors.New("this isn't a folder")
		}
		out, err = listItems(at, p == "")
		return err
	})
	return out, err
}

func (w *work) poolBack(ctx context.Context, x Wish) error {
	return w.mounted(ctx, x.Version, func(dir string, units []Unit) error {
		return w.bring(ctx, dir, &Version{Name: x.Version, Units: units, Links: true}, x)
	})
}

// poolFetch lets f read one file of a version.
func (w *work) poolFetch(ctx context.Context, version, p string, f func(name string, t time.Time, r io.ReadSeeker) error) error {
	return w.mounted(ctx, version, func(dir string, _ []Unit) error {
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

// poolFind looks for names in all versions, the newest first. It takes as long as it may, and
// says then that there is more.
func (w *work) poolFind(ctx context.Context, text string) (out []Found, more bool, err error) {
	ok, err := w.poolOwn(ctx, false)
	if err != nil || !ok {
		return nil, false, err
	}
	names, err := w.poolVersionNames(ctx)
	if err != nil {
		return nil, false, err
	}
	till := time.Now().Add(45 * time.Second)
	at := map[string]int{}
	for _, v := range slices.Backward(names) {
		if time.Now().After(till) {
			return out, true, nil
		}
		err := w.mounted(ctx, v, func(dir string, _ []Unit) error {
			return filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if time.Now().After(till) {
					more = true
					return filepath.SkipAll
				}
				if err != nil || e.IsDir() || !strings.Contains(strings.ToLower(e.Name()), text) {
					return nil
				}
				r, _ := filepath.Rel(dir, p)
				i, ok := at[r]
				if !ok {
					if len(out) >= 300 {
						more = true
						return nil
					}
					i = len(out)
					at[r] = i
					out = append(out, Found{Path: r})
				}
				out[i].In = append(out[i].In, v)
				return nil
			})
		})
		if err != nil {
			return out, more, err
		}
	}
	return out, more, nil
}

// checkPool reads the newest version completely. ZFS compares all of it with its checksums.
//
// ZFS can repair a snapshot from its original (zfs receive -c), but that isn't used: with
// ZFS 2.4.5 the damaged file was right again in our test, and the snapshot couldn't be opened
// any more. A file that is damaged is right again as soon as it's changed and sent anew.
func (w *work) checkPool(ctx context.Context) (p Proof, version string, err error) {
	if ok, err := w.poolOwn(ctx, false); err != nil || !ok {
		return p, "", err
	}
	names, err := w.poolVersionNames(ctx)
	if err != nil || len(names) == 0 {
		return p, "", err
	}
	version = names[len(names)-1]
	base, snap := w.poolBase(), w.job.prefix()+version
	all, err := datasets(ctx, base)
	if err != nil {
		return p, version, err
	}
	var bad []dataset
	w.phase("reads it again and compares")
	for _, d := range all {
		if d.name == base {
			continue
		}
		ps, err := points(ctx, d.name)
		if err != nil {
			return p, version, err
		}
		x := named(ps, snap)
		if x == nil {
			continue
		}
		n, e := w.readThrough(ctx, d, snap)
		if ctx.Err() != nil {
			return p, version, context.Cause(ctx)
		}
		p.Files += x.files
		p.Bytes += n
		if e != nil {
			bad = append(bad, d)
		}
	}
	if len(bad) == 0 {
		return p, version, nil
	}
	// Which files are they?
	hit := map[string]bool{}
	w.mounted(ctx, version, func(dir string, _ []Unit) error {
		for _, d := range bad {
			n := strings.TrimPrefix(d.name, base+"/")
			buf := make([]byte, 1<<20)
			filepath.WalkDir(filepath.Join(dir, n), func(f string, e fs.DirEntry, err error) error {
				if ctx.Err() != nil || len(p.Damaged) >= 1000 {
					return filepath.SkipAll
				}
				r, _ := filepath.Rel(dir, f)
				if err == nil && e.Type().IsRegular() {
					if _, err = SumFile(ctx, f, buf); err == nil {
						return nil
					}
				}
				if err != nil && ctx.Err() == nil && !slices.Contains(p.Damaged, r) {
					p.Damaged, hit[d.name] = append(p.Damaged, r), true
				}
				return nil
			})
		}
		return nil
	})
	for _, d := range bad {
		if !hit[d.name] {
			p.Damaged = append(p.Damaged, strings.TrimPrefix(d.name, base+"/"))
		}
	}
	if ctx.Err() != nil {
		return p, version, context.Cause(ctx)
	}
	return p, version, nil
}

// readThrough reads all of a snapshot, and keeps nothing of it.
func (w *work) readThrough(ctx context.Context, d dataset, snap string) (int64, error) {
	a := []string{"send", "-L", "-c", "-e"}
	if d.encrypted {
		a = []string{"send", "-w"}
	}
	c := exec.Command("zfs", append(a, d.name+"@"+snap)...)
	group(c)
	out, err := c.StdoutPipe()
	if err != nil {
		return 0, err
	}
	if err := c.Start(); err != nil {
		return 0, err
	}
	over := context.AfterFunc(ctx, func() { end(c, syscall.SIGTERM) })
	defer over()
	var n int64
	buf, told := make([]byte, 1<<20), time.Now()
	for {
		k, err := out.Read(buf)
		n += int64(k)
		if time.Since(told) > 500*time.Millisecond {
			told = time.Now()
			w.m.step(w.g, func(x *Now) { x.Moved += n - x.Bytes; x.Bytes = n; x.File = d.name })
		}
		if err != nil {
			break
		}
	}
	return n, c.Wait()
}

// forgetPool removes our snapshots and bookmarks from the sources of a job that is gone. The
// copies stay.
func (m *Manager) forgetPool(ctx context.Context, j Job) error {
	if !validID.MatchString(j.ID) {
		return errors.New("this isn't a job")
	}
	all, err := datasets(ctx, "")
	if err != nil {
		return err
	}
	var bad error
	for _, d := range all {
		if d.job != "" {
			continue
		}
		ps, err := points(ctx, d.name)
		bad = errors.Join(bad, err)
		for _, p := range ps {
			if _, ok := j.made(p.name); ok {
				sign := map[bool]string{true: "#", false: "@"}[p.mark]
				_, err := tool(ctx, "zfs", "destroy", d.name+sign+p.name)
				bad = errors.Join(bad, err)
			}
		}
	}
	return bad
}
