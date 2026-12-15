package clock

import (
	"context"
	"encoding/binary"
	"math"
	"net"
	"testing"
	"time"
)

// server answers as one whose clock differs from ours.
func server(t *testing.T, off time.Duration, change func([]byte)) string {
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	go func() {
		b := make([]byte, 100)
		for {
			n, from, err := c.ReadFrom(b)
			if err != nil {
				return
			}
			r := make([]byte, 48)
			r[0], r[1] = 4<<3|4, 2
			copy(r[24:32], b[40:n])
			binary.BigEndian.PutUint64(r[32:], stamp(time.Now().Add(off)))
			binary.BigEndian.PutUint64(r[40:], stamp(time.Now().Add(off)))
			if change != nil {
				change(r)
			}
			c.WriteTo(r, from)
		}
	}()
	return c.LocalAddr().String()
}

func TestAsk(t *testing.T) {
	ctx := context.Background()
	if x := Ask(ctx, server(t, 0, nil)); !x.Good || math.Abs(x.Off) > 50 || x.Took < 0 || x.Took > 500 {
		t.Error(x)
	}
	if x := Ask(ctx, server(t, 90*time.Second, nil)); !x.Good || math.Abs(x.Off+90000) > 50 { // ours is too slow
		t.Error(x)
	}
	for what, f := range map[string]func([]byte){
		"another question": func(b []byte) { b[25]++ },
		"not a server":     func(b []byte) { b[0] = 4<<3 | 3 },
		"unsure":           func(b []byte) { b[0] |= 3 << 6 },
		"refuses":          func(b []byte) { b[1] = 0 },
		"no time":          func(b []byte) { clear(b[40:]) },
	} {
		if x := Ask(ctx, server(t, 0, f)); x.Good || x.Why == "" {
			t.Error(what, x)
		}
	}
}

func TestTurn(t *testing.T) {
	for _, s := range []string{"2026-12-13T10:00:00Z", "2036-02-07T06:28:15Z", "2036-02-07T06:28:17Z", "2050-01-01T00:00:00Z"} {
		x, _ := time.Parse(time.RFC3339, s)
		if got := when(stamp(x), x.Add(3*time.Hour)); !got.Equal(x) {
			t.Error(s, got.UTC())
		}
	}
}

func TestMessage(t *testing.T) {
	n, at, usual := message("LinkNTPServers=\nSystemNTPServers=time.example.org\nFallbackNTPServers=0.debian.pool.ntp.org 1.debian.pool.ntp.org\nServerName=time.example.org\nServerAddress=192.0.2.1\nNTPMessage={ Leap=0, Version=4, Mode=4, Stratum=2, TransmitTimestamp=Sun 2026-12-13 10:00:00 UTC, DestinationTimestamp=Sun 2026-12-13 10:00:01 UTC, Ignored=no, PacketCount=5, Jitter=1.2ms }\n")
	if n != "time.example.org" || len(usual) != 2 || !at.Equal(time.Date(2026, 12, 13, 10, 0, 1, 0, time.UTC)) {
		t.Error(n, at, usual)
	}
	if n, at, usual := message(""); n != "" || !at.IsZero() || usual == nil {
		t.Error(n, at, usual)
	}
	if Plausible(time.Unix(0, 0)) == nil || Plausible(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) != nil {
		t.Error("plausible")
	}
}
