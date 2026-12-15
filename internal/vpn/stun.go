package vpn

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"net/netip"
)

// Helpers are asked how this home looks from the internet. They see nothing but its address,
// as each page does that somebody opens. They answer with STUN, as for calls in a browser.
var Helpers = []string{"stun.cloudflare.com:3478", "stun.nextcloud.com:443"}

const cookie = 0x2112a442

// stunAsk is the question: where does this come from?
func stunAsk() []byte {
	b := make([]byte, 20)
	binary.BigEndian.PutUint16(b, 1)
	binary.BigEndian.PutUint32(b[4:], cookie)
	rand.Read(b[8:])
	return b
}

// stunAnswer reads the address from the answer to a question.
func stunAnswer(ask, b []byte) (a netip.Addr, ok bool) {
	if len(b) < 20 || binary.BigEndian.Uint16(b) != 0x101 || !bytes.Equal(b[4:20], ask[4:20]) {
		return a, false
	}
	n := int(binary.BigEndian.Uint16(b[2:]))
	for b = b[20:min(len(b), 20+n)]; len(b) >= 4; {
		kind, n := binary.BigEndian.Uint16(b), int(binary.BigEndian.Uint16(b[2:]))
		if len(b) < 4+n {
			return a, false
		}
		v := bytes.Clone(b[4 : 4+n])
		if kind == 0x20 || kind == 1 { // the first is mixed with the question, because some routers change addresses that they see
			if len(v) != 8 && len(v) != 20 {
				return a, false
			}
			v = v[4:]
			for i := range v {
				if kind == 0x20 {
					v[i] ^= ask[4+i]
				}
			}
			a, ok = netip.AddrFromSlice(v)
			return a, ok
		}
		b = b[min(len(b), 4+(n+3)/4*4):]
	}
	return a, false
}
