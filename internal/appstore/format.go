package appstore

import (
	"cmp"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"arrayinspect/internal/docker"
)

// appEntry is a single container of the list: its description, and what only the list knows.
type appEntry struct {
	docker.App
	// User is who the program runs as, such as "1000:1000". It becomes --user.
	User string `toml:"user"`
	// Ranges are many ports in a row. Each becomes a port of its own, so that it's checked as
	// the others are.
	Ranges []Range `toml:"port_ranges"`
	// Home gives it an address of its own in the server's network at home, for a program that
	// has to answer on ports such as 80 there, or that other devices look for in the network.
	Home bool `toml:"home"`
}

// Range is a row of ports, the same outside and inside.
type Range struct {
	First    int    `toml:"first"`
	Last     int    `toml:"last"`
	Protocol string `toml:"protocol"`
	Title    string `toml:"title"`
}

// mostInRange is how many ports a row may have. Docker starts a helper for each.
const mostInRange = 256

// File is one that a program finds in its own folder when it's installed, if it isn't there
// yet. Path is below that folder.
type File struct {
	Path  string `toml:"path" json:"path"`
	Text  string `toml:"text" json:"-"`
	Owner string `toml:"owner,omitempty" json:"owner,omitempty"` // such as "1000:1000"
	// Mode is one of Modes, such as "0600" for a key or "0755" for a script. It's "0644" if
	// nothing is said.
	Mode string `toml:"mode,omitempty" json:"mode,omitempty"`
}

// Modes are those a file may have: nobody else may write it, and it gives no other rights.
var Modes = []string{"0600", "0640", "0644", "0700", "0750", "0755"}

// perm is a file's mode.
func (f File) perm() os.FileMode {
	if f.Mode == "" {
		return 0o644
	}
	n, _ := strconv.ParseUint(f.Mode, 8, 32)
	return os.FileMode(n)
}

// mostFile is how large one may be.
const mostFile = 64 << 10

// A secret is {secret}, or of a set form: {secret:hex64}, {secret:len32}, {secret:digits6},
// {secret:base64:32} or {secret:base64url:32} (as many bytes). #name makes it the same
// wherever it stands in one program, such as {secret:hex64#key}. Keys have parts, such as
// {secret#key.public}; see keyParts. A part that is locked names the secret that is its password,
// as in {secret#cert.p12:pass}.
var secretMark = regexp.MustCompile(`\{secret(?::([a-z0-9]+(?::[A-Za-z0-9.-]+)?))?(?:#([A-Za-z0-9_-]+)(?:\.([a-z0-9]+)(?::([A-Za-z0-9_-]+))?)?)?\}`)

// placeholder is what looks like one, known or not.
var placeholder = regexp.MustCompile(`\{[a-z][a-z0-9]*(?:[:#][A-Za-z0-9:#._-]*)?\}`)

// unknown says whether a text has a placeholder that isn't filled, leaving out hashes, which
// are made when the program is installed.
func unknown(s string) bool { return placeholder.MatchString(hashMark.ReplaceAllString(s, "")) }

var secretForm = regexp.MustCompile(`^(?:(hex|len|digits)([0-9]+)|(base64|base64url):([0-9]+))$`)

// makeSecret makes one of the form.
func makeSecret(form string) (string, error) {
	if form == "" {
		return rand.Text(), nil
	}
	if kind(form) != "" {
		return makeKey(form)
	}
	m := secretForm.FindStringSubmatch(form)
	if m == nil {
		return "", fmt.Errorf("{secret:%s} isn't a form that can be made", form)
	}
	kind, n := m[1]+m[3], m[2]+m[4]
	size, _ := strconv.Atoi(n)
	limits := map[string][2]int{"hex": {16, 256}, "len": {12, 256}, "digits": {4, 32}, "base64": {16, 128}, "base64url": {16, 128}}[kind]
	if size < limits[0] || size > limits[1] {
		return "", fmt.Errorf("{secret:%s} has to be of %d to %d", form, limits[0], limits[1])
	}
	switch kind {
	case "hex":
		b := make([]byte, (size+1)/2)
		rand.Read(b)
		return hex.EncodeToString(b)[:size], nil
	case "base64", "base64url":
		b := make([]byte, size)
		rand.Read(b)
		if kind == "base64" {
			return base64.StdEncoding.EncodeToString(b), nil
		}
		return base64.URLEncoding.EncodeToString(b), nil
	}
	letters := "0123456789"
	if kind == "len" {
		letters += "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	}
	out := make([]byte, size)
	for i := range out {
		k, err := rand.Int(rand.Reader, big.NewInt(int64(len(letters))))
		if err != nil {
			return "", err
		}
		out[i] = letters[k.Int64()]
	}
	return string(out), nil
}

// secrets fills in the secrets of one program. Those with a name are the same each time, and
// can be given beforehand, such as those of a version that is installed already.
type secrets struct {
	named map[string]string
	forms map[string]string // of those with a name, if it's said once
	parts map[string]string // made from them, such as "key.cert", so that each is made once
	// dry makes keys up without the work, for a program that is only looked at.
	dry bool
	err error
}

func (s *secrets) fill(text string) string {
	return secretMark.ReplaceAllStringFunc(text, func(m string) string {
		p := secretMark.FindStringSubmatch(m)
		form := p[1]
		if form == "" {
			form = s.forms[p[2]]
		}
		v, ok := s.named[p[2]]
		if !ok || p[2] == "" {
			var err error
			if s.dry && kind(form) != "" {
				v = "(" + form + ")"
			} else if v, err = makeSecret(form); err != nil {
				s.err = errors.Join(s.err, err)
				return ""
			}
			if p[2] != "" {
				s.named[p[2]] = v
				if form != "" {
					if s.forms == nil {
						s.forms = map[string]string{}
					}
					s.forms[p[2]] = form
				}
			}
		}
		if p[3] == "" {
			return v
		}
		if s.dry {
			return "(" + form + "." + p[3] + ")"
		}
		k := p[2] + "." + p[3]
		if x, ok := s.parts[k]; ok {
			return x
		}
		var x string
		var err error
		if p[3] == "p12" {
			cert := s.fill("{secret#" + p[2] + ".cert}")
			x, err = p12(v, cert, s.value(p[4]))
		} else {
			x, err = keyPart(form, v, p[3])
		}
		if err != nil {
			s.err = errors.Join(s.err, err)
			return ""
		}
		if s.parts == nil {
			s.parts = map[string]string{}
		}
		s.parts[k] = x
		return x
	})
}

// value is a named secret, which is made if it wasn't yet.
func (s *secrets) value(name string) string {
	return s.fill("{secret#" + name + "}")
}

// alone is the name of the secret that a value is, if it's only that.
func alone(value string) string {
	if p := secretMark.FindStringSubmatch(value); p != nil && p[0] == value && p[3] == "" {
		return p[2]
	}
	return ""
}

var owner = regexp.MustCompile(`^[0-9]{1,9}(:[0-9]{1,9})?$`)
var user = regexp.MustCompile(`^[a-z0-9_][a-z0-9_.-]{0,31}(:[a-z0-9_][a-z0-9_.-]{0,31})?$`)

// below says whether p is a path below a program's own folder.
func below(p string) bool {
	return p != "" && !strings.HasPrefix(p, "/") && path.Clean(p) == p && p != "." && p != ".." && !strings.HasPrefix(p, "../")
}

// checkFiles says what is wrong with the files of a program.
func checkFiles(fs []File) error {
	seen := map[string]bool{}
	for _, f := range fs {
		switch {
		case !below(f.Path):
			return fmt.Errorf("the file %q has to be a path below the program's own folder", f.Path)
		case seen[f.Path]:
			return fmt.Errorf("the file %s is there twice", f.Path)
		case len(f.Text) > mostFile:
			return fmt.Errorf("the file %s is larger than %d kB", f.Path, mostFile>>10)
		case f.Owner != "" && !owner.MatchString(f.Owner):
			return fmt.Errorf("the owner of %s is a number such as 1000:1000", f.Path)
		case f.Mode != "" && !slices.Contains(Modes, f.Mode):
			return fmt.Errorf("the mode of %s is one of %s", f.Path, strings.Join(Modes, ", "))
		}
		seen[f.Path] = true
	}
	return nil
}

// checkOwners says what is wrong with the owners of a program's folders.
func checkOwners(o map[string]string) error {
	for p, who := range o {
		if !below(p) && p != "." {
			return fmt.Errorf("the folder %q has to be the program's own one (\".\") or below it", p)
		}
		if !owner.MatchString(who) {
			return fmt.Errorf("the owner of %s is a number such as 1000:1000", p)
		}
	}
	return nil
}

// ranges makes ports of rows of them.
func ranges(rs []Range) ([]docker.Port, error) {
	var out []docker.Port
	for _, r := range rs {
		if r.First < 1 || r.Last > 65535 || r.Last < r.First || r.Last-r.First >= mostInRange || r.Protocol != "tcp" && r.Protocol != "udp" {
			return nil, fmt.Errorf("the ports %d-%d/%s aren't a row of at most %d tcp or udp ports", r.First, r.Last, r.Protocol, mostInRange)
		}
		for p := r.First; p <= r.Last; p++ {
			out = append(out, docker.Port{Outside: p, Inside: p, Protocol: r.Protocol, Help: docker.Help{Title: r.Title, Advanced: true}})
		}
	}
	return out, nil
}

// check says what is wrong with what only the list knows of a program.
func (e entry) check() error {
	if err := checkFiles(e.Files); err != nil {
		return err
	}
	if err := checkOwners(e.Owners); err != nil {
		return err
	}
	if e.App.User != "" && !user.MatchString(e.App.User) {
		return fmt.Errorf("the user %q is a name or number, with a group after : if it needs one", e.App.User)
	}
	if _, err := ranges(e.App.Ranges); err != nil {
		return err
	}
	if e.App.Home && e.App.Network != "bridge" {
		return errors.New("a program with an address of its own at home has no other network")
	}
	if err := checkSteps(e.Setup, e.Many); err != nil {
		return err
	}
	for _, v := range e.App.Vars {
		if v.Empty && v.Required {
			return fmt.Errorf("the value %s can't be required and passed when empty", v.Name)
		}
	}
	for _, n := range e.Show {
		if !slices.ContainsFunc(e.App.Vars, func(v docker.Variable) bool { return v.Name == n }) && !slices.Contains(envNames(e.Group.Env), n) {
			return fmt.Errorf("it shows %s, which isn't one of its values", n)
		}
	}
	if e.App.Home && slices.ContainsFunc(e.App.Ports, func(p docker.Port) bool { return p.Local }) {
		return errors.New("a program with an address of its own at home has no ports at 127.0.0.1")
	}
	for _, q := range e.Group.Asks {
		if !slices.Contains(AskKinds, q.Kind) {
			return fmt.Errorf("the value %s is one of the kinds %s", q.Name, strings.Join(AskKinds, ", "))
		}
	}
	_, err := e.forms()
	return err
}

// forms are those of the secrets with a name. One may be said once, and left out elsewhere.
func (e entry) forms() (map[string]string, error) {
	texts := []string{e.Group.Env, e.App.Command, e.App.Options}
	for _, v := range e.App.Vars {
		texts = append(texts, v.Value)
	}
	for _, f := range e.App.Folders {
		texts = append(texts, f.Outside)
	}
	for _, f := range e.Files {
		texts = append(texts, f.Text)
	}
	for _, x := range e.Setup {
		texts = append(append(texts, x.Command...), x.Entrypoint...)
	}
	forms, names := map[string]string{}, map[string]bool{}
	var parts [][]string
	for _, t := range texts {
		// A certificate may be for the server's address, which is known only then.
		t = strings.ReplaceAll(t, "{host}", "host")
		for _, m := range secretMark.FindAllStringSubmatch(t, -1) {
			if err := checkForm(m[1]); err != nil {
				return nil, err
			}
			if m[3] != "" {
				parts = append(parts, m)
			}
			names[m[2]] = true
			if was := forms[m[2]]; m[2] != "" && m[1] != "" && was != "" && was != m[1] {
				return nil, fmt.Errorf("the secret #%s has two forms", m[2])
			}
			if m[2] != "" && m[1] != "" {
				forms[m[2]] = m[1]
			}
		}
	}
	for _, m := range parts {
		form := cmp.Or(m[1], forms[m[2]])
		if !slices.Contains(keyParts[kind(form)], m[3]) {
			return nil, fmt.Errorf("%s: the secret #%s of the form %q has no part .%s", m[0], m[2], form, m[3])
		}
		switch {
		case m[3] == "p12" && m[4] == "":
			return nil, fmt.Errorf("%s needs a password: .p12:NAME, where NAME is another secret", m[0])
		case m[3] != "p12" && m[4] != "":
			return nil, fmt.Errorf("%s: only .p12 has a password", m[0])
		case m[4] != "" && (!names[m[4]] || m[4] == m[2] || kind(forms[m[4]]) != ""):
			return nil, fmt.Errorf("%s: its password #%s has to be another secret of the program, not a key", m[0], m[4])
		}
	}
	return forms, nil
}

// checkForm says whether secrets of a form can be made, without making one.
func checkForm(form string) error {
	if k := kind(form); k != "" {
		_, arg, _ := strings.Cut(form, ":")
		if arg != "" && k != "cert" || k == "cert" && !certName.MatchString(arg) {
			return fmt.Errorf("{secret:%s} isn't a form that can be made", form)
		}
		return nil
	}
	_, err := makeSecret(form)
	return err
}
