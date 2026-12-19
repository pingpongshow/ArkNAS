package manage

import (
	"strings"
	"testing"

	"arrayinspect/internal/gear"
)

func TestSlotWords(t *testing.T) {
	l := &gear.Link{Width: 4, MostWidth: 8, SlotWidth: 4, GBs: 3.92, Need: 4.4, Drives: 4, SSDs: true, Slow: "slot"}
	if w, d := slotWhy(l), slotDo(l); slotLevel(l) != "tip" || w != "It runs with 4 of 8 lanes, about 3.9 GB/s. What is on it could use up to 4.4 GB/s, so large copies may be slightly limited." || !strings.HasPrefix(d, "The slot has only 4 lanes") {
		t.Error(w, d)
	}
	l.Slow, l.SlotWidth = "seat", 8
	if slotLevel(l) != "warn" || !strings.Contains(slotDo(l), "sit firmly") {
		t.Error(slotDo(l))
	}
	l.Need = 9
	if !strings.HasSuffix(slotWhy(l), "so it's limited.") {
		t.Error(slotWhy(l))
	}
}
