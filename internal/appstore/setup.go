package appstore

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"slices"
	"strings"

	"arrayinspect/internal/docker"
)

// Step is a command that is run once in a program's container after it has started for the
// first time, such as one that makes its administrator. It runs as it is written, without a
// shell; a step that needs one names the image's own, such as ["sh", "-c", "…"].
type Step struct {
	Title   string   `toml:"title" json:"title"`
	Command []string `toml:"command" json:"-"`
	Service string   `toml:"service,omitempty" json:"service,omitempty"` // of a group, the container it runs in
	User    string   `toml:"user,omitempty" json:"-"`                    // in the container, if not its own
	Timeout int      `toml:"timeout,omitempty" json:"-"`                 // seconds
	// Interactive is a step that somebody does at a command line, in a container that runs
	// once like the program's own, with this command instead of the image's, while that one
	// is stopped. It is for programs that don't run before they have been set up so, such as
	// those that ask for a sign-in. Entrypoint replaces the image's own, if it is given.
	Interactive bool     `toml:"interactive,omitempty" json:"interactive,omitempty"`
	Entrypoint  []string `toml:"entrypoint,omitempty" json:"-"`
	// Show keeps what the step writes, such as a token that the program makes, and shows it
	// to the person under this title, instead of among the steps.
	Show string `toml:"show,omitempty" json:"-"`
	// WaitPort is a port in the container that has to answer before the step runs, for a
	// program that needs a while to start; with WaitPath, as a page that has to answer without
	// a fault of the server. WaitTime is how long that may take, in seconds.
	WaitPort int    `toml:"wait_port,omitempty" json:"-"`
	WaitPath string `toml:"wait_path,omitempty" json:"-"`
	WaitTime int    `toml:"wait_time,omitempty" json:"-"`
}

const (
	stepTime    = 120  // seconds, if the step doesn't say
	waitTime    = 300  // seconds, for its program, if the step doesn't say
	mostStep    = 1800 // seconds
	mostArgs    = 64
	mostSteps   = 16
	mostArgSize = 16 << 10
)

// Version is the same as long as the step is. A step that has run isn't run again before it
// changes.
func (x Step) Version() string {
	s := sha256.Sum256(fmt.Appendf(nil, "%q %q %q %q", x.Title, x.Command, x.Service, x.User))
	if x.Interactive {
		s = sha256.Sum256(fmt.Appendf(nil, "%q %q %q %q once %q", x.Title, x.Command, x.Service, x.User, x.Entrypoint))
	}
	return hex.EncodeToString(s[:8])
}

// Waits is how long the step may wait for its program, in seconds.
func (x Step) Waits() int {
	if x.WaitTime == 0 {
		return waitTime
	}
	return x.WaitTime
}

// Seconds is how long it may take.
func (x Step) Seconds() int {
	if x.Timeout == 0 {
		return stepTime
	}
	return x.Timeout
}

func checkSteps(xs []Step, many bool) error {
	if len(xs) > mostSteps {
		return fmt.Errorf("it has more than %d setup steps", mostSteps)
	}
	for i, x := range xs {
		at := fmt.Sprintf("setup step %d", i+1)
		switch {
		case x.Title == "":
			return fmt.Errorf("%s needs a title", at)
		case len(x.Command) == 0 || len(x.Command) > mostArgs || x.Command[0] == "":
			return fmt.Errorf("%s needs a command of at most %d words", at, mostArgs)
		case many && x.Service == "":
			return fmt.Errorf("%s needs the service of the group that it runs in", at)
		case !many && x.Service != "":
			return fmt.Errorf("%s is of a single container, so it has no service", at)
		case x.User != "" && !user.MatchString(x.User):
			return fmt.Errorf("%s: the user %q is a name or number", at, x.User)
		case x.Interactive && x.Timeout != 0:
			return fmt.Errorf("%s is done by somebody, so it has no timeout", at)
		case !x.Interactive && len(x.Entrypoint) > 0:
			return fmt.Errorf("%s runs in the program's own container, so it has no entrypoint", at)
		case len(x.Entrypoint) > mostArgs:
			return fmt.Errorf("%s has an entrypoint of more than %d words", at, mostArgs)
		case x.Interactive && (x.Show != "" || x.WaitPort != 0):
			return fmt.Errorf("%s is done by somebody, so it shows nothing and waits for nobody", at)
		case x.WaitPort < 0 || x.WaitPort > 65535:
			return fmt.Errorf("%s waits for a port that can't be", at)
		case (x.WaitPath != "" || x.WaitTime != 0) && x.WaitPort == 0:
			return fmt.Errorf("%s waits for a page or a time, so it needs wait_port", at)
		case x.WaitPath != "" && !strings.HasPrefix(x.WaitPath, "/"):
			return fmt.Errorf("%s: wait_path begins with /", at)
		case x.WaitTime < 0 || x.WaitTime > mostStep:
			return fmt.Errorf("%s may wait at most %d seconds", at, mostStep)
		case len(x.Show) > 80:
			return fmt.Errorf("%s: what it shows has a title of at most 80 characters", at)
		case x.Timeout < 0 || x.Timeout > mostStep:
			return fmt.Errorf("%s may take at most %d seconds", at, mostStep)
		}
		for _, a := range append(slices.Clone(x.Command), x.Entrypoint...) {
			if len(a) > mostArgSize {
				return fmt.Errorf("%s has a word longer than %d kB", at, mostArgSize>>10)
			}
		}
	}
	return nil
}

// Ready is a step with its command filled in.
type ReadyStep struct {
	Step
	Command    []string
	Entrypoint []string
	Version    string
}

// Steps are those of a program from a list, filled in for one installed under this name with
// these values, and what the person does afterwards.
func Steps(from, name string, a Around, values map[string]string) ([]ReadyStep, string, error) {
	e, ok := byFrom(from)
	if !ok {
		return nil, "", nil
	}
	fill, made := e.filler(path.Join(a.data(), name), a, values)
	var out []ReadyStep
	for _, x := range e.Setup {
		r := ReadyStep{Step: x, Version: x.Version()}
		for _, w := range x.Command {
			r.Command = append(r.Command, fill(w))
		}
		for _, w := range x.Entrypoint {
			r.Entrypoint = append(r.Entrypoint, fill(w))
		}
		out = append(out, r)
	}
	return out, strings.TrimSpace(e.Finish), made.err
}

func steps(xs []Step) string {
	out := ""
	for _, x := range xs {
		out += " " + x.Version()
	}
	return out
}

// Shown are the values that the person needs of a program from a list, with their titles.
func Shown(from string) (names, titles []string) {
	e, _ := byFrom(from)
	for _, n := range e.Show {
		t := n
		if i := slices.IndexFunc(e.App.Vars, func(v docker.Variable) bool { return v.Name == n }); i >= 0 && e.App.Vars[i].Title != "" {
			t = e.App.Vars[i].Title
		}
		if i := slices.IndexFunc(e.Group.Asks, func(q Ask) bool { return q.Name == n }); i >= 0 && e.Group.Asks[i].Title != "" {
			t = e.Group.Asks[i].Title
		}
		names, titles = append(names, n), append(titles, t)
	}
	return
}

// Finish is what the person does in a program's console after installing it, if anything.
func Finish(from string) string {
	e, _ := byFrom(from)
	return strings.TrimSpace(e.Finish)
}
