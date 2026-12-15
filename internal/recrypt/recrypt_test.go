package recrypt

import (
	"bytes"
	"encoding/json"
	"errors"
	"math/rand"
	"os"
	"reflect"
	"testing"
)

// ram is a partition that loses a random part of what wasn't synced when the power is cut.
type ram struct {
	now, safe []byte
	rnd       *rand.Rand
	fuse      int
}

var errCut = errors.New("cut")

func (r *ram) spark() {
	if r.fuse--; r.fuse == 0 {
		for at := 0; at < len(r.now); at += 4096 {
			if r.rnd.Intn(2) == 0 {
				copy(r.safe[at:at+4096], r.now[at:at+4096])
			}
		}
		copy(r.now, r.safe)
		panic(errCut)
	}
}
func (r *ram) ReadAt(p []byte, o int64) (int, error) { return bytes.NewReader(r.now).ReadAt(p, o) }
func (r *ram) WriteAt(p []byte, o int64) (int, error) {
	r.spark()
	half := len(p) / 2
	copy(r.now[o:], p[:half])
	r.spark()
	return half + copy(r.now[o+int64(half):], p[half:]), nil
}
func (r *ram) Sync() error { r.spark(); copy(r.safe, r.now); r.spark(); return nil }

// Cut at every moment, also while undoing: the filesystem is always as it was.
func TestCut(t *testing.T) {
	const size = 4 * Free
	files := make([]byte, size-Free)
	rand.New(rand.NewSource(1)).Read(files)
	powered := func(f func()) (cut bool) {
		defer func() {
			if x := recover(); x != nil {
				if cut = true; x != errCut {
					panic(x)
				}
			}
		}()
		f()
		return false
	}
	for _, encrypt := range []bool{true, false} {
		for at, ended := 1, false; !ended; at++ {
			r := &ram{now: make([]byte, size), safe: make([]byte, size), rnd: rand.New(rand.NewSource(int64(at))), fuse: at}
			copy(r.now, files)
			copy(r.safe, files)
			stage := "copy"
			ended = !powered(func() {
				if err := Save(r, size, encrypt); err != nil {
					t.Fatal(err)
				}
				stage = "init"
				junk := make([]byte, Slot)
				r.rnd.Read(junk)
				if encrypt {
					r.WriteAt(r.now[:Slot], size-Slot) // as cryptsetup does
				}
				r.WriteAt(junk, 0)
				r.Sync()
				if !encrypt {
					r.WriteAt(junk, size-Slot)
					r.Sync()
				}
			})
			if stage == "init" {
				for r.fuse = r.rnd.Intn(12) + 1; powered(func() {
					if err := Undo(r, size, encrypt); err != nil {
						t.Fatal(err)
					}
				}); r.fuse = r.rnd.Intn(12) + 1 {
				}
			}
			if !bytes.Equal(r.now[:size-Free], files) {
				t.Fatalf("encrypt %v, cut at %d in %s: the filesystem was damaged", encrypt, at, stage)
			}
		}
	}
}

// Headers that cryptsetup 2.7.5 wrote, shortened to what is read.
func TestLook(t *testing.T) {
	const size = 400 << 20
	for name, want := range map[string]State{
		"new":  {Moving: true, Offset: Slot},
		"mid":  {Moving: true, Offset: Slot, Share: 0.5},
		"full": {Offset: Slot, Share: 1},
		"tail": {Moving: true, Tail: true, Share: 1},
		// The power failed while a drive got a new header.
		"keyless": {Offset: Slot, Share: 1, Keyless: true},
		// The power failed at the very end of taking encryption away.
		"ended": {Tail: true},
	} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		d := make([]byte, size)
		at := 0
		if want.Tail {
			at = size - Slot
		}
		copy(d[at:], b)
		check := func(how string) {
			t.Helper()
			got := Look(bytes.NewReader(d), size)
			if name == "mid" && got.Share > 0.02 && got.Share < 0.98 {
				got.Share = 0.5
			}
			if got.Share > 0.9 && name == "tail" {
				got.Share = 1
			}
			if name == "tail" {
				got.Offset = 0
			}
			if got != want {
				t.Errorf("%s, %s: %+v", name, how, got)
			}
		}
		check("whole")
		if err := Ready(bytes.NewReader(d), size); (err == nil) != (name == "full") {
			t.Error(name, err)
		}
		clear(d[at : at+5000]) // the first copy is torn
		check("second copy only")
		clear(d[at+16<<10 : at+20000+16<<10])
		if got := Look(bytes.NewReader(d), size); got != (State{}) {
			t.Errorf("%s, no header: %+v", name, got)
		}
	}
}

// The power failed between the last slot and the end. cryptsetup wrote both of the headers.
func TestFinish(t *testing.T) {
	const size = 96 << 20
	last, err := os.ReadFile("testdata/last")
	if err != nil {
		t.Fatal(err)
	}
	done, _ := os.ReadFile("testdata/done")
	text := func(b []byte) (v any) {
		b = b[4096:]
		if err := json.Unmarshal(b[:bytes.IndexByte(b, 0)], &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	want := text(done)
	for at, ended := 1, false; !ended; at++ {
		r := &ram{now: make([]byte, size), rnd: rand.New(rand.NewSource(int64(at)))}
		r.rnd.Read(r.now)
		copy(r.now, last)
		r.safe = bytes.Clone(r.now)
		before := bytes.Clone(r.now)
		finish := func(fuse int) (cut bool) {
			r.fuse = fuse
			defer func() {
				if x := recover(); x != nil {
					if cut = true; x != errCut {
						panic(x)
					}
				}
			}()
			if err := Finish(r, size); err != nil {
				t.Fatal(err)
			}
			return false
		}
		ended = !finish(at)
		if s := Look(r, size); s.Share != 1 || s.Offset != Slot || s.Keyless || ended && s.Moving {
			t.Fatalf("cut at %d: %+v", at, s)
		}
		finish(0)
		if s := Look(r, size); s.Moving {
			t.Fatalf("cut at %d, and again: %+v", at, s)
		}
		b, _ := header(r, 0)
		if !reflect.DeepEqual(text(b), want) {
			t.Fatalf("cut at %d: another text than cryptsetup's", at)
		}
		if !bytes.Equal(r.now[32<<10:size-Slot], before[32<<10:size-Slot]) || bytes.Equal(r.now[size-Slot:], before[size-Slot:]) {
			t.Fatalf("cut at %d: the wrong places were written", at)
		}
	}
	// All others are left alone.
	for _, name := range []string{"new", "mid", "full", "tail", "keyless", "ended", "done"} {
		b, _ := os.ReadFile("testdata/" + name)
		r := &ram{now: make([]byte, size)}
		copy(r.now, b)
		before := bytes.Clone(r.now)
		if err := Finish(r, size); err != nil || !bytes.Equal(r.now, before) {
			t.Error(name, err)
		}
	}
}
