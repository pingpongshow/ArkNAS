// Package extra loads packages that aren't in the system itself, such as Nvidia's driver. A
// package is a signed filesystem for one kernel. It's checked, copied to memory and opened
// there, so that it holds up no pool, and nobody can change it after the check.
package extra

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"arrayinspect/internal/bundle"
)

// magic begins a package's file. After it come the length of the signed description, the
// description, and the filesystem.
const magic = "ARKNASP1"

// Pack writes a package.
func Pack(w io.Writer, signed []byte, content io.Reader) error {
	b := binary.BigEndian.AppendUint32([]byte(magic), uint32(len(signed)))
	if _, err := w.Write(append(b, signed...)); err != nil {
		return err
	}
	_, err := io.Copy(w, content)
	return err
}

// Unpack checks the beginning of a package. The filesystem comes next from r.
func Unpack(r io.Reader, t bundle.Trust) (p bundle.Package, head []byte, err error) {
	b := make([]byte, len(magic)+4)
	if _, err := io.ReadFull(r, b); err != nil || string(b[:len(magic)]) != magic {
		return p, nil, errors.New("this isn't a package for ArkNAS")
	}
	n := binary.BigEndian.Uint32(b[len(magic):])
	if n > 64<<10 {
		return p, nil, errors.New("this isn't a package for ArkNAS")
	}
	s := make([]byte, n)
	if _, err := io.ReadFull(r, s); err != nil {
		return p, nil, errors.New("the package is incomplete")
	}
	p, err = bundle.VerifyPackage(s, t)
	return p, append(b, s...), err
}

// content copies the filesystem, and checks it on the way.
func content(w io.Writer, r io.Reader, p bundle.Package) error {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(r, p.Size+1))
	if err != nil {
		return err
	}
	if n != p.Size || hex.EncodeToString(h.Sum(nil)) != p.SHA256 {
		return errors.New("the package is damaged")
	}
	return nil
}

// Host is the running system.
type Host interface {
	Kernel() string
	// Open makes a checked filesystem usable, and Close ends that.
	Open(p bundle.Package, file string) error
	Close(p bundle.Package) error
	// Place is a folder that stays, on a share. It can't be used as long as storage is closed.
	Place() (string, error)
	// Cards are the numbers of the cards in this computer that such a package is for.
	Cards() []string
}

// A keeper is a host whose place doesn't stay by itself: it's told what has to be kept.
type keeper interface {
	Save(file string) error
	Clear() error
}

// Ahead is the package for the system that starts next.
type Ahead struct {
	Kernel string `json:"kernel"`
	State  string `json:"state"` // "working", "ready" or "failed"
	Why    string `json:"why,omitempty"`
}

// View is for the pages.
type View struct {
	Kernel  string          `json:"kernel"`
	Package *bundle.Package `json:"package,omitempty"` // what is installed
	State   string          `json:"state"`             // "none", "held" in safe mode, "waiting", "working", "loaded", "other" for another kernel, or "failed"
	Why     string          `json:"why,omitempty"`
	From    string          `json:"from"`             // where packages come from, or nothing
	Choice  string          `json:"choice"`           // the versions that may be fetched: "" for any, or such as "580"
	Auto    bool            `json:"auto"`             // a newer one is fetched by itself, and not only told
	Offers  []Seen          `json:"offers"`           // newest first, as far as they are known
	Usual   string          `json:"usual,omitempty"`  // the version that is recommended for this computer
	Newest  string          `json:"newest,omitempty"` // the newest one that fits
	Newer   string          `json:"newer,omitempty"`  // a newer one that fits the choice
	Loaded  string          `json:"loaded,omitempty"` // the version that is used now
	Ahead   *Ahead          `json:"ahead,omitempty"`  // for the system that starts next
	// Nouveau are the cards that the free driver has although this one is installed, such as
	// "0000:01:00.0". It isn't loaded after the next restart.
	Nouveau []string `json:"nouveau,omitempty"`
	Folder  string   `json:"folder,omitempty"` // where its files are kept
}

// Nvidia is the name of the package with the driver for graphics cards.
const Nvidia = "nvidia"

// Seen is an offer, and whether it's for this computer.
type Seen struct {
	Offer
	Fits bool   `json:"fits"`
	Why  string `json:"why,omitempty"` // why it doesn't fit
}

// Manager keeps one package.
type Manager struct {
	Name    string // such as "nvidia"
	What    string // such as "the driver for graphics cards"
	Run     string // "/run/arknas/extra"
	File    string // "extra.toml"
	Persist func() error
	Trust   func() (bundle.Trust, error)
	Host    Host
	From    func() string
	Client  *http.Client
	Log     func(string)
	Safe    bool // nothing is loaded this time
	// Away is for Nvidia's driver: the free one isn't loaded while it's installed.
	Away *Away

	mu     sync.Mutex
	now    *bundle.Package // loaded
	seen   *bundle.Package // installed, as far as it's known
	state  string
	why    string
	next   time.Time
	asked  time.Time
	missed int // how often the address couldn't be reached, one after the other
	asleep time.Duration
	swap   bool // what is loaded isn't what is installed
	choice string
	auto   bool
	list   []Offer
	ahead  *Ahead
	busy   bool
}

func (m *Manager) be(state, why string) {
	if why != m.why && why != "" && m.Log != nil {
		m.Log(m.What + ": " + why)
	}
	m.state, m.why = state, why
}

// View says how it is.
func (m *Manager) View() View {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := View{Kernel: m.Host.Kernel(), Package: m.seen, State: m.state, Why: m.why, From: m.From(), Choice: m.choice, Auto: m.auto, Offers: []Seen{}}
	if d, err := m.Host.Place(); err == nil {
		v.Folder = d
	}
	cards := m.Host.Cards()
	for _, o := range m.list {
		x := Seen{o, o.knows(cards), ""}
		if !x.Fits {
			x.Why = "It doesn't know this card"
		}
		x.Devices = nil // long, and nobody reads it
		v.Offers = append(v.Offers, x)
	}
	if o, err := pick(m.list, "", cards); err == nil {
		v.Usual = o.Version
	}
	if o, err := pick(m.list, Newest, cards); err == nil {
		v.Newest = o.Version
	}
	if m.now != nil {
		v.Loaded = m.now.Version
	}
	if m.ahead != nil {
		a := *m.ahead
		v.Ahead = &a
	}
	if m.seen != nil && len(m.list) > 0 {
		if o, err := pick(m.list, m.choice, cards); err == nil && compare(o.Version, m.seen.Version) > 0 {
			v.Newer = o.Version
		}
	}
	if v.State == "" {
		v.State = "none"
	}
	if m.Away != nil && m.seen != nil {
		v.Nouveau = Held(m.Away.Sys)
	}
	return v
}

// Loaded says whether it can be used.
func (m *Manager) Loaded() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.now != nil
}

// Coming says whether an installed package is still to be loaded, as at the start of the server.
// Containers that need it wait for it then, instead of failing.
func (m *Manager) Coming() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.now != nil || m.Safe || m.state == "failed" || m.state == "other" || m.state == "held" {
		return false
	}
	f, err := m.file(m.Host.Kernel())
	if err != nil {
		return false
	}
	l, _ := filepath.Glob(filepath.Join(filepath.Dir(f), m.Name+"-*.pkg"))
	return len(l) > 0
}

func (m *Manager) file(kernel string) (string, error) {
	d, err := m.Host.Place()
	return filepath.Join(d, m.Name+"-"+kernel+".pkg"), err
}

// Tick loads what is installed as soon as storage is open. It's called every few seconds.
func (m *Manager) Tick() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Safe {
		m.be("held", "")
		return
	}
	if m.state == "working" {
		return
	}
	m.tick()
}

func (m *Manager) tick() {
	if m.now != nil && m.swap && m.Host.Close(*m.now) == nil {
		m.now, m.swap, m.next = nil, false, time.Time{}
	}
	if m.now != nil || time.Now().Before(m.next) {
		return
	}
	f, err := m.file(m.Host.Kernel())
	if err != nil {
		if m.seen != nil {
			m.be("waiting", err.Error())
		}
		return
	}
	if _, err := os.Stat(f); os.IsNotExist(err) {
		if l, _ := filepath.Glob(filepath.Join(filepath.Dir(f), m.Name+"-*.pkg")); len(l) > 0 { // the system was changed
			f = l[len(l)-1]
		}
	}
	if _, err := os.Stat(f); os.IsNotExist(err) {
		m.seen = nil
		m.away(false)
		m.be("none", "")
		return
	}
	m.away(true)
	if err := m.load(f); err != nil {
		if m.state != "other" && exists(f+".old") && os.Rename(f+".old", f) == nil { // the one before still works
			why := fmt.Sprintf("Version %s can't be used, so the one before is used again: %v", m.seen.Version, err)
			if err := errors.Join(m.save(f), m.load(f)); err == nil {
				m.be("loaded", why)
				return
			}
		}
		m.asleep = min(max(2*m.asleep, time.Minute), time.Hour)
		m.next = time.Now().Add(m.asleep)
		if m.state != "other" {
			m.be("failed", err.Error())
		}
		return
	}
	m.asleep = 0
	os.Remove(f + ".old")
	m.be("loaded", "")
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func (m *Manager) save(f string) error {
	if k, ok := m.Host.(keeper); ok {
		return k.Save(f)
	}
	return nil
}

var errKernel = errors.New("the package is for another version of the system")

// load checks the file and opens it. m.mu must be held.
func (m *Manager) load(file string) error {
	t, err := m.Trust()
	if err != nil {
		return err
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	p, _, err := Unpack(f, t)
	if err != nil {
		return err
	}
	if p.Name != m.Name {
		return errors.New("this is another package")
	}
	m.seen = &p
	if p.Kernel != m.Host.Kernel() {
		m.be("other", fmt.Sprintf("it's for the kernel %s, and %s is running", p.Kernel, m.Host.Kernel()))
		return errKernel
	}
	if err := os.MkdirAll(m.Run, 0o755); err != nil {
		return err
	}
	to := filepath.Join(m.Run, m.Name+".squashfs")
	os.Remove(to)
	w, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	err = content(w, f, p)
	if err = errors.Join(err, w.Close()); err == nil {
		err = m.Host.Open(p, to)
	}
	if err != nil {
		os.Remove(to)
		return err
	}
	m.now = &p
	return nil
}

// Install takes a package for the running system.
func (m *Manager) Install(r io.Reader) error { return m.install(r, m.Host.Kernel()) }

func (m *Manager) install(r io.Reader, kernel string) error {
	t, err := m.Trust()
	if err != nil {
		return err
	}
	p, head, err := Unpack(r, t)
	if err != nil {
		return err
	}
	if p.Name != m.Name {
		return errors.New("this is another package")
	}
	if p.Kernel != kernel {
		return fmt.Errorf("this package is for the kernel %s, and %s is running. Each version of ArkNAS has its own", p.Kernel, kernel)
	}
	m.mu.Lock()
	if m.state == "working" {
		m.mu.Unlock()
		return errors.New("a package is being installed already")
	}
	was, why, loaded := m.state, m.why, m.now != nil
	m.be("working", "")
	m.mu.Unlock()
	err = func() error {
		f, err := m.file(kernel)
		if err != nil {
			return err
		}
		w, err := os.OpenFile(f+".new", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		defer os.Remove(f + ".new")
		if _, err = w.Write(head); err == nil {
			err = content(w, r, p)
		}
		if err == nil {
			err = w.Sync()
		}
		if err = errors.Join(err, w.Close()); err != nil {
			return err
		}
		if err := m.save(f + ".new"); err != nil {
			return err
		}
		if loaded && kernel == m.Host.Kernel() { // it comes back if the new one doesn't work
			os.Rename(f, f+".old")
		}
		if err := os.Rename(f+".new", f); err != nil {
			return err
		}
		m.keep(filepath.Dir(f), m.Host.Kernel(), kernel)
		return nil
	}()
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.be(was, why)
		return err
	}
	m.away(true)
	if kernel != m.Host.Kernel() { // for later
		m.be(was, why)
		return nil
	}
	m.seen, m.next, m.asleep = &p, time.Time{}, 0
	if !loaded {
		m.be("waiting", "")
		if !m.Safe {
			m.tick()
		}
		return nil
	}
	// What is used can't be changed under its programs.
	m.swap = true
	m.be("loaded", "The new version is used as soon as nothing needs the present one, and at the latest after a restart of the server")
	m.tick()
	return nil
}

// quiet is the try without an answer that is written down, about 15 minutes after the first.
const quiet = 5

// Refresh looks once a day whether there is a newer one, and gets a fitting one by itself if
// the system was updated. It returns at once.
func (m *Manager) Refresh(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Safe || m.busy || m.From() == "" || m.state == "working" || m.seen == nil && m.state != "other" || time.Since(m.asked) < 24*time.Hour {
		return
	}
	m.asked, m.busy = time.Now(), true
	do := m.Look
	if m.state == "other" {
		do = m.Fetch
	} else if m.auto {
		do = func(ctx context.Context) error {
			if err := m.Look(ctx); err != nil || m.View().Newer == "" {
				return err
			}
			return m.Fetch(ctx)
		}
	}
	go func() {
		err := do(ctx)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.busy = false
		var net *url.Error
		if errors.As(err, &net) { // there was no answer at all, such as right after the start
			m.missed++
		} else {
			m.missed = 0
		}
		if err != nil && !errors.Is(err, errNothing) {
			again := time.Hour
			if m.missed > 0 {
				again = min(again, time.Minute<<min(m.missed-1, 6))
			}
			if m.state == "other" {
				again = min(again, 2*time.Minute)
			}
			m.asked = time.Now().Add(again - 24*time.Hour)
		}
		if m.missed > 0 && m.missed < quiet { // nothing is wrong yet
			return
		}
		if err != nil && m.Log != nil {
			m.Log(m.What + ": " + err.Error())
		}
	}()
}

// Remove deletes it. What is loaded stays until the server is restarted.
func (m *Manager) Remove() error {
	f, err := m.file(m.Host.Kernel())
	if err != nil {
		return err
	}
	if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
		return err
	}
	os.Remove(f + ".old")
	if k, ok := m.Host.(keeper); ok {
		if err := k.Clear(); err != nil {
			return err
		}
	}
	m.keep(filepath.Dir(f))
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seen, m.ahead = nil, nil
	m.away(false)
	if m.now == nil {
		m.be("none", "")
		return nil
	}
	if err := m.Host.Close(*m.now); err != nil {
		m.swap = true
		m.be("loaded", "It's gone as soon as nothing needs it, and at the latest after a restart of the server")
		return nil
	}
	m.now = nil
	m.be("none", "")
	return nil
}

// pkg makes a package in memory, for tests.
func pkg(p bundle.Package, sign func(bundle.Package) ([]byte, error), fs []byte) ([]byte, error) {
	h := sha256.Sum256(fs)
	p.Size, p.SHA256 = int64(len(fs)), hex.EncodeToString(h[:])
	s, err := sign(p)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	err = Pack(&b, s, bytes.NewReader(fs))
	return b.Bytes(), err
}
