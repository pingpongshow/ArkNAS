package manage

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"arrayinspect/internal/access"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/rest"
)

// TermsNow is the number of the text under "Terms and warnings". It only grows when the text
// changes in what it says. Then a notice asks to read it again.
const TermsNow = 1

// Terms is who has read them, and when.
type Terms struct {
	Now  int       `json:"now"`            // the number of the present text
	Read int       `json:"read,omitempty"` // the number of the text that was confirmed
	By   string    `json:"by,omitempty"`
	At   time.Time `json:"at,omitzero"`
}

// TermsRead confirms a text.
type TermsRead struct {
	Text int `json:"text"` // its number
}

// Licence is one whose text is on the server.
type Licence struct {
	Name string `json:"name"` // such as "preact-MIT.txt"
	Of   string `json:"of"`   // "arknas" for what was added by us, or "debian"
}

func (s *Server) termsFile() string { return filepath.Join(s.Config, "terms.json") }

// Terms reads what was confirmed.
func (s *Server) Terms() Terms {
	var x Terms
	if b, err := os.ReadFile(s.termsFile()); err == nil {
		json.Unmarshal(b, &x)
	}
	x.Now = TermsNow
	return x
}

// agree keeps that somebody confirmed the text with a number.
func (s *Server) agree(text int, by string) error {
	if text != TermsNow {
		return rest.Invalid("this is the text with the number %d. Read the present one", text)
	}
	b, err := json.Marshal(Terms{Read: text, By: by, At: time.Now().UTC().Truncate(time.Second)})
	if err != nil {
		return err
	}
	if err := put(s.termsFile(), string(b)+"\n", 0o600); err != nil {
		return err
	}
	return s.Persist()
}

func termsFacts(x Terms, add func(key string, l notify.Level, title, text, do, page string)) {
	switch {
	case x.Read == 0:
		add("server:terms", notify.Note, "Nobody has confirmed the terms and warnings yet", "They say what can happen to your data.", "Read them, and confirm them at the end of the page", "/tools/terms")
	case x.Read < x.Now:
		add("server:terms", notify.Note, "The terms and warnings have changed", "", "Read them, and confirm them at the end of the page", "/tools/terms")
	}
}

// Where the image keeps the texts of licences.
var licenceDirs = map[string]string{"arknas": "/usr/share/arknas/licences", "debian": "/usr/share/doc"}

var licenceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+._-]*$`)

func licences() []Licence {
	out := []Licence{}
	es, _ := os.ReadDir(licenceDirs["arknas"])
	for _, e := range es {
		if e.Type().IsRegular() {
			out = append(out, Licence{e.Name(), "arknas"})
		}
	}
	es, _ = os.ReadDir(licenceDirs["debian"])
	for _, e := range es {
		if _, err := os.Stat(filepath.Join(licenceDirs["debian"], e.Name(), "copyright")); err == nil {
			out = append(out, Licence{e.Name(), "debian"})
		}
	}
	slices.SortStableFunc(out, func(a, b Licence) int {
		if a.Of != b.Of {
			return strings.Compare(a.Of, b.Of)
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out
}

func licence(of, name string) ([]byte, error) {
	dir := licenceDirs[of]
	if dir == "" || !licenceName.MatchString(name) {
		return nil, rest.Fail(http.StatusNotFound, "unknown", "there is no such licence")
	}
	f := filepath.Join(dir, name)
	if of == "debian" {
		f = filepath.Join(dir, name, "copyright")
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return nil, rest.Fail(http.StatusNotFound, "unknown", "there is no such licence")
	}
	if !utf8.Valid(b) {
		b = []byte(strings.ToValidUTF8(string(b), "?"))
	}
	return b, nil
}

func termRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	see := Right{Group: "system"}
	return []Route{
		r("GET", "/system/terms", "Whether an administrator has confirmed the terms and warnings, and which text that was.", see, nil, Terms{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.Terms(), nil
		}),
		r("POST", "/system/terms", "Confirms the terms and warnings.", commander, TermsRead{}, Terms{}, func(s *Server, _ http.ResponseWriter, q *http.Request, w access.Who) (any, error) {
			var x TermsRead
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.agree(x.Text, w.Name); err != nil {
				return nil, refuse(err)
			}
			return s.Terms(), nil
		}),
		r("GET", "/system/licences", "The licences whose texts are on the server.", see, nil, []Licence{}, func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error) {
			return licences(), nil
		}),
		r("GET", "/system/licences/{of}/{name}", "The text of one.", see, nil, "text/plain; charset=utf-8", func(_ *Server, w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			b, err := licence(q.PathValue("of"), q.PathValue("name"))
			if err != nil {
				return nil, err
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Write(b)
			return nil, nil
		}),
	}
}
