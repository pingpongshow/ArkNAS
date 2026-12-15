package backup

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Clouds are reached with the program rclone. It gets what it needs to know in its
// environment and in a file that only root can read, never as an argument. All it sends goes
// through a proxy of ours, so it's counted and kept below the highest speed.

// rclone is one way to a cloud that is open.
type rclone struct {
	dir  string // private, in memory
	env  []string
	hide []string // secrets, which never show up in a message
	m    *meterer
	p    *proxy
	src  *source
	base string // "far:" and the folder of the destination
	stop []func()
}

var errCloudNone = errors.New("this isn't there")

// errCloud is errNet with words that fit.
type errCloud struct{ why string }

func (e errCloud) Error() string        { return "the cloud can't be reached: " + e.why }
func (e errCloud) Is(target error) bool { return target == errNet }

var errCloudFull = fmt.Errorf("%w. Free some there, or keep fewer versions", ErrFull)

type errRefused struct{ why string }

func (e errRefused) Error() string {
	return "the cloud refused this: " + e.why + ". Look at the name, the password or key, and what they allow"
}

func word() string {
	b := make([]byte, 24)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// cloudDir makes a folder of its own in memory, and removes those of a program that was killed.
func (m *Manager) cloudDir() (string, error) {
	if err := os.MkdirAll(m.Temp, 0o700); err != nil {
		return "", err
	}
	mine := fmt.Sprintf("cloud-%d-", os.Getpid())
	es, _ := os.ReadDir(m.Temp)
	for _, e := range es {
		if strings.HasPrefix(e.Name(), "cloud-") && !strings.HasPrefix(e.Name(), mine) {
			os.RemoveAll(filepath.Join(m.Temp, e.Name()))
		}
	}
	return os.MkdirTemp(m.Temp, mine)
}

// reach prepares everything for a cloud. Nothing is sent yet.
func (m *Manager) reach(ctx context.Context, p Place, access map[string]string, meter *meterer) (r *rclone, err error) {
	k := cloudKind(p.Cloud)
	if k == nil {
		return nil, errors.New("this kind of cloud isn't known")
	}
	if err := k.check(access); err != nil {
		return nil, err
	}
	o := &rclone{m: meter, base: "far:" + p.Path}
	r = o
	defer func() {
		if err != nil { // r is nil then
			o.Close()
		}
	}()
	if r.dir, err = m.cloudDir(); err != nil {
		return nil, err
	}
	r.stop = append(r.stop, func() { os.RemoveAll(r.dir) })
	if r.p, err = newProxy(meter); err != nil {
		return nil, err
	}
	r.stop = append(r.stop, r.p.Close)
	if r.src, err = newSource(); err != nil {
		return nil, err
	}
	r.stop = append(r.stop, r.src.Close)
	at := "http://arknas:" + r.p.word + "@" + r.p.l.Addr().String()
	r.env = []string{"RCLONE_CONFIG=" + filepath.Join(r.dir, "rclone.conf"), "RCLONE_CACHE_DIR=" + filepath.Join(r.dir, "cache"), "HTTP_PROXY=" + at, "HTTPS_PROXY=" + at, "RCLONE_CONFIG_SRC_TYPE=http", "RCLONE_CONFIG_SRC_URL=" + r.src.url()}
	for _, f := range k.Fields {
		if f.Kind == "secret" && access[f.Name] != "" {
			r.hide = append(r.hide, access[f.Name])
		}
	}
	file := "[far]\n"
	set := func(k, v string) { r.env = append(r.env, "RCLONE_CONFIG_FAR_"+strings.ToUpper(k)+"="+v) }
	for k, v := range k.fixed {
		set(k, v)
	}
	if k.SignIn {
		// What rclone itself writes again is in its file: the access is renewed every hour.
		for _, n := range []string{"token", "drive_id", "drive_type"} {
			if v := access[n]; v != "" {
				file += n + " = " + v + "\n"
			}
		}
		file += "type = " + p.Cloud + "\n"
	} else {
		set("type", p.Cloud)
	}
	for _, f := range k.Fields {
		v := access[f.Name]
		if v == "" || f.ours {
			continue
		}
		if f.hidden {
			if v, err = r.obscure(ctx, v); err != nil {
				return nil, err
			}
		}
		set(f.Name, v)
	}
	if p.Cloud == "sftp" {
		port, _ := strconv.Atoi(access["port"])
		to := Place{Host: access["host"], Port: port}
		at, end, err := relay(ctx, to.addr(), meter)
		if err != nil {
			return nil, err
		}
		r.stop = append(r.stop, end)
		hosts := filepath.Join(r.dir, "known")
		if err := os.WriteFile(hosts, fmt.Appendf(nil, "[127.0.0.1]:%d %s\n", at, access["known"]), 0o600); err != nil {
			return nil, err
		}
		set("host", "127.0.0.1")
		set("port", strconv.Itoa(at))
		set("known_hosts_file", hosts)
		if access["pass"] == "" {
			if _, _, err := m.identity(); err != nil {
				return nil, err
			}
			set("key_file", filepath.Join(m.Secrets, "ssh", "id"))
		}
	}
	return r, os.WriteFile(filepath.Join(r.dir, "rclone.conf"), []byte(file), 0o600)
}

func (r *rclone) Close() {
	for _, f := range slices.Backward(r.stop) {
		f()
	}
}

// obscure turns a password into the form that rclone wants. It isn't safe, only harder to read.
func (r *rclone) obscure(ctx context.Context, v string) (string, error) {
	r.hide = append(r.hide, v)
	out := ""
	err := program(ctx, nil, strings.NewReader(v), func(l string) { out = l }, nil, "rclone", "obscure", "-")
	if err != nil || out == "" {
		return "", errors.New("the program rclone doesn't work on this server")
	}
	r.hide = append(r.hide, out)
	return out, nil
}

// data makes the folder in which everything is: encrypted, if there's a key.
func (r *rclone) data(ctx context.Context, at, key string) error {
	kind := "alias"
	if key != "" {
		kind = "crypt"
		v, err := r.obscure(ctx, key)
		if err != nil {
			return err
		}
		r.env = append(r.env, "RCLONE_CONFIG_DATA_PASSWORD="+v)
	}
	r.env = append(r.env, "RCLONE_CONFIG_DATA_TYPE="+kind, "RCLONE_CONFIG_DATA_REMOTE="+at)
	return nil
}

// do runs rclone.
func (r *rclone) do(ctx context.Context, in io.Reader, out func(string), a ...string) error {
	var words []string
	r.p.down.Store(nil)
	err := program(ctx, r.env, in, out, func(l string) {
		if len(words) < 50 {
			words = append(words, l)
		}
	}, "rclone", append(a, "--retries=1", "--low-level-retries=3", "--contimeout=20s", "--timeout=3m", "--log-level=ERROR", "--stats=0", "--use-mmap")...)
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if err == nil {
		return nil
	}
	return r.fault(code(err), words)
}

// has looks for one of several words.
func has(s string, words ...string) bool {
	return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(s, w) })
}

var logHead = regexp.MustCompile(`^\d{4}/\d\d/\d\d \d\d:\d\d:\d\d (?:ERROR|CRITICAL|NOTICE|Failed)[ :]*`)
var queries = regexp.MustCompile(`(https?://[^\s"?]+)\?[^\s"]*`)
var manySpaces = regexp.MustCompile(`\s+`)

// fault finds out what rclone means.
func (r *rclone) fault(n int, words []string) error {
	if d := r.p.down.Load(); d != nil {
		return errCloud{*d}
	}
	all := strings.ToLower(strings.Join(words, "\n"))
	last := ""
	for _, l := range words {
		if l = logHead.ReplaceAllString(l, ""); l != "" && (last == "" || strings.Contains(l, "Failed to")) && !strings.HasPrefix(l, "Attempt ") {
			last = l
		}
	}
	last = r.clean(last)
	switch {
	case has(all, "ratelimit", "rate limit", "too many requests", "queries per", "slowdown", "slow down"):
		return errCloud{"it asks us to be slower"}
	case has(all, "no space left", "insufficient storage", "insufficientstorage", "quotaexceeded", "quota exceeded", "quota_exceeded", "insufficient_space", "quotalimitreached", "cap exceeded", "not enough space", "out of space", "storage limit", "disk quota"):
		return errCloudFull
	case has(all, "x509:"):
		return errors.New("the certificate of the cloud can't be trusted, so nothing was sent: " + last)
	case has(all, "knownhosts: key mismatch", "knownhosts: key is unknown"):
		return errors.New("the other server has another key than the one you confirmed. If it was set up anew, confirm it again on the page Destinations. Otherwise somebody else may be answering in its place, so nothing was sent")
	case has(all, "connection refused", "connection reset", "no such host", "i/o timeout", "timed out", "deadline exceeded", "network is unreachable", "no route to host", "tls handshake", "unexpected eof", "bad gateway", "service unavailable", "gateway timeout", "server misbehaving", "ssh: handshake failed: eof", "connection lost", "internal server error", "internalerror"):
		return errCloud{last}
	case has(all, "accessdenied", "access denied", "invalidaccesskeyid", "signaturedoesnotmatch", "unauthorized", "forbidden", "bad_auth_token", "invalid_grant", "invalid_access_token", "permission denied", "unable to authenticate", "403 ", "401 ", "not authorized"):
		return errRefused{last}
	case n == 3 || n == 4:
		return errCloudNone
	}
	if last == "" {
		last = fmt.Sprintf("rclone ended with %d", n)
	}
	return errors.New(last)
}

// clean takes out what nobody should read.
func (r *rclone) clean(s string) string {
	s = queries.ReplaceAllString(s, "$1")
	for _, h := range r.hide {
		if len(h) > 3 {
			s = strings.ReplaceAll(s, h, "…")
			s = strings.ReplaceAll(s, url.QueryEscape(h), "…")
		}
	}
	s = strings.ReplaceAll(s, r.src.word, "…")
	s = strings.ReplaceAll(s, r.p.word, "…")
	s = manySpaces.ReplaceAllString(s, " ")
	if len(s) > 300 {
		s = strings.ToValidUTF8(s[:300], "") + "…"
	}
	return s
}

// list names what is in a folder there. One that isn't there is empty.
func (r *rclone) list(ctx context.Context, at string, more ...string) ([]string, error) {
	var out []string
	err := r.do(ctx, nil, func(l string) { out = append(out, l) }, append([]string{"lsf", at}, more...)...)
	if errors.Is(err, errCloudNone) {
		return nil, nil
	}
	return out, err
}

// torn tells whether an encrypted file itself ends too early, and not the connection: then it can
// be fetched as it is. rclone says the same in both cases.
func (r *rclone) torn(ctx context.Context, raw, name string, err error) bool {
	var net errCloud
	if !errors.As(err, &net) || !has(strings.ToLower(net.why), "unexpected eof") || ctx.Err() != nil {
		return false
	}
	there := ""
	if r.do(ctx, nil, func(l string) { there = l }, "cryptdecode", "--reverse", "data:", name) != nil {
		return false
	}
	_, there, ok := strings.Cut(there, "\t")
	if there = strings.TrimSpace(there); !ok || there == "" {
		return false
	}
	to := filepath.Join(r.dir, "torn")
	defer os.Remove(to)
	return r.do(ctx, nil, nil, "copyto", joinCloud(raw, there), to) == nil
}

// text reads a small file there.
func (r *rclone) text(ctx context.Context, at string) ([]byte, error) {
	to := filepath.Join(r.dir, "text")
	os.Remove(to)
	defer os.Remove(to)
	if err := r.do(ctx, nil, nil, "copyto", at, to); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(to)
	if os.IsNotExist(err) { // some clouds don't tell
		return nil, errCloudNone
	}
	return b, err
}

// names gives a list of files to rclone.
func (r *rclone) names(of []string) (string, error) {
	f := filepath.Join(r.dir, "names")
	return f, os.WriteFile(f, []byte(strings.Join(of, "\n")+"\n"), 0o600)
}

// remove deletes files there. Some may be gone already.
func (r *rclone) remove(ctx context.Context, at string, of []string) error {
	for part := range slices.Chunk(of, 5000) {
		f, err := r.names(part)
		if err != nil {
			return err
		}
		if err := r.do(ctx, nil, nil, "delete", at, "--files-from-raw="+f, "--no-traverse", "--checkers=16"); err != nil && !errors.Is(err, errCloudNone) {
			return err
		}
	}
	return nil
}

// --- The proxy ---

type proxy struct {
	l    net.Listener
	word string
	m    *meterer
	down atomic.Pointer[string] // the last time that nobody answered
	tr   *http.Transport
	s    *http.Server
}

// outside is the proxy that the owner set up for this server, if there is one.
func outside(q *http.Request) (*url.URL, error) {
	if t, ok := http.DefaultTransport.(*http.Transport); ok && t.Proxy != nil {
		return t.Proxy(q)
	}
	return nil, nil
}

func newProxy(m *meterer) (*proxy, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &proxy{l: l, word: word(), m: m}
	p.tr = &http.Transport{Proxy: outside, DialContext: p.dial, DisableCompression: true, ResponseHeaderTimeout: 5 * time.Minute, TLSHandshakeTimeout: 20 * time.Second, ExpectContinueTimeout: time.Second, MaxIdleConnsPerHost: 32}
	p.s = &http.Server{Handler: p, ReadHeaderTimeout: time.Minute}
	go p.s.Serve(l)
	return p, nil
}

func (p *proxy) Close() { p.s.Close(); p.tr.CloseIdleConnections() }

func (p *proxy) dial(ctx context.Context, n, to string) (net.Conn, error) {
	d := net.Dialer{Timeout: 20 * time.Second}
	c, err := d.DialContext(ctx, n, to)
	if err != nil {
		if ctx.Err() == nil {
			why := plainNet(err).Error()
			p.down.Store(&why)
		}
		return nil, err
	}
	return metered{c, p.m}, nil
}

func (p *proxy) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("arknas:"+p.word))
	if subtle.ConstantTimeCompare([]byte(q.Header.Get("Proxy-Authorization")), []byte(want)) != 1 {
		w.Header().Set("Proxy-Authenticate", "Basic")
		w.WriteHeader(http.StatusProxyAuthRequired)
		return
	}
	q.Header.Del("Proxy-Authorization")
	q.Header.Del("Proxy-Connection")
	if q.Method == http.MethodConnect {
		o, err := p.through(q.Context(), q.Host)
		if err != nil {
			http.Error(w, "nobody answers", http.StatusBadGateway)
			return
		}
		c, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			o.Close()
			return
		}
		if _, err := io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n"); err != nil {
			c.Close()
			o.Close()
			return
		}
		join(c, o)
		return
	}
	if q.URL.Host == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	q = q.Clone(q.Context())
	q.RequestURI = ""
	a, err := p.tr.RoundTrip(q)
	if err != nil {
		http.Error(w, "nobody answers", http.StatusBadGateway)
		return
	}
	defer a.Body.Close()
	for k, v := range a.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(a.StatusCode)
	if _, err := io.Copy(w, a.Body); err != nil {
		panic(http.ErrAbortHandler) // half an answer must not look like a whole one
	}
}

// through opens a way to a host, through the proxy of this server if there is one.
func (p *proxy) through(ctx context.Context, host string) (net.Conn, error) {
	u, err := outside(&http.Request{URL: &url.URL{Scheme: "https", Host: host}})
	if err != nil {
		return nil, err
	}
	if u == nil {
		return p.dial(ctx, "tcp", host)
	}
	at := u.Host
	if u.Port() == "" {
		at = net.JoinHostPort(u.Hostname(), map[bool]string{true: "443", false: "80"}[u.Scheme == "https"])
	}
	c, err := p.dial(ctx, "tcp", at)
	if err != nil {
		return nil, err
	}
	if u.Scheme == "https" {
		c = tls.Client(c, &tls.Config{ServerName: u.Hostname()})
	}
	q := &http.Request{Method: "CONNECT", URL: &url.URL{Opaque: host}, Host: host, Header: http.Header{}}
	if u.User != nil {
		pw, _ := u.User.Password()
		q.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(u.User.Username()+":"+pw)))
	}
	c.SetDeadline(time.Now().Add(30 * time.Second))
	if err = q.Write(c); err == nil {
		var a *http.Response
		if a, err = http.ReadResponse(bufio.NewReaderSize(c, 16), q); err == nil && a.StatusCode != 200 {
			err = errors.New("the proxy of this server answers " + a.Status)
		}
	}
	if err != nil {
		c.Close()
		why := err.Error()
		p.down.Store(&why)
		return nil, err
	}
	c.SetDeadline(time.Time{})
	return c, nil
}

// --- What is sent ---

// sum is the checksum of a piece of a file, which is also its name in the cloud.
type sum [sha256.Size]byte

func (s sum) String() string { return hex.EncodeToString(s[:]) }

// at is its place there.
func (s sum) at() string { h := s.String(); return h[:2] + "/" + h }

func parseSum(h string) (s sum, err error) {
	if n, err := hex.Decode(s[:], []byte(h)); err != nil || n != len(s) || len(h) != 2*len(s) {
		return s, fmt.Errorf("%q is no checksum", h)
	}
	return s, nil
}

func (s sum) MarshalText() ([]byte, error) { return []byte(s.String()), nil }
func (s *sum) UnmarshalText(b []byte) (err error) {
	*s, err = parseSum(string(b))
	return err
}

// piece says where one is read.
type piece struct {
	path    string
	from, n int64
}

// source gives pieces of files to rclone under the names of their checksums. While it does, it
// compares. If a file was changed meanwhile, the transfer breaks before its end, so nothing
// gets a name in the cloud that doesn't fit it.
type source struct {
	l      net.Listener
	s      *http.Server
	word   string
	mu     sync.Mutex
	now    map[sum]piece
	bad    map[sum]error
	served atomic.Int64
}

var errOther = errors.New("it was changed")

func newSource() (*source, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &source{l: l, word: word()}
	s.s = &http.Server{Handler: s, ReadHeaderTimeout: time.Minute}
	go s.s.Serve(l)
	return s, nil
}

func (s *source) Close()      { s.s.Close() }
func (s *source) url() string { return "http://" + s.l.Addr().String() + "/" + s.word + "/" }

func (s *source) set(now map[sum]piece) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now, s.bad = now, map[sum]error{}
	s.served.Store(0)
}

func (s *source) broken() map[sum]error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bad
}

func (s *source) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	at, ok := strings.CutPrefix(q.URL.Path, "/"+s.word+"/")
	if !ok {
		http.NotFound(w, q)
		return
	}
	if at == "" || strings.HasSuffix(at, "/") {
		w.Header().Set("Content-Type", "text/html")
		return
	}
	h, err := parseSum(path.Base(at))
	s.mu.Lock()
	p, ok := s.now[h]
	s.mu.Unlock()
	if err != nil || !ok {
		http.NotFound(w, q)
		return
	}
	if q.Header.Get("Range") != "" { // a part can't be compared
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	w.Header().Set("Content-Length", strconv.FormatInt(p.n, 10))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Last-Modified", time.Unix(1e9, 0).UTC().Format(http.TimeFormat)) // the time of a file is in the list only
	if q.Method == http.MethodHead {
		return
	}
	fail := func(err error) {
		s.mu.Lock()
		s.bad[h] = err
		s.mu.Unlock()
		panic(http.ErrAbortHandler)
	}
	f, err := readFile(p.path)
	if err != nil {
		fail(err)
	}
	defer f.Close()
	sha, buf := sha256.New(), make([]byte, 256<<10)
	for at := int64(0); at < p.n; {
		b := buf[:min(int64(len(buf)), p.n-at)]
		if n, err := f.ReadAt(b, p.from+at); n < len(b) {
			if err == io.EOF {
				err = errOther
			}
			fail(err)
		}
		sha.Write(b)
		if at += int64(len(b)); at == p.n && sum(sha.Sum(nil)) != h {
			fail(errOther)
		}
		if _, err := w.Write(b); err != nil {
			return
		}
		s.served.Add(int64(len(b)))
	}
}
