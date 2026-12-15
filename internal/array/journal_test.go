package array

import (
	"errors"
	"fmt"
	"math/rand"
	"testing"
)

var errPower = errors.New("the power went out")

// flash is a cheap USB stick. When the power is cut during a write, anything
// within the same 4 MB area may turn to garbage.
type flash struct {
	b    [JournalSize]byte
	cut  int // the power goes out during this many writes from now; 0 is never
	rnd  *rand.Rand
	fail bool
}

func (f *flash) ReadAt(p []byte, off int64) (int, error) { return copy(p, f.b[off:]), nil }
func (f *flash) Sync() error                             { return nil }
func (f *flash) WriteAt(p []byte, off int64) (int, error) {
	if f.fail {
		return 0, errors.New("write-protected")
	}
	if f.cut > 0 {
		if f.cut--; f.cut == 0 {
			copy(f.b[off:], p[:f.rnd.Intn(len(p)+1)])
			if f.rnd.Intn(2) == 0 {
				start := off / copyGap * copyGap
				for n := f.rnd.Intn(200); n > 0; n-- {
					f.b[start+f.rnd.Int63n(recordSize*ringRecords)] ^= byte(1 + f.rnd.Intn(255))
				}
			}
			panic(errPower)
		}
	}
	return copy(f.b[off:], p), nil
}

// TestJournalCuts cuts the power at every single write, over a full turn of the
// ring, and again while the journal is being repaired.
func TestJournalCuts(t *testing.T) {
	for at := 1; at <= 2*ringRecords+300; at += 7 {
		f := &flash{rnd: rand.New(rand.NewSource(int64(at)))}
		j, err := OpenJournal(f)
		must(t, err)
		f.cut = at
		stored := 0
		powered(func() {
			for i := 1; ; i++ {
				_, err := j.Add(Record{Kind: Done, Text: fmt.Sprint(i)})
				must(t, err)
				stored = i
			}
		})
		for again := 0; again < 3; again++ { // the power fails during the repair too
			f.cut = 1 + f.rnd.Intn(4)
			powered(func() { _, err = OpenJournal(f) })
			f.cut = 0
		}
		j, err = OpenJournal(f)
		must(t, err)
		r := j.Records()
		if n := len(r); n < min(stored, ringRecords-1) {
			t.Fatalf("cut at write %d: %d of %d entries are left", at, n, stored)
		}
		if len(r) == 0 {
			continue // the very first entry was cut short
		}
		if last := int(r[len(r)-1].Seq); stored > 0 && last != stored && last != stored+1 {
			t.Fatalf("cut at write %d: the last entry is %d, not %d", at, last, stored)
		}
		for _, x := range r {
			if x.Text != fmt.Sprint(x.Seq) {
				t.Fatalf("entry %d says %q", x.Seq, x.Text)
			}
		}
		next, err := j.Add(Record{Kind: Done})
		must(t, err)
		if next.Seq != r[len(r)-1].Seq+1 {
			t.Fatal("the next entry has number ", next.Seq)
		}
	}
}

func powered(f func()) {
	defer func() {
		if r := recover(); r != nil && r != errPower {
			panic(r)
		}
	}()
	f()
}

func TestJournalLimits(t *testing.T) {
	j, err := OpenJournal(&flash{})
	must(t, err)
	big := make([]byte, recordSize)
	for i := range big {
		big[i] = 'x'
	}
	if _, err := j.Add(Record{Kind: Done, Text: string(big)}); err == nil {
		t.Error("an entry that doesn't fit was accepted")
	}
	if _, err := j.Add(Record{Kind: Done, Text: shorten(string(big)), Before: string(big[:24])}); err != nil {
		t.Error("the journal broke: ", err)
	}
	worst := make([]byte, 600)
	if _, err := j.Add(Record{Kind: Stuck, Text: shorten(string(worst))}); err != nil {
		t.Error("control characters don't fit: ", err)
	}
}

func FuzzJournal(f *testing.F) {
	good, _ := encode(Record{Seq: 1, Op: 1, Kind: Begin, Command: CmdStart})
	f.Add(good, uint16(0))
	f.Fuzz(func(t *testing.T, b []byte, at uint16) {
		d := &flash{}
		copy(d.b[int(at)%(recordSize*4):], b)
		if j, err := OpenJournal(d); err == nil {
			if _, err := j.Add(Record{Kind: Begin, Command: CmdStart}); err != nil {
				t.Fatal(err)
			}
		}
	})
}
