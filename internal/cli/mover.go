package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"arrayinspect/internal/api"
	"arrayinspect/internal/mover"
)

func moveFiles(c *api.Client, cmd string, o *options, out io.Writer) error {
	if len(o.set) > 0 {
		return errors.New("these choices are for \"settings set\" or \"share set\"")
	}
	var v api.Mover
	var err error
	switch cmd {
	case "mover start":
		if err = c.Do("POST", "/mover/start", api.Moving{Shares: o.rest}, &v); err != nil {
			return err
		}
		if o.json {
			return pretty(out, v)
		}
		for last := ""; v.Now != nil; { // until it has ended
			if s := strings.TrimSpace(v.Now.State + " " + v.Now.Why); v.Now.Why != "" && s != last {
				fmt.Fprintln(out, s)
				last = s
			}
			if err = c.Do("GET", "/mover?wait=10", nil, &v); err != nil {
				return err
			}
		}
	case "mover stop":
		err = c.Do("POST", "/mover/stop", nil, &v)
	default:
		err = c.Do("GET", "/mover", nil, &v)
	}
	if err != nil {
		return err
	}
	if o.json {
		return pretty(out, v)
	}
	if v.Now == nil && v.Last == nil {
		fmt.Fprintln(out, "The mover hasn't run since the server was started.")
	}
	if r := v.Now; r != nil {
		fmt.Fprintf(out, "The mover has been running since %s. %s\n", r.Began.Local().Format("2006-01-02 15:04:05"), moved(r))
		if r.Why != "" {
			fmt.Fprintln(out, "It's "+r.State+":", r.Why)
		} else if r.File != "" {
			fmt.Fprintln(out, "Now:", r.File)
		}
	} else if v.Last != nil {
		r := v.Last
		why := r.State
		if r.Why != "" {
			why += " (" + r.Why + ")"
		}
		fmt.Fprintf(out, "The last run was at %s and has %s. %s\n", r.Began.Local().Format("2006-01-02 15:04:05"), why, moved(r))
		for _, s := range r.Reasons {
			fmt.Fprintf(out, "- %s: %s\n", s.Path, s.Why)
		}
		if n := r.Left - len(r.Reasons); n > 0 {
			fmt.Fprintf(out, "- and %d more\n", n)
		}
	}
	return nil
}

func moved(r *mover.Run) string {
	s := fmt.Sprintf("Moved: %d files, %s.", r.Files, size(uint64(r.Bytes)))
	if r.Left > 0 {
		s += fmt.Sprintf(" Stayed: %d.", r.Left)
	}
	return s
}
