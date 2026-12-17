package docker

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeOnce struct {
	mu      sync.Mutex
	did     []string
	made    map[string]any
	started chan struct{}
	finish  chan struct{}
}

func (f *fakeOnce) done() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.did, ",")
}

// onceDocker answers as Docker does to a container that runs once. It ends when finish is
// closed, or at once if finish is nil.
func onceDocker(t *testing.T, finish chan struct{}) (string, *fakeOnce) {
	f := &fakeOnce{started: make(chan struct{}), finish: finish}
	sock := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		f.mu.Lock()
		f.did = append(f.did, q.Method+" "+strings.TrimPrefix(q.URL.Path, "/v1.43"))
		f.mu.Unlock()
		switch p := strings.TrimPrefix(q.URL.Path, "/v1.43"); p {
		case "/containers/app/json":
			w.Write([]byte(`{"Config":{"Image":"x/app","Cmd":["serve"],"Env":["A=1"],"Labels":{"org.arknas.app":"app"}},
				"HostConfig":{"NetworkMode":"home","Binds":["/mnt/user/appdata/app:/config"],"Privileged":true,"RestartPolicy":{"Name":"always"}},
				"State":{"Running":true},"Mounts":[{"Type":"bind","Destination":"/config"},{"Type":"volume","Name":"abc","Destination":"/cache"}],
				"NetworkSettings":{"Networks":{"home":{"IPAMConfig":{"IPv4Address":"192.168.1.60"},"MacAddress":"02:42:ac:11:00:42"}}}}`))
		case "/containers/create":
			f.mu.Lock()
			json.NewDecoder(q.Body).Decode(&f.made)
			f.mu.Unlock()
			w.Write([]byte(`{"Id":"once1"}`))
		case "/containers/once1/attach":
			h, _ := w.(http.Hijacker)
			c, b, _ := h.Hijack()
			b.WriteString("HTTP/1.1 101 UPGRADED\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\nhello\n")
			b.Flush()
			go func() { io.Copy(io.Discard, c); c.Close() }()
		case "/containers/once1/wait": // Docker answers at once, and says how it ended afterwards
			w.WriteHeader(200)
			w.(http.Flusher).Flush()
			<-f.started
			if f.finish != nil {
				<-f.finish
			}
			time.Sleep(50 * time.Millisecond)
			w.Write([]byte(`{"StatusCode":7}`))
		case "/containers/once1/start":
			close(f.started)
		}
	})}
	go s.Serve(l)
	t.Cleanup(func() { s.Close() })
	return sock, f
}

func TestRunOnce(t *testing.T) {
	sock, f := onceDocker(t, nil)
	made := f.made
	ended := make(chan int, 1)
	o, err := Dial(sock).RunOnce(context.Background(), "app", []string{"python"}, []string{"auth"}, "1000", 100, 30, func(code int, err error) { ended <- code })
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 6)
	io.ReadFull(o, b)
	if string(b) != "hello\n" {
		t.Error(string(b))
	}
	select {
	case c := <-ended:
		if c != 7 {
			t.Error(c)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("its end wasn't heard")
	}
	if c, ok := o.Code(); !ok || c != 7 {
		t.Error(c, ok)
	}
	o.Close()
	made = f.made
	h := made["HostConfig"].(map[string]any)
	ep := made["NetworkingConfig"].(map[string]any)["EndpointsConfig"].(map[string]any)["home"].(map[string]any)
	if made["Labels"].(map[string]any)[SetupOf] != "app" || made["Labels"].(map[string]any)["org.arknas.app"] != nil || made["Tty"] != true || made["User"] != "1000" ||
		strings.Join(anyStrings(made["Cmd"]), " ") != "auth" || strings.Join(anyStrings(made["Entrypoint"]), " ") != "python" ||
		h["Privileged"] != false || h["AutoRemove"] != true || h["RestartPolicy"].(map[string]any)["Name"] != "no" ||
		strings.Join(anyStrings(h["Binds"]), " ") != "/mnt/user/appdata/app:/config abc:/cache" || ep["MacAddress"] != "02:42:ac:11:00:42" {
		t.Errorf("%v", made)
	}
	if i := f.done(); !strings.Contains(i, "POST /containers/app/stop,") || !strings.Contains(i, "/containers/app-setup") {
		t.Error(i)
	}
}

// While somebody does a setup step, nothing here starts, changes or updates the program, and
// it starts again afterwards.
func TestRunSetup(t *testing.T) {
	finish := make(chan struct{})
	sock, f := onceDocker(t, finish)
	m := &Manager{Engine: Dial(sock), wake: make(chan bool, 1)}
	m.apps = map[string]App{"app": New("app")}
	m.state = "running"
	ended := make(chan int, 1)
	o, err := m.RunSetup(context.Background(), "app", "app", nil, []string{"auth"}, "", 80, 24, func(code int, err error) { ended <- code })
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	if _, err := m.Do(context.Background(), "app", "restart", "test"); err == nil || !strings.Contains(err.Error(), "setup") {
		t.Error("it was restarted meanwhile:", err)
	}
	m.mu.Lock()
	held := m.aside["app"] && m.asideWhy("app") != "" && m.onces["app-setup"]
	m.mu.Unlock()
	if !held {
		t.Error("it isn't set aside")
	}
	// A container of a setup that nobody runs any more is removed; this one isn't.
	m.leftOnce(context.Background(), []Box{{ID: "old1", Names: []string{"/other-setup"}, Labels: map[string]string{SetupOf: "other"}}, {ID: "once1", Names: []string{"/app-setup"}, Labels: map[string]string{SetupOf: "app"}}})
	if i := f.done(); !strings.Contains(i, "DELETE /containers/old1") || strings.Contains(i, "DELETE /containers/once1") {
		t.Error(i)
	}
	close(finish)
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("its end wasn't heard")
	}
	m.mu.Lock()
	held = m.aside["app"] || m.onces["app-setup"]
	m.mu.Unlock()
	if held || !strings.Contains(f.done(), "POST /containers/app/start") {
		t.Error("it isn't started again", f.done())
	}
}

// The command line is there at once, also while the program waits to be stopped, and says so.
func TestStartSetup(t *testing.T) {
	sock, f := onceDocker(t, nil)
	m := &Manager{Engine: Dial(sock), wake: make(chan bool, 1)}
	m.apps = map[string]App{"app": New("app")}
	m.making = map[string]int{"app": 1} // a task changes it now
	ended := make(chan int, 1)
	at := time.Now()
	l := m.StartSetup("app", "app", nil, []string{"auth"}, "", 80, 24, func(code int, err error) { ended <- code })
	if time.Since(at) > time.Second {
		t.Error("it waited")
	}
	b := make([]byte, 100)
	n, _ := l.Read(b)
	if !strings.HasPrefix(string(b[:n]), "Stopping app") {
		t.Errorf("%q", b[:n])
	}
	time.Sleep(300 * time.Millisecond)
	if strings.Contains(f.done(), "create") {
		t.Error("it didn't wait for the task", f.done())
	}
	m.mu.Lock()
	delete(m.making, "app")
	m.mu.Unlock()
	b = make([]byte, 6)
	io.ReadFull(l, b)
	if string(b) != "hello\n" {
		t.Errorf("%q", b)
	}
	select {
	case c := <-ended:
		if c != 7 {
			t.Error(c)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("its end wasn't heard")
	}
	l.Close()

	// One that can't be made says why, and lets go of the program.
	m.making = nil
	done := make(chan error, 1)
	l = m.StartSetup("gone", "gone", nil, []string{"auth"}, "", 80, 24, func(_ int, err error) { done <- err })
	io.ReadAll(l)
	if err := <-done; err == nil || l.Why() == "" {
		t.Error(err, l.Why())
	}
	m.mu.Lock()
	held := m.aside["gone"] || m.onces["gone-setup"]
	m.mu.Unlock()
	if held {
		t.Error("it's still set aside")
	}
}
