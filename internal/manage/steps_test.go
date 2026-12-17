package manage

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/docker"
)

func TestStepOutput(t *testing.T) {
	if got := hide("the password is Abcdefgh123 and 1234", map[string]string{"P": "Abcdefgh123", "PIN": "1234"}); got != "the password is •••••••• and 1234" {
		t.Error(got) // short values are words like any other
	}
	var b bytes.Buffer
	w := &stepOut{b: &b, most: 5}
	if n, err := w.Write([]byte("abcdefgh")); n != 8 || err != nil || b.String() != "abcde" {
		t.Error(n, err, b.String())
	}
	if setupKey("x", true) == setupKey("x", false) {
		t.Error("a group and a container of the same name")
	}
}

func TestWaitReady(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	go (&http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		w.Write([]byte(`{"HostConfig":{"NetworkMode":"bridge"},"NetworkSettings":{"Networks":{"bridge":{"IPAddress":"127.0.0.1"}}}}`))
	})}).Serve(l)
	ok := 0
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if ok++; ok < 2 || q.URL.Path != "/ready" {
			w.WriteHeader(503)
		}
	}))
	defer page.Close()
	_, p, _ := net.SplitHostPort(page.Listener.Addr().String())
	port, _ := strconv.Atoi(p)
	s := &Server{Docker: &docker.Manager{Engine: docker.Dial(sock)}}
	ctx := context.Background()
	if err := s.waitReady(ctx, "box", port, "", time.Second); err != nil {
		t.Error("the port", err)
	}
	if err := s.waitReady(ctx, "box", port, "/ready", 10*time.Second); err != nil || ok < 2 {
		t.Error("the page, once it's ready", err, ok)
	}
	if err := s.waitReady(ctx, "box", port, "/never", 3*time.Second); err == nil || !strings.Contains(err.Error(), "503") {
		t.Error(err)
	}
}
