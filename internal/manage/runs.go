package manage

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/journal"
	"arrayinspect/internal/rest"
)

// Run is one time that the server was on.
type Run struct {
	ID    string    `json:"id"`
	Began time.Time `json:"began"`
	Ended time.Time `json:"ended,omitzero"`
	// How it ended is "off", "restart", or "lost" if the power failed or the server crashed.
	// It's "now" for the present one, and empty if nobody knows.
	How string `json:"how"`
}

// RunLog is a run, and what is kept of its log.
type RunLog struct {
	Run
	Kept  bool      `json:"kept"`
	Lines int       `json:"lines"`
	Bytes int       `json:"bytes"`
	Last  time.Time `json:"last,omitzero"` // the last line
}

// RunLogs are the present run and the last ones.
type RunLogs struct {
	Runs []RunLog `json:"runs"`
	Why  string   `json:"why,omitempty"` // the stick can't be read
}

// RunBook remembers the last runs among the settings. It's written when the mark of a running
// server is, so it costs the stick nothing.
type RunBook struct{ File string }

const runsKept = 10

func (b RunBook) list() (out []Run) {
	x, err := os.ReadFile(b.File)
	if err == nil {
		err = json.Unmarshal(x, &out)
	}
	if err != nil && !os.IsNotExist(err) {
		log.Print("the list of the last runs can't be read: ", err)
	}
	return out
}

func (b RunBook) write(l []Run) {
	x, err := json.Marshal(l[:min(len(l), runsKept)])
	if err == nil {
		err = os.WriteFile(b.File+".new", x, 0o600)
	}
	if err == nil {
		err = os.Rename(b.File+".new", b.File)
	}
	if err != nil {
		log.Print("the list of the last runs can't be kept: ", err)
	}
}

// Begin adds this run. One that has no end was cut off.
func (b RunBook) Begin(id string, booted time.Time) {
	l := b.list()
	if len(l) > 0 && l[0].ID == id {
		return
	}
	for i := range l {
		if l[i].How == "now" {
			l[i].How = "lost"
		}
	}
	b.write(append([]Run{{ID: id, Began: booted.UTC().Truncate(time.Second), How: "now"}}, l...))
}

// End is for when the server is shut down.
func (b RunBook) End(id string, now time.Time, how string) {
	l := b.list()
	if len(l) > 0 && l[0].ID == id {
		l[0].Ended, l[0].How = now.UTC().Truncate(time.Second), how
		b.write(l)
	}
}

// RunEnding says whether the computer is started again or stays off.
func RunEnding() string {
	b, _ := exec.Command("systemctl", "list-jobs", "--no-legend", "--plain").Output()
	if s := string(b); strings.Contains(s, "reboot.target") || strings.Contains(s, "kexec.target") {
		return "restart"
	}
	return "off"
}

// Lost is the run before this one, if it was cut off and its log is kept.
func (s *Server) Lost() string {
	v := s.runLogs()
	if len(v.Runs) > 1 && v.Runs[1].How == "lost" && v.Runs[1].Kept {
		return v.Runs[1].ID
	}
	return ""
}

func (s *Server) runLogs() RunLogs {
	v := RunLogs{Runs: []RunLog{}}
	for _, r := range s.Runs.list() {
		v.Runs = append(v.Runs, RunLog{Run: r})
	}
	if s.Journal == nil || s.Journal.Runs == nil {
		return v
	}
	on, err := s.Journal.Runs.List()
	if err != nil {
		v.Why = err.Error()
		return v
	}
	for _, x := range on {
		i := slices.IndexFunc(v.Runs, func(r RunLog) bool { return r.ID == x.Run })
		if i < 0 { // the settings are older than the stick, such as after a backup was put back
			v.Runs = append(v.Runs, RunLog{Run: Run{ID: x.Run, Began: x.Start}})
			i = len(v.Runs) - 1
		}
		r := &v.Runs[i]
		r.Kept, r.Lines, r.Bytes, r.Last = true, x.Lines, x.Bytes, x.Last
	}
	slices.SortStableFunc(v.Runs, func(a, b RunLog) int { return b.Began.Compare(a.Began) })
	return v
}

// unitsOf are the services of a part of the log, or nil for all.
func unitsOf(of string) (units []string) {
	for i, a := range parts[of] {
		if a == "-k" {
			return []string{"kernel"}
		}
		if i > 0 && parts[of][i-1] == "-u" {
			units = append(units, a)
		}
	}
	return units
}

// earlier looks through the log of a former run, in the way journalctl does for this one.
func (s *Server) earlier(run, of, find string, bad bool, n int) (any, error) {
	if s.Journal == nil || s.Journal.Runs == nil {
		return nil, rest.Fail(http.StatusNotFound, "unknown", "there is no log of this run")
	}
	all, err := s.Journal.Runs.Read(run)
	if err != nil {
		return nil, refuse(err)
	}
	if all == nil {
		return nil, rest.Fail(http.StatusNotFound, "unknown", "there is no log of this run")
	}
	return among(all, unitsOf(of), find, bad, n), nil
}

func among(all []journal.Kept, units []string, find string, bad bool, n int) []Line {
	out := []Line{}
	find = strings.ToLower(find)
	for _, k := range slices.Backward(all) {
		if len(out) == n {
			break
		}
		unit := strings.TrimSuffix(k.Unit, ".service")
		if bad && k.Level > 4 || find != "" && !strings.Contains(strings.ToLower(k.Text), find) || units != nil && !slices.ContainsFunc(units, func(u string) bool { ok, _ := path.Match(u, unit); return ok }) {
			continue
		}
		out = append(out, Line{Time: time.UnixMicro(k.At).UTC(), Level: k.Level, From: k.From, Text: k.Text})
	}
	slices.Reverse(out)
	return out
}

func runRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	look := Right{Group: "system", Person: true, Admin: true}
	return []Route{
		r("GET", "/logs/runs", "The present run of the server and the last ones, how each ended, and whether its log is kept in the system folder. Its lines come from /logs?run=.", look, nil, RunLogs{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.runLogs(), nil
		}),
		r("POST", "/logs/write", "Writes the lines that wait in memory to the system folder now. They're written every 15 minutes by themselves.", commander, nil, Accepted{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			if s.Journal == nil {
				return nil, errors.New("the log isn't kept")
			}
			s.Journal.Write()
			return Accepted{}, nil
		}),
		r("DELETE", "/logs/runs", "Deletes the logs of the last runs from the system folder.", commander, nil, RunLogs{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			if s.Journal.Runs == nil {
				return nil, refuse(journal.ErrNoRoom)
			}
			if err := s.Journal.Runs.Forget(); err != nil {
				return nil, refuse(err)
			}
			return s.runLogs(), nil
		}),
		r("POST", "/logs/test", "Sends a line to the other computer with these settings, without saving them. What isn't given is as it's saved.", Right{Group: "settings", Change: true, Admin: true}, journal.Settings{}, Accepted{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x := s.Journal.View().Settings
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			ctx, stop := context.WithTimeout(q.Context(), 12*time.Second)
			defer stop()
			if err := s.Journal.Test(ctx, x); err != nil {
				return nil, refuse(err)
			}
			return Accepted{}, nil
		}),
	}
}

// linesOf reads how many lines somebody wants.
func linesOf(s string) int {
	n, _ := strconv.Atoi(s)
	if n <= 0 {
		n = 300
	}
	return min(n, 5000)
}
