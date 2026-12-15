package cooling

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Find tries all drivers for motherboards, and returns those that have found something.
func Find(ctx context.Context, sys Sys) ([]string, error) {
	var out []string
	count := func() int { a, b := sys.Look(); return len(a) + len(b) }
	loaded := func(d string) bool {
		_, err := filepath.EvalSymlinks(filepath.Join(string(sys), "module", strings.ReplaceAll(d, "-", "_")))
		return err == nil
	}
	for _, d := range Drivers {
		if loaded(d) {
			out = append(out, d) // it was found before
			continue
		}
		before := count()
		c, end := context.WithTimeout(ctx, 20*time.Second)
		err := exec.CommandContext(c, "modprobe", "-q", d).Run()
		end()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil { // there is no such chip
			continue
		}
		time.Sleep(300 * time.Millisecond)
		if count() > before {
			out = append(out, d)
		} else {
			exec.Command("modprobe", "-q", "-r", d).Run()
		}
	}
	return out, nil
}

// Begin loads the drivers that were found some time.
func Begin(s Settings) error {
	for _, c := range s.Chips {
		if slices.Contains(Drivers, c) {
			if out, err := exec.Command("modprobe", c).CombinedOutput(); err != nil {
				return fmt.Errorf("the driver %s can't be loaded: %s", c, strings.TrimSpace(string(out)))
			}
		}
	}
	return nil
}
