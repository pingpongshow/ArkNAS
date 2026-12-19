package manage

import (
	"bufio"
	"net"
	"testing"
	"time"
)

// A terminal that nobody types into stays connected, as long as the browser answers the pings.
func TestSocketWait(t *testing.T) {
	frame := func(op byte, p []byte) []byte {
		mask := [4]byte{1, 2, 3, 4}
		b := []byte{0x80 | op, 0x80 | byte(len(p)), mask[0], mask[1], mask[2], mask[3]}
		for i, c := range p {
			b = append(b, c^mask[i%4])
		}
		return b
	}
	for _, wait := range []time.Duration{100 * time.Millisecond, 0} {
		a, c := net.Pipe()
		s := &socket{Conn: a, r: bufio.NewReader(a), wait: wait}
		s.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		go func() { // what the server writes isn't read here
			b := make([]byte, 64)
			for {
				if _, err := c.Read(b); err != nil {
					return
				}
			}
		}()
		go func() {
			for range 6 { // pongs only, for longer than the wait
				time.Sleep(40 * time.Millisecond)
				if _, err := c.Write(frame(10, nil)); err != nil {
					return
				}
			}
			c.Write(frame(2, []byte{0, 'x'}))
		}()
		m, err := s.message(1 << 10)
		if wait > 0 && (err != nil || string(m) != "\x00x") {
			t.Error("it ended while the browser answered", m, err)
		}
		if wait == 0 && err == nil {
			t.Error("without a wait, the first deadline ends it")
		}
		a.Close()
		c.Close()
	}
}
