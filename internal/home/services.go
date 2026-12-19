package home

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
)

// Asking the programs that widgets show: what plays, what downloads, and the weather.

// Playing is something that is watched or heard now.
type Playing struct {
	Title   string `json:"title"`
	Who     string `json:"who,omitempty"` // only on the administrator's page
	Kind    string `json:"kind,omitempty"`
	Percent int    `json:"percent"`
	Paused  bool   `json:"paused,omitempty"`
}

// Transfers are what a download program does now.
type Transfers struct {
	Down   float64    `json:"down"` // bytes a second
	Up     float64    `json:"up"`
	Active int        `json:"active"`
	Items  []Download `json:"items"`
}

// Download is one of them.
type Download struct {
	Name    string `json:"name"`
	Percent int    `json:"percent"`
}

// Weather is now and today, from Open-Meteo.
type Weather struct {
	Celsius float64 `json:"celsius"`
	Code    int     `json:"code"` // WMO weather code
	High    float64 `json:"high"`
	Low     float64 `json:"low"`
}

func get(ctx context.Context, c *http.Client, method, at string, head map[string]string, body io.Reader, out any) (*http.Response, error) {
	q, err := http.NewRequestWithContext(ctx, method, at, body)
	if err != nil {
		return nil, err
	}
	q.Header.Set("Accept", "application/json")
	q.Header.Set("User-Agent", "ArkNAS")
	for k, v := range head {
		q.Header.Set(k, v)
	}
	r, err := c.Do(q)
	if err != nil {
		return nil, errors.New("it doesn't answer")
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	switch {
	case r.StatusCode == http.StatusUnauthorized || r.StatusCode == http.StatusForbidden:
		return r, errors.New("it doesn't accept the key or the password")
	case r.StatusCode == http.StatusConflict:
		return r, nil
	case r.StatusCode >= 300:
		return r, fmt.Errorf("it answered %s", r.Status)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			return r, errors.New("what answers there isn't the program that was chosen")
		}
	}
	return r, nil
}

func percent(part, all float64) int {
	if all <= 0 {
		return 0
	}
	return min(100, max(0, int(part*100/all)))
}

// NowPlaying asks Jellyfin or Plex.
func NowPlaying(ctx context.Context, c *http.Client, service, to, key string) ([]Playing, error) {
	to = strings.TrimSuffix(to, "/")
	out := []Playing{}
	switch service {
	case "jellyfin":
		var x []struct {
			UserName       string
			NowPlayingItem *struct {
				Name, SeriesName, Type string
				RunTimeTicks           float64
			}
			PlayState struct {
				PositionTicks float64
				IsPaused      bool
			}
		}
		if _, err := get(ctx, c, "GET", to+"/Sessions?activeWithinSeconds=960", map[string]string{"X-Emby-Token": key}, nil, &x); err != nil {
			return nil, err
		}
		for _, s := range x {
			if n := s.NowPlayingItem; n != nil {
				t := n.Name
				if n.SeriesName != "" {
					t = n.SeriesName + ": " + n.Name
				}
				out = append(out, Playing{Title: t, Who: s.UserName, Kind: strings.ToLower(n.Type), Percent: percent(s.PlayState.PositionTicks, n.RunTimeTicks), Paused: s.PlayState.IsPaused})
			}
		}
	case "plex":
		var x struct {
			MediaContainer struct {
				Metadata []struct {
					Title, GrandparentTitle, Type string
					Duration, ViewOffset          float64
					User                          struct{ Title string }
					Player                        struct{ State string }
				}
			}
		}
		if _, err := get(ctx, c, "GET", to+"/status/sessions", map[string]string{"X-Plex-Token": key}, nil, &x); err != nil {
			return nil, err
		}
		for _, m := range x.MediaContainer.Metadata {
			t := m.Title
			if m.GrandparentTitle != "" {
				t = m.GrandparentTitle + ": " + m.Title
			}
			out = append(out, Playing{Title: t, Who: m.User.Title, Kind: m.Type, Percent: percent(m.ViewOffset, m.Duration), Paused: m.Player.State == "paused"})
		}
	default:
		return nil, fmt.Errorf("%q can't be asked", service)
	}
	return out, nil
}

// Downloading asks qBittorrent, Transmission or SABnzbd.
func Downloading(ctx context.Context, c *http.Client, service, to, user, secret string) (Transfers, error) {
	to = strings.TrimSuffix(to, "/")
	t := Transfers{Items: []Download{}}
	switch service {
	case "qbittorrent":
		jar, _ := cookiejar.New(nil)
		cc := *c
		cc.Jar = jar
		if _, err := get(ctx, &cc, "POST", to+"/api/v2/auth/login", map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Accept": "text/plain"}, strings.NewReader(url.Values{"username": {user}, "password": {secret}}.Encode()), nil); err != nil {
			return t, err
		}
		var info struct {
			Down float64 `json:"dl_info_speed"`
			Up   float64 `json:"up_info_speed"`
		}
		if _, err := get(ctx, &cc, "GET", to+"/api/v2/transfer/info", nil, nil, &info); err != nil {
			return t, errors.New("qBittorrent doesn't accept the user and password")
		}
		var l []struct {
			Name     string  `json:"name"`
			Progress float64 `json:"progress"`
		}
		if _, err := get(ctx, &cc, "GET", to+"/api/v2/torrents/info?filter=downloading", nil, nil, &l); err != nil {
			return t, err
		}
		t.Down, t.Up, t.Active = info.Down, info.Up, len(l)
		for _, x := range l {
			t.Items = append(t.Items, Download{x.Name, percent(x.Progress, 1)})
		}
	case "transmission":
		body := `{"method":"torrent-get","arguments":{"fields":["name","percentDone","rateDownload","rateUpload","status"]}}`
		head := map[string]string{"Content-Type": "application/json"}
		var x struct {
			Arguments struct {
				Torrents []struct {
					Name         string  `json:"name"`
					PercentDone  float64 `json:"percentDone"`
					RateDownload float64 `json:"rateDownload"`
					RateUpload   float64 `json:"rateUpload"`
					Status       int     `json:"status"`
				} `json:"torrents"`
			} `json:"arguments"`
		}
		ask := func() (*http.Response, error) {
			q, err := http.NewRequestWithContext(ctx, "POST", to+"/transmission/rpc", strings.NewReader(body))
			if err != nil {
				return nil, err
			}
			if user != "" || secret != "" {
				q.SetBasicAuth(user, secret)
			}
			for k, v := range head {
				q.Header.Set(k, v)
			}
			r, err := c.Do(q)
			if err != nil {
				return nil, errors.New("it doesn't answer")
			}
			defer r.Body.Close()
			b, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
			if r.StatusCode == http.StatusOK && json.Unmarshal(b, &x) != nil {
				return r, errors.New("what answers there isn't Transmission")
			}
			return r, nil
		}
		r, err := ask()
		if err == nil && r.StatusCode == http.StatusConflict { // it gives a number to send along
			head["X-Transmission-Session-Id"] = r.Header.Get("X-Transmission-Session-Id")
			r, err = ask()
		}
		if err != nil {
			return t, err
		}
		if r.StatusCode == http.StatusUnauthorized {
			return t, errors.New("Transmission doesn't accept the user and password")
		}
		if r.StatusCode != http.StatusOK {
			return t, fmt.Errorf("Transmission answered %s", r.Status)
		}
		for _, x := range x.Arguments.Torrents {
			t.Down += x.RateDownload
			t.Up += x.RateUpload
			if x.Status == 4 { // downloading
				t.Active++
				t.Items = append(t.Items, Download{x.Name, percent(x.PercentDone, 1)})
			}
		}
	case "sabnzbd":
		var x struct {
			Queue struct {
				KBPerSec string `json:"kbpersec"`
				Slots    []struct {
					Filename   string `json:"filename"`
					Percentage string `json:"percentage"`
				} `json:"slots"`
			} `json:"queue"`
			Error string `json:"error"`
		}
		if _, err := get(ctx, c, "GET", to+"/api?"+url.Values{"mode": {"queue"}, "output": {"json"}, "apikey": {secret}}.Encode(), nil, nil, &x); err != nil {
			return t, err
		}
		if x.Error != "" {
			return t, errors.New("SABnzbd doesn't accept the API key")
		}
		k, _ := strconv.ParseFloat(x.Queue.KBPerSec, 64)
		t.Down, t.Active = k*1024, len(x.Queue.Slots)
		for _, s := range x.Queue.Slots {
			p, _ := strconv.Atoi(s.Percentage)
			t.Items = append(t.Items, Download{s.Filename, p})
		}
	default:
		return t, fmt.Errorf("%q can't be asked", service)
	}
	if len(t.Items) > 5 {
		t.Items = t.Items[:5]
	}
	return t, nil
}

// MeteoBase is Open-Meteo's address. Tests replace it.
var MeteoBase = "https://api.open-meteo.com"

// Forecast asks Open-Meteo, which needs no account.
func Forecast(ctx context.Context, c *http.Client, lat, lon float64) (Weather, error) {
	v := url.Values{"latitude": {strconv.FormatFloat(lat, 'f', 3, 64)}, "longitude": {strconv.FormatFloat(lon, 'f', 3, 64)}, "current": {"temperature_2m,weather_code"},
		"daily": {"temperature_2m_max,temperature_2m_min"}, "timezone": {"auto"}, "forecast_days": {"1"}}
	var x struct {
		Current struct {
			T    float64 `json:"temperature_2m"`
			Code int     `json:"weather_code"`
		} `json:"current"`
		Daily struct {
			Max []float64 `json:"temperature_2m_max"`
			Min []float64 `json:"temperature_2m_min"`
		} `json:"daily"`
	}
	if _, err := get(ctx, c, "GET", MeteoBase+"/v1/forecast?"+v.Encode(), nil, nil, &x); err != nil {
		return Weather{}, fmt.Errorf("Open-Meteo: %w", err)
	}
	w := Weather{Celsius: x.Current.T, Code: x.Current.Code}
	if len(x.Daily.Max) > 0 && len(x.Daily.Min) > 0 {
		w.High, w.Low = x.Daily.Max[0], x.Daily.Min[0]
	}
	return w, nil
}
