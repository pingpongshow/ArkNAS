package pool

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/guard"
	"arrayinspect/internal/luks"
	"arrayinspect/internal/match"
	"arrayinspect/internal/parttable"
	"arrayinspect/internal/recrypt"
)

// where finds the partition that a drive has for a pool, whatever is on it now.
func (l *Linux) where(id string) (d Device, err error) {
	ds, err := disk.Scan("/sys")
	if err != nil {
		return d, err
	}
	found := match.Find(id, ds)
	if len(found) != 1 {
		return d, fmt.Errorf("%s isn't connected", id)
	}
	x := found[0]
	if err := x.Open(); err != nil {
		return d, err
	}
	defer x.Close()
	n := 1
	if x.Table.Unraid() {
		n = 4
	}
	i := slices.IndexFunc(x.Table.Parts, func(p parttable.Part) bool { return p.Number == n })
	if x.TableErr != nil || i < 0 {
		return d, fmt.Errorf("%s has no partition for a pool", id)
	}
	if t, err := l.taken(); err != nil {
		return d, err
	} else if t[x.Name] {
		return d, fmt.Errorf("%s belongs to the array", id)
	}
	return Device{Drive: x.Name, Node: part(x.Name, n), ID: id, Bytes: x.Table.Parts[i].Bytes}, nil
}

func (l *Linux) Shrink(p *Pool) error {
	for _, d := range p.Devices {
		if err := recrypt.Shrink(p.FS, l.folder(p), d.Info.Number, d.Bytes); err != nil {
			return fmt.Errorf("%s: %w", d.ID, err)
		}
	}
	return nil
}

// Grow uses all of the space again.
func (l *Linux) Grow(p *Pool) (err error) {
	if l.Where(p) == "" {
		return nil
	}
	for _, d := range p.Devices {
		err = errors.Join(err, recrypt.Grow(p.FS, l.folder(p), d.Info.Number))
	}
	return err
}

// Save and Turn work on a closed pool.
func (l *Linux) Save(p *Pool, c *Change) error {
	return l.each(p, func(d Device) error {
		return recrypt.With("/dev/"+d.Node, func(x recrypt.Device, size int64) error {
			if c.What == "decrypt" {
				if err := recrypt.Ready(x, size); err != nil {
					return err
				}
			}
			return recrypt.Save(x, size, c.What == "encrypt")
		})
	})
}

func (l *Linux) Turn(p *Pool, c *Change, key luks.Secret) error {
	return l.each(p, func(d Device) error { return recrypt.Turn("/dev/"+d.Node, l.Run, c.What == "encrypt", key) })
}

// each does something with every partition of a closed pool, which can be written meanwhile.
func (l *Linux) each(p *Pool, f func(d Device) error) (err error) {
	if err := os.MkdirAll(l.Run, 0o700); err != nil {
		return err
	}
	if err = release(p); err != nil {
		return errors.Join(err, hold(p))
	}
	for _, d := range p.Devices {
		if opened(d.Node) {
			err = fmt.Errorf("%s is still unlocked", d.ID)
		} else if err = f(d); err != nil {
			err = fmt.Errorf("%s: %w", d.ID, err)
		}
		if err != nil {
			break
		}
	}
	return errors.Join(err, hold(p))
}

func (l *Linux) Undo(ids []string, c *Change) error {
	var ds []Device
	for _, id := range ids { // all of them, or none
		d, err := l.where(id)
		if err != nil {
			return err
		}
		ds = append(ds, d)
	}
	for _, d := range ds {
		if opened(d.Node) {
			if err := luks.Run(nil, "close", mapper(d.Node)); err != nil {
				return err
			}
		}
	}
	return l.each(&Pool{Devices: ds}, func(d Device) error {
		return recrypt.With("/dev/"+d.Node, func(x recrypt.Device, size int64) error {
			return recrypt.Undo(x, size, c.What == "encrypt")
		})
	})
}

// Work starts the long part, unless it runs already. The service gets the key from systemd,
// which keeps it in memory that only the service can read.
func (l *Linux) Work(p *Pool, c *Change, key luks.Secret) error {
	if busy, _, err := recrypt.Running(crypter(p), l.Run); busy || err != nil {
		return err
	}
	var todo [][2]string
	for _, d := range p.Devices {
		s, _, err := recrypt.See("/dev/" + d.Node)
		if err != nil {
			return err
		}
		if s.Moving {
			todo = append(todo, [2]string{"/dev/" + d.Node, mapper(d.Node)})
		}
	}
	if len(todo) == 0 {
		return nil
	}
	return recrypt.Start(crypter(p), l.Run, todo, c.What == "encrypt", key)
}

func crypter(p *Pool) string { return "arknas-pool-crypt-" + p.Name }

// rest ends whatever works on the drives of a pool that has just been closed.
func (l *Linux) rest(p *Pool) {
	if busy, _, _ := recrypt.Running(crypter(p), l.Run); busy {
		recrypt.Stop(crypter(p))
	}
}

func (l *Linux) Clean(p *Pool) error {
	return l.each(p, func(d Device) error {
		return recrypt.With("/dev/"+d.Node, func(x recrypt.Device, size int64) error {
			if s := recrypt.Look(x, size); s.Moving {
				return errors.New("it isn't finished")
			} else if !s.Tail { // a cut came after this
				return nil
			}
			return recrypt.Wipe(x, size)
		})
	})
}

// turned is how far a change of encryption is.
func (l *Linux) turned(p *Pool, c *Change) (g Progress, err error) {
	if p.FS == "zfs" {
		busy, why, err := l.busy(p, "crypt")
		if err != nil {
			return g, err
		}
		return l.renewed(p, c, busy, why)
	}
	busy, why, err := recrypt.Running(crypter(p), l.Run)
	if err != nil {
		return g, err
	}
	var sum float64
	moving := false
	for _, d := range p.Devices {
		s, _, err := recrypt.See("/dev/" + d.Node)
		if err != nil {
			return g, err
		}
		moving = moving || s.Moving
		sum += s.Share
	}
	if sum /= float64(max(len(p.Devices), 1)); c.What == "decrypt" {
		sum = 1 - sum
	}
	g.Percent = min(99, int(sum*100))
	switch {
	case busy:
		g.State = Running
	case !moving:
		g.State, g.Percent = Done, 100
	default:
		g.State, g.Why = Waiting, why
	}
	return g, nil
}

// ---- ZFS

// mark says that a drive was prepared completely since the last start.
func (l *Linux) mark(p *Pool) string { return filepath.Join(l.Run, p.Name+".empty") }

func (l *Linux) renewed(p *Pool, c *Change, busy bool, why string) (g Progress, err error) {
	switch c.Stage {
	case stageRenew:
		if _, err := os.Stat(l.mark(p)); busy {
			g.State = Running
		} else if err == nil {
			g.State = Done
		} else {
			g.State, g.Why = Waiting, why
		}
		return g, nil
	case stageFill:
		d, err := l.where(c.Old)
		if err != nil {
			return g, err
		}
		d.Vault = c.What == "encrypt"
		s, err := l.zstatus(p)
		if err != nil {
			return g, err
		}
		return s.filled(d, c.Device, d.Vault && !opened(d.Node)), nil
	}
	g.State = Waiting
	return g, nil
}

// filled is how far ZFS is with a drive that takes its own place. was is its old number.
func (s *zstatus) filled(d Device, was string, shut bool) (g Progress) {
	var now *vdev
	old := false
	for _, v := range s.all() { // both have the same name
		if v.GUID.String() == was {
			old = true
		} else if follow(v.Path) == follow(d.path()) {
			now = &v
		}
	}
	switch {
	case now == nil || shut:
		g.State = Waiting
	case s.Scan.Function == "RESILVER" && s.Scan.State == "SCANNING":
		total, _ := s.Scan.Total.Float64()
		done, _ := s.Scan.Done.Float64()
		if g.State = Running; total > 0 {
			g.Percent = min(99, int(done/total*100))
		}
	case now.State == "ONLINE" && !old:
		g.State, g.Percent = Done, 100
	case now.State == "ONLINE":
		g.State, g.Percent = Running, 99 // the old number leaves in a moment
	case now.State == "FAULTED":
		g.State, g.Why = Failed, "it makes too many mistakes"
	default:
		g.State = Waiting
	}
	return g
}

// Renew takes a drive out of an open ZFS pool, and prepares it.
func (l *Linux) Renew(p *Pool, c *Change, key luks.Secret) error {
	if busy, _, err := l.busy(p, "crypt"); busy || err != nil {
		return err
	}
	if err := os.MkdirAll(l.Run, 0o700); err != nil {
		return err
	}
	os.Remove(l.mark(p))
	d, err := l.where(c.Old)
	if err != nil {
		return err
	}
	s, err := l.zstatus(p)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(s.all(), func(v vdev) bool { return v.GUID.String() == c.Device })
	if i < 0 {
		return fmt.Errorf("ZFS doesn't know %s any more", c.Old)
	}
	if s.all()[i].State == "ONLINE" {
		if _, err := tool("zpool", "offline", zpool(p), c.Device); err != nil {
			return err
		}
	}
	if opened(d.Node) {
		if err := luks.Run(nil, "close", mapper(d.Node)); err != nil {
			return err
		}
	}
	if err := guard.UnlockPart(d.Drive, d.Node); err != nil {
		return err
	}
	if err := blank("/dev/" + d.Node); err != nil {
		return err
	}
	if c.What == "decrypt" {
		return os.WriteFile(l.mark(p), nil, 0o600)
	}
	if err := luks.Run([]luks.Secret{key}, "luksFormat", "--type", "luks2", "--key-file", "KEY0", "/dev/"+d.Node); err != nil {
		return err
	}
	if err := luks.Run([]luks.Secret{key}, "open", "--type", "luks", "--key-file", "KEY0", "/dev/"+d.Node, mapper(d.Node)); err != nil {
		return err
	}
	how := "whole"
	switch {
	case zeroes(d.Drive):
		how = "wipe"
	case p.Profile == "mirror":
		how = "rest"
	}
	return l.runWith(p, "crypt", []string{"--expand-environment=no"}, append([]string{"sh", "-c", before, "sh", how, "/dev/mapper/" + mapper(d.Node), l.mark(p), "/dev/" + d.Node, fmt.Sprint(d.Bytes), fmt.Sprint(beyond(p))}, parts(p)...)...)
}

// zeroes reports whether a drive can wipe itself so that only zeros are read afterwards.
func zeroes(drive string) bool {
	b, _ := os.ReadFile("/sys/block/" + drive + "/queue/write_zeroes_unmap_max_hw_bytes")
	n, _ := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	return n > 0
}

// Rest reports whether Clear has to follow for a drive. A RAID-Z leaves small gaps between
// its blocks, where nothing is ever written, so there the whole drive is overwritten before.
func (l *Linux) Rest(p *Pool, id string) bool {
	d, err := l.where(id)
	return p.Profile == "mirror" && (err != nil || !zeroes(d.Drive))
}

// before removes what was on a drive, which stays readable otherwise. Its arguments:
// how: "wipe": the drive does it itself, and samples have to be zeros, or else it's "whole".
// "whole": all of it is overwritten. "rest": only what Clear leaves out at the end; the start of
// the drive, the end that ZFS never uses, and the start of each of the parts into which ZFS
// divides it. "zpool initialize" leaves out 4 MB there (ZFS 2.4.5): it notes how far it is with
// its own 4 MB at the start of the drive included, but compares without them.
// The unlocked drive, the file that says it has ended, the partition and its size, where the end
// begins, and the size and divisor of the parts, once for each kind of group.
const before = `set -e; how=$1 d=$2 said=$3 raw=$4 size=$5 end=$6; shift 6; m=1048576
if [ $how = wipe ]; then
	from=$((16 * m)) k=0
	blkdiscard --force --offset $from "$raw" || how=whole
	while [ $how = wipe ] && [ $k -lt 4000 ]; do
		at=$(((from + (size - from - m) / 4000 * k) / 65536))
		dd if="$raw" bs=65536 skip=$at count=1 iflag=direct status=none | cmp -s -n 65536 - /dev/zero || how=whole
		k=$((k + 1))
	done
fi
if [ $how = whole ]; then
	blkdiscard --force --zeroout --step 64MiB "$d"
else
	blkdiscard --force --zeroout --length 8MiB "$d"
	blkdiscard --force --zeroout --offset $((size / m * m - 24 * m)) "$d"
fi
if [ $how = rest ]; then
	blkdiscard --force --zeroout --step 64MiB --offset "$end" "$d"
	while [ $# -ge 2 ]; do
		k=1
		while at=$(((k * $1 / $2 / m + 3) * m)); [ $at -lt $end ]; do
			blkdiscard --force --zeroout --offset $at --length 8MiB "$d"
			k=$((k + 1))
		done
		shift 2
	done
fi
sync; echo $how > "$said"`

// parts are the sizes of ZFS' parts of a drive, each as a size and what it's divided by.
func parts(p *Pool) (out []string) {
	for _, d := range p.Devices {
		if inUse(d) == 0 {
			continue
		}
		t, n := d.Info.ZFS.Tree, 1
		if t.Type == "raidz" {
			n = len(t.Children)
		}
		x := []string{fmt.Sprint(uint64(1) << t.Shift), fmt.Sprint(n)}
		if !slices.ContainsFunc(slices.Collect(slices.Chunk(out, 2)), func(y []string) bool { return slices.Equal(x, y) }) {
			out = append(out, x...)
		}
	}
	return out
}

// beyond is where the part of a drive begins that ZFS never uses, because it uses only
// whole parts of a certain size. It may be too low, as nothing is on the drive yet.
func beyond(p *Pool) uint64 {
	at := uint64(0)
	for _, d := range p.Devices {
		if n := inUse(d); n > 0 && (at == 0 || n < at) {
			at = n
		}
	}
	return at &^ (1<<20 - 1)
}

// inUse is how much of a drive ZFS uses after its own 4 MB at the start. It's 0 if that isn't known.
func inUse(d Device) uint64 {
	z := d.Info.ZFS
	if z == nil || z.Tree.Asize == 0 || z.Tree.Shift == 0 || z.Tree.Shift > 50 {
		return 0
	}
	need := z.Tree.Asize >> z.Tree.Shift << z.Tree.Shift
	if n := uint64(len(z.Tree.Children)); z.Tree.Type == "raidz" {
		need = (need + n - 1) / n
	}
	return need
}

// Clear overwrites the free space of these drives, and reports how far that is. They are in
// an open pool, and ZFS leaves everything alone that is in use.
func (l *Linux) Clear(p *Pool, ids []string) (g Progress, err error) {
	s, err := l.zstatus(p)
	if err != nil {
		return g, err
	}
	if s.State != "ONLINE" {
		return Progress{State: Failed}, nil
	}
	var on []Device
	for _, d := range p.Devices {
		if slices.Contains(ids, d.ID) {
			on = append(on, d)
		}
	}
	g, start := s.cleared(on)
	if len(start) > 0 {
		_, err = tool("zpool", append([]string{"initialize", zpool(p)}, start...)...)
	}
	return g, err
}

// cleared is how far the free space of drives is overwritten, and which of them have to be started.
func (s *zstatus) cleared(on []Device) (g Progress, start []string) {
	var done, all float64
	g.State = Done
	for _, d := range on {
		v := s.has(d)
		if v == nil || v.Clear == "COMPLETE" {
			continue
		}
		g.State = Running
		if v.Clear != "ACTIVE" { // it wasn't begun, or somebody stopped it
			start = append(start, v.GUID.String())
		}
	}
	for _, d := range on {
		if v := s.has(d); v != nil {
			a, _ := v.Ready.Float64()
			b, _ := v.Whole.Float64()
			done, all = done+min(a, b), all+b
		}
	}
	if g.Percent = 100; g.State == Running {
		if g.Percent = 0; all > 0 {
			g.Percent = min(99, int(done/all*100))
		}
	}
	return g, start
}

// Fill puts the emptied drive in its own place again.
func (l *Linux) Fill(p *Pool, c *Change, key luks.Secret) error {
	d, err := l.where(c.Old)
	if err != nil {
		return err
	}
	if d.Vault = c.What == "encrypt"; d.Vault && !opened(d.Node) {
		if len(key) == 0 {
			return ErrKeyless
		}
		if err := l.Unlock(&Pool{Devices: []Device{d}}, key, false); err != nil {
			return err
		}
	}
	if err := guard.UnlockPart(d.Drive, d.Node); err != nil {
		return err
	}
	at, err := link(d)
	if err != nil {
		return err
	}
	s, err := l.zstatus(p)
	if err != nil {
		return err
	}
	for _, v := range s.all() {
		if v.GUID.String() != c.Device && follow(v.Path) == follow(d.path()) {
			_, err = tool("zpool", "online", zpool(p), v.GUID.String())
			return err
		}
	}
	_, err = tool("zpool", "replace", zpool(p), c.Device, at)
	return err
}

// Fit checks that every drive is large enough for ZFS with a header in front.
func (l *Linux) Fit(p *Pool) error {
	for _, d := range p.Devices {
		need := inUse(d)
		if need == 0 {
			return fmt.Errorf("the size of %s in the pool isn't known", d.ID)
		}
		have := uint64(d.Bytes-recrypt.Slot)&^(256<<10-1) - 4608<<10 // without ZFS' own labels
		if have < need {
			return fmt.Errorf("%s is too small by %s, because encryption needs some space and ZFS can't be made smaller. Make a new encrypted pool, and copy the files", d.ID, size(need-have))
		}
	}
	return nil
}
