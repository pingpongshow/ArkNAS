package pool

import (
	"arrayinspect/internal/luks"
	"arrayinspect/internal/recrypt"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

func (l *Linux) Scrub(p *Pool) error {
	if p.FS == "zfs" {
		_, err := tool("zpool", "scrub", zpool(p))
		return err
	}
	return l.run(p, "scrub", "btrfs", "scrub", "start", "-B", l.folder(p))
}

func (l *Linux) ScrubStop(p *Pool) error {
	if p.FS == "zfs" {
		_, err := tool("zpool", "scrub", "-s", zpool(p))
		return unless(err, "no active scrub")
	}
	_, err := tool("btrfs", "scrub", "cancel", l.folder(p))
	return unless(err, "not running")
}

// unless ignores an error that says a certain thing.
func unless(err error, text string) error {
	if err != nil && strings.Contains(err.Error(), text) {
		return nil
	}
	return err
}

var (
	rawField = regexp.MustCompile(`(?m)^\s*(\w+): (\d+)$`)
	inFile   = regexp.MustCompile(`\(path: (.*)\)`)
	permille = regexp.MustCompile(`\(([\d.]+)%\)`)
)

func (l *Linux) Pass(p *Pool) (g Pass, err error) {
	if p.FS == "zfs" {
		return l.passZFS(p)
	}
	running, failed, err := l.busy(p, "scrub")
	if err != nil {
		return g, err
	}
	dir := l.folder(p)
	if m := permille.FindStringSubmatch(say("btrfs", "scrub", "status", "--raw", dir)); m != nil {
		f, _ := strconv.ParseFloat(m[1], 64)
		g.Percent = int(min(f, 100))
	}
	if running {
		g.Running = true
		return g, nil
	}
	n := map[string]uint64{}
	out := say("btrfs", "scrub", "status", "-R", "--raw", dir)
	for _, m := range rawField.FindAllStringSubmatch(out, -1) {
		n[m[1]], _ = strconv.ParseUint(m[2], 10, 64)
	}
	if !strings.Contains(out, "finished") {
		if failed != "" && !strings.Contains(failed, "cancel") && !strings.Contains(failed, "interrupt") {
			g.Why = failed
		}
		return g, nil // it was cut short
	}
	exec.Command("systemctl", "reset-failed", unitOf(p, "scrub")).Run() // it also "fails" if it found errors
	g.Finished, g.Percent, g.Fixed, g.Lost = true, 100, n["corrected_errors"]*4096, n["uncorrectable_errors"]
	if g.Lost > 0 {
		for _, m := range inFile.FindAllStringSubmatch(say("journalctl", "-k", "-b", "-o", "cat", "--no-pager", "--grep", "BTRFS.*path: "), -1) {
			if !slices.Contains(g.Files, m[1]) && len(g.Files) < 100 {
				g.Files = append(g.Files, m[1])
			}
		}
	}
	return g, nil
}

func (l *Linux) passZFS(p *Pool) (g Pass, err error) {
	s, err := l.zstatus(p)
	if err != nil {
		return g, err
	}
	if s.Scan.Function != "SCRUB" { // a resilver takes its place, and it's begun again after that
		g.Running = s.Scan.State == "SCANNING"
		return g, nil
	}
	num := func(n string) uint64 { x, _ := strconv.ParseUint(n, 10, 64); return x }
	total, _ := s.Scan.Total.Float64()
	done, _ := s.Scan.Done.Float64()
	if total > 0 {
		g.Percent = min(100, int(done/total*100))
	}
	switch s.Scan.State {
	case "SCANNING":
		g.Running = true
	case "FINISHED":
		g.Began, g.Ended = s.when()
		g.Finished, g.Percent, g.Fixed, g.Lost = true, 100, num(s.Scan.Fixed.String()), num(s.Scan.Errors.String())
		if g.Lost > 0 {
			if _, list, ok := strings.Cut(say("zpool", "status", "-v", zpool(p)), "following files:"); ok {
				for _, x := range strings.Split(list, "\n") {
					if x = strings.TrimSpace(x); x != "" && len(g.Files) < 100 {
						g.Files = append(g.Files, strings.TrimPrefix(x, l.folder(p)+"/"))
					}
				}
			}
		}
	}
	return g, nil
}

// Forget resets the counts of errors, after everything was found right or repaired.
func (l *Linux) Forget(p *Pool) error {
	if p.FS == "zfs" {
		_, err := tool("zpool", "clear", zpool(p))
		return err
	}
	_, err := tool("btrfs", "device", "stats", "-z", l.folder(p))
	if err != nil && strings.Contains(err.Error(), "exit status") { // it says so if there were errors
		return nil
	}
	return err
}

// unseal opens a drive that was just encrypted.
func (l *Linux) unseal(node string, key luks.Secret) error {
	return recrypt.Open("/dev/"+node, mapper(node), key, false, !l.hides.Load())
}

// Hide says whether encrypted drives, from their next opening on, aren't told which space is
// free. Then nobody who has one can see how full it is.
func (l *Linux) Hide(on bool) { l.hides.Store(on) }

// Hidden reports whether encryption keeps SSDs from being told.
func (l *Linux) Hidden(p *Pool) bool {
	return slices.ContainsFunc(p.Devices, func(d Device) bool {
		return d.Vault && d.Node != "" && !trims(d.path()) && trims("/dev/"+d.Node)
	})
}

// trims reports whether a device can be told about free space.
func trims(path string) bool {
	name := filepath.Base(follow(path))
	read := func(f string) string {
		at := "/sys/class/block/" + name
		if _, err := os.Stat(at + "/queue"); err != nil {
			at += "/.." // a partition's queue is its drive's
		}
		b, _ := os.ReadFile(at + "/queue/" + f)
		return strings.TrimSpace(string(b))
	}
	n, _ := strconv.ParseUint(read("discard_max_bytes"), 10, 64)
	return n > 0
}

// CanTrim is about SSDs of pools only. Nothing in this system ever trims a disk of the
// array: parity would no longer fit.
func (l *Linux) CanTrim(p *Pool) bool {
	t, err := l.taken()
	if err != nil || slices.ContainsFunc(p.Devices, func(d Device) bool { return t[d.Drive] }) {
		return false
	}
	return slices.ContainsFunc(p.Devices, func(d Device) bool { return trims(d.path()) })
}

func (l *Linux) Trim(p *Pool) error {
	if !l.CanTrim(p) { // once more: the array may have changed
		return errors.New("its drives can't be trimmed")
	}
	if p.FS == "zfs" {
		_, err := tool("zpool", "trim", zpool(p))
		return err
	}
	if l.Where(p) == "" {
		return errors.New("it isn't open")
	}
	return l.run(p, "trim", "fstrim", l.folder(p))
}

// Room is how full an open pool is. It reads nothing from the drives.
func (l *Linux) Room(p *Pool) (r Room) {
	var s syscall.Statfs_t
	if within(10e9, func() error { return syscall.Statfs(l.folder(p), &s) }) != nil || s.Blocks == 0 {
		return r
	}
	b := uint64(s.Bsize)
	r.Bytes, r.Used = (s.Blocks-s.Bfree+s.Bavail)*b, (s.Blocks-s.Bfree)*b
	if p.FS == "zfs" { // the folder's own dataset shows only its own files
		if out, err := tool("zfs", "list", "-Hp", "-d", "0", "-o", "used,available", zpool(p)); err == nil {
			if f := strings.Fields(out); len(f) == 2 {
				used, _ := strconv.ParseUint(f[0], 10, 64)
				free, _ := strconv.ParseUint(f[1], 10, 64)
				r.Bytes, r.Used = used+free, used
			}
		}
	}
	if p.FS == "btrfs" {
		at := "/sys/fs/btrfs/" + p.UUID + "/allocation/"
		read := func(f string) uint64 {
			b, _ := os.ReadFile(at + f)
			n, _ := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
			return n
		}
		var all uint64
		for _, d := range p.data() {
			all += uint64(d.Bytes)
		}
		given := read("data/disk_total") + read("metadata/disk_total") + read("system/disk_total") + read("mixed/disk_total")
		have, used := read("metadata/total_bytes"), read("metadata/bytes_used")+read("global_rsv_size")
		// No space is left to give to anything, and that of the records is nearly used up.
		r.Tight = given > 0 && all > 4<<30 && given+1<<30 > all && have > 0 && used > have-have/10
	}
	return r
}
