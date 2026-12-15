package access

import (
	"testing"
	"time"
)

// A stranger who never stops guessing must not keep the owner out.
func TestNobodyLocksOutTheOwner(t *testing.T) {
	k := &Keeper{waits: map[string]*wait{}, Now: time.Now}
	for range 40 {
		k.wrong("10.0.0.66", "anna")
	}
	if k.slow("10.0.0.5", "anna") == nil {
		t.Fatal("guesses at one name from many places have to be slowed down")
	}
	k.places = map[string]bool{"anna\x0010.0.0.5": true}
	if err := k.slow("10.0.0.5", "anna"); err != nil {
		t.Fatal("the owner is kept out:", err)
	}
	for range 5 {
		k.wrong("10.0.0.5", "anna")
	}
	if k.slow("10.0.0.5", "anna") == nil {
		t.Fatal("guesses from a known place have to be slowed down too")
	}
}
