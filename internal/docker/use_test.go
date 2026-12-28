package docker

import (
	"context"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// A container that keeps two of 24 threads busy uses 200 % of one thread, and a twelfth of the server.
func TestUse(t *testing.T) {
	dir, err := os.MkdirTemp("", "use") // the path of a socket has to be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"cpu_stats":{"cpu_usage":{"total_usage":3000},"system_cpu_usage":34000,"online_cpus":24},
			"precpu_stats":{"cpu_usage":{"total_usage":1000},"system_cpu_usage":10000},
			"memory_stats":{"usage":500,"stats":{"inactive_file":100}}}`)
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	x, err := Dial(sock).Use(context.Background(), "a")
	if err != nil || math.Abs(x.CPU-200) > 1e-6 || math.Abs(x.Share-100.0/12) > 1e-6 || x.Memory != 400 {
		t.Errorf("%+v %v", x, err)
	}
}
