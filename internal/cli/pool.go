package cli

import (
	"fmt"
	"io"
	"strings"

	"arrayinspect/internal/api"
)

func pools(out io.Writer, v []api.Pool) {
	if len(v) == 0 {
		fmt.Fprintln(out, "There are no pools.")
	}
	for _, p := range v {
		name := p.Name
		if !p.Known {
			name = "Not in the settings"
			if p.Name != "" {
				name += ": " + p.Name
			}
		}
		what := p.Filesystem
		if p.Profile != "" {
			what += " " + p.Profile
		}
		if p.Encrypted {
			what += ", encrypted"
		}
		fmt.Fprintf(out, "%s  %s  %s", name, p.State, what)
		if p.State == "open" {
			fmt.Fprintf(out, "  %s used of %s  at %s", size(p.Used), size(p.Bytes), p.Mounted)
		}
		fmt.Fprintln(out)
		if p.Trouble != "" {
			fmt.Fprintf(out, "  %s: %s\n  %s\n", strings.ToUpper(p.Health), p.Trouble, p.Do)
		}
		if s := p.Scrub; s != nil {
			switch {
			case s.Outcome == "":
				fmt.Fprintf(out, "  a scrub is running: %d%%\n", p.ScrubDone)
			case s.Outcome == "finished":
				fmt.Fprintf(out, "  last scrub: %s, %s repaired, %d places lost\n", when(s.Ended), size(s.Fixed), s.Lost)
			default:
				fmt.Fprintf(out, "  last scrub: %s, %s. %s\n", when(s.Ended), s.Outcome, s.Why)
			}
		}
		if p.Work != "" {
			fmt.Fprintf(out, "  %s: %d%%\n", p.Work, p.Percent)
		}
		for _, d := range p.Drives {
			role := ""
			if d.Role != "" {
				role = "  for " + d.Role
			}
			fmt.Fprintf(out, "  %s  %s  %s%s\n", d.Device, size(uint64(d.Bytes)), d.ID, role)
		}
		for _, m := range p.Missing {
			fmt.Fprintln(out, "  missing: "+m)
		}
		for _, x := range append(p.Problems, p.Notes...) {
			fmt.Fprintln(out, "  "+x)
		}
		if p.Why != "" {
			fmt.Fprintln(out, "  "+p.Why)
		}
	}
}
