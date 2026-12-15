package rest

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReadOver(t *testing.T) {
	type entry struct {
		Name   string `json:"name"`
		Hidden bool   `json:"hidden,omitempty"`
	}
	type all struct {
		On   bool              `json:"on"`
		List []entry           `json:"list"`
		By   map[string]string `json:"by"`
	}
	for body, want := range map[string]string{
		`{}`:                                    `{true [{a true} {b false}] map[x:1]}`,
		`{"list":[{"name":"b"}]}`:               `{true [{b false}] map[x:1]}`,
		`{"on":false,"list":[],"by":{"y":"2"}}`: `{false [] map[y:2]}`,
	} {
		x := all{true, []entry{{"a", true}, {"b", false}}, map[string]string{"x": "1"}}
		if err := Read(httptest.NewRequest("PUT", "/", strings.NewReader(body)), &x); err != nil || fmt.Sprint(x) != want {
			t.Error(body, x, err)
		}
	}
	var l []string
	if err := Read(httptest.NewRequest("PUT", "/", strings.NewReader(`["a"]`)), &l); err != nil || len(l) != 1 {
		t.Error(l, err)
	}
}
