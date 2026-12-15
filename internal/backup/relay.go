package backup

import (
	"context"
	"io"
	"net"
	"sync"
	"time"
)

// meterer counts what really goes through the internet, and keeps it below a speed.
type meterer struct {
	speed int64       // bytes each second, or 0
	count func(int64) // may be nil

	mu   sync.Mutex
	next time.Time // when the next byte may go
	sum  int64
}

func (m *meterer) pass(n int) {
	m.mu.Lock()
	m.sum += int64(n)
	var wait time.Duration
	if m.speed > 0 {
		now := time.Now()
		if m.next.Before(now) {
			m.next = now
		}
		m.next = m.next.Add(time.Duration(float64(n) / float64(m.speed) * float64(time.Second)))
		wait = m.next.Sub(now)
	}
	m.mu.Unlock()
	if m.count != nil {
		m.count(int64(n))
	}
	if wait > 0 {
		time.Sleep(wait)
	}
}

func (m *meterer) total() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sum
}

// metered is a connection that is counted.
type metered struct {
	net.Conn
	m *meterer
}

func (c metered) Read(b []byte) (int, error) {
	if c.m.speed > 0 && len(b) > 16<<10 {
		b = b[:16<<10]
	}
	n, err := c.Conn.Read(b)
	if n > 0 {
		c.m.pass(n)
	}
	return n, err
}

func (c metered) Write(b []byte) (n int, err error) {
	for len(b) > 0 {
		k := len(b)
		if c.m.speed > 0 {
			k = min(k, 16<<10)
		}
		w, err := c.Conn.Write(b[:k])
		n += w
		if w > 0 {
			c.m.pass(w)
		}
		if err != nil {
			return n, err
		}
		b = b[w:]
	}
	return n, nil
}

// join carries bytes between two connections until both are at their end.
func join(a, b net.Conn) {
	var both sync.WaitGroup
	both.Add(2)
	one := func(to, from net.Conn) {
		defer both.Done()
		io.Copy(to, from)
		if c, ok := to.(interface{ CloseWrite() error }); ok {
			c.CloseWrite()
		} else if c, ok := to.(metered); ok {
			if t, ok := c.Conn.(*net.TCPConn); ok {
				t.CloseWrite()
			}
		}
	}
	go one(a, b)
	go one(b, a)
	both.Wait()
	a.Close()
	b.Close()
}

// relay listens on this server only, and leads each connection to one other place. So other
// programs' transfers are counted and slowed down, whatever they say themselves.
func relay(ctx context.Context, to string, m *meterer) (port int, stop func(), err error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, nil, err
	}
	ctx, end := context.WithCancel(ctx)
	go func() { <-ctx.Done(); l.Close() }()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				d := net.Dialer{Timeout: 20 * time.Second}
				o, err := d.DialContext(ctx, "tcp", to)
				if err != nil {
					c.Close()
					return
				}
				go func() { <-ctx.Done(); c.Close(); o.Close() }()
				join(c, metered{o, m})
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, end, nil
}
