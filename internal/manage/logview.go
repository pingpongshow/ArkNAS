package manage

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/logview"
	"arrayinspect/internal/plugin"
	"arrayinspect/internal/rest"
)

// LogView is a part of the log.
type LogView struct {
	Entries []logview.Entry `json:"entries"` // newest last
	More    bool            `json:"more"`    // there are older ones
}

// LogPart is something whose lines can be shown alone.
type LogPart struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"` // of a container, machine or plugin
	Group string `json:"group"`          // "server", "container", "machine" or "plugin"
	None  bool   `json:"none,omitempty"` // it has written nothing
}

// LogParts is what can be chosen.
type LogParts struct {
	Parts []LogPart      `json:"parts"`
	Boots []logview.Boot `json:"boots"` // the present run of the server first
}

// asked runs journalctl for something else than lines. It's replaced in tests.
var asked = func(ctx context.Context, args ...string) []byte {
	b, _ := exec.CommandContext(ctx, "journalctl", append([]string{"-q", "--no-pager"}, args...)...).Output()
	return b
}

// machineLogs is where the emulator writes about each machine.
var machineLogs = "/var/log/libvirt/qemu"

// The order in which the parts are shown, and the services of each.
var partOrder = []string{"all", "signs", "storage", "kernel", "pages", "sharing", "docker", "vms", "network"}

func (s *Server) logParts(_ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	ctx, done := context.WithTimeout(q.Context(), 20*time.Second)
	defer done()
	units, names := strings.Fields(string(asked(ctx, "-F", "_SYSTEMD_UNIT"))), strings.Fields(string(asked(ctx, "-F", "SYSLOG_IDENTIFIER")))
	out := LogParts{Parts: []LogPart{}, Boots: boots(asked(ctx, "--list-boots", "-o", "json"))}
	for _, id := range partOrder {
		p := LogPart{ID: id, Group: "server"}
		if args := parts[id]; len(args) > 1 && (len(units) > 0 || len(names) > 0) {
			p.None = true
			for i := 0; i+1 < len(args); i += 2 {
				in, want := units, args[i+1]
				if args[i] == "-t" {
					in = names
				}
				if slices.ContainsFunc(in, func(n string) bool {
					ok, _ := filepath.Match(want, strings.TrimSuffix(n, ".service"))
					return ok
				}) {
					p.None = false
				}
			}
		}
		out.Parts = append(out.Parts, p)
	}
	mine := map[string]string{}
	if s.Plugins != nil {
		for _, p := range s.Plugins.List() {
			mine[plugin.Prefix+p.Manifest.ID] = p.Manifest.Name
			out.Parts = append(out.Parts, LogPart{ID: "plugin:" + p.Manifest.ID, Name: p.Manifest.Name, Group: "plugin"})
		}
	}
	if s.Docker != nil {
		v, _ := s.Docker.Look(ctx, "")
		for _, a := range v.Apps {
			if mine[a.Name] == "" {
				out.Parts = append(out.Parts, LogPart{ID: "container:" + a.Name, Name: a.Name, Group: "container", None: a.State == "missing"})
			}
		}
	}
	if s.VMs != nil {
		v, _ := s.VMs.Look()
		for _, m := range v.Machines {
			x, err := os.Stat(filepath.Join(machineLogs, filepath.Base(m.Name)+".log"))
			out.Parts = append(out.Parts, LogPart{ID: "machine:" + m.Name, Name: m.Name, Group: "machine", None: err != nil || x.Size() == 0})
		}
	}
	return out, nil
}

// boots reads the list of runs.
func boots(b []byte) []logview.Boot {
	var l []struct {
		Index int    `json:"index"`
		ID    string `json:"boot_id"`
		First int64  `json:"first_entry"`
		Last  int64  `json:"last_entry"`
	}
	json.Unmarshal(b, &l)
	out := []logview.Boot{}
	for _, x := range slices.Backward(l) {
		if logview.BootID(x.ID) == nil {
			out = append(out, logview.Boot{ID: x.ID, From: time.UnixMicro(x.First).UTC(), To: time.UnixMicro(x.Last).UTC(), Again: x.Index == 0})
		}
	}
	return out
}

func (s *Server) logView(_ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	v := q.URL.Query()
	n, _ := strconv.Atoi(v.Get("lines"))
	if n <= 0 {
		n = 500
	}
	n = min(n, 20000)
	level := 7
	if l := v.Get("level"); l != "" {
		x, err := strconv.Atoi(l)
		if err != nil || x < 0 || x > 7 {
			return nil, rest.Invalid("a kind of line has a number from 0 to 7")
		}
		level = x
	}
	find, from := v.Get("find"), v.Get("from")
	if len(find) > 200 || len(from) > 200 {
		return nil, rest.Invalid("this text is too long to look for")
	}
	var at time.Time
	if a := v.Get("at"); a != "" {
		t, err := time.Parse(time.RFC3339, a)
		if err != nil {
			return nil, rest.Invalid("this isn't a time")
		}
		at = t.Add(10 * time.Minute) // some of what came after it helps too
	}
	ctx, done := context.WithTimeout(q.Context(), 30*time.Second)
	defer done()
	of := v.Get("of")
	if of == "" {
		of = "all"
	}
	if kind, name, ok := strings.Cut(of, ":"); ok {
		ls, more, err := s.linesOf(ctx, kind, name, n)
		if err != nil {
			return nil, err
		}
		ls = slices.DeleteFunc(ls, func(l Line) bool {
			return l.Level > level || !at.IsZero() && l.Time.After(at) || find != "" && !strings.Contains(strings.ToLower(l.Text), strings.ToLower(find))
		})
		return LogView{logview.Fold(ls), more}, nil
	}
	args, ok := parts[of]
	if !ok {
		return nil, rest.Invalid("there is no part %q", of)
	}
	args = append(slices.Clone(args), "-n", strconv.Itoa(n))
	boot := v.Get("boot")
	if boot != "" {
		if err := logview.BootID(boot); err != nil {
			return nil, rest.Invalid("%v", err)
		}
		args = append(args, "-b", boot)
	}
	if level < 7 {
		args = append(args, "-p", strconv.Itoa(level))
	}
	if find != "" {
		args = append(args, "--case-sensitive=no", "--grep="+regexp.QuoteMeta(find))
	}
	if from != "" {
		args = append(args, "-t", from)
	}
	if !at.IsZero() {
		args = append(args, "--until=@"+strconv.FormatInt(at.Unix(), 10))
	}
	ls, err := lately(ctx, args...)
	if err != nil {
		return nil, err
	}
	out := LogView{logview.Fold(ls), len(ls) >= n}
	if boot == "" && from == "" && level >= 6 && (of == "all" || of == "signs") {
		var since time.Time
		if out.More {
			since = ls[0].Time
		}
		out.Entries = append(out.Entries, s.pageSigns(since, at, find)...)
		slices.SortStableFunc(out.Entries, func(a, b logview.Entry) int { return a.Time.Compare(b.Time) })
	}
	return out, nil
}

// pageSigns are those who signed in on the pages, or tried to. The server's log doesn't have them.
func (s *Server) pageSigns(since, until time.Time, find string) []logview.Entry {
	out := []logview.Entry{}
	for _, e := range s.SignIns.List() {
		good := e.Problem == ""
		if e.Time.Before(since) || !until.IsZero() && e.Time.After(until) {
			continue
		}
		x := logview.Entry{Line: Line{Time: e.Time, Level: 6, From: "arknas-manager", Text: "signed in", Unit: "arknas-manager.service"}, Kind: "sign",
			Sign: &logview.Sign{User: e.User, From: e.From, Page: true, Good: good, Why: e.Problem}}
		if !good {
			x.Text = e.Problem
		}
		if find != "" && !strings.Contains(strings.ToLower(e.User+" "+e.From+" "+x.Text), strings.ToLower(find)) {
			continue
		}
		out = append(out, x)
	}
	return out
}

// linesOf reads what a container, machine or plugin wrote itself.
func (s *Server) linesOf(ctx context.Context, kind, name string, n int) ([]Line, bool, error) {
	none := rest.Fail(http.StatusNotFound, "unknown", "there is no %s %q", kind, name)
	switch kind {
	case "machine":
		v, err := s.VMs.Look()
		if err != nil {
			return nil, false, refuse(err)
		}
		for _, m := range v.Machines {
			if m.Name == name {
				b, more, err := end(filepath.Join(machineLogs, filepath.Base(name)+".log"), 1<<20)
				if err != nil && !os.IsNotExist(err) {
					return nil, false, refuse(err)
				}
				return logview.Machine(string(b), name), more, nil
			}
		}
		return nil, false, none
	case "plugin":
		if s.Plugins == nil {
			return nil, false, none
		}
		for _, p := range s.Plugins.List() {
			if p.Manifest.ID == name {
				return s.boxLines(ctx, plugin.Prefix+name, p.Manifest.Name, n)
			}
		}
		return nil, false, none
	case "container":
		return s.boxLines(ctx, name, name, n)
	}
	return nil, false, rest.Invalid("there is no part %q", kind+":"+name)
}

func (s *Server) boxLines(ctx context.Context, name, called string, n int) ([]Line, bool, error) {
	b := &capped{most: 8 << 20}
	if err := s.Docker.Engine.Logs(ctx, name, n, false, b); err != nil {
		return nil, false, refuse(err)
	}
	ls := logview.Stamped(b.String(), called)
	// What a program says as an error and what as usual comes in two streams.
	slices.SortStableFunc(ls, func(a, b Line) int { return a.Time.Compare(b.Time) })
	return ls, bytes.Count(b.Bytes(), []byte("\n")) >= n, nil
}

// capped keeps the beginning of something that could be very long.
type capped struct {
	bytes.Buffer
	most int
}

func (s *capped) Write(b []byte) (int, error) {
	if k := s.most - s.Len(); k > 0 {
		s.Buffer.Write(b[:min(k, len(b))])
	}
	return len(b), nil
}

// end reads the last bytes of a file, from the beginning of a line on.
func end(file string, most int64) ([]byte, bool, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	x, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	more := x.Size() > most
	if more {
		f.Seek(-most, io.SeekEnd)
	}
	b, err := io.ReadAll(io.LimitReader(f, most))
	if more {
		if _, rest, ok := bytes.Cut(b, []byte("\n")); ok {
			b = rest
		}
	}
	return b, more, err
}
