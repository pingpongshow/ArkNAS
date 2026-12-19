package manage

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/home"
)

// The page for everybody learns nothing that only the administrator may see.
func TestWidgetsForEverybody(t *testing.T) {
	dir := t.TempDir()
	b := &home.Book{File: filepath.Join(dir, "home.toml"), Keys: filepath.Join(dir, "keys.toml"), Persist: func() error { return nil }}
	b.Load()
	x := b.Settings()
	x.Widgets = []home.Widget{
		{ID: "a", Kind: "search", Admin: true, Everyone: true, Engine: "https://duckduckgo.com/?q=%s"},
		{ID: "b", Kind: "bookmarks", Admin: true, Links: []home.Link{{Title: "Router", To: "http://192.168.1.1/"}}},
		{ID: "c", Kind: "clock", Everyone: true, Place: "Town", Lat: 50.1, Lon: 8.6},
		{ID: "d", Kind: "media", Admin: true, Everyone: true, Service: "plex", To: "http://192.168.1.9:32400", Secret: "plex-token"},
	}
	if err := b.Set(x); err != nil {
		t.Fatal(err)
	}
	s := &Server{Home: b}
	// what media shows comes from the cache, so that nobody is asked here
	c := s.widgetCache()
	c.m["d|media|http://192.168.1.9:32400|plex|"] = shownData{at: time.Now(), data: MediaData{Count: 1, Playing: []home.Playing{{Title: "Film", Who: "ann", Percent: 10}}}}
	everybody := s.homeWidgets(context.Background(), false)
	j, _ := json.Marshal(everybody)
	for _, no := range []string{"192.168.1", "plex-token", "ann", "Film", "50.1", "\"lat\"", "kept"} {
		if strings.Contains(string(j), no) {
			t.Error("the page for everybody has", no, string(j))
		}
	}
	if len(everybody.Widgets) != 3 || everybody.Widgets[0].Kind != "search" || everybody.Widgets[1].Kind != "clock" || everybody.Widgets[2].Data.(MediaData).Count != 1 {
		t.Error(string(j))
	}
	admin := s.homeWidgets(context.Background(), true)
	j, _ = json.Marshal(admin)
	if len(admin.Widgets) != 3 || !strings.Contains(string(j), "ann") || !strings.Contains(string(j), "192.168.1.1") || strings.Contains(string(j), "plex-token") {
		t.Error(string(j))
	}
}

func TestPlainData(t *testing.T) {
	w := home.Widget{Kind: "notices"}
	l := ListData{Count: 2, Levels: []string{"warning", "note"}, Items: []ListItem{{Title: "Disk 2 is hot", Page: "/main"}}}
	if p := plainData(w, l, false).(ListData); p.Items != nil || p.Count != 2 {
		t.Error(p)
	}
	w.Details = true
	if p := plainData(w, l, false).(ListData); len(p.Items) != 1 || p.Items[0].Page != "" || l.Items[0].Page != "/main" {
		t.Error(p, l)
	}
	n := NetData{Public: "203.0.113.5", Cards: []NetCard{{Name: "eth0", Up: true, Addresses: []string{"192.168.1.10/24"}}}}
	if p := plainData(home.Widget{Kind: "network"}, n, false).(NetData); p.Public != "" || p.Cards[0].Addresses != nil || n.Cards[0].Addresses == nil {
		t.Error(p)
	}
	if p := plainData(home.Widget{Kind: "status"}, StatusData{Version: "1.0"}, false).(StatusData); p.Version != "" {
		t.Error(p)
	}
	d := home.Transfers{Active: 1, Items: []home.Download{{Name: "x"}}}
	if p := plainData(home.Widget{Kind: "downloads"}, d, false).(home.Transfers); p.Items != nil || p.Active != 1 {
		t.Error(p)
	}
}
