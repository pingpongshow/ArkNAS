package api

import (
	"net/http"

	"arrayinspect/internal/lan"
	"arrayinspect/internal/rest"
)

// Realm is what the server has to do with an Active Directory domain.
type Realm interface {
	Standing() lan.DomainView
	Members() (lan.DomainNames, error)
	Join(lan.Joining) error
	Quit(lan.Joining) error
}

func domainRoutes() []Route {
	r := func(method, path, says string, in, out any, do func(*Server, *http.Request) (any, error)) Route {
		return route(method, path, says, in, out, "", func(s *Server, _ http.ResponseWriter, q *http.Request) (any, error) {
			if s.Domain == nil {
				return nil, invalid("this server can't join a domain")
			}
			v, err := do(s, q)
			if _, ok := err.(*rest.Failure); err != nil && !ok {
				err = rest.Fail(http.StatusConflict, "refused", "%v", err)
			}
			return v, err
		})
	}
	change := func(do func(Realm, lan.Joining) error) func(*Server, *http.Request) (any, error) {
		return func(s *Server, q *http.Request) (any, error) {
			var j lan.Joining
			if err := read(q, &j); err != nil {
				return nil, err
			}
			if err := s.refused("domain"); err != nil { // Unraid may be in it under the same name, and would be thrown out
				return nil, err
			}
			if err := do(s.Domain, j); err != nil {
				return nil, err
			}
			s.offer()
			return s.Domain.Standing(), nil
		}
	}
	return []Route{
		r("GET", "/domain", "The Active Directory domain in which the server is, and whether it answers.", nil, lan.DomainView{}, func(s *Server, _ *http.Request) (any, error) { return s.Domain.Standing(), nil }),
		r("GET", "/domain/names", "The people and groups of the domain, as they're written in the settings of shares.", nil, lan.DomainNames{}, func(s *Server, _ *http.Request) (any, error) { return s.Domain.Members() }),
		r("POST", "/domain/join", "Makes the server a member of a domain. The account is used once, and not kept.", lan.Joining{}, lan.DomainView{}, change(Realm.Join)),
		r("POST", "/domain/leave", "Ends that. People of the domain can't use shares any more.", lan.Joining{}, lan.DomainView{}, change(Realm.Quit)),
	}
}
