package api

import (
	"net/http"

	"arrayinspect/internal/rest"
)

// OpenAPI describes the API of the storage daemon.
func OpenAPI() map[string]any {
	var all []rest.Route
	for _, r := range Routes {
		all = append(all, r.Route)
	}
	return rest.Describe("ArkNAS storage", all)
}

func (s *Server) openapi(http.ResponseWriter, *http.Request) (any, error) { return OpenAPI(), nil }
