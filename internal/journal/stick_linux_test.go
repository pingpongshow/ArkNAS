package journal

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

type memRegion struct{ *bytes.Reader }

func (memRegion) WriteAt(b []byte, _ int64) (int, error) { return len(b), nil }
func (memRegion) Sync() error                            { return nil }

func TestInSystem(t *testing.T) {
	dir := t.TempDir()
	stick := 0
	old := func(bool) (Region, func(), error) {
		stick++
		return memRegion{bytes.NewReader([]byte("from the stick"))}, func() {}, nil
	}
	s := InSystem("run", func() (string, error) { return dir, nil })
	s.Open = func(write bool) (Region, func(), error) {
		f := filepath.Join(dir, SystemFile)
		if _, err := os.Stat(f); os.IsNotExist(err) && !write {
			return old(false)
		}
		return openFile(f, write, old)
	}
	if _, done, err := s.Open(false); err != nil || stick != 1 {
		t.Fatal("before, the stick is read", err)
	} else {
		done()
	}
	r, done, err := s.Open(true)
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 14)
	r.ReadAt(b, 0)
	done()
	st, _ := os.Stat(filepath.Join(dir, SystemFile))
	if string(b) != "from the stick" || st.Size() != runs*part || st.Mode().Perm() != 0o600 {
		t.Fatal(string(b), st.Size(), st.Mode())
	}
	if _, done, err := s.Open(true); err != nil || stick != 2 {
		t.Error("the stick is read again", err, stick)
	} else {
		done()
	}
}
