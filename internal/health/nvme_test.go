package health

import (
	"encoding/binary"
	"testing"
)

func TestWatts(t *testing.T) {
	b := make([]byte, 4096)
	b[263] = 4
	for i, x := range []struct {
		w    uint16
		fine bool
	}{{900, false}, {460, false}, {380, false}, {450, true}, {50, true}} {
		binary.LittleEndian.PutUint16(b[2048+32*i:], x.w)
		if x.fine {
			b[2048+32*i+3] = 1
		}
	}
	for s, want := range map[uint32]string{0: "at most 9 W now, 9 W at full speed", 3: "at most 0.045 W now, 9 W at full speed", 4 | 2<<5: "at most 0.005 W now, 9 W at full speed"} {
		if v, ok := watts(b, s); !ok || v.Raw != want {
			t.Error(s, v, ok)
		}
	}
	if _, ok := watts(b, 5); ok {
		t.Error("a state that it doesn't have")
	}
	if _, ok := watts(make([]byte, 4096), 0); ok {
		t.Error("a drive that says nothing")
	}
}
