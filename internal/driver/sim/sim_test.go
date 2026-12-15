package sim

import (
	"bytes"
	"math/rand"
	"testing"

	"arrayinspect/internal/parity"
)

// The parity here must equal that of the inspector, which was checked against
// real arrays, and any two lost disks must come back.
func TestMath(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	for width := 1; width <= 28; width++ {
		data := make([][]byte, width)
		for i := range data {
			data[i] = make([]byte, block)
			rnd.Read(data[i])
		}
		p, q := sums(data)
		wp, wq := parity.Compute(data, block)
		if !bytes.Equal(p, wp) || !bytes.Equal(q, wq) {
			t.Fatal("parity differs at width ", width)
		}
		for a := 0; a < width; a++ {
			for b := a; b < width; b++ {
				for _, use := range []int{1, 2, 3} {
					lost := []int{a, b}
					if a == b {
						lost = lost[:1]
					} else if use != 3 {
						continue
					}
					c := append([][]byte(nil), data...)
					up, uq := p, q
					if use == 1 {
						uq = nil
					} else if use == 2 {
						up = nil
					}
					for _, i := range lost {
						c[i] = nil
					}
					restore(c, up, uq, lost)
					for _, i := range lost {
						if !bytes.Equal(c[i], data[i]) {
							t.Fatalf("width %d, lost %v, parity %d", width, lost, use)
						}
					}
				}
			}
		}
	}
}

func TestUnsafeCommands(t *testing.T) {
	s := Load("x", nil, nil)
	for _, c := range []string{"import -1 x 0 4 0 y", "set rderror 30", "set wrerror -1"} {
		if s.Command(c) != ErrUnsafe {
			t.Error(c)
		}
	}
}

func FuzzCommand(f *testing.F) {
	f.Add("import 1 a 0 4 0 x\nstart NEW_ARRAY\ncheck")
	f.Fuzz(func(t *testing.T, text string) {
		s := Load("x", []byte(text), map[string]*Disk{"a": NewDisk(8192)})
		for _, l := range bytes.Split([]byte(text), []byte("\n")) {
			s.Command(string(l))
			if _, err := s.Status(); err != nil {
				t.Fatal(err)
			}
			s.Advance(3)
		}
	})
}
