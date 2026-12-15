package web

import (
	"testing"

	"arrayinspect/internal/manage"
)

// Keys for programs: what is counted, refused and changed.
func TestPrograms(t *testing.T) {
	w := begin(t)
	admin, viewer := w.sign("anna", "admin"), w.sign("vera", "viewer")
	var tok manage.NewToken
	if s, c := admin.do("POST", "/auth/tokens", manage.TokenWish{Password: "password of anna", Name: "Monitor", Says: "In the hall", Can: []string{"system:read"}, Days: 7}, &tok); s != 200 || tok.Says != "In the hall" {
		t.Fatal(s, c)
	}
	p := w.browser()
	p.h = map[string]string{"Authorization": "Bearer " + tok.Text}
	p.wants(200, "", "GET", "/system", nil)
	p.wants(403, "forbidden", "GET", "/vpn", nil)
	p.wants(403, "forbidden", "PUT", "/auth/programs", manage.ProgramsOn{})
	bad := w.browser()
	bad.h = map[string]string{"Authorization": "Bearer arknas_wrong"}
	bad.wants(401, "sign-in", "GET", "/system", nil)
	var v manage.Programs
	if s, c := admin.do("GET", "/auth/programs", nil, &v); s != 200 || !v.On || v.Today != 4 || v.Refused != 3 || len(v.Tries) != 3 || v.Tries[0].Key != "" || v.Tries[2].Name != "Monitor" || v.Tries[2].Request != "GET /vpn" || v.Tries[2].Problem == "" {
		t.Errorf("%d %s %+v", s, c, v)
	}
	if viewer.do("GET", "/auth/programs", nil, &v); len(v.Tries) != 0 {
		t.Error("somebody sees what others' programs did", v.Tries)
	}
	path := "/auth/tokens/" + tok.ID
	admin.wants(403, "password", "PUT", path, manage.TokenWish{Name: "Monitor", Can: []string{"network:read"}, Keep: true})
	p.wants(403, "forbidden", "GET", "/vpn", nil)
	admin.wants(200, "", "PUT", path, manage.TokenWish{Name: "Monitor", Can: []string{"network:read"}, Keep: true, Password: "password of anna"})
	p.wants(200, "", "GET", "/vpn", nil)
	admin.wants(200, "", "PUT", path, manage.TokenWish{Name: "Still the monitor", Can: []string{"network:read"}, Days: 2})
	viewer.wants(404, "unknown", "PUT", path, manage.TokenWish{Name: "Mine now", Can: []string{"network:read"}, Days: 2})
	admin.wants(200, "", "PUT", "/auth/programs", manage.ProgramsOn{})
	p.wants(403, "forbidden", "GET", "/vpn", nil)
	admin.wants(200, "", "PUT", "/auth/programs", manage.ProgramsOn{On: true})
	p.wants(200, "", "GET", "/vpn", nil)
	d := manage.OpenAPI()["paths"].(map[string]map[string]any)
	if r := d["/vpn"]["get"].(map[string]any)["x-right"]; r != "network:read" {
		t.Error(r)
	}
	if r := d["/mover/start"]["post"].(map[string]any)["x-right"]; r != "shares:change" {
		t.Error(r)
	}
	if r := d["/auth/password"]["put"].(map[string]any)["x-right"]; r != "person" {
		t.Error(r)
	}
}
