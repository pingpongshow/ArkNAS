// Package users keeps the people who may use shares over the network or the server's pages.
// They get the same numbers as on an Unraid system, so that files keep their owners in both
// directions. Nobody of them can sign in to the system below.
package users

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/md4"
)

const (
	First  = 1000     // the number of the first person, as on Unraid
	Last   = 59999    // above, systemd takes numbers for itself
	Guest  = 99       // who a guest is, and who owns files that belong to nobody in particular
	Group  = 100      // everybody is in this group, and files in shares belong to it
	Nobody = "shared" // the name of Guest here. On Unraid it's "nobody", which is another one in Debian
)

// User is one person.
type User struct {
	Name    string `toml:"name" json:"name"`
	Number  int    `toml:"number" json:"number"`
	Comment string `toml:"comment" json:"comment"`
	// Role is "admin", who may do everything, "viewer", who may look at everything, or
	// "share", who has nothing to do with the server's pages.
	Role     string `toml:"role,omitempty" json:"role"`
	Password bool   `toml:"-" json:"password"` // has one. Without it, nobody can use this name
	Shares   bool   `toml:"-" json:"shares"`   // the password is also good for shares
}

// Roles in the order of what they may do.
const (
	Share  = "share"
	Viewer = "viewer"
	Admin  = "admin"
)

// secret is kept in another file, which is never part of a report. Anybody who has the
// Windows hash can connect as that person, so it's worth as much as the password.
type secret struct {
	Windows string `toml:"windows"` // what Windows' way of signing in needs
	Web     string `toml:"web"`     // for our own pages, and much harder to guess from
}

// Manager changes the people.
type Manager struct {
	Dir     string       // where the files are kept
	Persist func() error // copies them to the boot stick
	// Apply makes the system know these people. It may be nil.
	Apply func([]Account) error

	mu    sync.Mutex
	next  int // numbers are never used again, or a new person would own a former one's files
	least int // characters of a password for the pages; 0 is Short
	all   []User
	keys  map[string]secret
}

// Account is what the system has to know about a person.
type Account struct {
	User
	Login string // the name in the system, if the person's own name is taken there
	Hash  string // the Windows hash, or ""
}

// Refusal says why a wish isn't possible.
type Refusal struct{ Why string }

func (r *Refusal) Error() string { return r.Why }

func no(f string, a ...any) error { return &Refusal{fmt.Sprintf(f, a...)} }

type people struct {
	Schema int    `toml:"schema"`
	Next   int    `toml:"next_number"`
	Least  int    `toml:"least_password,omitzero"` // 0 is Short
	Users  []User `toml:"user"`
}

type secrets struct {
	Schema int               `toml:"schema"`
	Users  map[string]secret `toml:"user"`
}

var named = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`)

// never are names that mean something to Samba or to people.
var never = []string{"root", "nobody", "guest", "administrator", "admin", Nobody, "users", "everyone"}

func valid(name string) error {
	switch {
	case !named.MatchString(name) || strings.HasSuffix(name, "."):
		return no("%q can't be a user's name. Use small letters, digits, and - _ .", name)
	case slices.Contains(never, name):
		return no("%q is used by the system itself", name)
	}
	return nil
}

func decode(file string, into any) error {
	b, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	m, err := toml.Decode(string(b), into)
	if err != nil {
		// The text of the mistake may show what is in the file.
		return fmt.Errorf("%s can't be read", filepath.Base(file))
	}
	if u := m.Undecoded(); len(u) > 0 {
		return fmt.Errorf("%s: %q isn't a setting", filepath.Base(file), u[0].String())
	}
	return nil
}

// Load reads the files. With a mistake in them, nobody is known.
func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.all, m.keys, m.next, m.least = nil, map[string]secret{}, First, 0
	p, s := people{Schema: 1, Next: First}, secrets{Schema: 1}
	if err := errors.Join(decode(filepath.Join(m.Dir, "users.toml"), &p), decode(filepath.Join(m.Dir, "passwords.toml"), &s)); err != nil {
		return err
	}
	if p.Schema != 1 || s.Schema != 1 {
		return errors.New("the users' settings are from another version")
	}
	seen := map[int]bool{}
	for _, u := range p.Users {
		if err := valid(u.Name); err != nil {
			return fmt.Errorf("users.toml: %w", err)
		}
		if u.Number < First || u.Number > Last || seen[u.Number] || slices.ContainsFunc(m.all, func(x User) bool { return x.Name == u.Name }) {
			m.all = nil
			return fmt.Errorf("users.toml: the name or number of %s is there twice, or can't be used", u.Name)
		}
		if u.Role != "" && u.Role != Viewer && u.Role != Admin {
			m.all = nil
			return fmt.Errorf("users.toml: %q isn't a role", u.Role)
		}
		seen[u.Number] = true
		p.Next = max(p.Next, u.Number+1)
		m.all = append(m.all, u)
	}
	m.next = max(First, p.Next)
	if p.Least >= Fewest && p.Least <= Most {
		m.least = p.Least
	}
	if s.Users != nil {
		m.keys = s.Users
	}
	return m.apply()
}

// Accounts is everybody, for the system.
func (m *Manager) Accounts() []Account {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.accounts()
}

func (m *Manager) accounts() []Account {
	out := []Account{}
	for _, u := range m.all {
		k := m.keys[u.Name]
		h := k.Windows
		u.Password, u.Shares = h != "" || k.Web != "", h != ""
		if u.Role == "" {
			u.Role = Share
		}
		out = append(out, Account{User: u, Login: u.Name, Hash: h})
	}
	return out
}

func (m *Manager) apply() error {
	if m.Apply == nil {
		return nil
	}
	return m.Apply(m.accounts())
}

// List is everybody.
func (m *Manager) List() []User {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []User{}
	for _, a := range m.accounts() {
		out = append(out, a.User)
	}
	return out
}

func (m *Manager) Has(name string) bool {
	return slices.ContainsFunc(m.List(), func(u User) bool { return u.Name == name })
}

// Change is what becomes different. What isn't given stays as it was.
type Change struct {
	Comment  *string
	Password string
	Role     string
	// Shares says whether the password is also good for shares. If nobody says, it is for a
	// person who only uses shares. It isn't for the others, because what Windows' way of
	// signing in needs is easy to guess a password from, and it's on the boot stick.
	Shares *bool
}

// Short is how many characters the password of someone who uses the pages must have, unless
// an administrator chose another number between Fewest and Most.
const (
	Short  = 8
	Fewest = 4
	Most   = 64
)

// Least is how many characters a password for the pages must have now.
func (m *Manager) Least() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.leastNow()
}

func (m *Manager) leastNow() int {
	if m.least == 0 {
		return Short
	}
	return m.least
}

// SetLeast changes it. Passwords that are shorter stay good until they're changed.
func (m *Manager) SetLeast(n int) error {
	if n < Fewest || n > Most {
		return no("the minimum password length must be %d to %d", Fewest, Most)
	}
	return m.change(func() error {
		m.least = n
		if n == Short {
			m.least = 0
		}
		return nil
	})
}

// Set makes a person or changes them.
func (m *Manager) Set(name string, c Change) error {
	if err := valid(name); err != nil {
		return err
	}
	if c.Comment != nil && (strings.ContainsAny(*c.Comment, ":\n\r") || len(*c.Comment) > 200) {
		return no("the comment can't have more than one line, or a colon")
	}
	if c.Role != "" && c.Role != Share && c.Role != Viewer && c.Role != Admin {
		return no("%q isn't a role. There are %s, %s and %s", c.Role, Admin, Viewer, Share)
	}
	var k *secret
	if c.Password != "" {
		s, err := hash(c.Password)
		if err != nil {
			return err
		}
		k = &s
	}
	return m.change(func() error {
		i := slices.IndexFunc(m.all, func(u User) bool { return u.Name == name })
		if i < 0 {
			if m.next > Last {
				return no("there are no numbers left for another user")
			}
			m.all = append(m.all, User{Name: name, Number: m.next})
			m.next++
			i = len(m.all) - 1
		}
		u, old := &m.all[i], m.keys[name]
		was := *u
		if c.Comment != nil {
			u.Comment = *c.Comment
		}
		if c.Role != "" {
			u.Role = c.Role
		}
		if u.Role == Share {
			u.Role = "" // as in older files
		}
		pages, now := u.Role != "", old
		if k != nil {
			if pages && utf8.RuneCountInString(c.Password) < m.leastNow() {
				return no("the password must have at least %d characters", m.leastNow())
			}
			now = *k
			if c.Shares == nil && (pages && old.Windows == "" || !pages && old.Web != "" && old.Windows == "" && was.Role == "") {
				now.Windows = ""
			}
		} else if pages && was.Role == "" {
			return no("give %s a new password of at least %d characters together with the role", name, m.leastNow())
		}
		if c.Shares != nil && !*c.Shares {
			now.Windows = ""
		} else if c.Shares != nil && now.Windows == "" {
			return no("give the password again, so that it can be used for shares too")
		}
		if was.Role == Admin && u.Role != Admin {
			if err := m.another(name); err != nil {
				return err
			}
		}
		if now != (secret{}) {
			m.keys[name] = now
		}
		return nil
	})
}

// another makes sure that someone else can still look after the server.
func (m *Manager) another(than string) error {
	for _, u := range m.all {
		if u.Name != than && u.Role == Admin && m.keys[u.Name].Web != "" {
			return nil
		}
	}
	return no("%s is the only administrator. Make someone else one first", than)
}

// Person finds someone by name. The stamp is another one after every change of the password.
func (m *Manager) Person(name string) (u User, stamp string, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.accounts() {
		if a.Name == name {
			k := m.keys[name]
			h := sha256.Sum256([]byte("stamp\x00" + k.Web + "\x00" + k.Windows))
			return a.User, hex.EncodeToString(h[:8]), true
		}
	}
	return u, "", false
}

// Remove forgets a person. Their files stay, with their number.
func (m *Manager) Remove(name string) error {
	return m.change(func() error {
		n := len(m.all)
		if slices.ContainsFunc(m.all, func(u User) bool { return u.Name == name && u.Role == Admin }) {
			if err := m.another(name); err != nil {
				return err
			}
		}
		m.all = slices.DeleteFunc(m.all, func(u User) bool { return u.Name == name })
		if len(m.all) == n {
			return no("there is no user %q", name)
		}
		delete(m.keys, name)
		return nil
	})
}

// change does something to the people, and saves it. If that fails, nothing has changed.
func (m *Manager) change(do func() error) (err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	all, next, least, keys := slices.Clone(m.all), m.next, m.least, map[string]secret{}
	for n, k := range m.keys {
		keys[n] = k
	}
	if err = do(); err == nil {
		err = m.save()
	}
	if err != nil {
		m.all, m.next, m.least, m.keys = all, next, least, keys
		return err
	}
	return m.apply()
}

func (m *Manager) save() (err error) {
	files := []struct {
		name string
		v    any
	}{{"users.toml", people{1, m.next, m.least, m.all}}, {"passwords.toml", secrets{1, m.keys}}}
	var undo []func() error
	defer func() {
		for _, u := range undo {
			if err != nil {
				err = errors.Join(err, u())
			}
		}
	}()
	for _, f := range files {
		var b bytes.Buffer
		if err := toml.NewEncoder(&b).Encode(f.v); err != nil {
			return err
		}
		at := filepath.Join(m.Dir, f.name)
		old, had := os.ReadFile(at)
		undo = append(undo, func() error {
			if had != nil {
				return os.Remove(at)
			}
			return replace(at, old)
		})
		if err := replace(at, b.Bytes()); err != nil {
			return err
		}
	}
	if m.Persist == nil {
		return nil
	}
	return m.Persist()
}

func replace(file string, b []byte) error {
	tmp := file + ".new"
	os.Remove(tmp)
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// ---- passwords

// NT is the hash that Windows' way of signing in is made of.
func NT(password string) string {
	h := md4.New()
	for _, c := range utf16.Encode([]rune(password)) {
		h.Write([]byte{byte(c), byte(c >> 8)})
	}
	return strings.ToUpper(hex.EncodeToString(h.Sum(nil)))
}

func hash(password string) (s secret, err error) {
	if !utf8.ValidString(password) || strings.ContainsAny(password, "\x00\r\n") || len(password) > 512 {
		return s, no("that can't be a password")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return s, err
	}
	k := argon2.IDKey([]byte(password), salt, 3, 64*1024, 2, 32)
	e := base64.RawStdEncoding.EncodeToString
	return secret{NT(password), "$argon2id$v=19$m=65536,t=3,p=2$" + e(salt) + "$" + e(k)}, nil
}

// Check reports whether it's the person's password.
func (m *Manager) Check(name, password string) bool {
	m.mu.Lock()
	k := m.keys[name]
	m.mu.Unlock()
	p := strings.Split(k.Web, "$")
	if len(p) != 6 || p[1] != "argon2id" {
		return k.Windows != "" && subtle.ConstantTimeCompare([]byte(k.Windows), []byte(NT(password))) == 1
	}
	var mem, t uint32
	var par uint8
	if _, err := fmt.Sscanf(p[3], "m=%d,t=%d,p=%d", &mem, &t, &par); err != nil || t == 0 || par == 0 {
		return false
	}
	salt, e1 := base64.RawStdEncoding.DecodeString(p[4])
	want, e2 := base64.RawStdEncoding.DecodeString(p[5])
	if e1 != nil || e2 != nil || len(want) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare(want, argon2.IDKey([]byte(password), salt, t, mem, par, uint32(len(want)))) == 1
}

// ---- from an Unraid system

// Offer is who an Unraid system knows.
type Offer struct {
	Users []User   `json:"users"`
	Notes []string `json:"notes"`

	keys map[string]secret
}

var hashed = regexp.MustCompile(`^[0-9A-Fa-f]{32}$`)

// FromUnraid reads the people in a copy of an Unraid config folder. Their passwords for
// shares go on working. Those for Unraid's own pages aren't needed, because only its
// administrator can open them.
func FromUnraid(dir string) (*Offer, error) {
	if _, err := os.Stat(filepath.Join(dir, "config")); err == nil {
		dir = filepath.Join(dir, "config")
	}
	b, err := os.ReadFile(filepath.Join(dir, "passwd"))
	if os.IsNotExist(err) {
		return nil, fmt.Errorf("%s has no users of an Unraid system", dir)
	} else if err != nil {
		return nil, err
	}
	o := &Offer{Users: []User{}, Notes: []string{}, keys: map[string]secret{}}
	sums := map[string]string{}
	s, err := os.ReadFile(filepath.Join(dir, "smbpasswd"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, l := range lines(s) { // name:number:LM hash:NT hash:[flags]:LCT-time:
		if f := strings.Split(l, ":"); len(f) >= 5 && hashed.MatchString(f[3]) && !strings.Contains(f[4], "D") && !strings.Contains(f[4], "N") {
			sums[f[0]] = strings.ToUpper(f[3])
		}
	}
	for _, l := range lines(b) { // name:x:number:group:comment:home:shell
		f := strings.Split(l, ":")
		if len(f) < 7 {
			continue
		}
		n, err := strconv.Atoi(f[2])
		if err != nil || n < First || n >= 65534 {
			continue // the system's own
		}
		if err := valid(f[0]); err != nil || n > Last {
			if err == nil {
				err = errors.New("its number is too high")
			}
			o.Notes = append(o.Notes, f[0]+": left out, because "+err.Error())
			continue
		}
		u := User{Name: f[0], Number: n, Role: Share, Comment: strings.TrimRight(f[4], ",")}
		if h := sums[f[0]]; h != "" {
			u.Password, u.Shares, o.keys[f[0]] = true, true, secret{Windows: h}
		} else {
			o.Notes = append(o.Notes, f[0]+": has no password for shares. Please give them a new one")
		}
		o.Users = append(o.Users, u)
	}
	return o, nil
}

func lines(b []byte) []string {
	return strings.FieldsFunc(string(b), func(r rune) bool { return r == '\n' || r == '\r' })
}

// Import takes the people of an Unraid system. Those who are here already stay as they are.
func (m *Manager) Import(o *Offer) (notes []string, err error) {
	err = m.change(func() error {
		for _, u := range o.Users {
			if slices.ContainsFunc(m.all, func(x User) bool { return x.Name == u.Name }) {
				notes = append(notes, u.Name+": is a user here already, who stays the same")
				continue
			}
			if i := slices.IndexFunc(m.all, func(x User) bool { return x.Number == u.Number }); i >= 0 {
				notes = append(notes, fmt.Sprintf("%s: left out, because the number %d belongs to %s here, who would own the files", u.Name, u.Number, m.all[i].Name))
				continue
			}
			m.all = append(m.all, User{Name: u.Name, Number: u.Number, Comment: strings.NewReplacer(":", " ", "\n", " ").Replace(u.Comment)})
			m.next = max(m.next, u.Number+1)
			if k, ok := o.keys[u.Name]; ok {
				m.keys[u.Name] = k
			}
		}
		return nil
	})
	return notes, err
}

// Waste takes as long as checking a password does.
func Waste(password string) {
	argon2.IDKey([]byte(password), []byte("nobody has this."), 3, 64*1024, 2, 32)
}
