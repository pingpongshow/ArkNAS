package script

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Kind says in which language a text is, by its first line: "shell", "python" or "other".
func Kind(text string) string {
	first, _, _ := strings.Cut(text, "\n")
	if !strings.HasPrefix(first, "#!") {
		return "shell"
	}
	f := strings.Fields(first[2:])
	for i, w := range f {
		n := path.Base(w)
		if n == "env" || i > 0 && strings.HasPrefix(w, "-") {
			continue
		}
		switch {
		case strings.HasPrefix(n, "python"):
			return "python"
		case n == "sh" || n == "bash" || n == "dash" || n == "ash":
			return "shell"
		}
		break
	}
	return "other"
}

// Fault is a mistake in a text.
type Fault struct {
	Line int    `json:"line"` // from 1 on, or 0 if it isn't known
	Text string `json:"text"`
}

// Checked is what a look at a text showed. Nothing of it was run.
type Checked struct {
	Kind   string  `json:"kind"`
	Faults []Fault `json:"faults"`
}

// python only reads the text. It prints the place and the reason of the first mistake.
const python = `import sys, json, warnings
warnings.simplefilter("ignore")
try: compile(sys.stdin.buffer.read(), "script", "exec", dont_inherit=True)
except SyntaxError as e: print(json.dumps({"line": e.lineno or 0, "text": e.msg or "this isn't Python"}))
except ValueError as e: print(json.dumps({"line": 0, "text": str(e)}))
`

var atLine = regexp.MustCompile(`^.*?: line (\d+): (.*)$`)

// Check looks for mistakes without running anything.
func Check(ctx context.Context, text string) (Checked, error) {
	out := Checked{Kind(text), []Fault{}}
	ctx, end := context.WithTimeout(ctx, 10*time.Second)
	defer end()
	var c *exec.Cmd
	switch out.Kind {
	case "shell":
		c = exec.CommandContext(ctx, "bash", "-n")
		c.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
	case "python":
		c = exec.CommandContext(ctx, "python3", "-I", "-c", python)
	default:
		return out, nil
	}
	c.Stdin = strings.NewReader(strings.ReplaceAll(text, "\r\n", "\n"))
	b, err := c.CombinedOutput()
	if ctx.Err() != nil {
		return out, errors.New("the check took too long")
	}
	if out.Kind == "python" {
		var f Fault
		if json.Unmarshal(b, &f) == nil && f.Text != "" {
			out.Faults = append(out.Faults, f)
		} else if err != nil {
			return out, errors.New("Python doesn't answer")
		}
		return out, nil
	}
	var none *exec.Error
	if errors.As(err, &none) {
		return out, errors.New("the shell doesn't answer")
	}
	out.Faults = append(out.Faults, shellFaults(string(b))...)
	return out, nil
}

// shellFaults reads what the shell says. The line with the text itself is left out.
func shellFaults(said string) (out []Fault) {
	for _, l := range strings.Split(said, "\n") {
		m := atLine.FindStringSubmatch(strings.TrimSpace(l))
		if m == nil || strings.HasPrefix(m[2], "`") {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		out = append(out, Fault{n, m[2]})
	}
	return out
}

// jobs are what people commonly used scripts for, and what does it here.
var jobs = []struct {
	has  *regexp.Regexp
	says string
}{
	{regexp.MustCompile(`docker\s+(image|system)\s+prune|docker\s+rmi\b`), "Old images: Docker removes those that an update leaves behind"},
	{regexp.MustCompile(`(?m)^[^#\n]*\b(zfs\s+snapshot|sanoid|syncoid|btrfs\s+subvolume\s+snapshot)\b`), "Snapshots: the page ZFS makes and removes them by a plan"},
	{regexp.MustCompile(`\bfstrim\b`), "Cleaning SSDs: the server does that by a plan of its own"},
	{regexp.MustCompile(`\b(rsync|rclone|restic|borg|duplicati)\b`), "Copies: the page Backup makes them by a plan, and tells when one fails"},
	{regexp.MustCompile(`docker\s+pull\b|watchtower`), "Newer versions of containers: Docker's settings can get them by themselves"},
	{regexp.MustCompile(`mdcmd\s+check|parity`), "Checking parity: the array does that by a plan"},
	{regexp.MustCompile(`\bmover\s+start|/usr/local/sbin/mover\b`), "Moving files to the array: that has a plan of its own"},
	{regexp.MustCompile(`newperms|chmod\s+-R|chown\s+-R`), "Rights of files: the page Files can repair them"},
	{regexp.MustCompile(`\bsmartctl\b`), "Health of drives: the server looks at them by itself, and tells"},
}

// Known says what of a script's job is built in. Nobody but its owner can know whether
// that's all, so it's only a hint.
func Known(text string) (out []string) {
	for _, j := range jobs {
		if j.has.MatchString(text) {
			out = append(out, j.says)
		}
	}
	return out
}
