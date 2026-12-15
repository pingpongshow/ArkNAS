package pool

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"arrayinspect/internal/mnt"
)

const scrubHint = "Every file is still right, because the other copy was used. Check the drive's health and its cable. If the number grows, replace the drive"

// here reports whether the kernel still knows a pool's drive.
func here(d Device) bool {
	_, err := os.Stat("/sys/class/block/" + d.Node)
	return err == nil
}

func (l *Linux) Watch(p *Pool) Condition {
	var gone []string
	for _, d := range p.data() {
		if !here(d) {
			gone = append(gone, d.ID)
		}
	}
	dead := func(f string, a ...any) Condition {
		return Condition{Grade: Dead, Text: fmt.Sprintf(f, a...), Lost: gone,
			Do: "Stop the programs that use it, and close the pool. Look at the drives and their cables, and then open it again"}
	}
	switch p.FS {
	case "btrfs":
		return l.watchBtrfs(p, gone, dead)
	case "zfs":
		return l.watchZFS(p, dead)
	}
	if len(gone) > 0 {
		return dead("its drive %s is gone", gone[0])
	}
	// A filesystem that was shut down by an error refuses even this. The answer comes from
	// memory, because it's asked for all the time.
	err := within(10*time.Second, func() error {
		f, err := os.Open(l.folder(p))
		if err != nil {
			return err
		}
		defer f.Close()
		if _, err := f.Readdirnames(1); err != io.EOF {
			return err
		}
		return nil
	})
	if err != nil {
		return dead("its files can't be read (%v)", err)
	}
	if mnt.ReadOnly(l.folder(p)) {
		return dead("the filesystem stopped writing after an error")
	}
	return Condition{}
}

// watchBtrfs reads only what the kernel has in memory.
func (l *Linux) watchBtrfs(p *Pool, gone []string, dead func(string, ...any) Condition) Condition {
	if mnt.ReadOnly(l.folder(p)) {
		return dead("Btrfs stopped writing after an error")
	}
	var bad []string
	count := map[string]uint64{}
	lost := slices.Clone(gone)
	dir := "/sys/fs/btrfs/" + p.UUID + "/devinfo"
	es, _ := os.ReadDir(dir)
	missing := 0
	for _, e := range es {
		at := filepath.Join(dir, e.Name())
		id := "device " + e.Name()
		for _, d := range p.Devices {
			if strconv.FormatUint(d.Info.Number, 10) == e.Name() {
				id = d.ID
			}
		}
		if b, _ := os.ReadFile(filepath.Join(at, "missing")); strings.TrimSpace(string(b)) == "1" {
			missing++
			continue
		}
		if slices.Contains(gone, id) {
			continue
		}
		n := map[string]uint64{}
		b, _ := os.ReadFile(filepath.Join(at, "error_stats"))
		for _, x := range strings.Split(string(b), "\n") {
			if f := strings.Fields(x); len(f) == 2 {
				n[f[0]], _ = strconv.ParseUint(f[1], 10, 64)
			}
		}
		for _, x := range n {
			count[id] += x
		}
		if s := mistakes(n["read_errs"], n["write_errs"]+n["flush_errs"], n["corruption_errs"]+n["generation_errs"]); s != "" {
			bad = append(bad, id+": "+s)
		}
	}
	switch {
	case len(gone)+missing > survives(p.Profile, len(p.data())+missing) && len(gone) > 0:
		return dead("too many of its drives are gone: %s", strings.Join(gone, " and "))
	case len(gone)+missing > 0:
		for _, id := range p.Missing {
			if !slices.Contains(lost, id) {
				lost = append(lost, id)
			}
		}
		return Condition{Grade: Weak, Lost: lost, Errors: count, Text: strings.Join(lost, " and ") + " is missing"}
	case len(bad) > 0:
		return Condition{Grade: Errors, Errors: count, Text: strings.Join(bad, "; "), Do: scrubHint}
	}
	return Condition{}
}

// watchZFS asks for details only when ZFS says that something is wrong, or once a minute.
func (l *Linux) watchZFS(p *Pool, dead func(string, ...any) Condition) Condition {
	b, err := os.ReadFile("/proc/spl/kstat/zfs/" + zpool(p) + "/state")
	state := strings.TrimSpace(string(b))
	if err != nil {
		return dead("ZFS doesn't know it any more")
	}
	if state == "SUSPENDED" || state == "FAULTED" || state == "UNAVAIL" {
		c := dead("ZFS stopped using it (%s), because too many of its drives are gone or fail", strings.ToLower(state))
		c.Do = "Connect the drives again, and then use \"pool open\". If they don't come back, restart the server"
		return c
	}
	l.mu.Lock()
	old := l.zfs[p.Name]
	l.mu.Unlock()
	if old.state == state && time.Since(old.at) < time.Minute {
		return old.c
	}
	s, err := l.zstatus(p)
	if err != nil {
		return old.c
	}
	c := Condition{Errors: map[string]uint64{}}
	var bad, why []string
	num := func(n string) uint64 { x, _ := strconv.ParseUint(n, 10, 64); return x }
	for _, v := range s.all() {
		id := v.Path
		for _, d := range p.Devices {
			if d.Info.ZFS != nil && strconv.FormatUint(d.Info.ZFS.GUID, 10) == v.GUID.String() {
				id = d.ID
				break
			} else if follow(v.Path) == follow(d.path()) {
				id = d.ID
			}
		}
		c.Errors[id] += num(v.Read.String()) + num(v.Write.String()) + num(v.Bad.String())
		if v.State != "ONLINE" {
			if len(p.Missing) == 1 && !slices.ContainsFunc(p.Devices, func(d Device) bool { return d.ID == id }) {
				id = p.Missing[0]
			}
			c.Lost = append(c.Lost, id)
			how := map[string]string{"UNAVAIL": "missing", "CANT_OPEN": "missing", "REMOVED": "missing", "FAULTED": "broken", "OFFLINE": "switched off", "DEGRADED": "failing"}[v.State]
			if how == "" {
				how = "not in use (" + v.State + ")"
			}
			why = append(why, id+" is "+how)
		} else if t := mistakes(num(v.Read.String()), num(v.Write.String()), num(v.Bad.String())); t != "" {
			bad = append(bad, id+": "+t)
		}
	}
	switch {
	case len(why) > 0 || state == "DEGRADED":
		c.Grade, c.Text = Weak, strings.Join(why, ", ")
	case len(bad) > 0:
		c.Grade, c.Text, c.Do = Errors, strings.Join(bad, "; "), scrubHint
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.zfs == nil {
		l.zfs = map[string]seen{}
	}
	l.zfs[p.Name] = seen{state, time.Now(), c}
	return c
}

type seen struct {
	state string
	at    time.Time
	c     Condition
}

// broken reports errors that mean that a filesystem can't be written any more, so that
// waiting for it or asking it to store something is of no use.
func broken(err error) bool {
	return errors.Is(err, syscall.EIO) || errors.Is(err, syscall.EROFS) || errors.Is(err, errSlow)
}

// Stuck reports whether ZFS waits for drives of a pool that has failed. It does that without
// end, also if the pool's folder is gone already, and then the computer can't be switched off
// in the usual way. Disks of the array count too. This asks the kernel and nobody else, because
// ZFS's own programs could wait as well.
func Stuck() bool {
	fs, _ := filepath.Glob("/proc/spl/kstat/zfs/*/state")
	return slices.ContainsFunc(fs, func(f string) bool {
		b, _ := os.ReadFile(f)
		return strings.TrimSpace(string(b)) == "SUSPENDED"
	})
}
