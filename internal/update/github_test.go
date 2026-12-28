package update

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/bundle"
)

func TestReleases(t *testing.T) {
	man, sig, trust := signed(t, 20)
	pack := func(man, sig []byte) []byte {
		var b bytes.Buffer
		w := tar.NewWriter(&b)
		for _, x := range []struct {
			n string
			b []byte
		}{{bundle.ManifestName, man}, {bundle.SigName, sig}} {
			w.WriteHeader(&tar.Header{Name: x.n, Size: int64(len(x.b)), Mode: 0o644})
			w.Write(x.b)
		}
		w.Close()
		return b.Bytes()
	}
	says, file, asked, logs := man, pack(man, sig), 0, 0
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		switch q.URL.Path {
		case "/r/latest/download/manifest.json":
			http.Redirect(w, q, "/r/download/v1.2/manifest.json", http.StatusFound)
		case "/r/download/v1.2/manifest.json":
			w.Write(says)
		case "/r/download/v1.2/arknas-1.2-20.update":
			asked++
			w.Write(file)
		case "/log":
			if logs++; logs > 1 {
				http.Error(w, "too often", http.StatusForbidden)
				return
			}
			io.WriteString(w, `[{"tag_name":"v1.3","prerelease":true,"body":"x"},{"tag_name":"v1.2","published_at":"2026-12-28T07:20:44Z","body":"Build 20.\r\n\r\n## What changed\r\n\r\n- **Better**\r\n\r\n## Good to know\r\n\r\nMore\r\n\r\n## Downloads\r\n\r\n| a |"},{"tag_name":"v1.1","body":"## Downloads\nonly"}]`)
		default:
			http.NotFound(w, q)
		}
	}))
	defer web.Close()
	now, run, got := time.Unix(1e9, 0), int64(10), 0
	from := web.URL + "/r"
	m := &Manager{Client: web.Client(), Releases: web.URL + "/r", LogAt: web.URL + "/log", Now: func() time.Time { return now }, From: func() string { return from }, Trust: func() (bundle.Trust, error) { return trust, nil }, Run: func(_ context.Context, in io.Reader, a ...string) ([]byte, error) {
		if in != nil {
			b, _ := io.ReadAll(in)
			got = len(b)
		}
		return json.Marshal(Copies{Running: Copy{Version: "1.1", Build: run}, Confirmed: true})
	}}
	ctx := context.Background()
	if err := m.Look(ctx); err != nil {
		t.Fatal(err)
	}
	v, err := m.View(ctx)
	if err != nil || !v.GitHub || v.Found == nil || v.Found.Version != "1.2" || v.Found.Bytes != 40 || asked != 1 {
		t.Fatalf("%+v %v %d", v, err, asked)
	}
	if err := m.Fetch(ctx); err != nil {
		t.Fatal(err)
	}
	for range 200 {
		if v, _ = m.View(ctx); v.Busy == "" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if v.Why != "" || got != len(file) {
		t.Error("it isn't installed", v.Why, got)
	}
	// Who has the newest one doesn't ask for its file.
	asked, run = 0, 20
	m.Changed()
	if err := m.Look(ctx); err != nil || asked != 0 {
		t.Error(err, asked)
	}
	if v, _ := m.View(ctx); v.Found != nil || v.Looked.IsZero() {
		t.Errorf("%+v", v)
	}
	// Neither a changed description nor one that says something else than its file is offered.
	run = 10
	m.Changed()
	for _, x := range []struct{ says, file []byte }{{man, pack(append(bytes.Clone(man), ' '), sig)}, {bytes.Replace(man, []byte(`"1.2"`), []byte(`"../../x"`), 1), file}, {[]byte("<html>"), file}} {
		says, file = x.says, x.file
		if m.Look(ctx) == nil {
			t.Errorf("%.80s is offered", x.says)
		}
	}
	l, err := m.Log(ctx)
	if err != nil || len(l) != 2 || l[0].Version != "1.2" || !strings.HasPrefix(l[0].Text, "- **Better**") || !strings.HasSuffix(l[0].Text, "More") || l[1].Text != "" {
		t.Errorf("%+v %v", l, err)
	}
	if m.Log(ctx); logs != 1 {
		t.Error("it's asked for each time")
	}
	now = now.Add(2 * time.Hour) // GitHub refuses now, and the earlier one is still good
	if l, err := m.Log(ctx); err != nil || len(l) != 2 || logs != 2 {
		t.Error(l, err, logs)
	}
	from = "https://own.example"
	if l, err := m.Log(ctx); err != nil || l == nil || len(l) != 0 || logs != 2 {
		t.Error("GitHub is asked although there is an address of one's own")
	}
}
