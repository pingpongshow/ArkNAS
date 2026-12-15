// Package clock looks after the server's clock: whether it's right, who says so, and setting it
// by hand where no time server can be reached.
package clock

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Seen is how the clock is.
type Seen struct {
	Now    time.Time `json:"now"`
	Zone   string    `json:"time_zone"`
	Hand   bool      `json:"by_hand"` // no time server is asked
	Right  bool      `json:"right"`   // a time server has set it
	Server string    `json:"server,omitempty"`
	// Off is how much it differs from that server now, in milliseconds. More than 0 is too fast.
	Off   *float64  `json:"off_ms,omitempty"`
	Asked time.Time `json:"asked,omitzero"` // when that server was asked last
	Why   string    `json:"why,omitempty"`  // it isn't right
	Usual []string  `json:"usual_servers"`  // those that are asked if nobody chose others
}

// Tried is what one time server says.
type Tried struct {
	Server string  `json:"server"`
	Good   bool    `json:"good"`
	Off    float64 `json:"off_ms"`
	Took   float64 `json:"took_ms"`
	Why    string  `json:"why,omitempty"`
}

// era is 1970 as time servers count, in seconds since 1900.
const era = 2208988800

func stamp(t time.Time) uint64 {
	return uint64(t.Unix()+era)<<32 | uint64(t.Nanosecond())<<32/1e9
}

// when reads a server's time. Its seconds begin anew in 2036, so the turn next to near is meant.
func when(x uint64, near time.Time) time.Time {
	s := int64(x>>32) - era
	for s < near.Unix()-1<<31 {
		s += 1 << 32
	}
	return time.Unix(s, int64(x&0xffffffff)*1e9>>32)
}

// Ask asks one time server once. Nothing is changed.
func Ask(ctx context.Context, server string) (t Tried) {
	t.Server = server
	fail := func(f string, a ...any) Tried { t.Why = fmt.Sprintf(f, a...); return t }
	at := server
	if _, _, err := net.SplitHostPort(at); err != nil {
		at = net.JoinHostPort(strings.Trim(at, "[]"), "123")
	}
	ctx, done := context.WithTimeout(ctx, 4*time.Second)
	defer done()
	c, err := (&net.Dialer{}).DialContext(ctx, "udp", at)
	if err != nil {
		return fail("its name can't be found")
	}
	defer c.Close()
	end, _ := ctx.Deadline()
	c.SetDeadline(end)
	q := make([]byte, 48)
	q[0] = 4<<3 | 3                              // version 4, a client
	if _, err := rand.Read(q[40:]); err != nil { // not our time: the answer has to repeat it
		return fail("%v", err)
	}
	from := time.Now()
	if _, err := c.Write(q); err != nil {
		return fail("it can't be reached")
	}
	r := make([]byte, 512)
	n, err := c.Read(r)
	to := time.Now()
	if err != nil {
		return fail("it doesn't answer")
	}
	if n < 48 || r[0]&7 != 4 || string(r[24:32]) != string(q[40:48]) {
		return fail("its answer isn't that of a time server")
	}
	if r[0]>>6 == 3 || r[1] == 0 || r[1] > 15 {
		return fail("it doesn't know the right time itself")
	}
	in, out := binary.BigEndian.Uint64(r[32:]), binary.BigEndian.Uint64(r[40:])
	if out == 0 {
		return fail("its answer isn't that of a time server")
	}
	a, b := when(in, to), when(out, to)
	t.Good = true
	t.Off = -float64(a.Sub(from)+b.Sub(to)) / 2 / float64(time.Millisecond)
	t.Took = float64(to.Sub(from)-b.Sub(a)) / float64(time.Millisecond)
	return t
}

var before struct {
	sync.Mutex
	at time.Time
	t  Tried
}

// lately is as Ask, but a server on the internet isn't asked again for each look at a page.
func lately(ctx context.Context, server string) Tried {
	before.Lock()
	defer before.Unlock()
	if before.t.Server != server || time.Since(before.at).Abs() > 5*time.Minute {
		before.t, before.at = Ask(ctx, server), time.Now()
	}
	return before.t
}

// Plausible says what is wrong with a time that somebody gives.
func Plausible(t time.Time) error {
	if y := t.Year(); y < 2026 || y > 2099 {
		return errors.New("the year has to be between 2026 and 2099")
	}
	return nil
}

// message reads what systemd's time service says about itself.
func message(s string) (server string, asked time.Time, usual []string) {
	usual = []string{}
	for _, l := range strings.Split(s, "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
		switch k {
		case "ServerName":
			server = v
		case "FallbackNTPServers":
			usual = append(usual, strings.Fields(v)...)
		case "NTPMessage":
			if _, at, ok := strings.Cut(v, "DestinationTimestamp="); ok {
				at, _, _ = strings.Cut(at, ",")
				asked = moment(at)
			}
		}
	}
	return server, asked, usual
}

// moment reads "Sun 2026-12-13 20:15:04 CET" in the server's zone, or "@" with microseconds.
func moment(s string) time.Time {
	if n, err := strconv.ParseInt(strings.TrimPrefix(s, "@"), 10, 64); err == nil && strings.HasPrefix(s, "@") {
		return time.UnixMicro(n)
	}
	if f := strings.Fields(s); len(f) >= 3 {
		l := time.Local
		if len(f) > 3 && f[3] == "UTC" {
			l = time.UTC
		}
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", f[1]+" "+f[2], l); err == nil {
			return t
		}
	}
	return time.Time{}
}
