package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/task"
)

func (d *toy) kept() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return strings.Join(slices.Sorted(maps.Keys(d.images)), " ") + " | " + strings.Join(slices.Sorted(maps.Keys(d.left)), " ")
}

func TestSweep(t *testing.T) {
	m, d := start(t)
	d.images["mine:before"] = "safe"
	d.left = map[string]bool{"old": true, "used": true, "pinned": true}
	d.boxes["x"] = &toyBox{ID: "x", Name: "x", Image: "used", State: "exited"}
	m.stacks["s"] = Stack{Name: "s", Compose: "image: a/b@pinned"}
	now := time.Now()
	look := func(after time.Duration, want string) {
		t.Helper()
		if err := m.sweep(t.Context(), now.Add(after)); err != nil || d.kept() != want {
			t.Errorf("after %s: %s, %v", after, d.kept(), err)
		}
	}
	look(0, "mine:before | old pinned used")
	look(4*time.Minute, "mine:before | old pinned used") // somebody may just be about to run it
	look(6*time.Minute, "mine:before | pinned used")
	delete(d.boxes, "x")
	look(20*time.Minute, "mine:before | pinned used") // only now it's seen that nobody uses it
	d.boxes["y"] = &toyBox{ID: "y", Name: "y", Image: "used"}
	look(23*time.Minute, "mine:before | pinned used")
	delete(d.boxes, "y")
	look(26*time.Minute, "mine:before | pinned used") // it was used in between, so the time begins anew
	look(32*time.Minute, "mine:before | pinned")
	m.stacks = map[string]Stack{}
	m.set.Copy = "/mnt/cache/docker.img"
	look(40*time.Minute, "mine:before | pinned")
	look(50*time.Minute, "mine:before | pinned") // Unraid's own file is left as it is
}

func TestRemoveWithImage(t *testing.T) {
	m, d := start(t)
	d.on = true
	d.boxes = map[string]*toyBox{"1": {ID: "1", Name: "one", Image: "a", Ref: "a/one:latest"}, "2": {ID: "2", Name: "two", Image: "b", Ref: "a/two"}, "3": {ID: "3", Name: "three", Image: "b", Ref: "a/two"}, "4": {ID: "4", Name: "four", Image: "c", Ref: "a/four:latest"}}
	d.images = map[string]string{"a/one:latest": "a", "a/two": "b", "a/four:latest": "c"}
	if err := m.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct{ name, what, want string }{
		{"four", "remove", "a/four:latest a/one:latest a/two | "}, // only if somebody asks for it
		{"one", RemoveAll, "a/four:latest a/two | "},
		{"two", RemoveAll, "a/four:latest a/two | "}, // the other one still uses it
		{"three", RemoveAll, "a/four:latest | "},
	} {
		if _, err := m.Do(t.Context(), x.name, x.what, ""); err != nil || d.kept() != x.want {
			t.Errorf("%s: %s, %v", x.name, d.kept(), err)
		}
	}
	// One that another container from here is made from later stays too.
	d.images["a/two"] = "b"
	d.boxes["5"] = &toyBox{ID: "5", Name: "five", Image: "b", Ref: "a/two"}
	m.apps["later"] = App{Name: "later", Image: "a/two:latest"}
	if _, err := m.Do(t.Context(), "five", RemoveAll, ""); err != nil || d.kept() != "a/four:latest a/two | " {
		t.Errorf("%s, %v", d.kept(), err)
	}
}

func TestAbove(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`[{"Id":"base"},{"Id":"step","ParentId":"base"},{"Id":"app","ParentId":"step"},{"Id":"test","ParentId":"app"},{"Id":"other"}]`))
	})}
	go s.Serve(l)
	defer s.Close()
	got, err := Dial(sock).Above(t.Context(), []Image{{ID: "base"}, {ID: "app"}, {ID: "test"}, {ID: "other"}})
	if want := "map[app:[test] base:[app test] step:[app test]]"; err != nil || fmt.Sprint(got) != want {
		t.Error(got, err)
	}
}

func TestRemoveGroupWithImages(t *testing.T) {
	m, d := start(t)
	d.on = true
	if err := m.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	m.Tasks.Handle("docker stack", func(ctx context.Context, x task.Task, s task.Step) error {
		var j StackJob
		json.Unmarshal(x.Args, &j)
		return m.MakeStack(ctx, j, s)
	})
	m.stacks["web"] = Stack{Name: "web", Compose: "x"}
	in := map[string]string{project: "web"}
	d.boxes = map[string]*toyBox{"1": {ID: "1", Name: "web-a-1", Image: "a", Ref: "a/one:latest", Labels: in}, "2": {ID: "2", Name: "web-b-1", Image: "b", Ref: "a/two:latest", Labels: in}, "3": {ID: "3", Name: "other", Image: "b", Ref: "a/two:latest"}}
	d.images = map[string]string{"a/one:latest": "a", "a/two:latest": "b"}
	d.compose = func(string, ...string) (string, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		delete(d.boxes, "1")
		delete(d.boxes, "2")
		return "", nil
	}
	j, err := m.DoStack("web", RemoveAll, "")
	if y := m.done(t, j, err); y.Error != "" || d.kept() != "a/two:latest | " {
		t.Errorf("%s %s", y.Error, d.kept())
	}
}
