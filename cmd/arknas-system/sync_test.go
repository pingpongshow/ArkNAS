package main

import (
	"bytes"
	"io"
	"os"
	"testing"
)

func TestSyncFile(t *testing.T) {
	f, err := os.Create(t.TempDir() + "/x")
	if err != nil {
		t.Fatal(err)
	}
	w, b := &syncFile{f: f}, bytes.Repeat([]byte("x"), syncEvery+100)
	if n, err := io.Copy(w, bytes.NewReader(b)); err != nil || int(n) != len(b) || w.wait >= syncEvery {
		t.Fatal(n, err, w.wait)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if g, _ := os.ReadFile(f.Name()); !bytes.Equal(g, b) {
		t.Error("something else was written")
	}
}
