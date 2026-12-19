package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEraseOther(t *testing.T) {
	var got []string
	s := &Server{Disks: func() ([]Disk, error) { return []Disk{}, nil }, EraseOther: func(serial, confirm string) error {
		got = append(got, serial+"|"+confirm)
		if confirm != serial {
			return errors.New("repeat the drive's serial number")
		}
		return nil
	}}
	h := s.Handler()
	do := func(body string) int {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", Base+"/disks/ABC123/erase", strings.NewReader(body)))
		return w.Code
	}
	if c := do(`{"erase":"ABC123"}`); c != http.StatusOK {
		t.Error(c)
	}
	if c := do(`{"erase":"nope"}`); c != http.StatusBadRequest {
		t.Error(c)
	}
	if strings.Join(got, " ") != "ABC123|ABC123 ABC123|nope" {
		t.Error(got)
	}
}
