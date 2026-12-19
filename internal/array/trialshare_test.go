package array_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"arrayinspect/internal/api"
	"arrayinspect/internal/array"
	"arrayinspect/internal/share"
)

// made only remembers which folders were made: on a ZFS pool, each is a dataset.
type made struct{ dirs []string }

func (h *made) Show([]string, string) error       { return nil }
func (h *made) Free(string) (int64, int64, error) { return 1 << 40, 1 << 39, nil }
func (h *made) Make(dir string) error             { h.dirs = append(h.dirs, dir); return os.Mkdir(dir, 0o777) }
func (h *made) Remove(dir string) error           { return os.Remove(dir) }
func (h *made) Rename(dir, to string) error       { return os.Rename(dir, to) }
func (h *made) Where() string                     { return "/mnt/user" }

// In a trial, a new share on a pool is made as usual: Unraid makes a dataset for each share
// on a ZFS pool itself. Only commands for the array and pools are refused.
func TestTrialShare(t *testing.T) {
	y := array.NewToy(t)
	top := t.TempDir()
	if err := os.Mkdir(filepath.Join(top, "fast"), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &made{}
	st := share.Storage{Pools: []share.Pool{{Name: "fast", Dir: filepath.Join(top, "fast")}}}
	sh := &share.Manager{Dir: filepath.Join(top, "shares"), Persist: func() error { return nil }, Storage: func() share.Storage { return st }, Host: h}
	sh.Load()
	set := api.Defaults
	refused := 0
	s := &api.Server{E: y.E, Shares: sh, Settings: func() api.Settings { return set }, SetSettings: func(x api.Settings) error { set = x; return nil },
		Refuse: func(string) error { refused++; return errors.New("not in a trial") }}
	x := share.Usual("Films")
	x.Place.Primary = "pool:fast"
	b, _ := json.Marshal(x)
	q := httptest.NewRequest("PUT", api.Base+"/shares/Films", strings.NewReader(string(b)))
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, q)
	if w.Code != http.StatusOK || len(h.dirs) != 1 || refused != 0 {
		t.Error(w.Code, w.Body.String(), h.dirs, refused)
	}
}
