package docker

import (
	"fmt"
	"slices"
	"testing"
)

func TestBase(t *testing.T) {
	for i, yes := range []string{"postgres:16", "docker.io/library/postgres:16-alpine", "tensorchord/pgvecto-rs:pg14-v0.2.0", "lscr.io/linuxserver/mariadb", "redis", "valkey/valkey:8", "mongo:7@sha256:abc", "bitnami/redis:7"} {
		if !Base(yes) {
			t.Error(i, yes)
		}
	}
	for i, no := range []string{"ghcr.io/immich-app/immich-server", "nextcloud", "postgres-backup", "adminer", "redisinsight/redisinsight"} {
		if Base(no) {
			t.Error(i, no)
		}
	}
}

func TestReaches(t *testing.T) {
	for i, c := range []struct {
		value string
		yes   bool
	}{
		{"postgres://u:p@books-db:5432/books", true},
		{"books-db", true},
		{"10.0.0.2:5433", true},
		{"5433", true},
		{"10.0.0.2:54330", false},
		{"my-books-db", false},
		{"books-dbx", false},
		{"", false},
	} {
		if reaches(c.value, "books-db", []int{5433}) != c.yes {
			t.Error(i, c.value)
		}
	}
}

// An app and its database are stopped together, the app first, and started again together,
// the database first.
func TestTogether(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	d.there["postgres:16"] = "pg"
	db := app("books-db")
	db.Image = "postgres:16"
	db.Ports = []Port{{Outside: 5433, Inside: 5432, Protocol: "tcp"}}
	books := app("books")
	books.Vars = []Variable{{Name: "DB", Value: "postgres://books:x@10.0.0.2:5433/books"}}
	for _, a := range []App{db, books, app("one"), app("two"), app("lone")} {
		x, err := m.SetApp("", a, "")
		m.done(t, x, err)
	}
	if err := m.Bundle("", "pair", []string{"one", "two"}); err != nil {
		t.Fatal(err)
	}
	tick(t, m)
	us, err := m.Units(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, u := range us {
		got[u.Name] = fmt.Sprint(u.With, u.Base)
	}
	want := map[string]string{"books": "[books-db] false", "books-db": "[books] true", "one": "[two] false", "two": "[one] false", "lone": "[] false"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("\n%v\n%v", got, want)
	}
	d.starts, d.stops = nil, nil
	release, err := m.Hold(t.Context(), []string{"books-db", "books"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(d.stops, []string{"books", "books-db"}) {
		t.Error("stopped", d.stops)
	}
	release()
	tick(t, m)
	if !slices.Equal(d.starts, []string{"books-db", "books"}) {
		t.Error("started", d.starts, d.states())
	}
}
