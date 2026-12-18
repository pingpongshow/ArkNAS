package appstore

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

type mem struct{ live, held, alloc float64 }

// measure is what the program keeps after a collection (live), what it holds from the system
// without having given it back (held, near its RSS), and all it allocated so far, in MB.
func measure() mem {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return mem{float64(m.HeapAlloc) / (1 << 20), float64(m.HeapSys-m.HeapReleased) / (1 << 20), float64(m.TotalAlloc) / (1 << 20)}
}

// What a large list costs: read at the start, then fetched again in a newer version. ARKNAS_LIST
// names a .tar.gz such as the one of ArkNAS's own list; without it there is nothing to measure.
func TestMemoryOfAList(t *testing.T) {
	f := os.Getenv("ARKNAS_LIST")
	if f == "" {
		t.Skip("ARKNAS_LIST names no list")
	}
	raw, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	// The newer version is the same, packed again, so that its bytes differ.
	z, _ := gzip.NewReader(bytes.NewReader(raw))
	var b bytes.Buffer
	w, _ := gzip.NewWriterLevel(&b, 9)
	io.Copy(w, z)
	w.Close()
	newer := b.Bytes()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { w.Write(newer) }))
	defer srv.Close()
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "sources"), 0o755)
	os.WriteFile(filepath.Join(dir, "sources", "big.tar.gz"), raw, 0o644)
	raw = nil
	s := &Store{File: filepath.Join(dir, "sources.toml"), Dir: filepath.Join(dir, "sources"), HTTP: srv.Client, Persist: func() error { return nil }}
	os.WriteFile(s.File, []byte("[[source]]\nid = \"arknas\"\ntitle = \"ArkNAS\"\naddress = \""+UsualAddress+"\"\noff = true\n[[source]]\nid = \"big\"\ntitle = \"Big\"\naddress = \""+srv.URL+"/x.tar.gz\"\n"), 0o644)
	a := measure()
	if err := s.Load(); err != nil {
		t.Fatal(err)
	}
	l := measure()
	s.Refresh(context.Background(), "big")
	r := measure()
	if x := s.Sources(); x[1].Apps < 1000 || x[1].Wrong != "" {
		t.Fatal(x[1].Apps, x[1].Wrong)
	}
	t.Logf("loaded: %.1f MB live, %.1f MB held, %.1f MB allocated", l.live-a.live, l.held-a.held, l.alloc-a.alloc)
	t.Logf("refreshed: %.1f MB live, %.1f MB held, %.1f MB allocated by the refresh", r.live-a.live, r.held-a.held, r.alloc-l.alloc)
	c := current.Load()
	icons, capacity := 0, 0
	for _, b := range c.icons {
		icons, capacity = icons+len(b), capacity+cap(b)
	}
	t.Logf("icons: %d, %.1f MB, %.1f MB with their spare room; %d apps", len(c.icons), float64(icons)/(1<<20), float64(capacity)/(1<<20), len(c.apps))
}

// readB reads a source's file that is in memory.
func readB(source, have string, b []byte) (content, error) {
	return read(source, have, bytes.NewReader(b))
}
