package manage

import (
	"net/http"

	"arrayinspect/internal/access"
	"arrayinspect/internal/python"
	"arrayinspect/internal/rest"
)

// PythonSet is a shared set of libraries, with the password of who changes it, because scripts
// run what is in there with all rights.
type PythonSet struct {
	python.Set
	Own string `json:"own_password"`
}

func pythonRoutes() []Route {
	r := func(method, path, says string, in, out any, do func(*Server, *http.Request, access.Who) error) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, Right{Group: "system", Change: true, Person: true, Admin: true}, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			if err := do(s, q, who); err != nil {
				return nil, refuse(err)
			}
			return s.Python.View(), nil
		}}
	}
	return []Route{
		r("GET", "/python", "Python's version, and the sets of libraries for scripts.", nil, python.View{}, func(*Server, *http.Request, access.Who) error { return nil }),
		r("PUT", "/python/sets", "Makes a shared set of libraries, or changes one. They're installed afterwards.", PythonSet{}, python.View{}, func(s *Server, q *http.Request, who access.Who) error {
			var x PythonSet
			if err := rest.Read(q, &x); err != nil {
				return err
			}
			if err := s.again(who, x.Own, q); err != nil {
				return err
			}
			if err := s.Python.Put(x.Set); err != nil {
				return err
			}
			s.Python.Tick()
			return nil
		}),
		r("DELETE", "/python/sets/{id}", "Removes a shared set that no script uses.", nil, python.View{}, func(s *Server, q *http.Request, _ access.Who) error {
			if err := s.Python.Remove(q.PathValue("id")); err != nil {
				return err
			}
			s.Python.Tick()
			return nil
		}),
		r("POST", "/python/sets/{id}/look", "Asks pypi.org whether there are newer versions of what is in a set.", nil, python.View{}, func(s *Server, q *http.Request, _ access.Who) error {
			return s.Python.Look(q.Context(), q.PathValue("id"))
		}),
		r("POST", "/python/sets/{id}/update", "Gets newer versions, as far as the list of the set allows them.", nil, python.View{}, func(s *Server, q *http.Request, _ access.Who) error {
			return s.Python.Update(q.PathValue("id"))
		}),
		r("POST", "/python/sets/{id}/again", "Tries once more to install a set.", nil, python.View{}, func(s *Server, q *http.Request, _ access.Who) error {
			s.Python.Again(q.PathValue("id"))
			s.Python.Tick()
			return nil
		}),
	}
}
