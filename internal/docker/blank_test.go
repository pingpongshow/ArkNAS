package docker

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"arrayinspect/internal/task"
)

const resolvedFile = `{"name":"web","services":{"app":{"image":"a/web","environment":{"DOMAIN":"","MODE":"on","PASSWORD":"","PIN":"","COST":"$$5","PATH_X":null,"OFF":""}},"db":{"image":"a/db","environment":{"PASSWORD":""},"pids_limit":100}}}`
const rawFile = `{"services":{"app":{"environment":["DOMAIN=${DOMAIN}","MODE=${MODE}","PASSWORD=${SECRET}","PIN=${PIN:-}","COST=$$5","PATH_X","OFF="]},"db":{"environment":{"PASSWORD":"${DB}"}}}}`

func TestKeptEmpty(t *testing.T) {
	env := "DOMAIN=\nSECRET=\"\" # empty\nexport PIN='' #empty\nNOTE= # empty\nMODE=on # empty\n"
	if k := keptEmpty(env); !slices.Equal(k, []string{"SECRET", "PIN"}) {
		t.Error(k)
	}
	// What is kept of a removed group keeps the mark; there is nothing secret in it.
	if h := hushed("SERVER_PASSWORD=\"\" # empty\nADMIN_PASSWORD=x\n", false); h != "SERVER_PASSWORD=\"\" # empty\nADMIN_PASSWORD=\n" {
		t.Errorf("%q", h)
	}
}

func TestDropBlank(t *testing.T) {
	run, blank, err := dropBlank([]byte(resolvedFile), []byte(rawFile), []string{"SECRET", "PIN"})
	if err != nil {
		t.Fatal(err)
	}
	// DOMAIN and the database's PASSWORD are left out; PASSWORD of app comes from SECRET, which is
	// kept, as is PIN. Filled ones, and those without a value, stay as they were.
	if !slices.Equal(blank, []string{"app DOMAIN", "db PASSWORD"}) {
		t.Error(blank)
	}
	var x struct {
		Services map[string]struct {
			Environment map[string]*string
			Pids        json.Number `json:"pids_limit"`
		}
	}
	if err := json.Unmarshal(run, &x); err != nil {
		t.Fatal(err)
	}
	a := x.Services["app"].Environment
	if _, ok := a["DOMAIN"]; ok || *a["PASSWORD"] != "" || *a["PIN"] != "" || *a["MODE"] != "on" || *a["COST"] != "$$5" || a["PATH_X"] != nil || len(x.Services["db"].Environment) != 0 || x.Services["db"].Pids != "100" {
		t.Errorf("%s", run)
	}
	if v, ok := a["OFF"]; !ok || *v != "" {
		t.Error("what the file itself has empty went")
	}
	// Without kept ones, everything empty that comes from a value goes.
	if _, blank, _ := dropBlank([]byte(resolvedFile), []byte(rawFile), nil); len(blank) != 4 {
		t.Error(blank)
	}
	// Nothing empty: nothing else is run.
	if run, _, err := dropBlank([]byte(`{"services":{"a":{"image":"x","environment":{"A":"1"}}}}`), []byte(`{}`), nil); run != nil || err != nil {
		t.Error(string(run), err)
	}
}

// TestDropBlankCompose lets Docker's own program read the file that is run, where it's there.
func TestDropBlankCompose(t *testing.T) {
	if _, err := exec.LookPath("docker-compose"); err != nil {
		t.Skip("no docker-compose")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte("services:\n  app:\n    image: alpine\n    volumes: [./data:/data]\n    environment:\n      - DOMAIN=${DOMAIN}\n      - PASSWORD=${SECRET}\n      - COST=$$5\n      - OFF=\n  db:\n    image: alpine\n    environment:\n      MODE: ${MODE}\n"), 0o600)
	os.WriteFile(filepath.Join(dir, ".env"), []byte("DOMAIN=\nSECRET=\"\" # empty\nMODE=on\n"), 0o600)
	c := func(args ...string) []byte {
		b, err := exec.Command("docker-compose", append([]string{"--project-name", "web", "--project-directory", dir, "--env-file", filepath.Join(dir, ".env")}, args...)...).Output()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	own := []string{"--file", filepath.Join(dir, "compose.yaml")}
	env, _ := os.ReadFile(filepath.Join(dir, ".env"))
	run, blank, err := dropBlank(c(append(own, "config", "--format", "json")...), c(append(own, "config", "--format", "json", "--no-interpolate")...), keptEmpty(string(env)))
	if err != nil || !slices.Equal(blank, []string{"app DOMAIN"}) {
		t.Fatal(blank, err)
	}
	f := filepath.Join(t.TempDir(), "run.json")
	os.WriteFile(f, run, 0o600)
	again := c("--file", f, "config", "--format", "json")
	var x struct {
		Services map[string]struct {
			Environment map[string]string
			Volumes     []struct{ Source string }
		}
	}
	json.Unmarshal(again, &x)
	a := x.Services["app"]
	if _, off := a.Environment["OFF"]; !off {
		t.Error("what the file itself has empty went")
	}
	if _, ok := a.Environment["DOMAIN"]; ok || a.Environment["PASSWORD"] != "" || a.Environment["COST"] != "$$5" || a.Environment["OFF"] != "" || x.Services["db"].Environment["MODE"] != "on" || a.Volumes[0].Source != filepath.Join(dir, "data") {
		t.Errorf("%s", again)
	}
}

func TestBlankGroups(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	d.compose = func(_ string, args ...string) (string, error) {
		if slices.Contains(args, "--no-interpolate") {
			return rawFile, nil
		}
		return resolvedFile, nil
	}
	m.Tasks.Handle("docker stack", func(ctx context.Context, x task.Task, s task.Step) error {
		var j StackJob
		json.Unmarshal(x.Args, &j)
		return m.MakeStack(ctx, j, s)
	})
	ups := func() []string {
		d.mu.Lock()
		defer d.mu.Unlock()
		var out []string
		for _, r := range d.ran {
			if strings.HasSuffix(r, "up --detach --remove-orphans") {
				out = append(out, r)
			}
		}
		d.ran = nil
		return out
	}
	// Made by hand: its own files, with everything.
	x := Stack{Name: "web", Compose: "services: {}", Env: "DOMAIN=\nSECRET=\"\" # empty\n"}
	j, err := m.SetStack(t.Context(), x, "")
	if y := m.done(t, j, err); y.Error != "" {
		t.Fatal(y)
	}
	if u := ups(); len(u) != 1 || !strings.Contains(u[0], "compose.yaml") {
		t.Error(u)
	}
	if _, err := os.Stat(m.runFile("web")); !os.IsNotExist(err) {
		t.Error("a file is run that isn't its own")
	}
	// From a list: the file without its empty values, also when it's restarted.
	x.From, x.Compose = "arknas/web", "services: {app: {}}"
	j, err = m.SetStack(t.Context(), x, "")
	if y := m.done(t, j, err); y.Error != "" {
		t.Fatal(y)
	}
	if u := ups(); len(u) != 1 || !strings.Contains(u[0], "--file "+m.runFile("web")+" ") || strings.Contains(u[0], "compose.yaml") {
		t.Error(u)
	}
	b, _ := os.ReadFile(m.runFile("web"))
	if strings.Contains(string(b), "DOMAIN") || !strings.Contains(string(b), `"PASSWORD":""`) {
		t.Errorf("%s", b)
	}
	j, err = m.DoStack("web", "restart", "")
	if y := m.done(t, j, err); y.Error != "" {
		t.Fatal(y)
	}
	d.mu.Lock()
	last := d.ran[len(d.ran)-1]
	d.mu.Unlock()
	if !strings.HasSuffix(last, "restart") || !strings.Contains(last, m.runFile("web")) {
		t.Error(last)
	}
	// Removed, nothing of it is left.
	j, err = m.DoStack("web", "remove", "")
	if y := m.done(t, j, err); y.Error != "" {
		t.Fatal(y)
	}
	if _, err := os.Stat(m.runFile("web")); !os.IsNotExist(err) {
		t.Error("its file is still there")
	}
}
