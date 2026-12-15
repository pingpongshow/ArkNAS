package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"arrayinspect/internal/keep"
)

// tower is a server of which only folders are there.
type tower struct{ ready func(string) string }

func (h tower) Ready(p string) string {
	if h.ready != nil {
		return h.ready(p)
	}
	return ""
}
func (tower) Checking() bool                               { return false }
func (tower) Plugged() ([]Plugged, error)                  { return nil, nil }
func (tower) Open(string, string) (string, bool, error)    { return "", false, elsewhereTest }
func (tower) Prepare(string, string, string, string) error { return elsewhereTest }
func (tower) Close(string) error                           { return nil }
func (tower) Freeze(context.Context, string, string) (string, map[string]string, func(), error) {
	return "", nil, nil, nil
}
func (tower) Own(context.Context, string, string, func(Step)) (string, []string, error) {
	return "", nil, elsewhereTest
}

var elsewhereTest = fmt.Errorf("this isn't there in the test")

// open makes a manager whose state is in a folder, as after a start of the server.
func open(t *testing.T, dir string, s *Settings) *Manager {
	t.Helper()
	ahead, _ := strconv.Atoi(os.Getenv("AHEAD")) // seconds
	m := &Manager{File: dir + "/backup.toml", State: dir + "/history.json", Secrets: dir + "/secrets", Temp: filepath.Join(os.TempDir(), "arknas-backup-test"), Persist: func() error { return nil },
		Log: func(s string) { fmt.Println("LOG " + s) }, Host: tower{}, Now: func() time.Time { return time.Now().Add(time.Duration(ahead) * time.Second) }}
	must(t, os.MkdirAll(m.Temp, 0o700))
	must(t, m.Load())
	if s != nil {
		m.mu.Lock()
		err := m.put(*s)
		m.mu.Unlock()
		must(t, err)
	}
	return m
}

// through runs a job once and waits for its end.
func (m *Manager) through(t *testing.T, id string) Run {
	t.Helper()
	must(t, m.Start(id))
	for {
		m.Tick(context.Background())
		m.mu.Lock()
		g := m.runs[id]
		k := *m.kept(id)
		m.mu.Unlock()
		if g != nil {
			<-g.over
			m.mu.Lock()
			defer m.mu.Unlock()
			return m.st.Runs[len(m.st.Runs)-1]
		}
		if k.Waits != "" {
			return Run{State: "waits", Error: k.Waits}
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestReal does one thing with real datasets, for test/os/send.py, which prepares them in an
// emulated PC and looks at what came of it.
func TestReal(t *testing.T) {
	do := strings.Fields(os.Getenv("DO"))
	if len(do) == 0 {
		t.Skip("only in an emulated PC")
	}
	env := func(k, or string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return or
	}
	num := func(k string, or int) int { n, _ := strconv.Atoi(env(k, strconv.Itoa(or))); return n }
	s := Usual
	s.Rules.Brake = num("BRAKE", 50)
	s.Sets = []Set{{ID: "set", Name: "Set", Items: strings.Split(env("ITEMS", "/mnt/tank/Photos"), "|")}}
	s.Places = []Place{{ID: "place", Name: "Place", Kind: "pool", Path: env("TO", "vault/backups")}}
	s.Jobs = []Job{{ID: env("JOB", "ab12"), At: "Photos-" + env("JOB", "ab12"), Name: "Photos", Set: "set", Place: "place", Keep: keep.Rule{Last: num("KEEP", 5)}, Room: env("ROOM", "") != ""}}
	id := s.Jobs[0].ID
	m := open(t, env("STATE", "/mnt/tank/state"), &s)
	if k := env("KILL", ""); k != "" { // "sent 2" is the second time that it comes there
		at, n, _ := strings.Cut(k, " ")
		left, _ := strconv.Atoi(n)
		poolTrace = func(p string) {
			if p == at {
				if left--; left <= 0 {
					syscall.Kill(os.Getpid(), syscall.SIGKILL)
					select {}
				}
			}
		}
	}
	if n := num("SLOW", 0); n > 0 {
		poolTrace = func(p string) {
			if p == "piece" {
				time.Sleep(time.Duration(n) * time.Millisecond)
			}
		}
	}
	ctx := context.Background()
	show := func(v any, err error) {
		if err != nil {
			v = map[string]string{"error": err.Error()}
		}
		b, _ := json.Marshal(v)
		fmt.Println("RESULT " + string(b))
	}
	arg := func(i int) string {
		if len(do) > i {
			return strings.ReplaceAll(do[i], "%20", " ")
		}
		return ""
	}
	last := func() string {
		v, err := m.Versions(ctx, id)
		if err != nil || len(v.List) == 0 {
			return ""
		}
		return v.List[0].Name
	}
	if do[0] != "run" && do[0] != "prove" && do[0] != "versions" && arg(1) == "last" {
		do[1] = last()
	}
	switch do[0] {
	case "run":
		show(m.through(t, id), nil)
	case "yes":
		show("ok", m.Answer(id, true))
	case "versions":
		show(m.Versions(ctx, id))
	case "list":
		show(m.Browse(ctx, id, arg(1), "", arg(2)))
	case "find":
		w, err := m.around(id)
		must(t, err)
		f, _, err := w.poolFind(ctx, arg(1))
		show(f, err)
	case "cat":
		w, err := m.around(id)
		must(t, err)
		show("", w.poolFetch(ctx, do[1], arg(2), func(_ string, _ time.Time, r io.ReadSeeker) error {
			b, err := io.ReadAll(r)
			fmt.Printf("TEXT %q\n", b)
			return err
		}))
	case "back": // VERSION TO [PATH]
		x := Wish{Version: arg(1), To: strings.TrimPrefix(arg(2), "-")}
		if arg(3) != "" {
			x.Paths = []string{arg(3)}
		}
		must(t, m.Restore(ctx, id, x))
		m.mu.Lock()
		g := m.runs[id]
		m.mu.Unlock()
		if g != nil {
			<-g.over
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		show(m.st.Runs[len(m.st.Runs)-1], nil)
	case "prove":
		must(t, m.Prove(id))
		m.Tick(ctx)
		m.mu.Lock()
		g := m.runs[id]
		m.mu.Unlock()
		if g != nil {
			<-g.over
		}
		show(m.kept(id).Proof, nil)
	case "unlock":
		show("ok", m.UnlockCopy(ctx, id, []byte(strings.TrimPrefix(os.Getenv("DO"), "unlock "))))
	case "sendable":
		show(m.Sendable(ctx, strings.Split(env("ASK", ""), "|")))
	case "spoil": // DEVICE TEXT: the sectors after it become nonsense
		f, err := os.OpenFile(arg(1), os.O_RDWR, 0)
		must(t, err)
		b := make([]byte, 4<<20)
		found := []int64{}
		for at := int64(0); ; at += int64(len(b)) - 512 {
			n, err := f.ReadAt(b, at)
			for k := 0; ; {
				i := bytes.Index(b[k:n], []byte(arg(2)))
				if i < 0 {
					break
				}
				k += i + 1
				if x := (at + int64(k)) / 512 * 512; !slices.Contains(found, x) {
					found = append(found, x)
				}
			}
			if err != nil {
				break
			}
		}
		for _, x := range found {
			f.WriteAt(bytes.Repeat([]byte{0xa5}, 2048), x+4096)
		}
		show(found, errors.Join(f.Sync(), f.Close()))
	case "forget":
		show("ok", m.forgetPool(ctx, s.Jobs[0]))
	}
}
