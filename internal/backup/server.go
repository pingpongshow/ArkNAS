package backup

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"
)

// Another server is reached over SSH, and rsync carries the files. Names go through the file
// protocol or rsync's own one, never through a shell.

// errNet means that the other side can't be reached now. The run goes on later.
var errNet = errors.New("the other server can't be reached")

// identity is this server's own key for backups. It's made once.
func (m *Manager) identity() (ssh.Signer, string, error) {
	f := filepath.Join(m.Secrets, "ssh", "id")
	b, err := os.ReadFile(f)
	if os.IsNotExist(err) {
		_, k, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, "", err
		}
		p, err := ssh.MarshalPrivateKey(k, "arknas-backup")
		if err != nil {
			return nil, "", err
		}
		b = pem.EncodeToMemory(p)
		if err := m.setSecret("ssh", "id", string(b)); err != nil {
			return nil, "", err
		}
	} else if err != nil {
		return nil, "", err
	}
	s, err := ssh.ParsePrivateKey(b)
	if err != nil {
		return nil, "", err
	}
	return s, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.PublicKey()))) + " arknas-backup", nil
}

// SSHKey is the public part, which the other server has to know.
func (m *Manager) SSHKey() (string, error) {
	_, pub, err := m.identity()
	return pub, err
}

func (p *Place) addr() string {
	port := p.Port
	if port == 0 {
		port = 22
	}
	return net.JoinHostPort(p.Host, strconv.Itoa(port))
}

// ServerSeen is what another server says about itself.
type ServerSeen struct {
	Known       string `json:"known"` // its key, to be kept with the destination
	Fingerprint string `json:"fingerprint"`
	In          bool   `json:"in"`            // our key is let in
	Why         string `json:"why,omitempty"` // what is missing
	Rsync       string `json:"rsync,omitempty"`
	Free        int64  `json:"free_bytes,omitempty"`
	Size        int64  `json:"size_bytes,omitempty"`
	OurKey      string `json:"our_key"`
}

// dial connects to another server. With an expected key any other one is refused.
func (m *Manager) dial(ctx context.Context, p *Place, password string, meter *meterer) (*ssh.Client, string, error) {
	signer, _, err := m.identity()
	if err != nil {
		return nil, "", err
	}
	auth := []ssh.AuthMethod{ssh.PublicKeys(signer)}
	if password != "" {
		auth = []ssh.AuthMethod{ssh.Password(password), ssh.KeyboardInteractive(func(_, _ string, qs []string, _ []bool) ([]string, error) {
			return slices.Repeat([]string{password}, len(qs)), nil
		})}
	}
	var known string
	var wrong bool
	c := &ssh.ClientConfig{User: p.User, Auth: auth, Timeout: 20 * time.Second, HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
		known = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
		if p.Known != "" && known != p.Known {
			wrong = true
			return errors.New("another key")
		}
		return nil
	}}
	if t, _, ok := strings.Cut(p.Known, " "); ok {
		c.HostKeyAlgorithms = []string{t}
		if t == "ssh-rsa" {
			c.HostKeyAlgorithms = []string{"rsa-sha2-512", "rsa-sha2-256"}
		}
	}
	d := net.Dialer{Timeout: 20 * time.Second}
	t, err := d.DialContext(ctx, "tcp", p.addr())
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", errNet, plainNet(err))
	}
	var conn net.Conn = t
	if meter != nil {
		conn = metered{t, meter}
	}
	t.SetDeadline(time.Now().Add(30 * time.Second))
	s, chans, reqs, err := ssh.NewClientConn(conn, p.addr(), c)
	if err != nil {
		t.Close()
		switch {
		case wrong:
			return nil, known, errors.New("the other server has another key than the one you confirmed. If it was set up anew, confirm it again on the page Destinations. Otherwise somebody else may be answering in its place, so nothing was sent")
		case known != "" && strings.Contains(err.Error(), "unable to authenticate"):
			return nil, known, errNotIn
		case strings.Contains(err.Error(), "no common algorithm for host key"):
			return nil, known, errors.New("the other server has another key than the one you confirmed, so nothing was sent")
		}
		return nil, known, fmt.Errorf("%w: %v", errNet, err)
	}
	t.SetDeadline(time.Time{})
	return ssh.NewClient(s, chans, reqs), known, nil
}

var errNotIn = errors.New("the other server doesn't let this one in yet. Add the key of this server there")

func plainNet(err error) error {
	var o *net.OpError
	if errors.As(err, &o) {
		return o.Err
	}
	return err
}

// answer runs a command there that has no names in it.
func answer(c *ssh.Client, command string) (string, error) {
	s, err := c.NewSession()
	if err != nil {
		return "", err
	}
	defer s.Close()
	b, err := s.Output(command)
	return string(b), err
}

var rsyncVersion = regexp.MustCompile(`rsync\s+version\s+v?(\d+)\.(\d+)\.(\d+)`)

func newer(v string, a, b, c int) bool {
	x := rsyncVersion.FindStringSubmatch(v)
	if x == nil {
		return false
	}
	have := [3]int{}
	for i := range have {
		have[i], _ = strconv.Atoi(x[i+1])
	}
	return slices.Compare(have[:], []int{a, b, c}) >= 0
}

// TestServer looks whether a destination on another server can be used. Nothing is written,
// but with a password our key is added there once.
func (m *Manager) TestServer(ctx context.Context, p Place, password string) (*ServerSeen, error) {
	p.Name, p.Kind = "test", "server"
	if err := p.valid(); err != nil {
		return nil, err
	}
	ctx, stop := context.WithTimeout(ctx, time.Minute)
	defer stop()
	out := &ServerSeen{}
	var err error
	if out.OurKey, err = m.SSHKey(); err != nil {
		return nil, err
	}
	if password != "" {
		if p.Known == "" {
			return nil, errors.New("confirm the key of the other server first, so that the password goes only to it")
		}
		c, _, err := m.dial(ctx, &p, password, nil)
		if errors.Is(err, errNotIn) {
			return nil, errors.New("the other server refused this name and password")
		} else if err != nil {
			return nil, err
		}
		err = letIn(c, out.OurKey)
		c.Close()
		if err != nil {
			return nil, err
		}
	}
	c, known, err := m.dial(ctx, &p, "", nil)
	if known != "" {
		k, _, _, _, e := ssh.ParseAuthorizedKey([]byte(known))
		if e != nil {
			return nil, e
		}
		out.Known, out.Fingerprint = known, ssh.FingerprintSHA256(k)
	}
	if err != nil {
		if known == "" || p.Known != "" && known != p.Known {
			return nil, err
		}
		out.Why = err.Error()
		return out, nil
	}
	defer c.Close()
	out.In = true
	v, _ := answer(c, "rsync --version")
	if x := rsyncVersion.FindStringSubmatch(v); x == nil {
		out.Why = "the program rsync isn't there. Install it on the other server"
		return out, nil
	} else {
		out.Rsync = x[1] + "." + x[2] + "." + x[3]
	}
	if !newer(v, 3, 1, 0) {
		out.Why = "its rsync is older than 3.1, which can't keep everything"
		return out, nil
	}
	f, err := newSFTP(c)
	if err != nil {
		out.Why = err.Error()
		return out, nil
	}
	defer f.Close()
	// The folder itself may come later, the one around it has to be there.
	at := p.Path
	for i := 0; i < 2; i++ {
		if x, err := f.Stat(at); err == nil && (x.dir() || x.link()) {
			out.Free, out.Size = f.Room(at)
			return out, nil
		}
		at = path.Dir(at)
	}
	out.Why = fmt.Sprintf("neither %s nor the folder around it is there", p.Path)
	return out, nil
}

// letIn adds our key to those that the other server accepts.
func letIn(c *ssh.Client, key string) error {
	f, err := newSFTP(c)
	if err != nil {
		return err
	}
	defer f.Close()
	home, err := f.Home()
	if err != nil {
		return err
	}
	dir := path.Join(home, ".ssh")
	if _, err := f.Stat(dir); missing(err) {
		if err := f.Mkdir(dir, 0o700); err != nil {
			return err
		}
	}
	at := path.Join(dir, "authorized_keys")
	b, err := f.Read(at, 1<<20)
	if err != nil && !missing(err) {
		return err
	}
	if bytes.Contains(b, []byte(strings.Fields(key)[1])) {
		return nil
	}
	line := key + "\n"
	if len(b) > 0 && b[len(b)-1] != '\n' {
		line = "\n" + line
	}
	return f.Write(at, []byte(line), 0o600, true)
}

// far is an open connection to the other server for one run.
type far struct {
	w     *work
	c     *ssh.Client
	f     *sftp
	dir   string // the job's folder there
	e     string // what rsync runs
	at    string // "user@127.0.0.1:"
	more  []string
	meter *meterer
	stop  []func()
}

func (w *work) meterer() *meterer {
	m := &meterer{}
	if w.place.Metered {
		m.speed, m.count = w.rules.Internet.Speed, w.m.sent
		if !w.rules.Internet.On {
			m.speed = 0
		}
	}
	return m
}

func (w *work) far(ctx context.Context) (x *far, err error) {
	if w.place.Known == "" {
		return nil, errors.New("the key of the other server isn't confirmed yet. Do that on the page Destinations")
	}
	o := &far{w: w, dir: path.Join(w.place.Path, w.job.Dir()), meter: w.meterer()}
	x = o
	defer func() {
		if err != nil { // x is nil then
			o.Close()
		}
	}()
	if x.c, _, err = w.m.dial(ctx, &w.place, "", x.meter); err != nil {
		return nil, err
	}
	x.stop = append(x.stop, func() { x.c.Close() })
	end := context.AfterFunc(ctx, func() { x.c.Close() })
	x.stop = append(x.stop, func() { end() })
	if x.f, err = newSFTP(x.c); err != nil {
		return nil, err
	}
	v, _ := answer(x.c, "rsync --version")
	if !newer(v, 3, 1, 0) {
		return nil, errors.New("the other server has no rsync, or one older than 3.1")
	}
	if newer(v, 3, 2, 4) {
		x.more = append(x.more, "--fsync")
	}
	if w.place.User != "root" {
		// Only root can give files to others, so owners and rights are kept as attributes.
		x.more = append(x.more, "--rsync-path=rsync --fake-super")
	}
	if w.place.Press {
		x.more = append(x.more, "--compress")
	}
	port, end2, err := relay(ctx, w.place.addr(), x.meter)
	if err != nil {
		return nil, err
	}
	x.stop = append(x.stop, end2)
	tmp := filepath.Join(w.m.Temp, "ssh-"+w.job.ID)
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return nil, err
	}
	x.stop = append(x.stop, func() { os.RemoveAll(tmp) })
	if err := errors.Join(os.WriteFile(filepath.Join(tmp, "known"), []byte("arknas-backup "+w.place.Known+"\n"), 0o600), os.MkdirAll(filepath.Join(tmp, "empty"), 0o700)); err != nil {
		return nil, err
	}
	x.e = fmt.Sprintf("ssh -F /dev/null -p %d -i %s -o UserKnownHostsFile=%s -o GlobalKnownHostsFile=/dev/null -o HostKeyAlias=arknas-backup -o StrictHostKeyChecking=yes -o IdentitiesOnly=yes -o BatchMode=yes -o ServerAliveInterval=15 -o ServerAliveCountMax=4", port, filepath.Join(w.m.Secrets, "ssh", "id"), filepath.Join(tmp, "known"))
	x.at = w.place.User + "@127.0.0.1:"
	return x, nil
}

func (x *far) Close() {
	if x.f != nil {
		x.f.Close()
	}
	for _, f := range slices.Backward(x.stop) {
		f()
	}
	if x.meter != nil && x.w.run != nil {
		x.w.run.Sent += x.meter.total()
	}
}

func (x *far) empty() string { return filepath.Join(x.w.m.Temp, "ssh-"+x.w.job.ID, "empty") }

// program runs one, and gives its lines to f. Its group ends with ctx.
func program(ctx context.Context, env []string, in io.Reader, out, errs func(string), name string, a ...string) error {
	c := exec.Command(name, a...)
	c.Env = append([]string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C.UTF-8", "HOME=/nonexistent"}, env...)
	c.Stdin = in
	group(c)
	o, e1 := c.StdoutPipe()
	e, e2 := c.StderrPipe()
	if err := errors.Join(e1, e2, c.Start()); err != nil {
		return err
	}
	over := make(chan struct{})
	defer close(over)
	go func() {
		select {
		case <-ctx.Done():
			end(c, syscall.SIGTERM)
			select {
			case <-over:
			case <-time.After(20 * time.Second):
				end(c, syscall.SIGKILL)
			}
		case <-over:
		}
	}()
	read := func(r io.Reader, f func(string)) chan struct{} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			s := bufio.NewScanner(r)
			s.Buffer(make([]byte, 64<<10), 4<<20)
			s.Split(func(b []byte, end bool) (int, []byte, error) { // progress ends with a return only
				if i := bytes.IndexAny(b, "\r\n"); i >= 0 {
					return i + 1, b[:i], nil
				}
				if end && len(b) > 0 {
					return len(b), b, nil
				}
				return 0, nil, nil
			})
			for s.Scan() {
				if f != nil && s.Text() != "" {
					f(s.Text())
				}
			}
			io.Copy(io.Discard, r)
		}()
		return done
	}
	a1, a2 := read(o, out), read(e, errs)
	<-a1
	<-a2
	return c.Wait()
}

func code(err error) int {
	var x *exec.ExitError
	if errors.As(err, &x) {
		return x.ExitCode()
	}
	if err != nil {
		return -1
	}
	return 0
}

// tally is what rsync says about one unit.
type tally struct {
	files, bytes, fresh, changed, moved, copied int64
}

var statLine = regexp.MustCompile(`^(Number of files|Total file size|Total transferred file size|Number of regular files transferred): (\d+)(?:.*?reg: (\d+))?(?:.*?dir: (\d+))?`)

// rsync runs it. Notes are what it couldn't read in the source.
func (x *far) rsync(ctx context.Context, t *tally, each func(string), in io.Reader, a ...string) error {
	args := append([]string{"-e", x.e, "--secluded-args", "--no-h"}, x.more...)
	var words []string
	full := false
	out := func(l string) {
		if each != nil {
			each(l)
		}
		if t == nil {
			return
		}
		if v := statLine.FindStringSubmatch(l); v != nil {
			n, _ := strconv.ParseInt(v[2], 10, 64)
			switch v[1] {
			case "Number of files":
				d, _ := strconv.ParseInt(v[4], 10, 64)
				t.files += n - d
			case "Total file size":
				t.bytes += n
			case "Total transferred file size":
				t.moved += n
			case "Number of regular files transferred":
				t.copied += n
			}
		} else if len(l) == 11 && strings.ContainsRune("<>ch.", rune(l[0])) && l[1] != 'd' {
			if strings.HasSuffix(l, "+++++++++") {
				t.fresh++
			} else if l[2] == 'c' || l[3] == 's' || l[4] == 't' || l[4] == 'T' {
				t.changed++
			}
		}
	}
	bad := func(l string) {
		if strings.Contains(l, "No space left") || strings.Contains(l, "Disk quota exceeded") {
			full = true
		}
		if strings.HasPrefix(l, "file has vanished") || strings.HasPrefix(l, "rsync warning:") || strings.HasPrefix(l, "Warning: Permanently added") {
			return
		}
		if len(words) < 30 {
			words = append(words, strings.TrimPrefix(l, "rsync: "))
		}
	}
	err := program(ctx, nil, in, out, bad, "rsync", append(args, a...)...)
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	last := ""
	if len(words) > 0 {
		last = words[0]
	}
	switch code(err) {
	case 0, 24:
		return nil
	case 23:
		if full {
			return ErrFull
		}
		for _, l := range words {
			if !strings.HasPrefix(l, "rsync error:") && !strings.HasPrefix(l, "IO error encountered") {
				x.w.note(l)
			}
		}
		return nil
	case 10, 12, 30, 35, 255:
		if full {
			return ErrFull
		}
		return fmt.Errorf("%w: %s", errNet, last)
	}
	if full {
		return ErrFull
	}
	return fmt.Errorf("rsync ended with %d: %s", code(err), last)
}

// own makes sure that the folder there is this job's.
func (x *far) own() error {
	if err := x.f.MkdirAll(x.w.place.Path, 0o755); err != nil {
		return fmt.Errorf("%s can't be made there: %w", x.w.place.Path, err)
	}
	m := path.Join(x.dir, markFile)
	if _, err := x.f.Stat(x.dir); missing(err) {
		if err := x.f.Mkdir(x.dir, 0o700); err != nil {
			return err
		}
	}
	b, err := x.f.Read(m, 1<<16)
	if err == nil {
		var k mark
		if json.Unmarshal(b, &k) == nil && k.Job != "" {
			if k.Job != x.w.job.ID {
				return fmt.Errorf("%s there belongs to another backup (%s), so nothing is written", x.dir, k.Name)
			}
			return nil
		} else if !strings.HasSuffix(x.dir, "-"+x.w.job.ID) {
			return fmt.Errorf("the mark in %s there can't be read, so nobody knows which backup it belongs to, and nothing is written", x.dir)
		}
		b, _ = json.MarshalIndent(mark{x.w.job.ID, x.w.job.Name, x.w.m.Now().UTC()}, "", "  ") // the connection broke just when it was made
		return x.f.Write(m, b, 0o600, false)
	} else if !missing(err) {
		return err
	}
	es, err := x.f.List(x.dir)
	if err != nil {
		return err
	}
	for _, e := range es {
		_, bad := when(e.Name)
		if !(x.w.job.Taken && (bad == nil || slices.Contains([]string{working, "latest", "BACKUP-MANIFEST.json"}, e.Name))) {
			return fmt.Errorf("%s there has something in it that isn't from this backup, so nothing is written", x.dir)
		}
	}
	b, _ = json.MarshalIndent(mark{x.w.job.ID, x.w.job.Name, x.w.m.Now().UTC()}, "", "  ")
	return x.f.Write(m, b, 0o600, false)
}

func (x *far) versions() ([]string, error) {
	es, err := x.f.List(x.dir)
	if missing(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range es {
		if _, err := when(e.Name); err == nil && e.dir() {
			out = append(out, e.Name)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (x *far) info(version string) *Version {
	v := &Version{}
	if b, err := x.f.Read(path.Join(x.dir, version, infoFile), 4<<20); err == nil {
		if json.Unmarshal(b, v) != nil {
			v = &Version{}
		}
	}
	v.Name = version
	return v
}

func (x *far) writeInfo(dir string, v *Version) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return x.f.Write(path.Join(dir, infoFile), b, 0o600, false)
}

// remove deletes a version there: first its name, then rsync makes the folder as empty as ours.
func (x *far) remove(ctx context.Context, name string) error {
	gone := path.Join(x.dir, removing+"-"+name)
	if err := x.f.Rename(path.Join(x.dir, name), gone); err != nil {
		return err
	}
	return x.tear(ctx, gone)
}

func (x *far) tear(ctx context.Context, at string) error {
	if err := x.rsync(ctx, nil, nil, nil, "-r", "--delete", x.empty()+"/", x.at+at+"/"); err != nil {
		return err
	}
	return x.f.Rmdir(at)
}

func (w *work) toServer(ctx context.Context, units []Unit) error {
	w.phase("connects to the other server")
	x, err := w.far(ctx)
	if err != nil {
		return err
	}
	defer x.Close()
	if err := x.own(); err != nil {
		return err
	}
	es, err := x.f.List(x.dir)
	if err != nil {
		return err
	}
	for _, e := range es {
		if strings.HasPrefix(e.Name, removing+"-") && e.dir() {
			w.phase("removes what was left over")
			if err := x.tear(ctx, path.Join(x.dir, e.Name)); err != nil {
				return err
			}
		}
	}
	all, err := x.versions()
	if err != nil {
		return err
	}
	var was *Version
	if n := len(all); n > 0 {
		was = x.info(all[n-1])
		w.m.step(w.g, func(n *Now) { n.OfAll = was.Bytes })
	}
	if !w.sure {
		if err := empty(units, was); err != nil {
			return err
		}
	}
	at := path.Join(x.dir, working)
	if err := x.f.MkdirAll(at, 0o700); err != nil {
		return err
	}
	// Units that aren't part of it any more go from an unfinished version.
	if es, err := x.f.List(at); err == nil {
		for _, e := range es {
			if e.dir() && !slices.ContainsFunc(units, func(u Unit) bool { return u.Name == e.Name || strings.HasPrefix(u.Name, e.Name+"/") }) {
				if err := x.tear(ctx, path.Join(at, e.Name)); err != nil {
					return err
				}
			}
		}
	}
	v := &Version{Began: w.m.Now().UTC()}
	w.m.mu.Lock()
	redo := w.m.kept(w.job.ID).Redo
	w.m.mu.Unlock()
	leave := filepath.Join(w.m.Temp, "ssh-"+w.job.ID, "leave")
	for _, u := range units {
		w.phase("copies")
		to := path.Join(at, u.Name)
		if err := x.f.MkdirAll(to, 0o755); err != nil {
			return err
		}
		n := Unit{Name: u.Name, Of: u.Of, From: u.Of}
		t := &tally{}
		// What a snapshot doesn't contain is read from its own place.
		parts := []string{""}
		for k := range u.Within {
			parts = append(parts, k)
		}
		slices.Sort(parts)
		for _, part := range parts {
			from := u.From
			if part != "" {
				from = u.Within[part]
			}
			list := append([]string{"/.zfs/", ".arknas-*"}, w.set.Leave...)
			for _, k := range parts {
				if k != part && (part == "" || strings.HasPrefix(k, part+"/")) {
					list = append(list, "/"+strings.NewReplacer("\\", "\\\\", "*", "\\*", "?", "\\?", "[", "\\[").Replace(strings.TrimPrefix(strings.TrimPrefix(k, part), "/")))
				}
			}
			if err := os.WriteFile(leave, []byte(strings.Join(list, "\n")+"\n"), 0o600); err != nil {
				return err
			}
			for try := 0; ; try++ {
				a := []string{"-aHAXS", "--numeric-ids", "--delete", "--partial-dir=.arknas-partial", "--stats", "--out-format=%i", "--info=progress2", "--exclude-from=" + leave}
				if was != nil {
					a = append(a, "--link-dest="+path.Join(x.dir, was.Name, u.Name, part))
				}
				if redo {
					a = append(a, "--checksum")
				}
				once := &tally{}
				before := w.run.Moved
				err := x.rsync(ctx, once, func(l string) {
					if f := strings.Fields(l); len(f) >= 4 && strings.HasSuffix(f[1], "%") {
						if b, err := strconv.ParseInt(f[0], 10, 64); err == nil {
							w.m.step(w.g, func(n *Now) { n.Moved = before + b; n.File = u.Of })
						}
					}
				}, nil, append(a, from+"/", x.at+path.Join(to, part)+"/")...)
				if errors.Is(err, ErrFull) && w.job.Room && len(all) > 2 {
					list := append(spare(w.job.Keep, all), all[0])
					if err := x.remove(ctx, list[0]); err != nil {
						return err
					}
					w.note("The version of " + human(list[0]) + " was removed to make room")
					all = slices.DeleteFunc(all, func(s string) bool { return s == list[0] })
					continue
				}
				if err != nil {
					if errors.Is(err, ErrFull) {
						return errors.New("there is no room left on the other server. Keep fewer versions, or allow this job to remove the oldest ones when it's full")
					}
					return err
				}
				t.files += once.files
				t.bytes += once.bytes
				t.fresh += once.fresh
				t.changed += once.changed
				t.moved += once.moved
				t.copied += once.copied
				break
			}
		}
		n.Files, n.Bytes, n.Changed = t.files, t.bytes, t.changed
		if was != nil {
			if i := slices.IndexFunc(was.Units, func(y Unit) bool { return y.Name == u.Name }); i >= 0 {
				n.Gone = max(0, was.Units[i].Files-(n.Files-t.fresh))
			}
		}
		v.Units = append(v.Units, n)
		v.Files += n.Files
		v.Bytes += n.Bytes
		v.Copied += t.copied
		v.Moved += t.moved
	}
	v.Ended = w.m.Now().UTC()
	if err := x.writeInfo(at, v); err != nil {
		return err
	}
	answer(x.c, "sync")
	if err := ctx.Err(); err != nil {
		return context.Cause(ctx)
	}
	for t := w.m.Now(); v.Name == "" || slices.Contains(all, v.Name); t = t.Add(time.Second) {
		v.Name = t.Format(nameForm)
	}
	if err := x.f.Rename(at, path.Join(x.dir, v.Name)); err != nil {
		return err
	}
	w.add(v)
	if redo {
		w.m.mu.Lock()
		w.m.kept(w.job.ID).Redo = false
		w.m.mu.Unlock()
	}
	if !w.sure && was != nil {
		if a := brake(was, v, int64(w.rules.Brake)); a != nil {
			return a
		}
	}
	w.phase("removes versions that aren't needed any more")
	for _, n := range spare(w.job.Keep, append(all, v.Name)) {
		if err := x.remove(ctx, n); err != nil {
			w.note(fmt.Sprintf("the version of %s can't be removed: %v", human(n), err))
		}
	}
	return nil
}

// checkServer reads everything there and here, and finds what is different although nobody
// changed it.
func (w *work) checkServer(ctx context.Context) (p Proof, version string, err error) {
	units, err := w.units(ctx)
	if err != nil {
		return p, "", err
	}
	x, err := w.far(ctx)
	if err != nil {
		return p, "", err
	}
	defer x.Close()
	all, err := x.versions()
	if err != nil || len(all) == 0 {
		return p, "", err
	}
	version = all[len(all)-1]
	for _, u := range units {
		w.phase("reads it again and compares")
		t := &tally{}
		err := x.rsync(ctx, t, func(l string) {
			// Only the contents are different: size and time are as they were copied.
			if len(l) > 12 && l[1] == 'f' && l[2] == 'c' && l[3] == '.' && l[4] == '.' && len(p.Damaged) < 1000 {
				p.Damaged = append(p.Damaged, u.Name+"/"+l[12:])
			}
		}, nil, "-aHAX", "--numeric-ids", "--checksum", "--dry-run", "--stats", "--out-format=%i %n", u.From+"/", x.at+path.Join(x.dir, version, u.Name)+"/")
		if err != nil {
			return p, version, err
		}
		p.Files += t.files
		p.Bytes += t.bytes
	}
	if len(p.Damaged) > 0 {
		w.m.mu.Lock()
		w.m.kept(w.job.ID).Redo = true
		w.m.mu.Unlock()
	}
	return p, version, nil
}

func (w *work) serverVersions(ctx context.Context) ([]VersionSeen, error) {
	x, err := w.far(ctx)
	if err != nil {
		return nil, err
	}
	defer x.Close()
	all, err := x.versions()
	if err != nil {
		return nil, err
	}
	out := []VersionSeen{}
	for _, n := range all {
		v := x.info(n)
		t, _ := when(n)
		s := VersionSeen{Name: n, Made: t, Files: v.Files, Bytes: v.Bytes, Copied: v.Moved, Units: v.Units, Notes: len(v.Notes)}
		if s.Units == nil {
			s.Units = []Unit{}
		}
		out = append(out, s)
	}
	return out, nil
}

// there finds something in a version on the other server, without following links.
func (x *far) there(version, p string) (string, remoteInfo, error) {
	if _, err := when(version); err != nil {
		return "", remoteInfo{}, errors.New("there is no such version")
	}
	at := path.Join(x.dir, version)
	i, err := x.f.Stat(at)
	for _, part := range strings.Split(p, "/") {
		if err != nil || !i.dir() && part != "" {
			return "", i, errors.New("this isn't in the version")
		}
		if part != "" {
			at = path.Join(at, part)
			i, err = x.f.Stat(at)
		}
	}
	if err != nil {
		return "", i, errors.New("this isn't in the version")
	}
	return at, i, nil
}

func (w *work) serverList(ctx context.Context, version, p string) ([]Item, error) {
	x, err := w.far(ctx)
	if err != nil {
		return nil, err
	}
	defer x.Close()
	at, i, err := x.there(version, p)
	if err != nil {
		return nil, err
	}
	if !i.dir() {
		return nil, errors.New("this isn't a folder")
	}
	es, err := x.f.List(at)
	if err != nil {
		return nil, err
	}
	out := []Item{}
	for _, e := range es {
		if p == "" && (strings.HasPrefix(e.Name, "arknas-") || e.Name == "BACKUP-MANIFEST.json") {
			continue
		}
		k := Item{Name: e.Name, Kind: "other", Time: e.Time.UTC()}
		switch {
		case e.dir():
			k.Kind = "folder"
		case e.link():
			k.Kind = "link"
		case e.file():
			k.Kind, k.Bytes = "file", e.Size
		}
		out = append(out, k)
	}
	return out, nil
}

func (w *work) serverBack(ctx context.Context, wish Wish) error {
	x, err := w.far(ctx)
	if err != nil {
		return err
	}
	defer x.Close()
	if _, _, err := x.there(wish.Version, ""); err != nil {
		return err
	}
	v := x.info(wish.Version)
	units := v.Units
	if len(units) == 0 {
		for _, i := range w.set.Items {
			units = append(units, Unit{Name: UnitName(i), Of: i})
		}
	}
	list := wish.Paths
	if len(list) == 0 || slices.Contains(list, "") {
		list = nil
		for _, u := range units {
			list = append(list, u.Name)
		}
	}
	// Each place here gets its own run. The names go in a list, so that nothing in them has a
	// meaning of its own.
	by := map[string][]string{}
	for _, p := range list {
		if _, _, err := x.there(wish.Version, p); err != nil {
			return err
		}
		to, err := goes(wish, units, p)
		if err != nil {
			return err
		}
		if why := w.m.Host.Ready(to); why != "" {
			return errors.New(why)
		}
		if err := straight(filepath.Dir(to)); err != nil {
			return err
		}
		root, ok := strings.CutSuffix(to, "/"+p)
		if !ok {
			return fmt.Errorf("%s has no old place here. Choose a folder for it", p)
		}
		by[root] = append(by[root], p)
	}
	for root, ps := range by {
		if err := os.MkdirAll(root, 0o777); err != nil {
			return err
		}
		t := &tally{}
		a := []string{"-aHAXS", "-r", "--numeric-ids", "--no-implied-dirs", "--files-from=-", "--from0", "--stats", "--info=progress2", "--partial-dir=.arknas-partial"}
		if !wish.Replace {
			a = append(a, "--ignore-existing")
		}
		err := x.rsync(ctx, t, func(l string) {
			if f := strings.Fields(l); len(f) >= 4 && strings.HasSuffix(f[1], "%") {
				if b, err := strconv.ParseInt(f[0], 10, 64); err == nil {
					w.m.step(w.g, func(n *Now) { n.Moved = b })
				}
			}
		}, strings.NewReader(strings.Join(ps, "\x00")+"\x00"), append(a, x.at+path.Join(x.dir, wish.Version)+"/", root+"/")...)
		if err != nil {
			return err
		}
		w.run.Files += t.files
		w.run.Copied += t.copied
		w.run.Moved += t.moved
		w.run.Bytes += t.bytes
	}
	return nil
}
