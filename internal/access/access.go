// Package access decides who may do what with the server's pages: signing in, sessions,
// second factors, tokens for programs, and delays after wrong attempts. It runs in the
// privileged service, so that the part that talks to the network never decides it.
package access

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/rest"
	"arrayinspect/internal/users"
)

// Groups are the parts of the server for which rights are given separately.
var Groups = []string{"system", "storage", "shares", "users", "docker", "vms", "network", "settings", "backup"}

// Who is someone who has proved who they are.
type Who struct {
	Name    string
	Number  int
	Role    string
	Session string   // its ID, or "" for a token
	Token   string   // its ID, or ""
	Can     []string // what a token may do, such as "storage:read"
	Local   bool     // root on the server itself
}

// May says whether someone may look at a part of the server, or change it.
func (w Who) May(group string, change bool) bool {
	switch {
	case w.Local:
		return true
	case w.Role == users.Viewer && change || w.Role != users.Viewer && w.Role != users.Admin:
		return false
	case w.Token == "":
		return true
	}
	return slices.Contains(w.Can, group+":change") || !change && slices.Contains(w.Can, group+":read")
}

// Keeper knows everybody's sessions and tokens.
type Keeper struct {
	File    string // "/etc/arknas/access.toml": second factors and tokens
	Run     string // a folder in memory, so that sessions outlive a restart of the service
	People  func() (*users.Manager, error)
	Persist func() error
	Idle    time.Duration // after this time without a request, a session ends
	Now     func() time.Time

	mu       sync.Mutex
	saved    saved
	sessions []*session
	waits    map[string]*wait
	places   map[string]bool // from where people signed in: name, zero byte, address
	used     map[string]use  // when a token was used last
	noted    time.Time       // when that was written last
	dirty    time.Time       // when the sessions were written last
	stored   time.Time       // when they were last put on the stick
	queue    map[string]int  // who waits for that
	checks   chan struct{}   // checking a password needs much memory, so only a few at once
}

// Longest is the age that no session reaches.
const Longest = 30 * 24 * time.Hour

type saved struct {
	Schema  int               `toml:"schema"`
	Seconds map[string]second `toml:"second_factor"` // by the user's number, which nobody else ever gets
	Tokens  []Token           `toml:"token"`
	Off     bool              `toml:"programs_off,omitempty"` // no token opens anything
}

type second struct {
	Secret   string   `toml:"secret"`
	Recovery []string `toml:"recovery"` // hashes of codes that work once
	Last     int64    `toml:"last"`     // the last code used, which can't be used again
}

// Token lets a program do some things without a password.
type Token struct {
	ID      string    `toml:"id" json:"id"`
	Name    string    `toml:"name" json:"name"`
	Says    string    `toml:"description,omitempty" json:"description,omitempty"`
	Number  int       `toml:"user" json:"-"`
	User    string    `toml:"-" json:"user"`
	Can     []string  `toml:"can" json:"can"`
	Created time.Time `toml:"created" json:"created"`
	Expires time.Time `toml:"expires" json:"expires"`
	Used    time.Time `toml:"-" json:"used,omitzero"`  // since the server started
	From    string    `toml:"-" json:"from,omitempty"` // the address from which it was used then
	Hash    string    `toml:"hash" json:"-"`
}

type session struct {
	Hash   string
	ID     string
	Name   string
	Number int
	Stamp  string
	Began  time.Time
	Seen   time.Time
	From   string
	With   string
}

// Session is what people get to see of one.
type Session struct {
	ID    string    `json:"id"`
	User  string    `json:"user"`
	Began time.Time `json:"began"`
	Seen  time.Time `json:"seen"`
	From  string    `json:"from"`
	With  string    `json:"with"` // the browser
	This  bool      `json:"this"`
}

func secretText() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // without good random numbers nothing is safe
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func sum(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func short(hash string) string { return hash[:12] }

// Load reads what was saved. With a mistake in the file, second factors can't be checked, so
// nobody with one gets in, rather than everybody.
func (k *Keeper) Load() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.Now == nil {
		k.Now = time.Now
	}
	k.queue = map[string]int{}
	k.waits, k.used, k.checks = map[string]*wait{}, map[string]use{}, make(chan struct{}, 2)
	if b, err := os.ReadFile(filepath.Join(k.Run, "sessions")); err == nil {
		json.Unmarshal(b, &k.sessions) // or everybody signs in again
	} else if b, err := os.ReadFile(k.kept()); err == nil { // the computer was started again
		json.Unmarshal(b, &k.sessions)
		k.stored = k.Now()
	}
	if b, err := os.ReadFile(filepath.Join(k.Run, "keys-used")); err == nil {
		json.Unmarshal(b, &k.used)
	}
	if k.used == nil {
		k.used = map[string]use{}
	}
	k.saved = saved{Schema: 1}
	b, err := os.ReadFile(k.File)
	if err == nil {
		var m toml.MetaData
		if m, err = toml.Decode(string(b), &k.saved); err != nil || k.saved.Schema != 1 || len(m.Undecoded()) > 0 {
			err = fmt.Errorf("%s can't be read", filepath.Base(k.File)) // its text may show a secret
			k.saved = saved{}
		}
	} else if os.IsNotExist(err) {
		err = nil
	}
	if k.saved.Seconds == nil {
		k.saved.Seconds = map[string]second{}
	}
	return err
}

var errBroken = errors.New("access.toml can't be read, so second factors can't be checked. Repair or remove the file on the server itself")

// change does something to what is saved. If saving fails, nothing has changed.
func (k *Keeper) change(do func(*saved) error) error {
	if k.saved.Schema != 1 {
		return errBroken
	}
	n := saved{Schema: 1, Seconds: map[string]second{}, Tokens: slices.Clone(k.saved.Tokens), Off: k.saved.Off}
	for i, s := range k.saved.Seconds {
		n.Seconds[i] = s
	}
	if err := do(&n); err != nil {
		return err
	}
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).Encode(n); err != nil {
		return err
	}
	old, had := os.ReadFile(k.File)
	if err := replace(k.File, b.Bytes()); err != nil {
		return err
	}
	if k.Persist != nil {
		if err := k.Persist(); err != nil {
			if had == nil {
				return errors.Join(err, replace(k.File, old))
			}
			return errors.Join(err, os.Remove(k.File))
		}
	}
	k.saved = n
	return nil
}

func replace(file string, b []byte) error {
	tmp := file + ".new"
	os.Remove(tmp)
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// keep writes the sessions to memory, where only root can read them. They hold no secrets
// that open a session, only hashes of them.
func (k *Keeper) keep() {
	k.dirty = k.Now()
	if b, err := json.Marshal(k.sessions); err == nil {
		replace(filepath.Join(k.Run, "sessions"), b)
	}
}

// storeEvery is how often sessions in use are put on the stick, so that they outlive a
// restart of the computer. A sign-in, a sign-out and the shutdown put them there at once.
const storeEvery = time.Hour

// SessionsFile holds the sessions on the stick, beside the second factors. It's passing state:
// backups of the settings leave it out, so that restoring one never brings back old sign-ins.
const SessionsFile = "sessions.json"

// kept is where the sessions are on the stick.
func (k *Keeper) kept() string {
	if k.File == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(k.File), SessionsFile)
}

// store puts the sessions on the stick. The stick is written in the background.
func (k *Keeper) store() {
	k.keep()
	if k.kept() == "" {
		return
	}
	k.stored = k.Now()
	b, err := json.Marshal(k.sessions)
	if err != nil || replace(k.kept(), b) != nil || k.Persist == nil {
		return
	}
	go k.Persist()
}

// Flush puts the sessions on the stick now, and waits for it. It's for the shutdown.
func (k *Keeper) Flush() error {
	k.mu.Lock()
	k.sweep()
	k.keep()
	b, err := json.Marshal(k.sessions)
	k.mu.Unlock()
	if err != nil || k.kept() == "" {
		return err
	}
	if err := replace(k.kept(), b); err != nil || k.Persist == nil {
		return err
	}
	return k.Persist()
}

// ---- delays

// wait slows down guessing. It counts for an address and for a name, so that a stranger
// can't lock out the owner, who comes from elsewhere, for longer than a short while.
type wait struct {
	wrong int
	until time.Time
}

// near is an address, or for the newer kind the network that it's in. Everybody has many
// billions of those to themselves.
func near(from string) string {
	if a, err := netip.ParseAddr(from); err == nil && a.Is6() && !a.Is4In6() {
		if p, err := a.WithZone("").Prefix(64); err == nil {
			return p.String()
		}
	}
	return from
}

// known says whether somebody signed in as this person from the same place before. Guesses
// from there are still slowed down, by what counts for the address.
func (k *Keeper) known(name, from string) bool {
	at := near(from)
	return k.places[name+"\x00"+at] || slices.ContainsFunc(k.sessions, func(s *session) bool { return s.Name == name && near(s.From) == at })
}

func (k *Keeper) slow(from, name string) error {
	now := k.Now()
	for _, key := range []string{"a " + near(from), "n " + name} {
		// Or a stranger who never stops guessing would keep the owner out as long as they like.
		if key[0] == 'n' && k.known(name, from) {
			continue
		}
		if w := k.waits[key]; w != nil && now.Before(w.until) {
			return rest.Fail(http.StatusTooManyRequests, "slow", "too many wrong attempts. Try again in %d seconds", int(w.until.Sub(now).Seconds())+1)
		}
	}
	return nil
}

func (k *Keeper) wrong(from, name string) {
	now := k.Now()
	for key, w := range k.waits {
		if now.Sub(w.until) > time.Hour {
			delete(k.waits, key)
		}
	}
	if len(k.waits) > 10000 {
		k.waits = map[string]*wait{}
	}
	for _, x := range []struct {
		key  string
		free int
		most time.Duration
	}{{"a " + near(from), 3, 5 * time.Minute}, {"n " + name, 10, 30 * time.Second}} {
		w := k.waits[x.key]
		if w == nil {
			w = &wait{}
			k.waits[x.key] = w
		}
		w.wrong++
		w.until = now
		if n := w.wrong - x.free; n > 0 {
			w.until = now.Add(min(time.Second<<min(n, 20), x.most))
		}
	}
}

// ---- signing in

// Trial is an attempt to sign in.
type Trial struct {
	Name, Password, Code string
	From, With           string
}

var (
	errSign   = rest.Fail(http.StatusUnauthorized, "sign-in", "the name or password is wrong")
	errSecond = rest.Fail(http.StatusUnauthorized, "second", "a code from your authenticator app is needed too")
)

// SignIn opens a session. The text it returns is what the browser keeps.
func (k *Keeper) SignIn(t Trial) (string, Who, error) {
	if len(t.Password) > 1000 || len(t.Name) > 100 || len(t.Code) > 100 {
		return "", Who{}, errSign
	}
	u, stamp, err := k.prove(t.Name, t.Password, t.From)
	if err != nil {
		return "", Who{}, err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.factor(u, t.Code, t.From); err != nil {
		return "", Who{}, err
	}
	delete(k.waits, "a "+near(t.From))
	delete(k.waits, "n "+t.Name)
	if k.places == nil || len(k.places) > 1000 {
		k.places = map[string]bool{}
	}
	k.places[u.Name+"\x00"+near(t.From)] = true
	text, now := secretText(), k.Now()
	s := &session{Hash: sum(text), ID: short(sum("id" + text)), Name: u.Name, Number: u.Number, Stamp: stamp, Began: now, Seen: now, From: t.From, With: cut(t.With, 200)}
	k.sweep()
	k.sessions = append(k.sessions, s)
	k.store()
	return text, Who{Name: u.Name, Number: u.Number, Role: u.Role, Session: s.ID}, nil
}

func cut(s string, n int) string { return strings.ToValidUTF8(s[:min(len(s), n)], "") }

// prove checks a name and password. Everything that is wrong gives the same answer and takes
// about the same time, or strangers could find out who has an account.
func (k *Keeper) prove(name, password, from string) (u users.User, stamp string, err error) {
	k.mu.Lock()
	err = k.slow(from, name)
	k.mu.Unlock()
	if err != nil {
		return u, "", err
	}
	m, err := k.People()
	if err != nil {
		return u, "", err
	}
	// Others wait here. Somebody who sends many attempts at once mustn't get around the delay,
	// nor keep everybody else out.
	at := near(from)
	k.mu.Lock()
	if k.queue[at] >= 4 || k.queue[""] >= 40 {
		k.mu.Unlock()
		return u, "", rest.Fail(http.StatusTooManyRequests, "slow", "too many attempts at once. Try again in a moment")
	}
	k.queue[at]++
	k.queue[""]++
	k.mu.Unlock()
	k.checks <- struct{}{}
	defer func() {
		<-k.checks
		k.mu.Lock()
		defer k.mu.Unlock()
		k.queue[""]--
		if k.queue[at]--; k.queue[at] == 0 {
			delete(k.queue, at)
		}
	}()
	k.mu.Lock()
	err = k.slow(from, name)
	k.mu.Unlock()
	if err != nil {
		return u, "", err
	}
	right := m.Check(name, password)
	if u, _, ok := m.Person(name); !ok || !u.Password {
		users.Waste(password)
	}
	u, stamp, _ = m.Person(name)
	if !right || u.Role != users.Admin && u.Role != users.Viewer {
		k.mu.Lock()
		defer k.mu.Unlock()
		k.wrong(from, name)
		return u, "", errSign
	}
	return u, stamp, nil
}

// factor checks the second one, if this person has set it up.
func (k *Keeper) factor(u users.User, code, from string) error {
	if k.saved.Schema != 1 {
		return errBroken
	}
	id := fmt.Sprint(u.Number)
	s, ok := k.saved.Seconds[id]
	if !ok {
		return nil
	}
	if code = strings.ToUpper(strings.Join(strings.FieldsFunc(code, func(r rune) bool { return r == ' ' || r == '-' }), "")); code == "" {
		return errSecond
	}
	if err := k.slow(from, u.Name); err != nil {
		return err
	}
	if step := matches(s.Secret, code, k.Now()); step > s.Last {
		return k.change(func(n *saved) error { s.Last = step; n.Seconds[id] = s; return nil })
	}
	if i := slices.Index(s.Recovery, sum(code)); i >= 0 {
		return k.change(func(n *saved) error {
			s.Recovery = slices.Delete(slices.Clone(s.Recovery), i, i+1)
			n.Seconds[id] = s
			return nil
		})
	}
	k.wrong(from, u.Name)
	return rest.Fail(http.StatusUnauthorized, "second", "this code isn't right, or it was used already")
}

// SetIdle changes how long a session lasts without a request.
func (k *Keeper) SetIdle(d time.Duration) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.Idle = d
}

// sweep removes sessions that have ended.
func (k *Keeper) sweep() {
	now := k.Now()
	k.sessions = slices.DeleteFunc(k.sessions, func(s *session) bool {
		return now.Sub(s.Seen) > k.Idle || now.Sub(s.Began) > Longest || s.Seen.Sub(now) > time.Hour
	})
}

var errNone = rest.Fail(http.StatusUnauthorized, "sign-in", "please sign in")

// Session finds out who sent a request, from what their browser keeps. Someone who was
// removed or got another password or role isn't let in any more, however that happened.
func (k *Keeper) Session(text string) (Who, error) {
	if text == "" {
		return Who{}, errNone
	}
	h := sum(text)
	m, err := k.People()
	if err != nil {
		return Who{}, err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.sweep()
	i := slices.IndexFunc(k.sessions, func(s *session) bool { return subtle.ConstantTimeCompare([]byte(s.Hash), []byte(h)) == 1 })
	if i < 0 {
		return Who{}, errNone
	}
	s := k.sessions[i]
	u, stamp, ok := m.Person(s.Name)
	if !ok || u.Number != s.Number || stamp != s.Stamp || u.Role != users.Admin && u.Role != users.Viewer {
		k.sessions = slices.Delete(k.sessions, i, i+1)
		k.keep()
		return Who{}, errNone
	}
	s.Seen = k.Now()
	if s.Seen.Sub(k.stored) > storeEvery {
		k.store()
	} else if s.Seen.Sub(k.dirty) > time.Minute {
		k.keep()
	}
	return Who{Name: u.Name, Number: u.Number, Role: u.Role, Session: s.ID}, nil
}

// Sessions are someone's own, and for an administrator everybody's.
func (k *Keeper) Sessions(w Who) []Session {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.sweep()
	out := []Session{}
	for _, s := range k.sessions {
		if s.Number == w.Number || w.Role == users.Admin || w.Local {
			out = append(out, Session{s.ID, s.Name, s.Began, s.Seen, s.From, s.With, s.ID == w.Session})
		}
	}
	return out
}

// End ends a session.
func (k *Keeper) End(w Who, id string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	n := len(k.sessions)
	k.sessions = slices.DeleteFunc(k.sessions, func(s *session) bool {
		return s.ID == id && (s.Number == w.Number || w.Role == users.Admin || w.Local)
	})
	if len(k.sessions) == n {
		return rest.Fail(http.StatusNotFound, "unknown", "there is no such session")
	}
	k.store()
	return nil
}

// Renew lets a session go on after its owner has changed their own password. All their
// others have ended by that.
func (k *Keeper) Renew(w Who) {
	m, err := k.People()
	if err != nil {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, s := range k.sessions {
		if s.ID == w.Session {
			_, s.Stamp, _ = m.Person(w.Name)
		}
	}
	k.keep()
}

// Again checks the password of someone who is signed in already, before something that
// nobody should be able to do at a computer that was left alone.
func (k *Keeper) Again(w Who, password, from string) error {
	if w.Local {
		return nil
	}
	_, _, err := k.prove(w.Name, password, from)
	if errors.Is(err, errSign) {
		return rest.Fail(http.StatusForbidden, "forbidden", "the password is wrong")
	}
	return err
}

// Proof is as Again, for what can do most harm: somebody with a second factor gives that too.
func (k *Keeper) Proof(w Who, password, code, from string) error {
	if w.Local {
		return nil
	}
	if err := k.Again(w, password, from); err != nil {
		return err
	}
	u, _, err := k.prove(w.Name, password, from)
	if err != nil {
		return err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.factor(u, code, from)
}

// ---- second factors

// Begin makes a secret for an authenticator app. It isn't used before Finish.
func (k *Keeper) Begin(w Who, server string) (secret, uri string) {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	secret = base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)
	return secret, address(secret, w.Name, server)
}

// Finish starts using a secret once a code shows that the app has it. It returns codes for
// the day on which the phone is lost.
func (k *Keeper) Finish(w Who, secret, code string) ([]string, error) {
	step := matches(secret, strings.ReplaceAll(code, " ", ""), k.Now())
	if step == 0 {
		return nil, rest.Invalid("this code isn't right. Check that the clocks of the server and the phone agree")
	}
	var codes, hashes []string
	for range 10 {
		b := make([]byte, 10)
		if _, err := rand.Read(b); err != nil {
			panic(err)
		}
		c := base32.StdEncoding.EncodeToString(b)
		codes, hashes = append(codes, c[:4]+"-"+c[4:8]+"-"+c[8:12]+"-"+c[12:]), append(hashes, sum(c))
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	return codes, k.change(func(n *saved) error {
		n.Seconds[fmt.Sprint(w.Number)] = second{Secret: secret, Recovery: hashes, Last: step}
		return nil
	})
}

// Second says whether someone has a second factor.
func (k *Keeper) Second(number int) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	_, ok := k.saved.Seconds[fmt.Sprint(number)]
	return ok
}

// Without ends a second factor.
func (k *Keeper) Without(number int) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.change(func(n *saved) error { delete(n.Seconds, fmt.Sprint(number)); return nil })
}

// ---- tokens

// Prefix makes a token easy to recognise, for people and for programs that look for
// secrets in the wrong places.
const Prefix = "arknas_"

// use is the last time that a token was used.
type use struct {
	At   time.Time `json:"at"`
	From string    `json:"from"`
}

// Wish is what a token is for, and what it may do.
type Wish struct {
	Name    string
	Says    string
	Can     []string
	Expires time.Time
}

func (x *Wish) valid(now time.Time) error {
	odd := func(r rune) bool { return r < ' ' }
	if x.Name = strings.TrimSpace(x.Name); x.Name == "" || len(x.Name) > 60 || strings.ContainsFunc(x.Name, odd) {
		return rest.Invalid("a token needs a name of up to 60 characters, which says what it's for")
	}
	if x.Says = strings.TrimSpace(x.Says); len(x.Says) > 300 || strings.ContainsFunc(x.Says, odd) {
		return rest.Invalid("the description of a token can have 300 characters in one line")
	}
	if len(x.Can) == 0 {
		return rest.Invalid("say what the token may do, such as storage:read")
	}
	for _, c := range x.Can {
		g, what, _ := strings.Cut(c, ":")
		if !slices.Contains(Groups, g) || what != "read" && what != "change" {
			return rest.Invalid("%q isn't a right. There are read and change for %s", c, strings.Join(Groups, ", "))
		}
		if g == "users" && what == "change" {
			return rest.Invalid("a token can't change users, because it could make itself an administrator")
		}
	}
	if x.Expires.Before(now) || x.Expires.Sub(now) > 366*24*time.Hour {
		return rest.Invalid("a token has to end within a year")
	}
	x.Can, x.Expires = slices.Compact(slices.Sorted(slices.Values(x.Can))), x.Expires.UTC().Truncate(time.Second)
	return nil
}

// NewToken makes a token. The text is shown once and isn't kept.
func (k *Keeper) NewToken(w Who, x Wish) (string, Token, error) {
	now := k.Now()
	if err := x.valid(now); err != nil {
		return "", Token{}, err
	}
	text := Prefix + secretText()
	t := Token{ID: short(sum("id" + text)), Name: x.Name, Says: x.Says, Number: w.Number, User: w.Name, Can: x.Can, Created: now.UTC().Truncate(time.Second), Expires: x.Expires, Hash: sum(text)}
	k.mu.Lock()
	defer k.mu.Unlock()
	return text, t, k.change(func(n *saved) error {
		if len(n.Tokens) >= 100 {
			return rest.Fail(http.StatusConflict, "refused", "there are 100 tokens already. Remove one first")
		}
		n.Tokens = append(n.Tokens, t)
		return nil
	})
}

// More says whether a token could do something with a wish that it can't now, or for longer.
func (t Token) More(x Wish) bool {
	return x.Expires.After(t.Expires.Add(time.Minute)) || slices.ContainsFunc(x.Can, func(c string) bool {
		g, what, _ := strings.Cut(c, ":")
		return !slices.Contains(t.Can, g+":change") && (what != "read" || !slices.Contains(t.Can, c))
	})
}

// ChangeToken changes one without a new text. sure is asked for a proof if it would be able
// to do more than before. Nobody changes another person's token, because it acts for them.
func (k *Keeper) ChangeToken(w Who, id string, x Wish, sure func() error) error {
	if err := x.valid(k.Now()); err != nil {
		return err
	}
	k.mu.Lock()
	i := slices.IndexFunc(k.saved.Tokens, func(t Token) bool { return t.ID == id && t.Number == w.Number })
	more := i >= 0 && k.saved.Tokens[i].More(x)
	k.mu.Unlock()
	if i < 0 {
		return rest.Fail(http.StatusNotFound, "unknown", "there is no such token of yours")
	}
	if more {
		if err := sure(); err != nil {
			return err
		}
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.change(func(n *saved) error {
		for i := range n.Tokens {
			if t := &n.Tokens[i]; t.ID == id && t.Number == w.Number {
				if !more && t.More(x) {
					break // somebody else changed it meanwhile
				}
				t.Name, t.Says, t.Can, t.Expires = x.Name, x.Says, x.Can, x.Expires
				return nil
			}
		}
		return rest.Fail(http.StatusNotFound, "unknown", "this token was changed or removed meanwhile")
	})
}

// Programs says whether tokens open anything, and SetPrograms changes that.
func (k *Keeper) Programs() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return !k.saved.Off
}

// SetPrograms lets programs in, or no more.
func (k *Keeper) SetPrograms(on bool) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.change(func(n *saved) error { n.Off = !on; return nil })
}

// Token finds out which program sent a request. It may never do more than its owner.
func (k *Keeper) Token(text, from string) (Who, error) {
	h := sum(text)
	m, err := k.People()
	if err != nil {
		return Who{}, err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.saved.Off {
		return Who{}, rest.Fail(http.StatusForbidden, "forbidden", "programs can't use this server, because the API is switched off")
	}
	now := k.Now()
	for _, t := range k.saved.Tokens {
		if subtle.ConstantTimeCompare([]byte(t.Hash), []byte(h)) != 1 || !now.Before(t.Expires) {
			continue
		}
		for _, u := range m.List() {
			if u.Number == t.Number && (u.Role == users.Admin || u.Role == users.Viewer) {
				k.used[t.ID] = use{now.UTC(), from}
				if now.Sub(k.noted).Abs() > time.Minute {
					k.noted = now
					if b, err := json.Marshal(k.used); err == nil {
						replace(filepath.Join(k.Run, "keys-used"), b)
					}
				}
				return Who{Name: u.Name, Number: u.Number, Role: u.Role, Token: t.ID, Can: t.Can}, nil
			}
		}
	}
	return Who{}, rest.Fail(http.StatusUnauthorized, "sign-in", "this token isn't valid, or isn't any more")
}

// Tokens are someone's own, and for an administrator everybody's. Those of people who
// aren't here any more are left out, because they're worth nothing.
func (k *Keeper) Tokens(w Who) ([]Token, error) {
	m, err := k.People()
	if err != nil {
		return nil, err
	}
	names := map[int]string{}
	for _, u := range m.List() {
		names[u.Number] = u.Name
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	out := []Token{}
	for _, t := range k.saved.Tokens {
		if t.User = names[t.Number]; t.User != "" && (t.Number == w.Number || w.Role == users.Admin || w.Local) {
			t.Used, t.From = k.used[t.ID].At, k.used[t.ID].From
			out = append(out, t)
		}
	}
	return out, nil
}

// DropToken ends one.
func (k *Keeper) DropToken(w Who, id string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.change(func(n *saved) error {
		was := len(n.Tokens)
		n.Tokens = slices.DeleteFunc(n.Tokens, func(t Token) bool {
			return t.ID == id && (t.Number == w.Number || w.Role == users.Admin || w.Local)
		})
		if len(n.Tokens) == was {
			return rest.Fail(http.StatusNotFound, "unknown", "there is no such token")
		}
		return nil
	})
}

// Guess counts a wrong attempt at something else, such as the code for a forgotten
// password, and says whether one may be made now.
func (k *Keeper) Guess(from string, right func() bool) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.slow(from, "\x00setup"); err != nil {
		return err
	}
	if !right() {
		k.wrong(from, "\x00setup")
		return rest.Fail(http.StatusForbidden, "forbidden", "this isn't the code that the server shows on its screen")
	}
	return nil
}
