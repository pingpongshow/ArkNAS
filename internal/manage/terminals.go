package manage

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/sshd"
	"arrayinspect/internal/terminal"
)

// Terminal is what somebody wants who opens one.
type Terminal struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// TerminalSeen is one that is open.
type TerminalSeen struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// SSHChange changes the settings of SSH.
type SSHChange struct {
	sshd.Settings
	New string `json:"new_password,omitempty"` // for root, only over SSH and at the server's own screen
	Own string `json:"own_password,omitempty"`
}

// SSHKey adds a key.
type SSHKey struct {
	Key string `json:"key"`
	Own string `json:"own_password,omitempty"`
}

// SSHGone removes one.
type SSHGone struct {
	Print string `json:"print"`
}

// trust is how long one can change more about SSH after giving the password.
const trust = 10 * time.Minute

var commander = Right{Group: "system", Change: true, Person: true, Admin: true}

func accessRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	ssh := func(s *Server, q *http.Request, w access.Who, x any, own *string, do func() error) (any, error) {
		if x != nil {
			if err := rest.Read(q, x); err != nil {
				return nil, err
			}
		}
		if err := s.sudo(q, w, *own); err != nil {
			return nil, err
		}
		if err := do(); err != nil {
			return nil, refuse(err)
		}
		return s.SSH.View(), nil
	}
	return []Route{
		r("GET", "/ssh", "The command line for other computers (SSH), and the keys that open it.", Right{Group: "system"}, nil, sshd.View{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.SSH.View(), nil
		}),
		r("PUT", "/ssh", "Switches it on or off, and changes its port and whether a password is enough. What isn't given stays as it was.", commander, SSHChange{}, sshd.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, w access.Who) (any, error) {
			x := SSHChange{Settings: s.SSH.View().Settings}
			return ssh(s, q, w, &x, &x.Own, func() error { return s.SSH.Set(x.Settings, x.New) })
		}),
		r("POST", "/ssh/keys", "Lets somebody in with a key. Only its public half is sent.", commander, SSHKey{}, sshd.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, w access.Who) (any, error) {
			var x SSHKey
			return ssh(s, q, w, &x, &x.Own, func() error { return s.SSH.Add(x.Key) })
		}),
		r("POST", "/ssh/keys/remove", "Doesn't let somebody in any more. It needs the key's fingerprint.", commander, SSHGone{}, sshd.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x SSHGone
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.SSH.Remove(x.Print); err != nil {
				return nil, refuse(err)
			}
			return s.SSH.View(), nil
		}),
		r("POST", "/terminals", "Opens root's command line on the server, for administrators who are signed in with a browser.", commander, Terminal{}, TerminalSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, w access.Who) (any, error) {
			return s.terminal(q, w, s.Host.Name(), func(id string, x Terminal) (terminal.Line, error) { return s.Shell(id, x.Cols, x.Rows) })
		}),
		r("POST", "/docker/apps/{name}/terminal", "Opens a command line in a container.", commander, Terminal{}, TerminalSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, w access.Who) (any, error) {
			n := q.PathValue("name")
			return s.terminal(q, w, n, func(_ string, x Terminal) (terminal.Line, error) {
				if s.Docker.State() != "running" {
					return nil, rest.Fail(http.StatusConflict, "refused", "Docker isn't running")
				}
				a, _ := s.Docker.App(n)
				ctx, end := context.WithTimeout(q.Context(), 20*time.Second)
				defer end()
				c, err := s.Docker.Engine.Console(ctx, n, a.Shell, x.Cols, x.Rows)
				if err != nil {
					return nil, rest.Fail(http.StatusConflict, "refused", "%v", err)
				}
				return c, nil
			})
		}),
		r("POST", "/docker/apps/{name}/setup/{step}", "Opens a command line in which a setup step of a program from a list is done: in a container like its own, which is stopped meanwhile and started again afterwards. ?stack=1 is for a group. The step is counted from 0.", commander, Terminal{}, TerminalSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, w access.Who) (any, error) {
			n, stack := q.PathValue("name"), q.URL.Query().Get("stack") != ""
			step, err := strconv.Atoi(q.PathValue("step"))
			if err != nil {
				return nil, rest.Fail(http.StatusBadRequest, "step", "the step is a number")
			}
			return s.terminal(q, w, n+" setup", func(_ string, x Terminal) (terminal.Line, error) {
				return s.runOnce(q, n, stack, step, x.Cols, x.Rows)
			})
		}),
		r("GET", "/terminals/{id}", "An open one, over a WebSocket. The first byte of each message is its kind. To the server: 0 is what is typed, 1 is the size of the screen as {\"cols\", \"rows\"}, 2 is how many bytes were shown, and 3 ends it. From the server: 0 is something to show, 1 is what was shown before, 2 means that it has ended, with the reason, and 3 that another window shows it now.", commander, nil, nil, (*Server).line),
	}
}

// sudo asks for the password again, unless this browser gave it just now. Else somebody who
// finds a computer on which an administrator is signed in would have the whole server.
func (s *Server) sudo(q *http.Request, w access.Who, password string) error {
	s.setting.Lock()
	t, ok := s.proved[w.Session]
	s.setting.Unlock()
	if password == "" && !w.Local {
		if ok && time.Since(t) < trust {
			return nil
		}
		return rest.Fail(http.StatusForbidden, "password", "please give your own password again")
	}
	if err := s.Keeper.Again(w, password, client(q)); err != nil {
		return err
	}
	s.setting.Lock()
	defer s.setting.Unlock()
	for k, t := range s.proved {
		if time.Since(t) > trust {
			delete(s.proved, k)
		}
	}
	if s.proved == nil {
		s.proved = map[string]time.Time{}
	}
	s.proved[w.Session] = time.Now()
	return nil
}

func (s *Server) terminal(q *http.Request, w access.Who, title string, open func(string, Terminal) (terminal.Line, error)) (any, error) {
	var x Terminal
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	if m, _ := s.Book.Load(); !m.Terminal {
		return nil, rest.Fail(http.StatusConflict, "off", "terminals are switched off in the settings of the server")
	}
	if x.Cols < 2 || x.Rows < 1 || x.Cols > 1000 || x.Rows > 500 {
		x.Cols, x.Rows = 80, 24
	}
	asked := q.Clone(context.Background())
	t, err := s.Lines.Open(title, w.Name+"/"+w.Session, func(id string) (terminal.Line, error) { return open(id, x) }, func() bool {
		m, _ := s.Book.Load()
		_, err := s.allowed(asked, commander)
		return m.Terminal && err == nil
	})
	if err != nil {
		return nil, err
	}
	return TerminalSeen{t.ID, title}, nil
}

// glass shows a terminal in a browser.
type glass struct{ *socket }

func (g glass) Send(kind byte, b []byte) error { return g.frame(2, append([]byte{kind}, b...)) }
func (g glass) Close() error                   { g.frame(8, nil); return g.socket.Close() }

func (s *Server) line(w http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	t := s.Lines.Find(q.PathValue("id"), who.Name+"/"+who.Session)
	if t == nil || !t.Allowed() {
		return nil, rest.Fail(http.StatusNotFound, "unknown", "this terminal has ended")
	}
	b, err := upgrade(w, q)
	if err != nil {
		return nil, err
	}
	g := &glass{b}
	defer b.Close()
	if t.Show(g) != nil {
		return nil, nil
	}
	defer t.Leave(g)
	// A browser that is gone without a word is noticed because it doesn't answer.
	end := make(chan bool)
	defer close(end)
	go func() {
		for k := time.NewTicker(25 * time.Second); ; {
			select {
			case <-end:
				k.Stop()
				return
			case <-k.C:
				if b.frame(9, nil) != nil {
					return
				}
			}
		}
	}()
	b.wait = 80 * time.Second // the browser answers the pings even when nothing is typed
	b.SetReadDeadline(time.Now().Add(b.wait))
	for {
		m, err := b.message(1 << 20)
		if err != nil || len(m) == 0 {
			return nil, nil
		}
		switch m[0] {
		case 0:
			if t.Type(m[1:]) != nil {
				return nil, nil
			}
		case 1:
			var x Terminal
			if json.Unmarshal(m[1:], &x) == nil {
				t.Size(x.Cols, x.Rows)
			}
		case 2:
			if n, err := strconv.Atoi(string(m[1:])); err == nil {
				t.Seen(g, n)
			}
		case 3:
			t.End()
		}
	}
}
