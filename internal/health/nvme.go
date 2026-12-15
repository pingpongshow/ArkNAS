package health

import (
	"encoding/binary"
	"fmt"
	"strconv"
)

// watts reads how much an NVMe drive may draw in the state that it's in, and in the first one,
// from what it tells about itself (NVMe Base Specification, Identify Controller, bytes 263 and
// 2048 onwards). Drives change to a state that needs less by themselves.
func watts(identify []byte, state uint32) (v Value, ok bool) {
	if len(identify) < 4096 {
		return v, false
	}
	states, now := int(identify[263])+1, int(state&0x1f)
	if states > 32 || now >= states {
		return v, false
	}
	most := func(n int) float64 {
		d := identify[2048+32*n:]
		w := float64(binary.LittleEndian.Uint16(d)) / 100
		if d[3]&1 != 0 { // counted in steps of 0.0001 W
			w /= 100
		}
		return w
	}
	if most(now) == 0 {
		return v, false
	}
	show := func(w float64) string { return strconv.FormatFloat(w, 'f', -1, 64) + " W" }
	return Value{Name: "Power", Raw: fmt.Sprintf("at most %s now, %s at full speed", show(most(now)), show(most(0))), Says: "What the drive says it draws at most. It saves power by itself when it isn't used"}, true
}
