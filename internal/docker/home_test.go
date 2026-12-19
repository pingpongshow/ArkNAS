package docker

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"arrayinspect/internal/task"
)

// A Compose project that was taken over keeps its folder, and what was made there.
func TestHome(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	d.compose = func(string, ...string) (string, error) {
		return `{"name":"dinner","services":{"app":{"image":"dinner:latest","build":{"context":"/mnt/docker/dinner","dockerfile":"Dockerfile"}}}}`, nil
	}
	m.Tasks.Handle("docker stack", func(ctx context.Context, x task.Task, s task.Step) error {
		var j StackJob
		json.Unmarshal(x.Args, &j)
		return m.MakeStack(ctx, j, s)
	})
	x := Stack{Name: "dinner", Compose: "services: {app: {build: .}}"}
	if _, err := m.SetStack(t.Context(), x, ""); err == nil || !strings.Contains(err.Error(), "switched off") {
		t.Error("made here without a word", err)
	}
	for _, h := range []string{"/etc/x", "/mnt/docker", "/mnt/docker/../x"} {
		x.Home = h
		if _, err := m.SetStack(t.Context(), x, ""); err == nil {
			t.Error(h)
		}
	}
	x.Home = "/mnt/docker/dinner"
	j, err := m.SetStack(t.Context(), x, "")
	if y := m.done(t, j, err); y.Error != "" {
		t.Fatal(y)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	up := ""
	for _, r := range d.ran {
		if strings.Contains(r, " up ") {
			up = r
		}
	}
	if !strings.Contains(up, "--project-directory /mnt/docker/dinner ") || !strings.HasSuffix(up, "--no-build") || !strings.Contains(up, "--file "+m.stackDir("dinner")+"/compose.yaml") {
		t.Error(up)
	}
	if s, _ := m.Stack("dinner"); s.Home != "/mnt/docker/dinner" {
		t.Error(s)
	}
}

// An image that was made on this server isn't loaded anew: the update says why.
func TestHomemade(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	a := app("tracker")
	a.Start = true
	x, err := m.SetApp("", a, "")
	m.done(t, x, err)
	d.mu.Lock()
	d.homemade = map[string]bool{a.Image: true}
	d.mu.Unlock()
	x, err = m.Do(t.Context(), "tracker", "update", "")
	if y := m.done(t, x, err); !strings.Contains(y.Error, "was made on this server, so it can't be downloaded") {
		t.Error(y.Error)
	}
	if err := m.homemade(t.Context(), []string{"nowhere/else"}); err != nil {
		t.Error("an image that isn't here", err)
	}
}
