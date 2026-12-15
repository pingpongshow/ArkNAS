package script

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"arrayinspect/internal/driver/sim"
)

var update = flag.Bool("update", false, "record transcripts from the real driver")

// same compares two transcripts and shows the first difference with context.
func same(t *testing.T, want, got, wantName, gotName string) {
	t.Helper()
	if want == got {
		return
	}
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	i := 0
	for i < len(w) && i < len(g) && w[i] == g[i] {
		i++
	}
	part := func(l []string) string { return strings.Join(l[max(0, min(i-6, len(l))):min(i+8, len(l))], "\n") }
	t.Errorf("line %d differs\n%s:\n%s\n%s:\n%s", i+1, wantName, part(w), gotName, part(g))
}

// scripts lists the named scripts and n random ones, which are made when needed.
func scripts(n int) (list []lazy) {
	for _, s := range Scenarios {
		list = append(list, lazy{s.Name, func() string { return s.Text }})
	}
	for i := 1; i <= n; i++ {
		list = append(list, lazy{fmt.Sprintf("random-%03d", i), func() string { return Random(int64(i), 60) }})
	}
	return
}

type lazy struct {
	Name string
	text func() string
}

func file(name string) string { return filepath.Join("testdata", name+".txt") }

// TestRecorded checks the simulation against transcripts of the real driver.
func TestRecorded(t *testing.T) {
	for _, s := range scripts(Recorded) {
		t.Run(s.Name, func(t *testing.T) {
			t.Parallel()
			want, err := os.ReadFile(file(s.Name))
			if err != nil {
				t.Fatal("not recorded on the real driver yet: ", err)
			}
			got, err := Run(NewSimBench(), s.text())
			if err != nil {
				t.Fatal(err)
			}
			same(t, string(want), got, "real driver", "simulation")
		})
	}
}

func TestCrashIsModelled(t *testing.T) {
	b := NewSimBench()
	Run(b, Crashes.Text)
	if _, err := b.Status(); err != sim.ErrCrashed {
		t.Error("the simulation survived: ", err)
	}
}

func TestSpoilingIsModelled(t *testing.T) {
	for _, s := range Spoils {
		b := NewSimBench()
		Run(b, s.Text)
		if _, err := b.Status(); err != sim.ErrSpoiled {
			t.Error(s.Name, ": not noticed: ", err)
		}
	}
}
