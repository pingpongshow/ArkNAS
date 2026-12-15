package manage

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/rest"
)

// A browser talks to a screen that sends back what it gets.
func TestSocket(t *testing.T) {
	ended := make(chan bool, 1)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		q.Header.Set(HostHeader, q.Host)
		b, err := upgrade(w, q)
		if err != nil {
			rest.Refuse(w, err)
			return
		}
		x, y := net.Pipe()
		go func() { io.Copy(y, y); y.Close() }()
		join(b, x, func() bool { return true })
		ended <- true
	}))
	defer s.Close()
	host := strings.TrimPrefix(s.URL, "http://")
	open := func(origin string) (net.Conn, *bufio.Reader, string) {
		c, err := net.Dial("tcp", host)
		if err != nil {
			t.Fatal(err)
		}
		c.SetDeadline(time.Now().Add(10 * time.Second))
		io.WriteString(c, "GET / HTTP/1.1\r\nHost: "+host+"\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Protocol: binary\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n"+origin+"\r\n")
		r := bufio.NewReader(c)
		l, _ := r.ReadString('\n')
		for {
			h, err := r.ReadString('\n')
			if err != nil || h == "\r\n" {
				break
			}
			l += h
		}
		return c, r, l
	}
	for _, o := range []string{"", "Origin: https://elsewhere.example\r\n"} {
		c, _, l := open(o)
		if !strings.Contains(l, " 403 ") {
			t.Errorf("%q: %s", o, l)
		}
		c.Close()
	}
	c, r, l := open("Origin: http://" + host + "\r\n")
	defer c.Close()
	if !strings.Contains(l, " 101 ") || !strings.Contains(l, "Sec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=") || !strings.Contains(l, "Protocol: binary") {
		t.Fatal(l)
	}
	send := func(op byte, b []byte) {
		h := []byte{0x80 | op}
		switch {
		case len(b) < 126:
			h = append(h, 0x80|byte(len(b)))
		default:
			h = append(h, 0x80|126, byte(len(b)>>8), byte(len(b)))
		}
		k := []byte{1, 2, 3, 4}
		h = append(h, k...)
		for i, x := range b {
			h = append(h, x^k[i%4])
		}
		c.Write(h)
	}
	frame := func() (byte, []byte) {
		var h [2]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			t.Fatal(err)
		}
		n := int(h[1])
		if n == 126 {
			var l [2]byte
			io.ReadFull(r, l[:])
			n = int(l[0])<<8 | int(l[1])
		}
		b := make([]byte, n)
		io.ReadFull(r, b)
		return h[0] & 15, b
	}
	for _, want := range [][]byte{[]byte("hello"), bytes.Repeat([]byte("0123456789"), 1000)} {
		send(2, want)
		var got []byte
		for len(got) < len(want) {
			_, b := frame()
			got = append(got, b...)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%q", got)
		}
	}
	send(9, []byte("there?"))
	if op, b := frame(); op != 10 || string(b) != "there?" {
		t.Error(op, b)
	}
	send(8, nil)
	if op, _ := frame(); op != 8 {
		t.Error(op)
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("it doesn't end")
	}
}
