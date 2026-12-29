package manage

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/home"
	"arrayinspect/internal/theme"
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

// What an administrator tries is shown before it's kept, but a program's key never goes to an
// address that isn't kept with it.
func TestWidgetDrafts(t *testing.T) {
	dir := t.TempDir()
	b := &home.Book{File: filepath.Join(dir, "home.toml"), Keys: filepath.Join(dir, "keys.toml"), Persist: func() error { return nil }}
	b.Load()
	x := b.Settings()
	plex := home.Widget{ID: "d", Kind: "media", Admin: true, Service: "plex", To: "http://192.168.1.9:32400", Secret: "plex-token"}
	x.Widgets = []home.Widget{plex}
	if err := b.Set(x); err != nil {
		t.Fatal(err)
	}
	s := &Server{Home: b}
	s.widgetCache().m["d|media|http://192.168.1.9:32400|plex|"] = shownData{at: time.Now(), data: MediaData{Count: 2}}
	kept, moved, fresh := plex, plex, plex
	kept.Secret, moved.Secret = "", ""
	moved.To = "http://192.168.1.66:32400"
	bad := home.Widget{ID: "e", Kind: "search", Admin: true, Engine: "javascript:%s"}
	see := func(w home.Widget) WidgetSeen {
		l := s.draftWidgets(context.Background(), WidgetDraft{Widgets: []home.Widget{w}}).Widgets
		if len(l) != 1 || l[0].Secret != "" {
			t.Fatal(l)
		}
		return l[0]
	}
	if v := see(kept); v.Why != "" || v.Data.(MediaData).Count != 2 {
		t.Error("the kept one isn't shown", v)
	}
	for name, w := range map[string]home.Widget{"another address": moved, "another key": fresh, "not valid": bad} {
		if v := see(w); v.Why == "" || v.Data != nil {
			t.Error(name, "was asked", v)
		}
	}
	if n := len(b.Settings().Widgets); n != 1 || b.Secret("d") != "plex-token" {
		t.Error("trying one changed what is kept")
	}
}

// Whoever sees the home page in somebody's theme learns the colours, and nothing else of them.
func TestFollowedTheme(t *testing.T) {
	c := theme.Choice{Mode: "auto", Light: "Mine", Dark: "ArkNAS dark", Own: []theme.Theme{{Name: "Mine"}, {Name: "Secret plans"}}, Language: "de", Start: "vms", Users: "settings", Holidays: theme.Holidays{On: true, Seasons: true}}
	f := followed(c)
	j, _ := json.Marshal(f)
	if len(f.Own) != 1 || f.Own[0].Name != "Mine" || !f.Holidays.On || strings.Contains(string(j), "Secret plans") || f.Language != "" || f.Start != "" || f.Users != "" {
		t.Error(string(j))
	}
}
