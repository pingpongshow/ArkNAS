package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"arrayinspect/internal/manage"
	"arrayinspect/internal/names"
)

func TestHomeAddr(t *testing.T) {
	nets := []netip.Prefix{netip.MustParsePrefix("2001:db8:1:2::/64")}
	for a, want := range map[string]bool{
		"192.168.1.20": true, "10.0.0.5": true, "127.0.0.1": true, "100.101.102.103": true, "fd00::5": true,
		"2001:db8:1:2::99": true, "::ffff:192.168.1.3": true,
		"203.0.113.7": false, "2001:db8:9::1": false, "8.8.8.8": false,
	} {
		if got := homeAddr(netip.MustParseAddr(a), nets); got != want {
			t.Errorf("%s: %v", a, got)
		}
	}
}

func TestAway(t *testing.T) {
	prog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { io.WriteString(w, "program") }))
	defer prog.Close()
	s := &Server{Port: "443"}
	h := s.Named(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { io.WriteString(w, "own pages") }))
	s.SetNames([]names.Way{{Host: "nas.home.arpa", To: prog.URL}})
	ask := func(host, from string) int {
		q := httptest.NewRequest("GET", "https://"+host+"/", nil)
		q.RemoteAddr = from + ":5000"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, q)
		return w.Code
	}
	outside, inside := "203.0.113.7", "192.168.1.20"
	for _, shut := range []bool{false, true} {
		s.guard.Store(&manage.Guard{Shut: shut})
		want := map[bool]int{false: 200, true: 403}[shut]
		for _, host := range []string{"server", "nas.home.arpa"} {
			if a, b := ask(host, outside), ask(host, inside); a != want || b != 200 {
				t.Errorf("%s, shut %v: %d from outside, %d at home", host, shut, a, b)
			}
		}
	}
}
