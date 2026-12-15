package array_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/api"
	"arrayinspect/internal/array"
	"arrayinspect/internal/cli"
)

const key = "correct horse battery"

func serve(t *testing.T) (*array.Toy, *httptest.Server, *api.Client) {
	y := array.NewToy(t)
	set, path := api.Defaults, filepath.Join(t.TempDir(), "storage.toml")
	s := &api.Server{E: y.E, Every: 5 * time.Millisecond, Settings: func() api.Settings { return set }, SetSettings: func(x api.Settings) error {
		if err := api.WriteSettings(path, x); err != nil {
			return err
		}
		var err error
		set, err = api.ReadSettings(path)
		return err
	}, Disks: func() ([]api.Disk, error) {
		return []api.Disk{{Serial: "N1AB", Model: "Maker Model", Bytes: 2e12, Holds: []string{"photos"}}}, nil
	}}
	h := httptest.NewServer(s.Handler())
	t.Cleanup(h.Close)
	c := &api.Client{HTTP: &http.Client{Transport: to(h.Listener.Addr().String())}}
	return y, h, c
}

// to sends every request to the test server.
type to string

func (a to) RoundTrip(q *http.Request) (*http.Response, error) {
	q = q.Clone(q.Context())
	q.URL.Host = string(a)
	return http.DefaultTransport.RoundTrip(q)
}

func TestAPI(t *testing.T) {
	y, h, c := serve(t)
	raw := func(method, path, body string) (int, string) {
		q, _ := http.NewRequest(method, h.URL+api.Base+path, strings.NewReader(body))
		r, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(b)
	}
	for _, x := range []struct {
		method, path, body string
		code               int
		says               string
	}{
		{"GET", "/nothing", "", 404, `"unknown"`},
		{"POST", "/array/plans", "{", 400, "isn't valid JSON"},
		{"POST", "/array/plans", `{"command":"array start"} x`, 400, "after the JSON"},
		{"POST", "/array/plans", `{"command":"array start","trsut":true}`, 400, "trsut"},
		{"POST", "/array/plans", `{"command":"format everything"}`, 400, "no command"},
		{"POST", "/array/plans", `{"command":"unlock","key":17}`, 400, `\"key\" has the wrong type`},
		{"POST", "/array/plans", `{"command":"array stop"}`, 409, `"refused"`},
		{"POST", "/array/plans", `{"command":"unlock","key":"wrong horse battery"}`, 409, "doesn't open any"},
		{"POST", "/array/plans/123", "", 404, "isn't known"},
		{"GET", "/array/operations/7", "", 404, "no such operation"},
		{"PUT", "/array/settings", `{"autostart":true,"parity_check":{"every":"month","day":40,"from":0,"to":0}}`, 400, "day must be"},
		{"GET", "/array/header/disk%202", "", 500, "isn't encrypted"},
		{"GET", "/array/header/bank%202", "", 400, "isn't a slot"},
	} {
		code, text := raw(x.method, x.path, x.body)
		if code != x.code || !strings.Contains(text, x.says) || strings.Contains(text, "horse") {
			t.Errorf("%s %s %s: %d %s", x.method, x.path, x.body, code, text)
		}
	}
	// Someone who pretends to be the schedule is still a person.
	var p api.Plan
	if err := c.Do("POST", "/array/plans", map[string]any{"command": "array start", "by": "schedule"}, &p); err != nil || len(p.Steps) != 2 {
		t.Fatal(p, err)
	}
	o, err := c.Run(p.Token)
	if err != nil || o.State != "done" {
		t.Fatal(o, err)
	}
	if code, text := raw("POST", "/array/plans/"+p.Token, ""); code != 404 {
		t.Error("a plan was confirmed twice: ", code, text)
	}
	var a api.Array
	if err := c.Do("GET", "/array", nil, &a); err != nil || a.State != "started" || len(a.Slots) != 4 || a.Slots[0].Condition != "ok" || !a.Slots[0].Parity {
		t.Fatalf("%+v %v", a, err)
	}
	// A plan goes stale.
	if err := c.Do("POST", "/array/plans", api.Ask{Command: "parity check"}, &p); err != nil {
		t.Fatal(err)
	}
	y.Later(time.Hour)
	if code, text := raw("POST", "/array/plans/"+p.Token, ""); code != 410 {
		t.Error(code, text)
	}
	// Watchers hear about changes.
	r, err := http.Get(h.URL + api.Base + "/array/events")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	d := json.NewDecoder(r.Body)
	if err := d.Decode(&a); err != nil || a.Work != nil {
		t.Fatal(a, err)
	}
	if err := c.Do("POST", "/array/plans", api.Ask{Command: "parity check"}, &p); err != nil {
		t.Fatal(err)
	}
	if o, err := c.Run(p.Token); err != nil || o.State != "done" {
		t.Fatal(o, err)
	}
	for a.Work == nil || a.Busy {
		if err := d.Decode(&a); err != nil {
			t.Fatal(err)
		}
	}
	if a.Work.What != "parity check" || a.Work.Total == 0 {
		t.Errorf("%+v", a.Work)
	}
}

// TestOpenAPI checks that the description is complete and consistent.
func TestOpenAPI(t *testing.T) {
	_, _, c := serve(t)
	var b []byte
	if err := c.Do("GET", "/openapi.json", nil, &b); err != nil {
		t.Fatal(err)
	}
	var v struct {
		Paths      map[string]map[string]any
		Components struct{ Schemas map[string]any }
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	for _, r := range api.Routes {
		if v.Paths[r.Path][strings.ToLower(r.Method)] == nil || r.Says == "" {
			t.Error("not described: ", r.Method, r.Path)
		}
	}
	for _, m := range regexp.MustCompile(`#/components/schemas/(\w+)`).FindAllStringSubmatch(string(b), -1) {
		if v.Components.Schemas[m[1]] == nil {
			t.Error("missing type ", m[1])
		}
	}
	if len(v.Components.Schemas) < 14 {
		t.Error(len(v.Components.Schemas), " types")
	}
}

func TestSettingsFile(t *testing.T) {
	f := filepath.Join(t.TempDir(), "storage.toml")
	if s, err := api.ReadSettings(f); err != nil || !reflect.DeepEqual(s, api.Defaults) {
		t.Error(s, err)
	}
	for _, p := range []array.Schedule{{Every: "off"}, {Every: "week", Weekday: time.Sunday, From: 30, To: 300}, {Every: "month", Day: 31}, {Every: "quarter", Month: 2, Day: 3, Correct: true}, {Every: "year", Month: 12, Day: 24, From: 1439}} {
		want := api.Settings{Autostart: p.Every != "off", Writes: "awake", Parity: p, Disks: api.Defaults.Disks, Pools: api.Defaults.Pools, Shares: api.Defaults.Shares, Mover: api.Defaults.Mover, SMB: api.Defaults.SMB, NFS: api.Defaults.NFS, Filesystem: api.Defaults.Filesystem, Direct: api.Defaults.Direct}
		if err := api.WriteSettings(f, want); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(f)
		if got, err := api.ReadSettings(f); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%+v became %+v (%v)\n%s", want, got, err, b)
		}
	}
	for text, says := range map[string]string{"schema = 2": "another version", "schema = 1\nautostrat = true": "isn't a setting", "schema = 1\n[parity_check]\nfrom = \"25:00\"": "isn't a time",
		"schema = 1\n[parity_check]\nevery = \"week\"\nweekday = \"someday\"": "isn't a weekday", "schema = 1\n[parity_check]\nday = 0": "day must", "schema =": "storage.toml"} {
		os.WriteFile(f, []byte(text), 0o600)
		if s, err := api.ReadSettings(f); err == nil || !strings.Contains(err.Error(), says) || !reflect.DeepEqual(s, api.Defaults) {
			t.Errorf("%q: %v", text, err)
		}
	}
}

// Health, alerts and how drives are looked after.
func TestHealthAPI(t *testing.T) {
	y := array.NewToy(t)
	set := api.Defaults
	s := &api.Server{E: y.E, Settings: func() api.Settings { return set }, SetSettings: func(x api.Settings) error { set = x; return nil }}
	h := httptest.NewServer(s.Handler())
	defer h.Close()
	c := &api.Client{HTTP: &http.Client{Transport: to(h.Listener.Addr().String())}}
	run := func(a ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := cli.Run(c, a, strings.NewReader(""), &out); err != nil {
			return "arknas: " + err.Error()
		}
		return out.String()
	}
	has := func(got string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("no %q in\n%s", w, got)
			}
		}
	}
	var ds []api.Drive
	if err := c.Do("GET", "/drives", nil, &ds); err != nil || len(ds) != 0 {
		t.Error(ds, err) // nothing watches them yet
	}
	s.Health = y.Watched(t)
	if err := c.Do("GET", "/drives", nil, &ds); err != nil || len(ds) != 5 {
		t.Fatalf("%v %+v", err, ds)
	}
	for _, d := range ds {
		if bad := strings.HasSuffix(d.ID, "N1AB"); bad != (len(d.Alerts) == 1) || bad != (d.Name == "") || d.Read.IsZero() || d.Wear != nil {
			t.Errorf("%+v", d)
		}
	}
	var a api.Array
	if err := c.Do("GET", "/array", nil, &a); err != nil || len(a.Alerts) == 0 || a.Alerts[0].Text != "3 sectors can't be read" {
		t.Errorf("%v %+v", err, a.Alerts)
	}
	has(run("array", "status"), "Look into this:", "Warning: ", "3 sectors can't be read")
	has(run("disk", "health"), "disk 1", "41 °C", "7000 hours", "warning")
	has(run("disk", "health", "N1AB"), "Sectors that can't be read: 3", "Transfer errors: 2")
	has(run("disk", "health", "disk 1"), "Sectors replaced: 0")
	has(run("disk", "health", "nope"), "isn't connected")
	has(run("disk", "accept"), "say which drive")
	has(run("disk", "accept", "nope"), "isn't connected")
	if err := c.Do("POST", "/drives/N1AB/accept", nil, &ds); err != nil {
		t.Error(err)
	}
	has(run("disk", "accept", "N1AB"), "N1AB")
	has(run("disk", "test", "disk", "1", "--long", "--yes"), "Start the extended test of disk 1", "Done")
	has(run("disk", "test", "--stop", "disk", "1", "--yes"), "Stop the test of disk 1", "Done")

	has(run("settings"), "sleep after 30 minutes", "Short tests run every 7 days", "long ones every 91 days")
	has(run("settings", "set", "--sleep", "never", "--long-test", "never"), "never sleep", "long ones never")
	has(run("settings", "set", "--sleep", "2"), "5 to 1440")
	if api.Defaults.Disks.Sleep != 30 || set.Disks.Sleep != 0 {
		t.Error(set)
	}
	// What isn't accepted must not change anything, not even inside of lists.
	was := fmt.Sprint(set)
	for body, says := range map[string]string{
		`{"disks":{"too_hot":{"hdd":[20,90]}}}`:  "two temperatures",
		`{"disks":{"too_hot":{"tape":[40,50]}}}`: "isn't a kind",
		`{"disks":{"sleep_after":{"A":1}}}`:      "5 to 1440",
		`{"disks":{"groups":[["A","B"],["B"]]}}`: "two groups",
		`{"disks":{"read_every_minutes":1}}`:     "read_every",
		`{"disks":{"short_test_days":-1}}`:       "out of range",
	} {
		if err := c.Do("PUT", "/array/settings", json.RawMessage(body), &set); err == nil || !strings.Contains(err.Error(), says) || fmt.Sprint(set) != was {
			t.Errorf("%s: %v\n%v", body, err, set)
		}
	}
	var got api.Settings
	if err := c.Do("PUT", "/array/settings", json.RawMessage(`{"disks":{"sleep_after":{"A":60},"groups":[["A","B"]]}}`), &got); err != nil {
		t.Fatal(err)
	}
	if err := c.Do("PUT", "/array/settings", json.RawMessage(`{"disks":{"sleep_after":{}}}`), &got); err != nil || len(set.Disks.SleepOf) != 0 || len(set.Disks.Groups) != 1 || len(set.Disks.Hot) != 3 {
		t.Errorf("%v %+v", err, set)
	}
	f := filepath.Join(t.TempDir(), "storage.toml")
	set.Disks.SleepOf = map[string]int{"Maker_Model_S1": 60}
	if err := api.WriteSettings(f, set); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(f)
	if back, err := api.ReadSettings(f); err != nil || !reflect.DeepEqual(back, set) {
		t.Errorf("%v\n%+v\n%+v\n%s", err, back, set, b)
	}
	w := set.Disks.Health()
	if w.RestOf["Maker_Model_S1"] != time.Hour || w.Rest != 0 || w.Hot["hdd"] != [2]int{50, 60} || w.Every != 30*time.Minute {
		t.Errorf("%+v", w)
	}
	t.Logf("%s", b)
}

// TestCommandLine does a whole day's work with the array without any web page.
func TestCommandLine(t *testing.T) {
	y, _, c := serve(t)
	dir := t.TempDir()
	var said strings.Builder
	do := func(in string, a ...string) (string, error) {
		var out bytes.Buffer
		err := cli.Run(c, a, strings.NewReader(in), &out)
		said.WriteString("$ arknas " + strings.Join(a, " ") + "\n" + out.String())
		if err != nil {
			said.WriteString("arknas: " + err.Error() + "\n")
		}
		return out.String(), err
	}
	ok := func(want, in string, a ...string) {
		t.Helper()
		if out, err := do(in, a...); err != nil || !strings.Contains(out, want) {
			t.Fatalf("%q: %v\n%s", a, err, out)
		}
	}
	no := func(want, in string, a ...string) {
		t.Helper()
		if out, err := do(in, a...); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%q: %v\n%s", a, err, out)
		}
	}
	end := func() {
		for y.Advance(1000) {
		}
		if _, err := y.E.Tick(array.Schedule{Every: "off"}); err != nil {
			t.Fatal(err)
		}
	}
	ok("Change something", "", "help")
	ok("Change something", "")
	ok("The array is stopped", "", "array", "status")
	ok(`"state": "stopped"`, "", "array", "status", "--json")
	no("no command", "", "array", "destroy")
	no("isn't known", "", "array", "start", "--forced")
	no("only for pools", "", "array", "start", "--force")
	no("there are no pools here", "", "pool", "open", "cache")
	no("doesn't fit", "", "array", "stop", "--maintenance")
	no("wasn't expected", "", "array", "start", "disk 1", "now", "please")
	no("needs a value", "", "disk", "add", "--disk")
	no("nothing was changed", "\n", "array", "start")
	ok("Mount the disks", "", "array", "start", "--plan")
	ok("The array is stopped", "", "array", "status")
	ok("Done. The array is started", "yes\n", "array", "start")
	ok("locked", "", "array", "status")
	no("doesn't open any", "wrong key here\n", "unlock")
	ok("Done", key+"\nyes\n", "unlock")
	no("aren't the same", key+"\nsomething new\nsomething old\n", "key", "change")
	ok("Done", key+"\nsomething new\nsomething new\nyes\n", "key", "change")
	ok("Keep it away", "", "header", "backup", "disk 1", filepath.Join(dir, "h"))
	no("exists", "", "header", "backup", "disk", "1", filepath.Join(dir, "h"))
	os.WriteFile(filepath.Join(dir, "k"), []byte("something new"), 0o600)
	os.WriteFile(filepath.Join(dir, "k2"), []byte("\x00\xff binary key\n"), 0o600)
	ok("Done", "", "key", "change", "--key-file", filepath.Join(dir, "k"), "--new-key-file", filepath.Join(dir, "k2"), "--yes")
	no("neither key opens", "", "key", "change", "--key-file", filepath.Join(dir, "k"), "--new-key-file="+filepath.Join(dir, "h"), "--yes")
	ok("Done", "", "lock", "--yes")
	ok("parity check is running", "", "parity", "check", "--yes")
	ok("Parity check: ", "", "array", "status")
	y.Advance(100)
	ok("Done", "", "parity", "pause", "--yes")
	ok("paused", "", "array", "status")
	ok("Done", "", "parity", "resume", "--yes")
	end()
	ok("finished at 100%, 0 errors", "", "parity", "history")
	ok("photos", "", "disk", "list")
	ok("stopped", "", "array", "stop", "--yes")
	no("isn't empty", "", "disk", "add", "--disk", "N1AB", "--yes")
	ok("This will be lost", "", "disk", "add", "--disk", "N1AB", "--erase", "N1AB", "--yes")
	end()
	ok("disk 4", "", "array", "status")
	ok("begin disk add", "", "array", "journal")
	ok("ArkNAS array report", "", "diagnostics")
	ok("on day 1, from 01:00 until 07:00", "", "settings")
	ok("every week on Saturday, from 02:30 until it's finished", "", "settings", "set", "--check", "week", "--weekday", "sat", "--start", "02:30", "--stop-at", "02:30", "--autostart", "no")
	no("yes or no", "", "settings", "set", "--autostart", "maybe")
	for _, k := range []string{key, "something new", "binary key"} {
		if strings.Contains(strings.ReplaceAll(said.String(), "\n"+key, ""), k) || strings.Contains(y.Stored(), k) {
			t.Errorf("the key %q was shown or stored", k)
		}
	}
	t.Log("\n" + said.String())
}
