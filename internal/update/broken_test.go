package update

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/bundle"
)

// A slow stick keeps the connection waiting, and GitHub closes it then.
func TestBrokenConnection(t *testing.T) {
	file := bytes.Repeat([]byte("0123456789abcdef"), 40000)
	for name, x := range map[string]struct {
		serves int  // so many answers bring something
		ranges bool // the server can send the rest
		ok     bool
	}{"goes on": {99, true, true}, "stays away": {2, true, false}, "sends it all again": {99, false, false}} {
		var asked []string
		var web *httptest.Server
		web = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
			if q.URL.Path == "/r/u" { // as GitHub does
				http.Redirect(w, q, "/blob", http.StatusFound)
				return
			}
			asked = append(asked, q.Header.Get("Range"))
			at := 0
			if len(asked) > x.serves {
				http.Error(w, "not now", http.StatusServiceUnavailable)
				return
			}
			if x.ranges && q.Header.Get("Range") != "" {
				fmt.Sscanf(q.Header.Get("Range"), "bytes=%d-", &at)
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", at, len(file)-1, len(file)))
			}
			w.Header().Set("Content-Length", fmt.Sprint(len(file)-at))
			if at > 0 {
				w.WriteHeader(http.StatusPartialContent)
			}
			w.Write(file[at:min(at+250000, len(file))]) // less than it said
		}))
		var got []byte
		var seen []string
		m := &Manager{Client: web.Client(), From: func() string { return web.URL + "/r" }, Trust: func() (bundle.Trust, error) { return bundle.Trust{}, nil }}
		m.Run = func(_ context.Context, in io.Reader, a ...string) ([]byte, error) {
			if in == nil {
				return json.Marshal(Copies{})
			}
			var err error
			for b := make([]byte, 100000); err == nil; {
				var n int
				n, err = in.Read(b)
				got = append(got, b[:n]...)
				v, _ := m.View(context.Background())
				seen = append(seen, fmt.Sprint(v.Busy, " ", v.Percent))
			}
			if err != io.EOF {
				return nil, fmt.Errorf("unexpected EOF")
			}
			return nil, nil
		}
		m.begin(writing)
		r, err := m.get(context.Background(), web.URL+"/r", "u")
		if err != nil {
			t.Fatal(err)
		}
		l := &lasting{ctx: context.Background(), m: m, r: r, wait: time.Millisecond}
		err = m.install(context.Background(), l, int64(len(file)))
		l.Close()
		web.Close()
		if x.ok != (err == nil) || x.ok && !bytes.Equal(got, file) || !x.ok && !strings.Contains(err.Error(), "didn't arrive completely") {
			t.Errorf("%s: %v, %d of %d bytes, asked %q", name, err, len(got), len(file), asked)
		}
		if x.ok && (fmt.Sprint(asked) != "[ bytes=250000- bytes=500000-]" || !strings.HasPrefix(seen[0], writing) || seen[len(seen)-1] != checking+" 0") {
			t.Errorf("%s: asked %q, showed %q", name, asked, seen)
		}
	}
}
