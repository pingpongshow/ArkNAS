package api

import (
	"net"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// Many questions by new clients, one after the other, go through the same connection.
func TestDialSharesConnections(t *testing.T) {
	at := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", at)
	if err != nil {
		t.Fatal(err)
	}
	var open atomic.Int32
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("{}")) }), ConnState: func(_ net.Conn, is http.ConnState) {
		if is == http.StateNew {
			open.Add(1)
		}
	}}
	go s.Serve(l)
	defer s.Close()
	for range 200 {
		var out struct{}
		if err := Dial(at).Do("GET", "/", nil, &out); err != nil {
			t.Fatal(err)
		}
	}
	if n := open.Load(); n > 2 {
		t.Fatalf("%d connections for 200 questions", n)
	}
}
