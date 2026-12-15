package vm

import (
	"context"
	"crypto/des"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
)

// Outside lets programs on other computers, such as a VNC viewer, use a machine's screen.
// They don't reach the machine's own connection: this service asks for the password and
// passes everything on. So it can be switched on and off while the machine runs, and the
// window in the browser needs no password.
type Outside struct {
	On       bool   `toml:"on" json:"on"`
	Port     int    `toml:"port" json:"port"`
	Password string `toml:"password" json:"password"` // the protocol only uses eight letters
}

// First and last port for screens. Viewers count from the first.
const firstPort, lastPort = 5900, 5999

func (o Outside) valid() error {
	if o.Port < firstPort || o.Port > lastPort {
		return fmt.Errorf("the port is a number from %d to %d", firstPort, lastPort)
	}
	if n := len(o.Password); n < 6 || n > 8 || slices.ContainsFunc([]byte(o.Password), func(c byte) bool { return c <= ' ' || c > '~' }) {
		return errors.New("the password has 6 to 8 plain letters, digits or signs, because VNC can't use more")
	}
	return nil
}

func (m *Manager) outsideFile() string { return filepath.Join(m.Dir, "screens.toml") }

// readOutside is part of Load.
func (m *Manager) readOutside() error {
	m.out = map[string]Outside{}
	var x struct{ Screen map[string]Outside }
	if _, err := toml.DecodeFile(m.outsideFile(), &x); err != nil && !os.IsNotExist(err) {
		return err
	}
	for id, o := range x.Screen {
		if err := o.valid(); err != nil {
			return err
		}
		m.out[id] = o
	}
	return nil
}

func (m *Manager) saveOutside(all map[string]Outside) error {
	b, err := toml.Marshal(struct{ Screen map[string]Outside }{all})
	if err != nil {
		return err
	}
	return m.store(m.outsideFile(), b)
}

// Outside says how a machine's screen can be reached by other programs. If that was never
// chosen, it suggests a free port.
func (m *Manager) Outside(id string) (Outside, error) {
	if _, ok := m.Text(id); !ok {
		return Outside{}, errors.New("there is no such machine")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if o, ok := m.out[id]; ok {
		return o, nil
	}
	used := map[int]bool{}
	for _, o := range m.out {
		used[o.Port] = true
	}
	for p := firstPort + 1; p <= lastPort; p++ {
		if !used[p] {
			return Outside{Port: p}, nil
		}
	}
	return Outside{Port: firstPort}, nil
}

// SetOutside changes that at once.
func (m *Manager) SetOutside(id string, o Outside) error {
	if _, ok := m.Text(id); !ok {
		return errors.New("there is no such machine")
	}
	if err := o.valid(); err != nil && (o.On || o.Password != "") {
		return err
	}
	m.act.Lock()
	defer m.act.Unlock()
	m.mu.Lock()
	all := map[string]Outside{}
	for k, v := range m.out {
		if all[k] = v; k != id && o.On && v.On && v.Port == o.Port {
			m.mu.Unlock()
			return fmt.Errorf("another machine uses the port %d already", o.Port)
		}
	}
	m.mu.Unlock()
	if all[id] = o; !o.On && o.Password == "" {
		delete(all, id)
	}
	if err := m.saveOutside(all); err != nil {
		return err
	}
	m.mu.Lock()
	m.out = all
	m.mu.Unlock()
	m.Doors()
	m.mu.Lock()
	defer m.mu.Unlock()
	if d := m.doors[id]; o.On && d != nil && d.why != "" {
		return fmt.Errorf("it's kept, but doesn't work yet: %s", d.why)
	}
	return nil
}

// Screens are the ports that are in use for this, for the firewall.
func (m *Manager) Screens() (out []int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, o := range m.out {
		if _, ok := m.all[id]; ok && o.On {
			out = append(out, o.Port)
		}
	}
	slices.Sort(out)
	return out
}

// door is an open port.
type door struct {
	o    Outside
	l    net.Listener
	why  string // it can't be opened
	end  context.CancelFunc
	mu   sync.Mutex
	bad  map[string]miss // wrong passwords, by address
	many chan bool       // keeps the number of connections small
}

type miss struct {
	n    int
	last time.Time
}

const tries, rest = 5, time.Minute // wrong passwords from one address, and how long it waits then

// Doors opens and closes ports as they were chosen. It's called often.
func (m *Manager) Doors() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.doors == nil {
		m.doors = map[string]*door{}
	}
	for id, d := range m.doors {
		if _, ok := m.all[id]; !ok || m.out[id] != d.o || d.why != "" {
			d.end()
			delete(m.doors, id)
		}
	}
	for id, o := range m.out {
		if _, ok := m.all[id]; !ok || !o.On || m.doors[id] != nil {
			continue
		}
		ctx, end := context.WithCancel(context.Background())
		d := &door{o: o, end: end, bad: map[string]miss{}, many: make(chan bool, 10)}
		m.doors[id] = d
		l, err := net.Listen("tcp", net.JoinHostPort(m.Listen, strconv.Itoa(o.Port)))
		if err != nil {
			d.why = fmt.Sprintf("the port %d is used by another program", o.Port)
			continue
		}
		d.l = l
		context.AfterFunc(ctx, func() { l.Close() })
		go d.serve(ctx, func() (net.Conn, error) { return m.Screen(id) }, func(s string) { m.Log(fmt.Sprintf("screen of machine %s: %s", id, s)) })
	}
}

func (d *door) serve(ctx context.Context, machine func() (net.Conn, error), say func(string)) {
	for {
		c, err := d.l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			time.Sleep(time.Second)
			continue
		}
		select {
		case d.many <- true:
		default:
			c.Close()
			continue
		}
		go func() {
			defer func() { <-d.many }()
			defer c.Close()
			stop := context.AfterFunc(ctx, func() { c.Close() }) // also ends those who are in when it's switched off
			defer stop()
			from, _, _ := net.SplitHostPort(c.RemoteAddr().String())
			c.SetDeadline(time.Now().Add(30 * time.Second))
			s, err := d.welcome(c, from, machine)
			if err != nil {
				if errors.Is(err, errPassword) {
					say("a wrong password from " + from)
				}
				return
			}
			defer s.Close()
			c.SetDeadline(time.Time{})
			say("used from " + from)
			done := make(chan bool, 2)
			go func() { io.Copy(s, c); done <- true }()
			go func() { io.Copy(c, s); done <- true }()
			<-done
		}()
	}
}

var errPassword = errors.New("the password is wrong")

// blocked reports whether an address has to wait, and counts a wrong password.
func (d *door) blocked(from string, wrong bool) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for k, x := range d.bad {
		if time.Since(x.last) > rest {
			delete(d.bad, k)
		}
	}
	x := d.bad[from]
	if wrong {
		d.bad[from] = miss{x.n + 1, time.Now()}
	}
	return x.n >= tries || len(d.bad) > 100
}

// welcome speaks the beginning of VNC's protocol (RFC 6143) with the viewer, and then with
// the machine, so that both sides are at the same point afterwards.
func (d *door) welcome(c net.Conn, from string, machine func() (net.Conn, error)) (net.Conn, error) {
	if _, err := io.WriteString(c, "RFB 003.008\n"); err != nil {
		return nil, err
	}
	v := make([]byte, 12)
	if _, err := io.ReadFull(c, v); err != nil {
		return nil, err
	}
	minor, err := strconv.Atoi(string(v[8:11]))
	if err != nil || string(v[:8]) != "RFB 003." {
		return nil, errors.New("this isn't a VNC viewer")
	}
	if minor >= 7 {
		c.Write([]byte{1, 2}) // one way to sign in: with a password
		if _, err := io.ReadFull(c, v[:1]); err != nil || v[0] != 2 {
			return nil, errors.Join(errors.New("it wants another way to sign in"), err)
		}
	} else {
		c.Write([]byte{0, 0, 0, 2})
	}
	ask, got := make([]byte, 16), make([]byte, 16)
	rand.Read(ask)
	c.Write(ask)
	if _, err := io.ReadFull(c, got); err != nil {
		return nil, err
	}
	no := func(why string) {
		c.Write([]byte{0, 0, 0, 1})
		if minor >= 8 {
			c.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(why))), why...))
		}
	}
	if d.blocked(from, false) {
		no("Too many wrong passwords. Wait a minute")
		return nil, errors.New("too many wrong passwords")
	}
	if subtle.ConstantTimeCompare(got, seal(d.o.Password, ask)) != 1 {
		d.blocked(from, true)
		time.Sleep(time.Second)
		no("The password is wrong")
		return nil, errPassword
	}
	s, err := machine()
	if err == nil {
		s.SetDeadline(time.Now().Add(10 * time.Second))
		if err = enter(s); err != nil {
			s.Close()
		} else {
			s.SetDeadline(time.Time{})
		}
	}
	if err != nil {
		no("The screen can't be shown now. The machine may be off")
		return nil, err
	}
	if _, err := c.Write([]byte{0, 0, 0, 0}); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// seal is how VNC proves that somebody knows the password: DES, with the bits of each letter
// in reverse order.
func seal(password string, ask []byte) []byte {
	key := make([]byte, 8)
	for i := range min(len(password), 8) {
		key[i] = bits.Reverse8(password[i])
	}
	b, _ := des.NewCipher(key)
	out := make([]byte, 16)
	b.Encrypt(out, ask)
	b.Encrypt(out[8:], ask[8:])
	return out
}

// enter signs in at the machine itself, which needs no password here.
func enter(s net.Conn) error {
	b := make([]byte, 256)
	if _, err := io.ReadFull(s, b[:12]); err != nil {
		return err
	}
	if _, err := io.WriteString(s, "RFB 003.008\n"); err != nil {
		return err
	}
	if _, err := io.ReadFull(s, b[:1]); err != nil {
		return err
	}
	n := int(b[0])
	if _, err := io.ReadFull(s, b[:n]); err != nil {
		return err
	}
	if !slices.Contains(b[:n], 1) {
		return errors.New("the machine's description has a password of its own")
	}
	s.Write([]byte{1})
	if _, err := io.ReadFull(s, b[:4]); err != nil {
		return err
	}
	if binary.BigEndian.Uint32(b) != 0 {
		return errors.New("the machine refuses")
	}
	return nil
}
