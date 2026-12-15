// Command inspect checks whether an Unraid server's disks and settings could be
// moved safely. It only reads.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"arrayinspect/internal"
	"arrayinspect/internal/disk"
	"arrayinspect/internal/guard"
	"arrayinspect/internal/report"
)

func main() { os.Exit(run()) }

func fail(v ...any) int { fmt.Fprintln(os.Stderr, v...); return 3 }

func run() int {
	cfg := flag.String("config", "", "copy of the Unraid stick's config folder")
	super := flag.String("super", "", "array file, if it isn't in the config folder")
	images := flag.String("images", "", "list of disk images to check instead of real drives")
	out := flag.String("out", "out", "folder for the reports")
	samples := flag.Int("samples", 2000, "how many places to compare with parity")
	lock := flag.Bool("lock", false, "first make every drive read-only in the kernel (never use this on a running server)")
	lockOnly := flag.Bool("lock-only", false, "make every drive read-only, then stop")
	except := flag.String("except", "", "drive names to leave unlocked, separated by commas")
	flag.Parse()
	if *cfg == "" && *super == "" && !*lockOnly {
		flag.Usage()
		return 3
	}
	o := internal.Options{ConfigDir: *cfg, Super: *super, Samples: *samples, Live: *images == ""}
	var err error
	if o.Live {
		o.Disks, err = disk.Scan("/sys")
	} else {
		o.Disks, err = disk.Manifest(*images)
	}
	if err != nil {
		return fail("Could not list the drives:", err)
	}
	if *lock || *lockOnly {
		if !o.Live {
			return fail("-lock works only with real drives")
		}
		var names []string
		for _, d := range o.Disks {
			if !strings.Contains(","+*except+",", ","+d.Name+",") {
				names = append(names, d.Name)
			}
		}
		res, err := guard.Lock(names)
		if err != nil {
			return fail("Stopped:", err)
		}
		fmt.Printf("Made read-only: %d devices\n", len(res))
		if *lockOnly {
			return 0
		}
	}
	o.Progress = func(d, t int) {
		if d%200 == 0 {
			fmt.Printf("Comparing with parity: %d of %d\n", d, t)
		}
	}
	if err := os.MkdirAll(*out, 0o700); err != nil {
		return fail(err)
	}
	var r *report.Report
	for _, v := range []struct {
		name   string
		redact bool
	}{{"report-to-share", true}, {"report-private", false}} {
		o.Redact = v.redact
		r = internal.Run(&o)
		for ext, f := range map[string]func(io.Writer) error{".html": r.HTML, ".json": r.JSON} {
			w, err := os.OpenFile(filepath.Join(*out, v.name+ext), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
			if err != nil {
				return fail(err)
			}
			if err := f(w); err != nil {
				return fail(err)
			}
			if err := w.Close(); err != nil {
				return fail(err)
			}
		}
	}
	fmt.Printf("\n%s\n%s\n\n", strings.ToUpper(r.Headline), r.NextSteps)
	for _, f := range r.Findings {
		fmt.Printf("%-8s %s\n", f.Level, f.Title)
		if f.Level >= report.Warn && f.Detail != "" {
			fmt.Printf("         %s\n", f.Detail)
		}
	}
	fmt.Printf("\nReports saved in %s\n", *out)
	return map[string]int{"ready": 0, "warnings": 1, "not-ready": 2}[r.Verdict]
}
