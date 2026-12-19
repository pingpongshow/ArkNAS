//go:build linux

package main

import "testing"

func TestSlotOwner(t *testing.T) {
	for name, want := range map[string]int{"slot-1234-5678": 1234, "slot-581183555": 0, "slot-x-1": 0, "slot-0-9": 0} {
		n, ok := slotOwner(name)
		if (want > 0) != ok || (ok && n != want) {
			t.Errorf("%s: got %d %v, want %d", name, n, ok, want)
		}
	}
}
