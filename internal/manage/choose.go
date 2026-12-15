package manage

import (
	"errors"
	"net/http"
	"slices"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/files"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/script"
)

// PlanAsk is a plan such as "30 4 * * 1".
type PlanAsk struct {
	Plan string `json:"plan"`
}

// PlanNext says when it's due, by the server's clock.
type PlanNext struct {
	Next []time.Time `json:"next"`
	Zone string      `json:"zone"` // such as "+01:00", now
}

// FolderFor says where a folder is made, and for which settings it's meant.
type FolderFor struct {
	Path string `json:"path"`
	Name string `json:"name"`
	For  string `json:"for"`
}

var errNotYours = rest.Fail(http.StatusForbidden, "forbidden", "you may not change these settings")

// chooses are the groups of settings that ask for a folder.
var chooses = []string{"backup", "docker", "vms", "shares", "system", "plugins"}

// chooseRoutes are what the fields for a folder and for a plan need on all pages.
func chooseRoutes() []Route {
	may := func(who access.Who, group string) error {
		if !slices.ContainsFunc(chooses, func(g string) bool { return who.May(g, true) }) {
			return errNotYours
		}
		if !slices.Contains(chooses, group) {
			return rest.Fail(http.StatusBadRequest, "invalid", "say for which settings the folder is")
		}
		if !who.May(group, true) {
			return errNotYours
		}
		return nil
	}
	return []Route{
		{rest.Route{Method: "GET", Path: "/folders", Says: "The names of the folders in a folder below /mnt, which is given as “path”. “for” says which settings need it: backup, docker, vms, shares, system or plugins. One has to be allowed to change these.", Out: files.Folders{}}, Own, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			if err := may(who, q.URL.Query().Get("for")); err != nil {
				return nil, err
			}
			v, err := s.Files.Folders(q.Context(), q.URL.Query().Get("path"))
			return v, refuse(err)
		}},
		{rest.Route{Method: "POST", Path: "/folders", Says: "Makes a folder, for settings that need one.", In: FolderFor{}, Out: files.Folders{}}, Own, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			var x FolderFor
			if err := rest.Read(q, &x); err != nil {
				if no := may(who, ""); errors.Is(no, errNotYours) {
					return nil, no
				}
				return nil, err
			}
			if err := may(who, x.For); err != nil {
				return nil, err
			}
			if err := s.Files.MakeFolder(q.Context(), x.Path, x.Name); err != nil {
				return nil, refuse(err)
			}
			v, err := s.Files.Folders(q.Context(), x.Path)
			return v, refuse(err)
		}},
		{rest.Route{Method: "POST", Path: "/plan", Says: "When a plan is due next, by the server's clock: minute, hour, day, month and weekday.", In: PlanAsk{}, Out: PlanNext{}}, Own, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x PlanAsk
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			now := time.Now()
			v := PlanNext{Next: []time.Time{}, Zone: now.Format("-07:00")}
			for at := now; len(v.Next) < 3; {
				n, err := script.Next(x.Plan, at)
				if err != nil {
					return nil, refuse(err)
				}
				if n.IsZero() {
					break
				}
				v.Next, at = append(v.Next, n), n
			}
			return v, nil
		}},
	}
}
