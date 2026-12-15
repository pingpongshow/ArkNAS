package zfs

import (
	"strings"
	"testing"
)

func TestCopiesStay(t *testing.T) {
	ctx := t.Context()
	m, f := start(t)
	f.sets["fast/copy"], f.props["fast/copy "+copied] = "/mnt/fast/copy", "ab12"
	if err := m.Plan(ctx, "fast", &Rule{Days: 3, Children: true}); err != nil {
		t.Fatal(err)
	}
	m.Tick(ctx)
	for _, s := range f.said {
		if strings.HasPrefix(s, "zfs snapshot") && strings.Contains(s, "fast/copy@") {
			t.Error("a copy got a snapshot by plan:", s)
		}
	}
	if err := m.Take(ctx, "fast/copy", "x", false); err == nil || !strings.Contains(err.Error(), "backup") {
		t.Error("a snapshot by hand:", err)
	}
	if err := m.Change(ctx, "fast/copy", Settings{Compression: "off"}); err == nil {
		t.Error("its settings were changed")
	}
}
