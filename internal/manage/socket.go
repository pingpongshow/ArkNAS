package manage

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/rest"
)

// socket is a WebSocket connection (RFC 6455) to a browser. For the screens of virtual
// machines it carries plain bytes, and for terminals one message after the other.
type socket struct {
	net.Conn
	r    *bufio.Reader
	left uint64 // of the message that is being read
	mask [4]byte
	at   int
	last bool       // no more of this message comes after what is being read
	mu   sync.Mutex // for writing
	// wait is how long the browser may say nothing, also no answer to a ping. Each frame counts,
	// so that a terminal that nobody types into stays.
	wait time.Duration
}

// upgrade answers a browser that wants such a connection. Browsers let every page on the
// internet ask for one, so the page has to be ours.
func upgrade(w http.ResponseWriter, q *http.Request) (*socket, error) {
	u, err := url.Parse(q.Header.Get("Origin"))
	if err != nil || u.Host == "" || u.Host != q.Header.Get(HostHeader) {
		return nil, rest.Fail(http.StatusForbidden, "forbidden", "this request didn't come from the server's own pages")
	}
	key := q.Header.Get("Sec-WebSocket-Key")
	if !strings.EqualFold(q.Header.Get("Upgrade"), "websocket") || q.Header.Get("Sec-WebSocket-Version") != "13" || key == "" {
		return nil, rest.Invalid("this address is for WebSocket connections")
	}
	c, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return nil, err
	}
	c.SetDeadline(time.Time{})
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	answer := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(sum[:]) + "\r\n"
	for _, p := range strings.Split(q.Header.Get("Sec-WebSocket-Protocol"), ",") {
		if strings.TrimSpace(p) == "binary" {
			answer += "Sec-WebSocket-Protocol: binary\r\n"
		}
	}
	if _, err := io.WriteString(c, answer+"\r\n"); err != nil {
		c.Close()
		return nil, err
	}
	return &socket{Conn: c, r: rw.Reader}, nil
}

// next finds the beginning of what the browser sends next, and answers what is only about the
// connection.
func (s *socket) next() error {
	for {
		var h [2]byte
		if _, err := io.ReadFull(s.r, h[:]); err != nil {
			return err
		}
		if s.wait > 0 {
			s.SetReadDeadline(time.Now().Add(s.wait))
		}
		n := uint64(h[1] & 0x7f)
		var long [8]byte
		switch n {
		case 126:
			if _, err := io.ReadFull(s.r, long[6:]); err != nil {
				return err
			}
			n = binary.BigEndian.Uint64(long[:])
		case 127:
			if _, err := io.ReadFull(s.r, long[:]); err != nil {
				return err
			}
			n = binary.BigEndian.Uint64(long[:])
		}
		if h[1]&0x80 == 0 || h[0]&0x70 != 0 {
			return errors.New("the browser sent something that isn't allowed")
		}
		if _, err := io.ReadFull(s.r, s.mask[:]); err != nil {
			return err
		}
		s.at = 0
		switch op := h[0] & 0x0f; {
		case op <= 2:
			s.left, s.last = n, h[0]&0x80 != 0
			return nil
		case n > 125:
			return errors.New("the browser sent something that isn't allowed")
		default:
			p := make([]byte, n)
			if _, err := io.ReadFull(s.r, p); err != nil {
				return err
			}
			for i := range p {
				p[i] ^= s.mask[i%4]
			}
			if op == 8 {
				s.frame(8, nil)
				return io.EOF
			}
			if op == 9 {
				if err := s.frame(10, p); err != nil {
					return err
				}
			}
		}
	}
}

func (s *socket) Read(b []byte) (int, error) {
	for s.left == 0 {
		if err := s.next(); err != nil {
			return 0, err
		}
	}
	if uint64(len(b)) > s.left {
		b = b[:s.left]
	}
	n, err := s.r.Read(b)
	for i := range b[:n] {
		b[i] ^= s.mask[s.at%4]
		s.at++
	}
	s.left -= uint64(n)
	return n, err
}

// message reads a whole one.
func (s *socket) message(most int) ([]byte, error) {
	var b []byte
	for {
		if err := s.next(); err != nil {
			return nil, err
		}
		if s.left > uint64(most-len(b)) {
			return nil, errors.New("the browser sent too much at once")
		}
		n := len(b)
		b = append(b, make([]byte, s.left)...)
		for s.left > 0 {
			k, err := s.Read(b[n:])
			if err != nil {
				return nil, err
			}
			n += k
		}
		if s.last {
			return b, nil
		}
	}
}

func (s *socket) Write(b []byte) (int, error) { return len(b), s.frame(2, b) }

func (s *socket) frame(op byte, b []byte) error {
	h := []byte{0x80 | op}
	switch n := len(b); {
	case n < 126:
		h = append(h, byte(n))
	case n < 1<<16:
		h = binary.BigEndian.AppendUint16(append(h, 126), uint16(n))
	default:
		h = binary.BigEndian.AppendUint64(append(h, 127), uint64(n))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.SetWriteDeadline(time.Now().Add(30 * time.Second))
	_, err := s.Conn.Write(append(h, b...))
	return err
}

// join carries bytes both ways until one side ends, or may returns false.
func join(a *socket, b net.Conn, may func() bool) {
	var once sync.Once
	done := make(chan bool)
	end := func() { once.Do(func() { close(done); a.frame(8, nil); a.Close(); b.Close() }) }
	defer end()
	go func() { defer end(); io.Copy(b, struct{ io.Reader }{a}) }()
	go func() { defer end(); io.Copy(struct{ io.Writer }{a}, b) }()
	for t := time.NewTicker(30 * time.Second); ; {
		select {
		case <-done:
			t.Stop()
			return
		case <-t.C: // a ping keeps what is between the two from ending a quiet connection
			if !may() || a.frame(9, nil) != nil {
				return
			}
		}
	}
}
