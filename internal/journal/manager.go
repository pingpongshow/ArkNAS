package journal

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
)

// Manager does the work.
type Manager struct {
	File string // the settings
	Mark string // remembers which line was kept last. It has to be gone after a restart, as the log is
	// Place is the system folder, or why it can't be used now. Logs are in its folder "logs".
	Place   func() (string, error)
	Server  func() string
	Persist func() error
	Log     func(string)
	Taken   func(port int) string // who uses a port already, or ""
	// Follow calls each with the server's own lines, from the one after a mark, until ctx ends.
	// It's replaced in tests.
	Follow func(ctx context.Context, after string, each func([]byte)) error
	Runs   *Runs // the logs of the last runs, on the boot stick

	mu    sync.Mutex
	s     Settings
	view  View
	stop  func() // ends what runs with the former settings
	ended chan struct{}
	ctx   context.Context

	poke  chan struct{}       // writes what waits now
	lines map[string][]string // to be written, by device
	sizes map[string]int64    // how much was written for a device today
	day   string
	last  string // the mark of the newest line that is in lines
	count int
}

const (
	waiting = 20000 // so many lines can wait for storage or for the other computer
	devices = 100   // more senders than this are a mistake, or somebody's joke
	// Lines are written to storage in batches, to spare its drives: every 15 minutes, when
	// half as many as can wait are there, and at the end.
	keepEvery = 15 * time.Minute
)

func (m *Manager) place() (string, error) {
	if m.Place == nil {
		return "", errors.New("there is no system folder")
	}
	return m.Place()
}

// Load reads the settings.
func (m *Manager) Load() error {
	s := Usual()
	if _, err := toml.DecodeFile(m.File, &s); err != nil && !os.IsNotExist(err) {
		m.s = Usual()
		return fmt.Errorf("the settings of the log can't be read: %w", err)
	}
	if err := s.Valid(); err != nil {
		m.s = Usual()
		return fmt.Errorf("the settings of the log: %w", err)
	}
	m.s = s
	return nil
}

// Port is where it listens for others, or 0. The firewall has to know.
func (m *Manager) Port() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.s.Receive {
		return m.s.Listen
	}
	return 0
}

// Set changes the settings.
func (m *Manager) Set(s Settings) error {
	if err := s.Valid(); err != nil {
		return err
	}
	m.mu.Lock()
	old := m.s
	m.mu.Unlock()
	if now := time.Now(); !s.OnStick {
		s.Until = time.Time{}
	} else if s.Until = old.Until; !old.writes(now) {
		if m.Runs == nil {
			return ErrNoRoom
		}
		r, done, err := m.Runs.Open(true) // in the system folder, it's made now
		if err != nil {
			return err
		}
		small := r.Size() < runs*part
		if done(); small {
			return ErrNoRoom
		}
		s.Until = now.Add(trying).UTC().Truncate(time.Second)
	}
	if s.Receive && (!old.Receive || old.Listen != s.Listen) && m.Taken != nil {
		if who := m.Taken(s.Listen); who != "" {
			return fmt.Errorf("the port %d is used by %s", s.Listen, who)
		}
	}
	f, err := os.CreateTemp(m.dir(), ".log-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := errors.Join(toml.NewEncoder(f).Encode(s), f.Sync(), f.Close(), os.Rename(f.Name(), m.File)); err != nil {
		return err
	}
	m.mu.Lock()
	m.s = s
	ctx := m.ctx
	m.mu.Unlock()
	if ctx != nil {
		m.begin(ctx)
	}
	if m.Persist != nil {
		return m.Persist()
	}
	return nil
}

func (m *Manager) dir() string {
	for i := len(m.File) - 1; i > 0; i-- {
		if m.File[i] == '/' {
			return m.File[:i]
		}
	}
	return "."
}

// View says what there is.
func (m *Manager) View() View {
	m.mu.Lock()
	v := m.view
	v.Settings = m.s
	m.mu.Unlock()
	if v.OnStick = v.writes(time.Now()); !v.OnStick {
		v.Until = time.Time{}
	}
	v.Devices = []Device{}
	top, err := m.place()
	if err != nil {
		return v
	}
	v.Folder = top + "/" + Folder
	r, err := os.OpenRoot(top)
	if err != nil {
		return v
	}
	defer r.Close()
	for n, all := range files(r) {
		d := Device{Name: n, Own: n == m.name(), Days: len(all), Last: all[len(all)-1].at}
		for _, f := range all {
			d.Bytes += f.size
		}
		v.Devices = append(v.Devices, d)
	}
	slices.SortFunc(v.Devices, func(a, b Device) int { return b.Last.Compare(a.Last) })
	return v
}

func (m *Manager) name() string { return word(m.Server(), 200) }

// Work runs until ctx ends.
func (m *Manager) Work(ctx context.Context) {
	m.mu.Lock()
	m.ctx = ctx
	m.mu.Unlock()
	m.begin(ctx)
	<-ctx.Done()
	m.mu.Lock()
	ended := m.ended
	m.mu.Unlock()
	if ended != nil {
		<-ended
	}
}

// begin starts everything with the present settings, after the former has ended.
func (m *Manager) begin(all context.Context) {
	m.mu.Lock()
	stop, ended := m.stop, m.ended
	m.mu.Unlock()
	if stop != nil {
		stop()
		<-ended
	}
	ctx, cancel := context.WithCancel(all)
	done := make(chan struct{})
	m.mu.Lock()
	s := m.s
	m.stop, m.ended = cancel, done
	m.view.SendWhy, m.view.TakeWhy, m.view.KeepWhy, m.view.StickWhy = "", "", "", ""
	m.lines, m.sizes, m.count = map[string][]string{}, map[string]int64{}, 0
	m.mu.Unlock()

	var work sync.WaitGroup
	run := func(f func()) { work.Add(1); go func() { defer work.Done(); f() }() }
	var out chan string
	if s.Send != "" {
		out = make(chan string, waiting)
		run(func() { m.send(ctx, s, out) })
	}
	if s.Send != "" || s.Keep {
		run(func() { m.own(ctx, s, out) })
	}
	if s.Receive {
		run(func() { m.take(ctx, s) })
	}
	if s.Keep || s.Receive {
		poke := make(chan struct{}, 1)
		m.mu.Lock()
		m.poke = poke
		m.mu.Unlock()
		run(func() { m.keep(ctx, s, poke) })
	}
	if s.writes(time.Now()) && m.Runs != nil {
		run(func() { m.live(ctx, s.Until) })
	}
	go func() { work.Wait(); close(done) }()
}

func pause(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// own reads this server's lines, for both ways.
func (m *Manager) own(ctx context.Context, s Settings, out chan string) {
	mark := ""
	if s.Keep {
		b, _ := os.ReadFile(m.Mark)
		mark = string(b)
	}
	for ctx.Err() == nil {
		err := m.Follow(ctx, mark, func(b []byte) {
			e, ok := parse(b)
			if !ok {
				return
			}
			mark = e.cursor
			if s.Keep && !e.Chatter() {
				m.add(m.name(), e, e.cursor)
			}
			if out != nil && e.Level <= s.Worst {
				select {
				case out <- e.Wire(m.Server()):
				default:
					m.lost()
				}
			}
		})
		if err != nil && ctx.Err() == nil {
			m.Log("the log can't be read: " + err.Error())
		}
		pause(ctx, 5*time.Second)
	}
}

func (m *Manager) lost() { m.mu.Lock(); m.view.Lost++; m.mu.Unlock() }

func (m *Manager) add(device string, e Entry, mark string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, known := m.lines[device]; m.count >= waiting || !known && len(m.lines) >= devices {
		m.view.Lost++
		return
	}
	m.lines[device] = append(m.lines[device], e.File())
	m.count++
	if mark != "" {
		m.last = mark
	}
}

func dial(ctx context.Context, s Settings) (net.Conn, error) {
	d := net.Dialer{Timeout: 10 * time.Second}
	return d.DialContext(ctx, s.Send, net.JoinHostPort(s.To, strconv.Itoa(s.Port)))
}

// send passes lines on. What can't be sent now waits.
func (m *Manager) send(ctx context.Context, s Settings, out chan string) {
	why := func(err error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if err == nil {
			m.view.SendWhy = ""
		} else {
			m.view.SendWhy = err.Error()
		}
	}
	var c net.Conn
	defer func() {
		if c != nil {
			c.Close()
		}
	}()
	for {
		var l string
		select {
		case <-ctx.Done():
			return
		case l = <-out:
		}
		for {
			var err error
			if c == nil {
				if c, err = dial(ctx, s); err != nil {
					c = nil
				} else if s.Send == "tcp" {
					// Nothing comes back. But reading notices at once when the other side ends it.
					go func(c net.Conn) { io.Copy(io.Discard, c); c.Close() }(c)
				}
			}
			if err == nil {
				b := l
				if s.Send == "tcp" {
					b += "\n"
				}
				c.SetWriteDeadline(time.Now().Add(20 * time.Second))
				if _, err = c.Write([]byte(b)); err != nil {
					c.Close()
					c = nil
				}
			}
			if why(err); err == nil {
				m.mu.Lock()
				m.view.Sent++
				m.mu.Unlock()
				break
			}
			if !pause(ctx, 5*time.Second) {
				return
			}
		}
	}
}

// take listens for other devices.
func (m *Manager) take(ctx context.Context, s Settings) {
	for ctx.Err() == nil {
		err := m.listen(ctx, s)
		if ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		m.view.TakeWhy = err.Error()
		m.mu.Unlock()
		pause(ctx, 10*time.Second)
	}
}

func (m *Manager) listen(ctx context.Context, s Settings) error {
	at := ":" + strconv.Itoa(s.Listen)
	u, err := net.ListenPacket("udp", at)
	if err != nil {
		return err
	}
	defer u.Close()
	t, err := net.Listen("tcp", at)
	if err != nil {
		return err
	}
	defer t.Close()
	m.mu.Lock()
	m.view.TakeWhy = ""
	m.mu.Unlock()
	got := func(from net.Addr, b []byte) {
		if e, ok := Took(b, time.Now()); ok {
			if d := device(from); d != "" {
				m.add(d, e, "")
				m.mu.Lock()
				m.view.Got++
				m.mu.Unlock()
			}
		}
	}
	bad := make(chan error, 2)
	go func() {
		b := make([]byte, 64<<10)
		for {
			n, from, err := u.ReadFrom(b)
			if err != nil {
				bad <- err
				return
			}
			got(from, b[:n])
		}
	}()
	inner, end := context.WithCancel(ctx)
	defer end()
	go func() {
		room := make(chan struct{}, devices)
		for {
			c, err := t.Accept()
			if err != nil {
				bad <- err
				return
			}
			select {
			case room <- struct{}{}:
			default:
				c.Close()
				continue
			}
			go func() {
				defer func() { c.Close(); <-room }()
				defer context.AfterFunc(inner, func() { c.Close() })()
				r := bufio.NewReaderSize(c, 64<<10)
				for {
					c.SetReadDeadline(time.Now().Add(time.Hour))
					b, err := frame(r)
					if len(b) > 0 {
						got(c.RemoteAddr(), b)
					}
					if err != nil {
						return
					}
				}
			}()
		}
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-bad:
		return err
	}
}

// frame reads one line of a connection. Some devices write its length before it, others end it
// with a new line.
func frame(r *bufio.Reader) ([]byte, error) {
	if b, err := r.Peek(1); err == nil && b[0] >= '1' && b[0] <= '9' {
		head, _ := r.Peek(min(7, max(r.Buffered(), 1)))
		for i, c := range head {
			if c == ' ' && i > 0 && i+1 < len(head) && head[i+1] == '<' {
				n, _ := strconv.Atoi(string(head[:i]))
				if n > 60<<10 {
					return nil, errors.New("a line is too long")
				}
				r.Discard(i + 1)
				b := make([]byte, n)
				for at := 0; at < n; {
					k, err := r.Read(b[at:])
					if at += k; err != nil {
						return b[:at], err
					}
				}
				return b, nil
			}
			if c < '0' || c > '9' {
				break
			}
		}
	}
	b, err := r.ReadSlice('\n')
	b = slices.Clone(b)
	if err == bufio.ErrBufferFull { // the rest of it is left out
		for err == bufio.ErrBufferFull {
			_, err = r.ReadSlice('\n')
		}
	}
	return b, err
}

// keep writes what came in every few seconds.
// Write writes what waits now, without waiting for the next time.
func (m *Manager) Write() {
	m.mu.Lock()
	p := m.poke
	m.mu.Unlock()
	if p != nil {
		select {
		case p <- struct{}{}:
		default:
		}
	}
}

func (m *Manager) keep(ctx context.Context, s Settings, poke chan struct{}) {
	var tidied, next time.Time // the first lines are written soon after the start
	for on := true; on; {
		poked := false
		t := time.NewTimer(3 * time.Second)
		select {
		case <-ctx.Done():
			on = false
		case <-poke:
			poked = true
		case <-t.C:
		}
		t.Stop()
		now := time.Now()
		m.mu.Lock()
		many := m.count >= waiting/2
		m.mu.Unlock()
		if on && !poked && !many && now.Before(next) {
			continue
		}
		next = now.Add(keepEvery)
		top, err := m.place()
		if err == nil {
			if err = m.flush(top, s, now); err == nil && now.Sub(tidied) > time.Hour {
				err, tidied = tidy(top, s, now), now
			}
		}
		if err != nil {
			next = now.Add(time.Minute)
		}
		m.mu.Lock()
		if m.view.KeepWhy = ""; err != nil {
			m.view.KeepWhy = err.Error()
		}
		m.mu.Unlock()
	}
}

func (m *Manager) flush(top string, s Settings, now time.Time) error {
	m.mu.Lock()
	lines, mark, day := m.lines, m.last, now.Format("2006-01-02")
	m.lines, m.count = map[string][]string{}, 0
	if m.day != day {
		m.day, m.sizes = day, map[string]int64{}
	}
	m.mu.Unlock()
	var bad error
	for name, l := range lines {
		if bad == nil {
			var n int64
			for _, x := range l {
				n += int64(len(x))
			}
			m.mu.Lock()
			if _, known := m.sizes[name]; !known { // it may have been written before a restart
				if i, err := os.Lstat(top + "/" + Folder + "/" + name + "/" + day + ".log"); err == nil {
					m.sizes[name] = i.Size()
				}
			}
			full := m.sizes[name]+n > int64(s.MB)<<20
			if full {
				m.view.Lost += int64(len(l))
			} else {
				m.sizes[name] += n
			}
			m.mu.Unlock()
			if full { // one that never stops shouldn't fill the storage
				continue
			}
			if bad = write(top, name, now, l); bad == nil {
				continue
			}
		}
		// They wait for the next time, before those that came since.
		m.mu.Lock()
		m.lines[name] = append(l, m.lines[name]...)
		m.count += len(l)
		m.mu.Unlock()
	}
	if bad == nil && mark != "" && len(lines) > 0 {
		os.WriteFile(m.Mark, []byte(mark), 0o600)
	}
	return bad
}

// Journal reads the lines with systemd's own program.
func Journal(ctx context.Context, after string, each func([]byte)) error {
	args := []string{"-f", "-q", "--no-pager", "-o", "json", "--output-fields=MESSAGE,PRIORITY,SYSLOG_FACILITY,SYSLOG_IDENTIFIER,_COMM,_PID"}
	if after != "" {
		args = append(args, "--after-cursor="+after)
	} else {
		args = append(args, "-b", "-n", "all")
	}
	c := exec.CommandContext(ctx, "journalctl", args...)
	p, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return err
	}
	r := bufio.NewReaderSize(p, 64<<10)
	for {
		b, err := r.ReadBytes('\n')
		if len(b) > 1 {
			each(b)
		}
		if err != nil {
			break
		}
	}
	return c.Wait()
}
