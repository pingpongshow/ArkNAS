package spare

import (
	"testing"

	"arrayinspect/internal/settings"
)

func TestPair(t *testing.T) {
	d := t.TempDir()
	if _, ok := Read(d); ok {
		t.Error("there is a spare from nowhere")
	}
	p := Pair{Epoch: 1, Lead: "aa", Main: Drive{ID: "aa", Name: "Stick"}, Spare: Drive{ID: "bb", Name: "SSD"}}
	if err := Write(d, p); err != nil {
		t.Fatal(err)
	}
	b, err := settings.Pack(d)
	if err != nil {
		t.Fatal(err)
	}
	if q, ok := Of(b); !ok || q != p {
		t.Errorf("%+v", q)
	}
	if _, ok := Of([]byte("x")); ok {
		t.Error("read from nothing")
	}
	if p.Ran("aa", "") || p.Other("aa").ID != "bb" || p.Other("bb").ID != "aa" {
		t.Error("the same one ran")
	}
	// The stick fails, and the spare runs. Later the stick is there again: its settings are older.
	q := p
	if !q.Ran("bb", "SSD") || q.Main.ID != "aa" || !p.Newer(q) || q.Newer(p) {
		t.Errorf("%+v", q)
	}
	// Another drive was made from the stick, and has its place now.
	n := p
	if !n.Ran("cc", "NVMe") || n.Main.ID != "cc" || n.Spare.ID != "bb" || n.Other("cc").ID != "bb" || !p.Newer(n) {
		t.Errorf("%+v", n)
	}
	if err := Write(d, Pair{}); err != nil {
		t.Error(err)
	}
	if _, ok := Read(d); ok {
		t.Error("it's still there")
	}
}
