package manage

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/rest"
)

// The setup assistant is a guide through pages that exist anyway. Here is only what's done and
// what somebody has left out, so that the card on the Dashboard knows when it isn't needed.

// assistantSteps are in the order in which they are shown.
var assistantSteps = []string{"server", "network", "storage", "shares", "notices", "docker", "safe"}

// Assistant says how far a new server is set up.
type Assistant struct {
	// Offer is true from the first administrator until all is done, or until it's put away.
	Offer bool            `json:"offer"`
	Steps []AssistantStep `json:"steps"`
}

// AssistantStep is one of its pages.
type AssistantStep struct {
	Key string `json:"key"`
	// State is "done", "left" if somebody left it out, or "open".
	State string `json:"state"`
}

// AssistantNote changes what is remembered.
type AssistantNote struct {
	Seen string `json:"seen,omitempty"` // a step that was gone through
	Left string `json:"left,omitempty"` // a step that was left out
	Away bool   `json:"away,omitempty"` // it isn't offered any more
}

type assistantFile struct {
	Offer bool     `toml:"offer"`
	Seen  []string `toml:"seen"`
	Left  []string `toml:"left"`
}

func (s *Server) assistantFile() string { return filepath.Join(s.Config, "assistant.toml") }

func (s *Server) assistantNotes() (f assistantFile) {
	toml.DecodeFile(s.assistantFile(), &f) // without it, it isn't offered, which harms nobody
	return f
}

func (s *Server) keepAssistant(f assistantFile) error {
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).Encode(f); err != nil {
		return err
	}
	if err := put(s.assistantFile(), b.String(), 0o600); err != nil {
		return err
	}
	return s.Persist()
}

// offerAssistant is called once, when the first administrator was made.
func (s *Server) offerAssistant() error {
	if _, err := os.Stat(s.assistantFile()); err == nil {
		return nil // the users were reset, and not the server
	}
	return s.keepAssistant(assistantFile{Offer: true})
}

func (s *Server) assistant(http.ResponseWriter, *http.Request, access.Who) (any, error) {
	f := s.assistantNotes()
	out := Assistant{Offer: f.Offer}
	all := true
	for _, k := range assistantSteps {
		state := "open"
		switch {
		case s.assistantDone(k, f):
			state = "done"
		case slices.Contains(f.Left, k):
			state = "left"
		default:
			all = false
		}
		out.Steps = append(out.Steps, AssistantStep{k, state})
	}
	out.Offer = out.Offer && !all
	return out, nil
}

// assistantDone looks at the server itself where it can. What was done on the usual pages counts too.
func (s *Server) assistantDone(step string, f assistantFile) bool {
	switch step {
	case "server", "network":
		return slices.Contains(f.Seen, step)
	case "storage":
		var a api.Array
		var ps []api.Pool
		return s.api.Do("GET", "/array", nil, &a) == nil && len(a.Slots) > 0 ||
			s.api.Do("GET", "/pools", nil, &ps) == nil && slices.ContainsFunc(ps, func(p api.Pool) bool { return p.Known })
	case "shares":
		l, _ := filepath.Glob(filepath.Join(s.Config, "shares", "*.toml"))
		return len(l) > 0
	case "notices":
		return s.Notices != nil && slices.ContainsFunc(s.Notices.Settings().Ways, func(w notify.Way) bool { return w.On })
	case "docker":
		return s.Docker != nil && s.Docker.Settings().Enabled
	case "safe":
		s.confs.mu.Lock()
		defer s.confs.mu.Unlock()
		return s.conf().On || time.Since(s.confs.asked) < 365*24*time.Hour
	}
	return false
}

func (s *Server) noteAssistant(w http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	var x AssistantNote
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	for _, k := range []string{x.Seen, x.Left} {
		if k != "" && !slices.Contains(assistantSteps, k) {
			return nil, rest.Invalid("%q isn't a step of the setup assistant", k)
		}
	}
	s.setting.Lock()
	f := s.assistantNotes()
	was := len(f.Seen) + len(f.Left)
	if x.Seen != "" && !slices.Contains(f.Seen, x.Seen) {
		f.Seen = append(f.Seen, x.Seen)
	}
	if x.Left != "" && !slices.Contains(f.Left, x.Left) {
		f.Left = append(f.Left, x.Left)
	}
	var err error
	if len(f.Seen)+len(f.Left) != was || x.Away && f.Offer {
		f.Offer = f.Offer && !x.Away
		err = s.keepAssistant(f)
	}
	s.setting.Unlock()
	if err != nil {
		return nil, err
	}
	return s.assistant(w, q, who)
}

func assistantRoutes() []Route {
	r := func(method, about string, in any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: "/assistant", Says: about, In: in, Out: Assistant{}}, Right{Group: "settings", Change: true, Person: true, Admin: true}, do}
	}
	return []Route{
		r("GET", "How far a new server is set up, for the setup assistant.", nil, (*Server).assistant),
		r("PUT", "Remembers that a step was gone through or left out, or that the assistant isn't wanted any more.", AssistantNote{}, (*Server).noteAssistant),
	}
}
