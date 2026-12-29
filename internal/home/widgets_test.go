package home

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWidgetsValid(t *testing.T) {
	good := []Widget{
		{ID: "a1", Kind: "status", Admin: true},
		{ID: "b", Kind: "clock", Everyone: true, Weather: true, Lat: 52.52, Lon: 13.41},
		{ID: "c", Kind: "search", Engine: "https://duckduckgo.com/?q=%s"},
		{ID: "d", Kind: "bookmarks", Links: []Link{{Title: "Router", To: "http://192.168.1.1/"}}},
		{ID: "e", Kind: "media", Service: "jellyfin", To: "http://10.0.0.2:8096"},
		{ID: "f", Kind: "downloads", Service: "sabnzbd", To: "https://dl.example:8080"},
	}
	if err := validWidgets(good); err != nil {
		t.Fatal(err)
	}
	for name, w := range map[string]Widget{
		"kind":       {ID: "a", Kind: "radio"},
		"id":         {ID: "A B", Kind: "status"},
		"weather":    {ID: "a", Kind: "clock", Weather: true},
		"engine":     {ID: "a", Kind: "search", Engine: "http://x/?q=%s"},
		"no %s":      {ID: "a", Kind: "search", Engine: "https://x/"},
		"script":     {ID: "a", Kind: "bookmarks", Links: []Link{{Title: "x", To: "javascript:alert(1)"}}},
		"user in it": {ID: "a", Kind: "bookmarks", Links: []Link{{Title: "x", To: "http://me:pw@x/"}}},
		"service":    {ID: "a", Kind: "media", Service: "kodi", To: "http://x"},
		"address":    {ID: "a", Kind: "downloads", Service: "qbittorrent", To: "x:8080"},
	} {
		if validWidgets([]Widget{w}) == nil {
			t.Error(name, "was taken")
		}
	}
	if validWidgets([]Widget{{ID: "a", Kind: "status"}, {ID: "a", Kind: "load"}}) == nil {
		t.Error("the same number twice")
	}
}

// Keys are kept apart, readable only by root, and never come back.
func TestWidgetKeys(t *testing.T) {
	dir := t.TempDir()
	b := &Book{File: filepath.Join(dir, "home.toml"), Keys: filepath.Join(dir, "keys.toml"), Persist: func() error { return nil }}
	if err := b.Load(); err != nil {
		t.Fatal(err)
	}
	s := b.Settings()
	s.Widgets = []Widget{{ID: "m", Kind: "media", Service: "plex", To: "http://x:32400", Secret: "token-1"}, {ID: "s", Kind: "status", Secret: "stray"}}
	if err := b.Set(s); err != nil {
		t.Fatal(err)
	}
	if s.Widgets[0].Secret != "token-1" {
		t.Error("the caller's settings were changed")
	}
	main, _ := os.ReadFile(b.File)
	if strings.Contains(string(main), "token-1") || strings.Contains(string(main), "stray") {
		t.Error("a key is in the settings:", string(main))
	}
	if st, err := os.Stat(b.Keys); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatal(st, err)
	}
	got := b.Settings()
	j, _ := json.Marshal(got)
	if strings.Contains(string(j), "token-1") || strings.Contains(string(j), "stray") || !got.Widgets[0].Keep || got.Widgets[1].Keep {
		t.Error(string(j))
	}
	if b.Secret("m") != "token-1" || b.Secret("s") != "" {
		t.Error("kept:", b.Secret("m"), b.Secret("s"))
	}
	// without a new one, the old one stays; with the widget gone, it goes
	got.Widgets[0].Secret = ""
	if err := b.Set(got); err != nil || b.Secret("m") != "token-1" {
		t.Error(err, b.Secret("m"))
	}
	got.Widgets = got.Widgets[1:]
	if err := b.Set(got); err != nil || b.Secret("m") != "" {
		t.Error(err)
	}
	c := &Book{File: b.File, Keys: b.Keys}
	if err := c.Load(); err != nil || c.Secret("m") != "" || len(c.Settings().Widgets) != 1 {
		t.Error(err, c.Settings().Widgets)
	}
}

func TestPlain(t *testing.T) {
	w := Widget{ID: "x", Kind: "downloads", Admin: true, Everyone: true, Service: "transmission", To: "http://10.1.2.3:9091", User: "me", Lat: 1, Lon: 2, Details: true}
	p := w.Plain()
	if p.To != "" || p.User != "" || p.Lat != 0 || p.Lon != 0 || p.Admin || p.Details || p.Service != "transmission" {
		t.Error(p)
	}
}

func TestServices(t *testing.T) {
	sv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		switch q.URL.Path {
		case "/Sessions":
			if q.Header.Get("X-Emby-Token") != "k" {
				w.WriteHeader(401)
				return
			}
			w.Write([]byte(`[{"UserName":"ann","NowPlayingItem":{"Name":"Pilot","SeriesName":"Show","Type":"Episode","RunTimeTicks":100},"PlayState":{"PositionTicks":25}},{"UserName":"bob"}]`))
		case "/status/sessions":
			w.Write([]byte(`{"MediaContainer":{"Metadata":[{"title":"Film","type":"movie","duration":200,"viewOffset":50,"User":{"title":"cy"},"Player":{"state":"paused"}}]}}`))
		case "/transmission/rpc":
			if q.Header.Get("X-Transmission-Session-Id") != "abc" {
				w.Header().Set("X-Transmission-Session-Id", "abc")
				w.WriteHeader(409)
				return
			}
			w.Write([]byte(`{"arguments":{"torrents":[{"name":"iso","percentDone":0.5,"rateDownload":1000,"rateUpload":10,"status":4},{"name":"done","percentDone":1,"rateUpload":5,"status":6}]}}`))
		case "/api":
			w.Write([]byte(`{"queue":{"kbpersec":"2.0","slots":[{"filename":"a","percentage":"40"}]}}`))
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "1", Path: "/"})
			w.Write([]byte("Ok."))
		case "/api/v2/transfer/info":
			if c, err := q.Cookie("SID"); err != nil || c.Value != "1" {
				w.WriteHeader(403)
				return
			}
			w.Write([]byte(`{"dl_info_speed":7,"up_info_speed":3}`))
		case "/api/v2/torrents/info":
			w.Write([]byte(`[{"name":"t","progress":0.25}]`))
		case "/v1/forecast":
			w.Write([]byte(`{"current":{"temperature_2m":4.5,"weather_code":61},"daily":{"temperature_2m_max":[7],"temperature_2m_min":[1]}}`))
		}
	}))
	defer sv.Close()
	ctx, c := context.Background(), sv.Client()
	if _, err := NowPlaying(ctx, c, "jellyfin", sv.URL, "wrong"); err == nil {
		t.Error("a wrong key was taken")
	}
	l, err := NowPlaying(ctx, c, "jellyfin", sv.URL+"/", "k")
	if err != nil || len(l) != 1 || l[0].Title != "Show: Pilot" || l[0].Percent != 25 || l[0].Who != "ann" {
		t.Error(l, err)
	}
	l, err = NowPlaying(ctx, c, "plex", sv.URL, "k")
	if err != nil || len(l) != 1 || !l[0].Paused || l[0].Percent != 25 {
		t.Error(l, err)
	}
	d, err := Downloading(ctx, c, "transmission", sv.URL, "", "")
	if err != nil || d.Active != 1 || d.Down != 1000 || d.Up != 15 || d.Items[0].Percent != 50 {
		t.Error(d, err)
	}
	d, err = Downloading(ctx, c, "sabnzbd", sv.URL, "", "k")
	if err != nil || d.Down != 2048 || d.Items[0].Percent != 40 {
		t.Error(d, err)
	}
	d, err = Downloading(ctx, c, "qbittorrent", sv.URL, "u", "p")
	if err != nil || d.Down != 7 || d.Active != 1 || d.Items[0].Percent != 25 {
		t.Error(d, err)
	}
	MeteoBase = sv.URL
	w, err := Forecast(ctx, c, 52.5, 13.4)
	if err != nil || w.Celsius != 4.5 || w.Code != 61 || w.High != 7 {
		t.Error(w, err)
	}
}

// Places are kept for each page, the page for everybody learns only its own, and none is outside.
func TestSpots(t *testing.T) {
	b := &Book{File: filepath.Join(t.TempDir(), "home.toml"), Persist: func() error { return nil }}
	if err := b.Load(); err != nil {
		t.Fatal(err)
	}
	s := b.Settings()
	s.Widgets = []Widget{{ID: "a", Kind: "status", Admin: true, Everyone: true, At: &Spot{X: 9, Y: 3, W: 3, H: 8, Fixed: true}, AtPublic: &Spot{W: 12, H: 4}}, {ID: "b", Kind: "load", Admin: true}}
	s.AppsAt, s.ThemeOf = &Spot{W: 9, H: 30}, "anna"
	if err := b.Set(s); err != nil {
		t.Fatal(err)
	}
	c := &Book{File: b.File, Persist: b.Persist}
	if err := c.Load(); err != nil {
		t.Fatal(err)
	}
	got := c.Settings()
	if w := got.Widgets[0]; *w.At != *s.Widgets[0].At || *w.AtPublic != *s.Widgets[0].AtPublic || got.Widgets[1].At != nil || *got.AppsAt != *s.AppsAt || got.AppsAtPublic != nil || got.ThemeOf != "anna" {
		t.Errorf("%+v", got)
	}
	if p := got.Widgets[0].Plain(); p.At != nil || p.AtPublic == nil {
		t.Errorf("%+v", p)
	}
	for _, bad := range []Spot{{X: -1, W: 3, H: 3}, {X: 10, W: 3, H: 3}, {W: 0, H: 3}, {W: 3}, {Y: 1 << 40, W: 3, H: 3}, {X: 1 << 62, W: 1 << 62, H: 1}} {
		if x := got; true {
			x.AppsAt = &bad
			if b.Set(x) == nil {
				t.Errorf("%+v was taken", bad)
			}
			if (Widget{ID: "a", Kind: "status", At: &bad}).Valid() == nil {
				t.Errorf("%+v was taken for a widget", bad)
			}
		}
	}
}
