package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"sync"
	"time"
)

// Socket is where the daemon listens.
const Socket = "/run/arknas/storage.sock"

// Client talks to the daemon.
type Client struct {
	HTTP *http.Client
	// Patience is for how long a question is asked again if nobody is there to answer it. The
	// daemon is away for a second when it's restarted, and that's no reason to end anything.
	Patience time.Duration
}

// lines are the ways to each socket. They are shared, because each keeps its connections for
// the next question: one that is only used once would leave them open for ever.
var lines sync.Map

// Dial doesn't connect yet.
func Dial(socket string) *Client {
	t, ok := lines.Load(socket)
	if !ok {
		t, _ = lines.LoadOrStore(socket, &http.Transport{MaxIdleConnsPerHost: 8, IdleConnTimeout: time.Minute, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		}})
	}
	return &Client{HTTP: &http.Client{Transport: t.(*http.Transport)}}
}

// Failed is the daemon's refusal.
type Failed struct{ Problem }

func (f Failed) Error() string { return f.Problem.Error }

// Do sends a request. The answer goes to out: a pointer for JSON, a *[]byte, or nil.
func (c *Client) Do(method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	q, err := http.NewRequest(method, "http://arknas"+Base+path, body)
	if err != nil {
		return err
	}
	r, err := c.HTTP.Do(q)
	for end := time.Now().Add(c.Patience); err != nil && method == "GET" && time.Now().Before(end) && !os.IsTimeout(err); {
		time.Sleep(200 * time.Millisecond)
		r, err = c.HTTP.Do(q)
	}
	if err != nil {
		return fmt.Errorf("the service doesn't answer: %w", err)
	}
	defer r.Body.Close()
	if r.StatusCode >= 300 {
		var p Problem
		if json.NewDecoder(r.Body).Decode(&p) != nil || p.Error == "" {
			p.Error = r.Status
		}
		return Failed{p}
	}
	if b, ok := out.(*[]byte); ok {
		*b, err = io.ReadAll(r.Body)
		return err
	}
	if out == nil {
		return nil
	}
	reflect.ValueOf(out).Elem().SetZero() // or what the answer leaves out would stay from before
	return json.NewDecoder(r.Body).Decode(out)
}

// Run confirms a plan and waits until it's done.
func (c *Client) Run(token string) (Operation, error) {
	var o Operation
	err := c.Do("POST", "/array/plans/"+url.PathEscape(token), nil, &o)
	for err == nil && o.State == "running" {
		if err = c.Do("GET", "/array/operations/"+o.ID+"?wait=30", nil, &o); err != nil {
			return o, fmt.Errorf("%w. The change goes on without this program. \"array status\" shows how it ends", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return o, err
}
