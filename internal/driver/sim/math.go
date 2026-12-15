package sim

import (
	"bytes"
	"crypto/subtle"
)

// Arithmetic for the second parity disk, in the field RAID 6 uses. Data slot n
// (counted from zero) has the weight 2^n.

const block = 4096

var zeros = make([]byte, block)

var times = func() (t [256][256]byte) {
	for a := range t {
		for b := range t[a] {
			t[a][b] = mul(byte(a), byte(b))
		}
	}
	return
}()

var expo, logs = func() (e [512]byte, l [256]byte) {
	x := 1
	for i := 0; i < 255; i++ {
		e[i], e[i+255] = byte(x), byte(x)
		l[x] = byte(i)
		x <<= 1
		if x > 255 {
			x ^= 0x11d
		}
	}
	return
}()

func mul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return expo[int(logs[a])+int(logs[b])]
}

func inv(a byte) byte { return expo[255-int(logs[a])] }

func weight(i int) byte { return expo[i%255] }

// addTo does dst += k * src.
func addTo(dst, src []byte, k byte) {
	if src == nil || k == 0 {
		return
	}
	if k == 1 {
		subtle.XORBytes(dst, dst, src)
		return
	}
	t := &times[k]
	for i, b := range src {
		dst[i] ^= t[b]
	}
}

// sums returns both parities of the data blocks. nil counts as zeros.
func sums(data [][]byte) (p, q []byte) {
	p, q = make([]byte, block), make([]byte, block)
	for i, d := range data {
		if d == nil || bytes.Equal(d, zeros) {
			continue
		}
		addTo(p, d, 1)
		addTo(q, d, weight(i))
	}
	return
}

// restore fills in the data blocks listed in lost, using whichever parity is
// not nil. The caller makes sure enough parity is there.
func restore(data [][]byte, p, q []byte, lost []int) {
	if len(lost) == 0 {
		return
	}
	known := append([][]byte(nil), data...)
	for _, i := range lost {
		known[i] = nil
	}
	kp, kq := sums(known)
	if p != nil {
		addTo(kp, p, 1) // what the lost blocks add up to
	}
	if q != nil {
		addTo(kq, q, 1)
	}
	a := lost[0]
	switch {
	case len(lost) == 1 && p != nil:
		data[a] = kp
	case len(lost) == 1:
		d := make([]byte, block)
		addTo(d, kq, inv(weight(a)))
		data[a] = d
	default:
		// x + y = kp and wa*x + wb*y = kq, so x = (kq + wb*kp) / (wa + wb)
		b := lost[1]
		wa, wb := weight(a), weight(b)
		t := append([]byte(nil), kq...)
		addTo(t, kp, wb)
		x := make([]byte, block)
		addTo(x, t, inv(wa^wb))
		addTo(kp, x, 1)
		data[a], data[b] = x, kp
	}
}
