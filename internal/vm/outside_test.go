package vm

import (
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// picture is QEMU's side: no password, and then it sends back what it gets.
func picture(t *testing.T) string {
	dir, err := os.MkdirTemp("/tmp", "ark") // the name of a socket must be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	l, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				b := make([]byte, 12)
				io.WriteString(c, "RFB 003.008\n")
				io.ReadFull(c, b)
				c.Write([]byte{2, 5, 1})
				if io.ReadFull(c, b[:1]); b[0] != 1 {
					return
				}
				c.Write([]byte{0, 0, 0, 0})
				io.Copy(c, c)
			}()
		}
	}()
	return filepath.Join(dir, "s")
}

// viewer signs in like a program on another computer.
func viewer(t *testing.T, at, version, password string) (net.Conn, string) {
	t.Helper()
	c, err := net.Dial("tcp", at)
	if err != nil {
		return nil, "closed"
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(10 * time.Second))
	b := make([]byte, 100)
	if _, err := io.ReadFull(c, b[:12]); err != nil {
		return nil, "ended"
	}
	io.WriteString(c, "RFB "+version+"\n")
	if version == "003.003" {
		io.ReadFull(c, b[:4])
	} else {
		io.ReadFull(c, b[:2])
		if b[0] != 1 || b[1] != 2 {
			t.Fatal("other ways to sign in are offered", b[:2])
		}
		c.Write([]byte{2})
	}
	io.ReadFull(c, b[:16])
	c.Write(seal(password, b[:16]))
	if _, err := io.ReadFull(c, b[:4]); err != nil {
		return nil, err.Error()
	}
	if binary.BigEndian.Uint32(b) == 0 {
		return c, ""
	}
	if version == "003.008" {
		io.ReadFull(c, b[:4])
		n, _ := io.ReadFull(c, b[:binary.BigEndian.Uint32(b)])
		return nil, string(b[:n])
	}
	return nil, "refused"
}

func TestOutside(t *testing.T) {
	// From the description of VNC's way to sign in, as other programs work it out.
	if x := seal("password", make([]byte, 16)); len(x) != 16 || string(x[:8]) != string(x[8:]) {
		t.Error(x)
	}
	m, d := start(t)
	m.Listen, m.Log = "127.0.0.1", func(string) {}
	a, b := add(t, m, machine("a")), add(t, m, machine("b"))
	sock := picture(t)
	d.mu.Lock()
	d.on = true
	d.texts[a.ID] = strings.Replace(d.texts[a.ID], `<listen type="socket"/>`, `<listen type="socket" socket="`+sock+`"/>`, 1)
	if !strings.Contains(d.texts[a.ID], sock) {
		t.Fatal(d.texts[a.ID])
	}
	d.mu.Unlock()
	if o, err := m.Outside(a.ID); err != nil || o.On || o.Port != firstPort+1 {
		t.Error(o, err)
	}
	for _, o := range []Outside{{true, 22, "secret1"}, {true, 5950, ""}, {true, 5950, "short"}, {true, 5950, "much too long"}, {true, 5950, "wörter"}} {
		if m.SetOutside(a.ID, o) == nil {
			t.Error("accepted", o)
		}
	}
	if err := m.SetOutside(a.ID, Outside{true, 5957, "secret1"}); err != nil {
		t.Fatal(err)
	}
	if m.SetOutside(b.ID, Outside{true, 5957, "secret2"}) == nil {
		t.Error("one port for two machines")
	}
	if s := m.Screens(); len(s) != 1 || s[0] != 5957 {
		t.Error(s)
	}
	const at = "127.0.0.1:5957"
	var in net.Conn
	for _, v := range []string{"003.003", "003.007", "003.008", "003.889"} {
		c, why := viewer(t, at, v, "secret1")
		if why != "" {
			t.Fatal(v, why)
		}
		io.WriteString(c, "hello")
		x := make([]byte, 5)
		if io.ReadFull(c, x); string(x) != "hello" {
			t.Error(v, "nothing gets through")
		}
		in = c
	}
	if _, why := viewer(t, at, "003.008", "secret2"); !strings.Contains(why, "wrong") {
		t.Error(why)
	}
	for range tries - 1 {
		viewer(t, at, "003.007", "nonsense")
	}
	if _, why := viewer(t, at, "003.008", "secret1"); !strings.Contains(why, "Too many") {
		t.Error("guessing isn't slowed down", why)
	}
	// It outlasts a restart, also without the machine itself.
	n := &Manager{Dir: m.Dir, Run: t.TempDir(), Persist: m.Persist, Host: d, Engine: d, Listen: "127.0.0.1", Log: m.Log}
	if n.Load(); n.out[a.ID].Password != "secret1" || len(n.broken) > 0 {
		t.Error(n.out, n.broken)
	}
	if i, err := os.Stat(m.outsideFile()); err != nil || i.Mode().Perm() != 0o600 {
		t.Error("others can read the password", err)
	}
	// Switching it off also ends who is in.
	if err := m.SetOutside(a.ID, Outside{false, 5957, "secret1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := in.Read(make([]byte, 1)); err == nil {
		t.Error("it goes on")
	}
	if _, why := viewer(t, at, "003.008", "secret1"); why != "closed" {
		t.Error(why)
	}
	if o, _ := m.Outside(a.ID); o.On || o.Password != "secret1" {
		t.Error("what was chosen is forgotten", o)
	}
	if _, err := m.Remove(a.ID, false); err != nil || m.out[a.ID].Port != 0 {
		t.Error(err, m.out)
	}
}
