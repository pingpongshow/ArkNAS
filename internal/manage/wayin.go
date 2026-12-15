package manage

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/users"
)

// WayIn is for an owner who can't get into the pages any more. It only begins in the menu at the
// start, so it needs the server's own keyboard and screen. Whoever has those could also read the
// boot stick, so it opens nothing to them that was closed before.
type WayIn struct {
	Cmdline string // "/proc/cmdline"
	Run     string // a folder in memory
	// Show puts a text on the server's own screen. "" takes it away.
	Show func(text string)
	// At is the address of the pages, as the screen shows it.
	At func() string

	mu    sync.Mutex
	asked string // what was chosen in the menu
	code  string
	until time.Time
	said  string
}

const wayInFor = time.Hour

func (w *WayIn) used() string { return filepath.Join(w.Run, "way-in-used") }

// Begin looks at what was chosen. It makes a code if a password was forgotten.
func (w *WayIn) Begin(now time.Time) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	l, err := os.ReadFile(w.Cmdline)
	if err != nil {
		return err
	}
	for f := range strings.FieldsSeq(string(l)) {
		if v, ok := strings.CutPrefix(f, "arknas.help="); ok && !exists(w.used()) {
			w.asked = v
		}
	}
	if w.asked != "password" {
		return nil
	}
	f := filepath.Join(w.Run, "way-in-code")
	if i, err := os.Stat(f); err == nil { // only this service was started again
		b, err := os.ReadFile(f)
		if err != nil || len(b) != 10 {
			return errors.Join(err, errors.New("the code for a forgotten password can't be read"))
		}
		w.code, w.until = string(b), i.ModTime().Add(wayInFor)
	} else {
		c, err := newCode()
		if err != nil {
			return err
		}
		if err := os.WriteFile(f, []byte(c), 0o600); err != nil {
			return err
		}
		w.code, w.until = c, now.Add(wayInFor)
	}
	at := Usual.Screen()
	if w.At != nil {
		at = w.At()
	}
	w.say("Open  " + at + "  in a browser, and choose \"Forgotten your password?\".\nThe code for a new password is  " + w.code[:5] + "-" + w.code[5:] + "\nIt works once, and for one hour.\n\n")
	return nil
}

func (w *WayIn) say(s string) {
	if s != w.said {
		w.said = s
		w.Show(s)
	}
}

// Open says whether somebody may choose a new password with the code now.
func (w *WayIn) Open(now time.Time) bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.open(now)
}

func (w *WayIn) open(now time.Time) bool { return w.code != "" && now.Before(w.until) }

func (w *WayIn) right(code string, now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.open(now) && sameCode(code, w.code)
}

// end makes sure that it works only once, also if this service is started again.
func (w *WayIn) end() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := os.WriteFile(w.used(), nil, 0o600); err != nil {
		return err
	}
	os.Remove(filepath.Join(w.Run, "way-in-code"))
	w.asked, w.code = "", ""
	w.say("")
	return nil
}

// Forgotten is a new password for an administrator.
type Forgotten struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	Password string `json:"password"`
}

func (s *Server) forgotten(w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	var x Forgotten
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	if !s.Way.Open(time.Now()) {
		return nil, rest.Fail(http.StatusConflict, "refused", "this has to be chosen in the menu at the server's start")
	}
	if err := s.Keeper.Guess(client(q), func() bool { return s.Way.right(x.Code, time.Now()) }); err != nil {
		return nil, err
	}
	m, err := s.Setup.People()
	if err != nil {
		return nil, err
	}
	l, names := m.List(), []string{}
	for _, u := range l {
		if u.Role == users.Admin {
			names = append(names, u.Name)
		}
	}
	if !slices.Contains(names, x.Name) { // whoever knows the code may know them
		return nil, rest.Invalid("%q isn't an administrator here. Those are: %s", x.Name, strings.Join(names, ", "))
	}
	if x.Password == "" {
		return nil, rest.Invalid("choose a password")
	}
	var p api.People
	if err := s.api.Do("PUT", "/users/"+escape(x.Name), api.Person{Password: x.Password}, &p); err != nil {
		return nil, from(err)
	}
	if err := s.Way.end(); err != nil {
		return nil, err
	}
	i := slices.IndexFunc(l, func(u users.User) bool { return u.Name == x.Name })
	if s.Keeper.Second(l[i].Number) { // the telephone with it may be what got lost
		if err := s.Keeper.Without(l[i].Number); err != nil {
			return nil, err
		}
	}
	if s.Notices != nil {
		s.Notices.Once(notify.Fact{Key: "way in " + time.Now().Format(time.RFC3339), Level: notify.Warning, Title: x.Name + " has a new password", Text: "It was chosen with a code from the server's own screen. The second factor is off.", Do: "If it wasn't you, somebody was at the server", Page: "/users"})
	}
	return s.enter(w, q, Login{Name: x.Name, Password: x.Password})
}

// WayTick does the rest: a code that is too old goes away, and settings of the network that lock
// the owner out are put back, which can be undone as any other reset.
func (s *Server) WayTick(now time.Time) {
	w := s.Way
	if w == nil {
		return
	}
	w.mu.Lock()
	asked, old := w.asked, w.code != "" && !w.open(now)
	w.mu.Unlock()
	if old {
		if err := w.end(); err != nil {
			log.Print(err)
		}
	}
	if asked != "network" {
		return
	}
	err := func() error {
		if exists(s.Setup.Failed) {
			return errors.New("the settings couldn't be read from the boot stick, so they aren't changed")
		}
		if l := s.stops(false); len(l) > 0 {
			return errors.New(strings.Join(l, ". "))
		}
		tmp, err := s.mixed("", []string{"network", "firewall"})
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		return s.replace(tmp, "Resetting: Network and Firewall", stays, true)
	}()
	text := "The network and the firewall are as after installing now. The server restarts.\n\n"
	if err == nil {
		err = w.end()
	}
	if err != nil {
		text = fmt.Sprintf("The network can't be reset yet. %s.\nIt's tried again every few seconds.\n\n", capital(err.Error()))
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.say(strings.ReplaceAll(text, "\\", "/"))
}

const letters = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ" // 32 without those that look alike

func newCode() (string, error) {
	r := make([]byte, 10)
	if _, err := rand.Read(r); err != nil {
		return "", err
	}
	for i := range r {
		r[i] = letters[r[i]&31]
	}
	return string(r), nil
}

func sameCode(typed, code string) bool {
	return subtle.ConstantTimeCompare([]byte(plain(typed)), []byte(code)) == 1
}

// plain forgives how a code is typed.
func plain(s string) string {
	return strings.ToUpper(strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == ' ' || r == '\r' || r == '\n' || r == '\t' || r == 0xFEFF }), ""))
}
