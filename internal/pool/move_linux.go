package pool

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/match"
)

// The copying of a move runs as a unit of its own, so that it goes on while the daemon is
// restarted. It leaves a mark when everything was copied. The mark is in /run, so after a
// restart of the computer the copying begins again, and only copies what is missing.

// copyArgs keep owners, rights, hard links, ACLs, extended attributes and sparse files, and
// stay in this filesystem: what is mounted below it, such as Docker's layers, isn't the pool's.
var copyArgs = []string{"-aHAXSx", "--numeric-ids", "--delete"}

// While the pool is used, files may vanish during the copying (rsync's code 24). That is
// fine, because the last pass copies them again from the closed pool. That one must be whole.
const (
	liveCopy = `rsync "$@"; r=$?; if [ $r -eq 0 ] || [ $r -eq 24 ]; then : > "$0"; exit 0; fi; exit $r`
	lastCopy = `rsync "$@" && : > "$0"`
)

func (l *Linux) movePlace(p *Pool) string { return filepath.Join(l.Run, "move", p.Name) }
func (l *Linux) moveMark(p *Pool) string  { return filepath.Join(l.Run, p.Name+".moved") }

// target is the filesystem on the drive that a move goes to.
func (l *Linux) target(c *Change) (Device, error) {
	ds, end, err := l.Drives()
	if err != nil {
		return Device{}, err
	}
	defer end()
	for _, d := range ds {
		if len(d.On) == 0 || len(match.Find(c.New[0], []*disk.Disk{d.Disk})) == 0 {
			continue
		}
		x := d.On[0]
		if x.Vault && !opened(x.Node) {
			return x, fmt.Errorf("%s is locked", c.New[0])
		}
		return x, nil
	}
	return Device{}, fmt.Errorf("%s isn't connected", c.New[0])
}

// mountNew opens the new drive at a place of its own, which programs don't know.
func (l *Linux) mountNew(p *Pool, c *Change) (string, error) {
	dir := l.movePlace(p)
	if mounted(dir) {
		return dir, nil
	}
	x, err := l.target(c)
	if err != nil {
		return "", err
	}
	if err := release(&Pool{Devices: []Device{x}}); err != nil { // drives that no pool uses are read-only
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if _, err := tool("mount", "-t", "xfs", "-o", "noatime", x.path(), dir); err != nil {
		return "", err
	}
	return dir, nil
}

func (l *Linux) beginMove(p *Pool, c *Change) error {
	from := l.folder(p)
	if l.Where(p) == "" {
		return errors.New("the pool isn't open")
	}
	to, err := l.mountNew(p, c)
	if err != nil {
		return err
	}
	os.Remove(l.moveMark(p))
	return l.run(p, "move", append([]string{"/bin/sh", "-c", liveCopy, l.moveMark(p)}, append(copyArgs, from+"/", to+"/")...)...)
}

func (l *Linux) progressMove(p *Pool, c *Change) (Progress, error) {
	run, failed, err := l.busy(p, "move")
	switch {
	case err != nil:
		return Progress{}, err
	case run:
		return Progress{State: Running, Percent: int(min(99, 100*used(l.movePlace(p))/max(1, used(l.folder(p)))))}, nil
	case failed != "":
		return Progress{State: Failed, Why: failed}, nil
	}
	if _, err := os.Stat(l.moveMark(p)); err == nil && mounted(l.movePlace(p)) {
		return Progress{State: Done, Percent: 100}, nil
	}
	return Progress{State: Waiting}, nil
}

func used(dir string) uint64 {
	var s syscall.Statfs_t
	if syscall.Statfs(dir, &s) != nil {
		return 0
	}
	return (s.Blocks - s.Bfree) * uint64(s.Bsize)
}

func (l *Linux) Finish(p *Pool, c *Change, from string) error {
	to, err := l.mountNew(p, c)
	if err != nil {
		return err
	}
	if run, _, _ := l.busy(p, "move"); run {
		return errors.New("the first copying still runs")
	}
	mark := l.moveMark(p) + "-last"
	os.Remove(mark)
	if err := l.run(p, "move", append([]string{"/bin/sh", "-c", lastCopy, mark}, append(copyArgs, from+"/", to+"/")...)...); err != nil {
		return err
	}
	for {
		run, failed, err := l.busy(p, "move")
		if err != nil {
			return err
		}
		if !run {
			if failed != "" {
				return errors.New(failed)
			}
			break
		}
		time.Sleep(2 * time.Second)
	}
	if _, err := os.Stat(mark); err != nil {
		return errors.New("the last copying didn't reach its end")
	}
	os.Remove(mark)
	if _, err := tool("sync", "-f", to); err != nil {
		return err
	}
	return l.unmountNew(p)
}

func (l *Linux) unmountNew(p *Pool) error {
	dir := l.movePlace(p)
	if mounted(dir) {
		if _, err := tool("umount", dir); err != nil {
			return fmt.Errorf("the new drive can't be let go: %w. In use by %s", err, who(dir, ""))
		}
	}
	syscall.Rmdir(dir) // only if it's empty
	return nil
}

func (l *Linux) Unmove(p *Pool, c *Change) error {
	exec.Command("systemctl", "stop", unitOf(p, "move")).Run()
	os.Remove(l.moveMark(p))
	if err := l.unmountNew(p); err != nil {
		return err
	}
	if x, err := l.target(c); err == nil && !x.Vault { // an encrypted one is locked as the move ends
		return hold(&Pool{Devices: []Device{x}})
	}
	return nil
}
