package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Console is a command line in a container.
type Console struct {
	io.ReadWriteCloser
	e     *Engine
	id    string
	shell bool // the description names it
	once  sync.Once
}

// without has a shell that is nearly always there, and prefers a more comfortable one.
var without = []string{"/bin/sh", "-c", "command -v bash >/dev/null 2>&1 && exec bash; exec sh"}

// Console opens one. shell is what the container's description names, or nothing.
func (e *Engine) Console(ctx context.Context, name, shell string, cols, rows int) (*Console, error) {
	run := without
	if f := strings.Fields(shell); len(f) > 0 {
		run = f
	}
	var x struct {
		ID string `json:"Id"`
	}
	err := e.do(ctx, "POST", "/containers/"+url.PathEscape(name)+"/exec", map[string]any{"AttachStdin": true, "AttachStdout": true, "AttachStderr": true, "Tty": true,
		"Env": []string{"TERM=xterm-256color", "COLORTERM=truecolor"}, "Cmd": run, "ConsoleSize": [2]int{rows, cols}}, &x)
	if err != nil {
		if strings.Contains(err.Error(), "is not running") { // Docker names it by its long number
			return nil, fmt.Errorf("the container %s is not running. Start it first", name)
		}
		return nil, err
	}
	// The connection goes on after this request, so it must not end with ctx.
	r, err := e.open(context.WithoutCancel(ctx), "POST", "/exec/"+x.ID+"/start", map[string]any{"Detach": false, "Tty": true, "ConsoleSize": [2]int{rows, cols}}, map[string]string{"Connection": "Upgrade", "Upgrade": "tcp"})
	if err != nil {
		return nil, err
	}
	b, ok := r.Body.(io.ReadWriteCloser)
	if r.StatusCode != http.StatusSwitchingProtocols || !ok {
		r.Body.Close()
		return nil, fmt.Errorf("Docker doesn't open a command line: %s", r.Status)
	}
	return &Console{ReadWriteCloser: b, e: e, id: x.ID, shell: len(strings.Fields(shell)) > 0}, nil
}

func (c *Console) Size(cols, rows int) error {
	ctx, end := context.WithTimeout(context.Background(), 10*time.Second)
	defer end()
	return c.e.do(ctx, "POST", fmt.Sprintf("/exec/%s/resize?h=%d&w=%d", c.id, rows, cols), nil, nil)
}

type running struct {
	Running  bool
	ExitCode *int
	Pid      int
}

func (c *Console) look() (x running, err error) {
	ctx, end := context.WithTimeout(context.Background(), 10*time.Second)
	defer end()
	r, err := c.e.open(ctx, "GET", "/exec/"+c.id+"/json", nil, nil)
	if err != nil {
		return x, err
	}
	defer r.Body.Close()
	return x, json.NewDecoder(r.Body).Decode(&x)
}

// Close ends it. Docker itself would let the shell run on for nobody, so it gets the same
// signal as when a window on a desktop is closed.
func (c *Console) Close() error {
	c.once.Do(func() {
		if x, err := c.look(); err == nil && x.Running && x.Pid > 1 {
			syscall.Kill(x.Pid, syscall.SIGHUP)
			go func() {
				time.Sleep(3 * time.Second)
				if y, err := c.look(); err == nil && y.Running && y.Pid == x.Pid {
					syscall.Kill(x.Pid, syscall.SIGKILL)
				}
			}()
		}
		c.ReadWriteCloser.Close()
	})
	return nil
}

// Why explains an end that came before the beginning.
func (c *Console) Why() string {
	x, err := c.look()
	if err != nil || x.ExitCode == nil || *x.ExitCode != 126 && *x.ExitCode != 127 {
		return ""
	}
	if c.shell {
		return "the shell that this container's settings name isn't in it"
	}
	return "this container has no shell, so it can't have a command line. That's usual for small ones"
}
