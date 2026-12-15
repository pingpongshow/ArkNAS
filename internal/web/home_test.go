package web

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"arrayinspect/internal/home"
	"arrayinspect/internal/users"
)

// What passes at the home page's port, with and without encryption.
func TestHome(t *testing.T) {
	w := begin(t)
	must(t, w.people.Set("anna", users.Change{Role: "admin", Password: "password of anna"}))
	must(t, w.people.Set("vera", users.Change{Role: "viewer", Password: "password of vera"}))
	s := &Server{Manager: w.sock, Files: fstest.MapFS{"home.html": {Data: []byte("the home page")}, "index.html": {Data: []byte("the page")}, "lasting/a.js": {Data: []byte("x")}}}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	stop := s.ServeHome(l)
	at := l.Addr().String()
	client := func() *http.Client {
		jar, _ := cookiejar.New(nil)
		return &http.Client{Jar: jar, Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	ask := func(c *http.Client, method, url, body string) (int, string) {
		q, _ := http.NewRequest(method, url, strings.NewReader(body))
		q.Header.Set("Sec-Fetch-Site", "same-origin")
		r, err := c.Do(q)
		must(t, err)
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, r.Header.Get("Location") + string(b)
	}
	plain, safe, c := "http://"+at, "https://"+at, client()
	wants := func(c *http.Client, code int, method, url string) {
		t.Helper()
		if s, b := ask(c, method, url, ""); s != code {
			t.Errorf("%s %s: %d instead of %d: %s", method, url, s, code, b)
		}
	}
	for _, at := range []string{plain, safe} {
		if s, b := ask(c, "GET", at+"/", ""); s != 200 || b != "the home page" {
			t.Error(s, b)
		}
		wants(c, 200, "GET", at+"/lasting/a.js")
		wants(c, 200, "GET", at+"/api/v1/home")
		wants(c, 404, "GET", at+"/api/v1/home/icon/x")
		for _, p := range []string{"/array", "/docker", "/system", "/users", "/home/../docker", "/home/icon/"} { // nothing else passes
			wants(c, 404, "GET", at+"/api/v1"+p)
		}
		wants(c, 404, "POST", at+"/api/v1/system/restart")
	}
	if s, b := ask(c, "GET", plain+"/admin", ""); s != 307 || !strings.HasPrefix(b, safe+"/admin<") {
		t.Error("passwords only with encryption", s, b)
	}
	wants(c, 404, "GET", plain+"/api/v1/home/all")
	wants(c, 404, "POST", plain+"/api/v1/auth/login")
	wants(c, 404, "GET", safe+"/index.html")
	wants(c, 401, "GET", safe+"/api/v1/home/all")
	vera, anna := client(), client()
	for c, n := range map[*http.Client]string{vera: "vera", anna: "anna"} {
		if s, b := ask(c, "POST", safe+"/api/v1/auth/login", `{"name":"`+n+`","password":"password of `+n+`"}`); s != 200 {
			t.Fatal(s, b)
		}
	}
	wants(vera, 403, "GET", safe+"/api/v1/home/all")
	wants(vera, 403, "PUT", safe+"/api/v1/home/settings")
	wants(anna, 200, "GET", safe+"/api/v1/home/all")
	// The picture behind it is for whoever may see the page, and nobody else.
	wants(c, 404, "GET", plain+"/api/v1/home/background")
	must(t, os.WriteFile(filepath.Join(w.m.Config, "home-background.jpg"), []byte("\xff\xd8\xff\xe0 a picture"), 0o600))
	wants(c, 200, "GET", plain+"/api/v1/home/background")
	wants(c, 404, "PUT", safe+"/api/v1/home/background") // it's changed in the settings only
	must(t, w.m.Home.Set(home.Settings{On: true, Port: 8800, SignIn: true}))
	wants(c, 401, "GET", safe+"/api/v1/home/background")
	wants(vera, 200, "GET", safe+"/api/v1/home/background")
	wants(c, 401, "GET", plain+"/api/v1/home")
	wants(c, 401, "GET", safe+"/api/v1/home")
	wants(vera, 200, "GET", safe+"/api/v1/home")
	must(t, w.m.Home.Set(home.Settings{Port: 8800}))
	wants(vera, 404, "GET", safe+"/api/v1/home")
	stop()
	if c, err := net.DialTimeout("tcp", at, time.Second); err == nil {
		c.Close()
		t.Error("the port is still open")
	}
}

// It opens, moves and closes as the settings say.
func TestWatchHome(t *testing.T) {
	w := begin(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	must(t, w.m.Home.Set(home.Settings{On: true, Port: port}))
	s := &Server{Manager: w.sock, Files: fstest.MapFS{"home.html": {Data: []byte("x")}}}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go s.WatchHome(ctx)
	open := func(want bool) {
		t.Helper()
		for i := 0; i < 100; i++ {
			c, err := net.Dial("tcp", l.Addr().String())
			if err == nil {
				c.Close()
			}
			if (err == nil) == want {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Error("open isn't", want)
	}
	open(true)
	must(t, w.m.Home.Set(home.Settings{Port: port}))
	open(false)

}
