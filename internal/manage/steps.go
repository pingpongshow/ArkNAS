package manage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/appstore"
	"arrayinspect/internal/docker"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/task"
)

// SetupTask runs the setup steps of a program from a list in its container.
const SetupTask = "docker setup"

// SetupJob is what it runs them for.
type SetupJob struct {
	Name  string `json:"name"`
	Stack bool   `json:"stack,omitempty"`
	From  string `json:"from"`
	Zone  string `json:"zone,omitempty"`
	Host  string `json:"host,omitempty"`
	Data  string `json:"data,omitempty"`
}

// StepSeen is how a setup step went.
type StepSeen struct {
	Title string `json:"title"`
	State string `json:"state"` // "waiting", "running", "done", "failed", "earlier" (done before) or "yours" (to be done by somebody)
	// Interactive is a step that somebody does at a command line.
	Interactive bool      `json:"interactive,omitempty"`
	Output      string    `json:"output,omitempty"`
	Error       string    `json:"error,omitempty"`
	Ended       time.Time `json:"ended,omitzero"`
}

// SetupSeen is what a program from a list wanted after it was installed.
type SetupSeen struct {
	Steps []StepSeen `json:"steps"`
	// Values are those that the person needs, such as a password that was made up for its
	// administrator. Only those who may change containers see them.
	Values []ShownValue `json:"values"`
	// Finish is what the person does in its console.
	Finish string `json:"finish,omitempty"`
}

// ShownValue is one of them.
type ShownValue struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	Value string `json:"value"`
}

// mostShown is how much of what a step writes is kept to be shown as a value.
const mostShown = 4 << 10

// mostOutput is how much of what a step writes is kept.
const mostOutput = 32 << 10

var setupSeen sync.Map // the key of a program: []StepSeen, of the last time

var onceWent sync.Map // the key of a program and the version of a step at a command line: why it didn't work

func setupKey(name string, stack bool) string {
	if stack {
		return "group-" + name
	}
	return "app-" + name
}

// done are the versions of the steps that have run, kept with the settings.
func (s *Server) setupFile(key string) string {
	return filepath.Join(s.Docker.Dir, "setup", key+".json")
}

func (s *Server) setupDone(key string) map[string]time.Time {
	out := map[string]time.Time{}
	if b, err := os.ReadFile(s.setupFile(key)); err == nil {
		json.Unmarshal(b, &out)
	}
	return out
}

// setup starts the steps of a program from a list that haven't run yet. fresh says that it was
// just installed, so that steps of an earlier one with the same name count for nothing.
func (s *Server) setup(q *http.Request, name string, stack bool, from, by string, fresh bool) error {
	if s.Tasks == nil || from == "" {
		return nil
	}
	a := s.around(q)
	steps, _, _ := appstore.Steps(from, name, appstore.Around{Dry: true}, nil)
	key := setupKey(name, stack)
	if fresh {
		os.Remove(s.setupFile(key))
		os.Remove(s.shownFile(key))
		setupSeen.Delete(key)
	}
	if len(steps) == 0 {
		return nil
	}
	_, err := s.Tasks.Add(SetupTask, name, by, SetupJob{Name: name, Stack: stack, From: from, Zone: a.Zone, Host: a.Host, Data: a.Data})
	return err
}

// SetupWork runs them: after the containers have started, each step that hasn't run in this
// version. A step that fails ends it; the next time it's tried again.
func (s *Server) SetupWork(ctx context.Context, t task.Task, step task.Step) error {
	var j SetupJob
	if err := json.Unmarshal(t.Args, &j); err != nil {
		return err
	}
	values := map[string]string{}
	if j.Stack {
		g, ok := s.Docker.Stack(j.Name)
		if !ok {
			return fmt.Errorf("there is no group %s", j.Name)
		}
		values = appstore.EnvValues(g.Env)
	} else {
		x, ok := s.Docker.Unhidden(j.Name)
		if !ok {
			return fmt.Errorf("there is no app %s", j.Name)
		}
		values = appstore.Values(x)
	}
	steps, _, err := appstore.Steps(j.From, j.Name, appstore.Around{Zone: j.Zone, Host: j.Host, Data: j.Data}, values)
	if err != nil {
		return err
	}
	key := setupKey(j.Name, j.Stack)
	done := s.setupDone(key)
	seen := make([]StepSeen, len(steps))
	for i, x := range steps {
		seen[i] = seenStep(x, done)
	}
	keep := func() { setupSeen.Store(key, append([]StepSeen(nil), seen...)) }
	keep()
	for i, x := range steps {
		if seen[i].State != "waiting" {
			continue
		}
		step(fmt.Sprintf("Setup: %s", x.Title), int64(i), int64(len(steps)))
		box, err := s.waitRunning(ctx, j.Name, x.Service)
		if err == nil && x.WaitPort != 0 {
			seen[i].State = "running"
			keep()
			err = s.waitReady(ctx, box, x.WaitPort, x.WaitPath, time.Duration(x.Waits())*time.Second)
		}
		if err == nil {
			seen[i].State = "running"
			keep()
			var out bytes.Buffer
			c, end := context.WithTimeoutCause(ctx, time.Duration(x.Seconds())*time.Second, fmt.Errorf("%d seconds", x.Seconds()))
			var code int
			code, err = s.Docker.Engine.Run(c, box, x.Command, x.User, &stepOut{b: &out, most: mostOutput})
			end()
			if err == nil && code != 0 {
				err = fmt.Errorf("it ended with %d", code)
			}
			seen[i].Output = hide(out.String(), values)
			if x.Show != "" && err == nil {
				// What it wrote is shown as a value of its own, and not among the steps.
				v := strings.TrimSpace(strings.ReplaceAll(out.String(), "\r", ""))
				if len(v) > mostShown {
					v = v[:mostShown]
				}
				seen[i].Output = ""
				err = s.keepShown(key, x.Version, ShownValue{Name: "", Title: x.Show, Value: v})
			}
		}
		seen[i].Ended = time.Now()
		if err != nil {
			seen[i].State, seen[i].Error = "failed", err.Error()
			keep()
			return fmt.Errorf("the setup step %q didn't work: %w", x.Title, err)
		}
		seen[i].State = "done"
		keep()
		done[x.Version] = time.Now().UTC()
		if err := s.keepDone(key, done); err != nil {
			return err
		}
	}
	return nil
}

// shownFile has what steps wrote that is shown to the person, by the version of the step.
func (s *Server) shownFile(key string) string {
	return filepath.Join(s.Docker.Dir, "setup", key+".shown.json")
}

func (s *Server) shown(key string) map[string]ShownValue {
	out := map[string]ShownValue{}
	if b, err := os.ReadFile(s.shownFile(key)); err == nil {
		json.Unmarshal(b, &out)
	}
	return out
}

func (s *Server) keepShown(key, version string, v ShownValue) error {
	all := s.shown(key)
	all[version] = v
	b, _ := json.Marshal(all)
	if err := os.MkdirAll(filepath.Dir(s.shownFile(key)), 0o700); err != nil {
		return err
	}
	return os.WriteFile(s.shownFile(key), b, 0o600)
}

// waitReady waits until a port of a container answers, and a page there if path isn't empty.
func (s *Server) waitReady(ctx context.Context, box string, port int, path string, most time.Duration) error {
	ctx, end := context.WithTimeout(ctx, most)
	defer end()
	what := fmt.Sprintf("port %d", port)
	if path != "" {
		what = fmt.Sprintf("the page %s at port %d", path, port)
	}
	for {
		ip, err := s.Docker.Engine.Address(ctx, box)
		if err == nil {
			at := net.JoinHostPort(ip, strconv.Itoa(port))
			if path == "" {
				var c net.Conn
				if c, err = (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp", at); err == nil {
					c.Close()
					return nil
				}
			} else {
				q, _ := http.NewRequestWithContext(ctx, "GET", "http://"+at+path, nil)
				r, e := (&http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(q)
				if err = e; err == nil {
					r.Body.Close()
					if r.StatusCode < 500 {
						return nil
					}
					err = fmt.Errorf("it answers with %s", r.Status)
				}
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s of %s didn't answer in %s: %v", what, box, most, err)
		case <-time.After(2 * time.Second):
		}
	}
}

func (s *Server) keepDone(key string, done map[string]time.Time) error {
	b, _ := json.Marshal(done)
	f := s.setupFile(key)
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(f, b, 0o600); err != nil {
		return err
	}
	if s.Persist != nil {
		return s.Persist()
	}
	return nil
}

// waitRunning waits until the container of a program, or of a service of a group, runs.
func (s *Server) waitRunning(ctx context.Context, name, service string) (string, error) {
	end := time.Now().Add(10 * time.Minute)
	for {
		box, running, err := s.Docker.Box(ctx, name, service)
		if err != nil {
			return "", err
		}
		if running {
			return box, nil
		}
		if time.Now().After(end) {
			if box == "" {
				return "", fmt.Errorf("there is no container %s", strings.Trim(name+" "+service, " "))
			}
			return "", fmt.Errorf("the container %s didn't start", box)
		}
		select {
		case <-ctx.Done():
			return "", context.Cause(ctx)
		case <-time.After(2 * time.Second):
		}
	}
}

// hide takes the program's secret values out of what a step wrote.
func hide(out string, values map[string]string) string {
	for _, v := range values {
		if len(v) >= 8 {
			out = strings.ReplaceAll(out, v, "••••••••")
		}
	}
	return out
}

type stepOut struct {
	b    *bytes.Buffer
	most int
}

func (c *stepOut) Write(p []byte) (int, error) {
	if room := c.most - c.b.Len(); room > 0 {
		c.b.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// setupSeenOf is what the pages show of a program.
func (s *Server) setupSeenOf(name string, stack, secrets bool) (SetupSeen, error) {
	from := ""
	if stack {
		g, ok := s.Docker.Stack(name)
		if !ok {
			return SetupSeen{}, rest.Fail(http.StatusNotFound, "unknown", "there is no group %s", name)
		}
		from = g.From
	} else {
		a, ok := s.Docker.App(name)
		if !ok {
			return SetupSeen{}, rest.Fail(http.StatusNotFound, "unknown", "there is no app %s", name)
		}
		from = a.From
	}
	out := SetupSeen{Steps: []StepSeen{}, Values: []ShownValue{}, Finish: appstore.Finish(from)}
	if names, titles := appstore.Shown(from); secrets && len(names) > 0 {
		_, values, err := s.installed(name, stack)
		if err != nil {
			return out, err
		}
		for i, n := range names {
			if v := values[n]; v != "" {
				out.Values = append(out.Values, ShownValue{n, titles[i], v})
			}
		}
	}
	if secrets {
		all := s.shown(setupKey(name, stack))
		for _, k := range slices.Sorted(maps.Keys(all)) {
			out.Values = append(out.Values, all[k])
		}
	}
	key := setupKey(name, stack)
	if l, ok := setupSeen.Load(key); ok {
		out.Steps = l.([]StepSeen)
		return out, nil
	}
	steps, _, _ := appstore.Steps(from, name, appstore.Around{Dry: true}, nil)
	done := s.setupDone(key)
	for _, x := range steps {
		y := seenStep(x, done)
		if why, ok := onceWent.Load(key + " " + x.Version); ok && y.State == "yours" {
			y.State, y.Error = "failed", why.(string)
		}
		out.Steps = append(out.Steps, y)
	}
	return out, nil
}

func seenStep(x appstore.ReadyStep, done map[string]time.Time) StepSeen {
	out := StepSeen{Title: x.Title, State: "waiting", Interactive: x.Interactive}
	if x.Interactive {
		out.State = "yours"
	}
	if _, ok := done[x.Version]; ok {
		out.State = "earlier"
	}
	return out
}

// values are those of an installed program, with where it came from.
func (s *Server) installed(name string, stack bool) (from string, values map[string]string, err error) {
	if stack {
		g, ok := s.Docker.Stack(name)
		if !ok {
			return "", nil, rest.Fail(http.StatusNotFound, "unknown", "there is no group %s", name)
		}
		return g.From, appstore.EnvValues(g.Env), nil
	}
	a, ok := s.Docker.Unhidden(name)
	if !ok {
		return "", nil, rest.Fail(http.StatusNotFound, "unknown", "there is no app %s", name)
	}
	return a.From, appstore.Values(a), nil
}

// runOnce opens a command line in which somebody does a setup step: in a container like the
// program's own, which is stopped meanwhile and started again afterwards. It answers at once;
// stopping the program can take a while, and the command line shows it.
func (s *Server) runOnce(q *http.Request, name string, stack bool, n int, cols, rows int) (*docker.Later, error) {
	if s.Docker.State() != "running" {
		return nil, rest.Fail(http.StatusConflict, "refused", "Docker isn't running")
	}
	from, values, err := s.installed(name, stack)
	if err != nil {
		return nil, err
	}
	a := s.around(q)
	steps, _, err := appstore.Steps(from, name, appstore.Around{Zone: a.Zone, Host: a.Host, Data: a.Data}, values)
	if err != nil {
		return nil, err
	}
	if n < 0 || n >= len(steps) || !steps[n].Interactive {
		return nil, rest.Fail(http.StatusNotFound, "unknown", "%s has no such step", name)
	}
	x := steps[n]
	ctx, end := context.WithTimeout(q.Context(), 20*time.Second)
	defer end()
	group := ""
	if stack {
		group = x.Service
	}
	box, _, err := s.Docker.Box(ctx, name, group)
	if err == nil && box == "" {
		err = fmt.Errorf("its container isn't there. Start it once first")
	}
	if err != nil {
		return nil, rest.Fail(http.StatusConflict, "refused", "%v", err)
	}
	key := setupKey(name, stack)
	unit := name
	if stack {
		unit = docker.StackUnit(name)
	}
	return s.Docker.StartSetup(unit, box, x.Entrypoint, x.Command, x.User, cols, rows, func(code int, err error) {
		if err == nil && code == 0 {
			done := s.setupDone(key)
			done[x.Version] = time.Now().UTC()
			s.keepDone(key, done)
			setupSeen.Delete(key)
			onceWent.Delete(key + " " + x.Version)
		} else {
			why := fmt.Sprintf("it ended with %d", code)
			if err != nil {
				why = err.Error()
			}
			onceWent.Store(key+" "+x.Version, why)
			setupSeen.Delete(key)
			log.Printf("the setup step %q of %s didn't work: %s", x.Title, name, why)
		}
	}), nil
}
