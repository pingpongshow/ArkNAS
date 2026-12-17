package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// SetupOf marks a container that runs a program's setup once, by hand. It is removed when it
// ends.
const SetupOf = "org.arknas.setup-of"

// Once is a container that runs once with a command line, made like another one: with its
// folders, values and network, but another command. That one is stopped first, and started
// again afterwards, for a program that doesn't run before it has been set up by somebody.
type Once struct {
	io.ReadWriteCloser
	e     *Engine
	id    string
	once  sync.Once
	ended chan struct{}
	code  int
	err   error
}

// RunOnce makes it. like is the container whose settings it takes. entry replaces the image's
// entry point if it isn't empty; argv is the command after it. after is called once in any case:
// when it has ended, or when it couldn't be made.
func (e *Engine) RunOnce(ctx context.Context, like string, entry, argv []string, user string, cols, rows int, after func(code int, err error)) (*Once, error) {
	var one sync.Once
	again := func(code int, err error) {
		one.Do(func() {
			if after != nil {
				after(code, err)
			}
		})
	}
	o, err := e.runOnce(ctx, like, entry, argv, user, cols, rows, again)
	if err != nil {
		again(-1, err)
	}
	return o, err
}

// runOnce calls again itself once the container has been waited for.
func (e *Engine) runOnce(ctx context.Context, like string, entry, argv []string, user string, cols, rows int, again func(int, error)) (*Once, error) {
	var x struct {
		Config     map[string]any
		HostConfig map[string]any
		State      struct{ Running, Restarting bool }
		Mounts     []struct{ Type, Name, Destination string }
		Network    struct {
			Networks map[string]map[string]any
		} `json:"NetworkSettings"`
	}
	if err := e.do(ctx, "GET", "/containers/"+url.PathEscape(like)+"/json", nil, &x); err != nil {
		return nil, err
	}
	if x.Config == nil || x.HostConfig == nil {
		return nil, fmt.Errorf("the container %s can't be read", like)
	}
	c := maps.Clone(x.Config)
	labels := map[string]any{SetupOf: like}
	c["Labels"] = labels // neither ours nor of a group, so nothing counts it as one of them
	c["Cmd"] = argv
	if len(entry) > 0 {
		c["Entrypoint"] = entry
	}
	if user != "" {
		c["User"] = user
	}
	c["Tty"], c["OpenStdin"], c["StdinOnce"], c["AttachStdin"], c["AttachStdout"], c["AttachStderr"] = true, true, true, true, true, true
	c["Env"] = append(anyStrings(c["Env"]), "TERM=xterm-256color")
	delete(c, "Hostname") // Docker's own for this one
	delete(c, "Healthcheck")
	h := maps.Clone(x.HostConfig)
	h["AutoRemove"] = true
	h["RestartPolicy"] = map[string]any{"Name": "no"}
	h["Privileged"] = false
	// Volumes without a name in its settings are its own, so they are named here; else this one
	// would get new ones.
	binds := anyStrings(h["Binds"])
	there := map[string]bool{}
	for _, b := range binds {
		if f := strings.Split(b, ":"); len(f) > 1 {
			there[f[1]] = true
		}
	}
	for _, m := range anyMaps(h["Mounts"]) {
		if t, ok := m["Target"].(string); ok {
			there[t] = true
		}
	}
	for _, m := range x.Mounts {
		if m.Type == "volume" && m.Name != "" && !there[m.Destination] {
			binds = append(binds, m.Name+":"+m.Destination)
		}
	}
	h["Binds"] = binds
	h["ConsoleSize"] = []int{rows, cols}
	body := map[string]any{}
	maps.Copy(body, c)
	body["HostConfig"] = h
	mode, _ := h["NetworkMode"].(string)
	if n, ok := x.Network.Networks[mode]; ok && !strings.HasPrefix(mode, "container:") && mode != "host" {
		ep := map[string]any{}
		for _, k := range []string{"IPAMConfig", "MacAddress", "Aliases"} {
			if v, ok := n[k]; ok && v != nil {
				ep[k] = v
			}
		}
		body["NetworkingConfig"] = map[string]any{"EndpointsConfig": map[string]any{mode: ep}}
	}
	name := like + "-setup"
	e.Remove(ctx, name, true)                  // of a time before, if the server stopped meanwhile
	if x.State.Running || x.State.Restarting { // one that waits to start again is stopped too
		if err := e.Stop(ctx, like, 10); err != nil {
			return nil, err
		}
	}
	id, err := e.Create(ctx, name, body)
	if err != nil {
		return nil, err
	}
	r, err := e.open(context.WithoutCancel(ctx), "POST", "/containers/"+id+"/attach?stream=1&stdin=1&stdout=1&stderr=1", nil, map[string]string{"Connection": "Upgrade", "Upgrade": "tcp"})
	if err == nil && r.StatusCode != http.StatusSwitchingProtocols {
		r.Body.Close()
		err = fmt.Errorf("Docker doesn't open a command line: %s", r.Status)
	}
	b, ok := io.ReadWriteCloser(nil), false
	if err == nil {
		if b, ok = r.Body.(io.ReadWriteCloser); !ok {
			r.Body.Close()
			err = fmt.Errorf("Docker doesn't open a command line")
		}
	}
	if err != nil {
		e.Remove(context.WithoutCancel(ctx), id, true)
		return nil, err
	}
	o := &Once{ReadWriteCloser: b, e: e, id: id, ended: make(chan struct{})}
	// It is waited for before it starts, so that its end isn't missed.
	w, err := e.open(context.WithoutCancel(ctx), "POST", "/containers/"+id+"/wait?condition=removed", nil, nil)
	if err != nil {
		b.Close()
		e.Remove(context.WithoutCancel(ctx), id, true)
		return nil, err
	}
	go func() {
		defer w.Body.Close()
		var s struct {
			StatusCode int
			Error      *struct{ Message string }
		}
		o.err = json.NewDecoder(w.Body).Decode(&s)
		o.code = s.StatusCode
		if o.err == nil && s.Error != nil && s.Error.Message != "" {
			o.err = fmt.Errorf("%s", s.Error.Message)
		}
		close(o.ended)
		again(o.code, o.err)
	}()
	if err := e.Start(ctx, id); err != nil {
		o.Close()
		return nil, err
	}
	return o, nil
}

func anyMaps(v any) []map[string]any {
	var out []map[string]any
	if l, ok := v.([]any); ok {
		for _, x := range l {
			if m, ok := x.(map[string]any); ok {
				out = append(out, m)
			}
		}
	}
	return out
}

func anyStrings(v any) []string {
	var out []string
	if l, ok := v.([]any); ok {
		for _, x := range l {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func (o *Once) Size(cols, rows int) error {
	ctx, end := context.WithTimeout(context.Background(), 10*time.Second)
	defer end()
	return o.e.do(ctx, "POST", fmt.Sprintf("/containers/%s/resize?h=%d&w=%d", o.id, rows, cols), nil, nil)
}

// Close ends it, if it still runs.
func (o *Once) Close() error {
	o.once.Do(func() {
		select {
		case <-o.ended:
		default:
			ctx, end := context.WithTimeout(context.Background(), 20*time.Second)
			o.e.Stop(ctx, o.id, 5)
			o.e.Remove(ctx, o.id, true)
			end()
		}
		o.ReadWriteCloser.Close()
	})
	return nil
}

// Why explains an end that came before the beginning.
func (o *Once) Why() string {
	select {
	case <-o.ended:
	case <-time.After(5 * time.Second):
		return ""
	}
	switch {
	case o.err != nil:
		return o.err.Error()
	case o.code == 126 || o.code == 127:
		return "its command isn't in the container"
	}
	return ""
}

// Code is how it ended, once it has.
func (o *Once) Code() (int, bool) {
	select {
	case <-o.ended:
		return o.code, o.err == nil
	default:
		return 0, false
	}
}
