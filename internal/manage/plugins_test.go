package manage

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"arrayinspect/internal/access"
	"arrayinspect/internal/docker"
	"arrayinspect/internal/plugin"
)

type pile map[string]docker.App

func (p pile) SetPlugin(a docker.App, _ string) error             { p[a.Name] = a; return nil }
func (p pile) DropPlugin(_ context.Context, name, _ string) error { delete(p, name); return nil }

const weather = `
schema = 1
id = "weather"
name = "Weather"
version = "1.0"
author = "Somebody"
about = "Shows the weather."
image = "example.org/weather:1.0"
tile = "Weather"
[needs]
api = ["system:read"]
keep = true
[[needs.folders]]
inside = "/pictures"
why = "It shows your own pictures of the sky"
[[settings]]
key = "CITY"
title = "City"
must = true
[[settings]]
key = "PASS"
title = "Password"
kind = "secret"
`

// A plugin gets what its owner agreed to, and nothing else, whoever it is in its container.
func TestPluginRights(t *testing.T) {
	top, err := os.MkdirTemp("/tmp", "plug") // a socket's path has to be short
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(top)
	boxes := pile{}
	s := &Server{Storage: filepath.Join(top, "no"), Keeper: &access.Keeper{}}
	s.Handler()
	// This test's own user may be root, like a program in a container.
	s.Plugins = &plugin.Manager{Dir: top + "/conf", Run: top + "/run", Data: func() (string, error) { return "/mnt/user/appdata", nil }, Persist: func() error { return nil }, Boxes: boxes, Serve: s.ForPlugin, HTTP: func() *http.Client { return nil }}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.Plugins.Load())
	defer s.Plugins.Close()
	m, err := plugin.Parse(weather)
	must(err)
	x := plugin.Installed{Manifest: m, Folders: map[string]string{"/pictures": "/mnt/user/Photos"}, Values: map[string]string{"CITY": "Bonn", "PASS": "geheim", "OTHER": "1"}}
	if err := s.Plugins.Install(plugin.Installed{Manifest: m, Folders: x.Folders}, "me"); err == nil || !strings.Contains(err.Error(), "City is missing") {
		t.Error(err)
	}
	if err := s.Plugins.Install(plugin.Installed{Manifest: m, Folders: map[string]string{"/pictures": "/etc"}, Values: x.Values}, "me"); err == nil {
		t.Error("it got /etc")
	}
	must(s.Plugins.Install(x, "me"))
	a := boxes["plugin-weather"]
	if a.Network != "none" || a.Full || !strings.Contains(a.Options, "cap-drop=ALL") || len(a.Folders) != 3 || a.Folders[1].Outside != "/mnt/user/appdata/plugin-weather" || !a.Folders[2].ReadOnly || len(a.Vars) != 4 {
		t.Errorf("%+v", a)
	}

	c := &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return net.Dial("unix", top+"/run/weather/api.sock")
	}}}
	ask := func(method, path, body string, want int) string {
		t.Helper()
		q, _ := http.NewRequest(method, "http://x"+path, strings.NewReader(body))
		q.Header.Set("Authorization", "Bearer arknas_wrong") // doesn't matter
		q.Header.Set(ClientHeader, "1.2.3.4")
		r, err := c.Do(q)
		must(err)
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		if r.StatusCode != want {
			t.Errorf("%s %s: %d %s", method, path, r.StatusCode, b)
		}
		return string(b)
	}
	ask("PUT", "/api/v1/plugin/tile", `{"lines":[{"name":"Now","value":"12 °C"}]}`, 204)
	ask("PUT", "/api/v1/plugin/tile", `{"lines":[{"name":"Now","value":"x","kind":"javascript"}]}`, 409)
	if l := s.Plugins.List(); len(l) != 1 || l[0].Tile == nil || l[0].Tile.Lines[0].Value != "12 °C" || l[0].Values["PASS"] != "" || l[0].Secret[0] != "PASS" {
		t.Errorf("%+v", l)
	}
	if b := ask("GET", "/api/v1/plugins", "", 200); strings.Contains(b, "geheim") {
		t.Error("a secret is shown")
	}
	ask("POST", "/api/v1/plugin/notice", `{"key":"a","title":"b"}`, 403) // it didn't ask for that
	for _, r := range []string{"PUT /plugins", "POST /terminals", "POST /docker/apps/x/terminal", "POST /system/shutdown", "GET /docker", "PUT /docker/apps", "GET /shares", "GET /auth/tokens", "GET /auth/sessions", "POST /auth/session", "PUT /users/me", "GET /nothing", "GET /network"} {
		method, path, _ := strings.Cut(r, " ")
		q := httptest.NewRequest(method, "/api/v1"+path, nil)
		w := httptest.NewRecorder()
		s.ForPlugin("weather").ServeHTTP(w, q)
		if w.Code < 400 || w.Code == 500 || w.Code == 502 {
			t.Error(r, w.Code, w.Body)
		}
	}
	for _, p := range []string{"/certificate", "/names", "/letgo", "/ports"} {
		ask("GET", p, "", 404)
	}

	// Its settings are changed without sending the secret again.
	x.Values = map[string]string{"CITY": "Ulm"}
	must(s.Plugins.Install(x, "me"))
	if v := boxes["plugin-weather"].Vars; v[2].Value != "Ulm" || v[3].Value != "geheim" || !v[3].Secret {
		t.Error(v)
	}
	// It's still there after a restart of the service.
	s.Plugins.Close()
	must(s.Plugins.Load())
	ask("GET", "/api/v1/plugins", "", 200)
	must(s.Plugins.Remove(context.Background(), "weather", "me"))
	if len(boxes) != 0 || len(s.Plugins.List()) != 0 {
		t.Error("it's still there")
	}
	w := httptest.NewRecorder() // a connection that was open
	s.ForPlugin("weather").ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/system", nil))
	if w.Code != 401 {
		t.Error("a removed plugin still gets answers:", w.Code)
	}
}
