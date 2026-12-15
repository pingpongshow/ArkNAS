package journal

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"arrayinspect/internal/stick"
)

// Stick keeps the logs on the stick from which the server was started. run is the kernel's
// number of this run.
func Stick(run string) *Runs {
	id := ""
	b, _ := os.ReadFile("/proc/cmdline")
	for _, f := range strings.Fields(string(b)) {
		if x, ok := strings.CutPrefix(f, "arknas.id="); ok {
			id = x
		}
	}
	s := &Runs{State: "/run/arknas/log-place", Run: run, Booted: time.Now(), Lines: Now}
	if b, err := os.ReadFile("/proc/stat"); err == nil { // it stays the same, while the clock may be set
		for l := range strings.Lines(string(b)) {
			if v, ok := strings.CutPrefix(l, "btime "); ok {
				if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
					s.Booted = time.Unix(n, 0)
				}
			}
		}
	}
	s.Open = func(write bool) (Region, func(), error) {
		d, err := stick.Find(id)
		if err != nil {
			return nil, nil, err
		}
		r, err := stick.OpenRegion(d, RunsPath, write)
		if errors.Is(err, os.ErrNotExist) {
			err = ErrNoRoom
		}
		if err != nil {
			return nil, nil, err
		}
		return r, func() { r.Close() }, nil
	}
	return s
}
