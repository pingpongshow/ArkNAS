package theme

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/evanw/esbuild/pkg/api"
)

// The themes of the holidays are readable, and each has a light and a dark one.
func TestHolidayThemes(t *testing.T) {
	b, err := os.ReadFile("../../web/ui/src/holidays.json")
	if err != nil {
		t.Fatal(err)
	}
	var ts []struct {
		Theme
		Holiday string `json:"holiday"`
	}
	if err := json.Unmarshal(b, &ts); err != nil {
		t.Fatal(err)
	}
	if len(ts) != 2*len(Days) {
		t.Fatal(len(ts), "themes")
	}
	for i, x := range ts {
		if x.Holiday != Days[i/2] || x.Dark != (i%2 == 1) {
			t.Error(x.Name, "is out of order")
		}
		if err := x.Valid(); err != nil {
			t.Error(x.Name, err)
		}
		if p := x.Poor(4.5); len(p) > 0 {
			t.Error(x.Name, p)
		}
		// Text stays readable where the shapes behind the page are, also through glass.
		if p := shapes(x.Theme); len(p) > 0 {
			t.Error(x.Name, "with its shapes:", p)
		}
	}
}

func day(s string) time.Time {
	d, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return d
}

func TestEaster(t *testing.T) {
	for y, want := range map[int]string{2024: "2024-03-31", 2025: "2025-04-20", 2026: "2026-04-05", 2027: "2027-03-28", 2038: "2038-04-25", 2285: "2285-03-22", 2019: "2019-04-21"} {
		if e := Easter(y).Format("2006-01-02"); e != want {
			t.Error(y, e)
		}
	}
	for y, want := range map[int]string{2025: "2025-11-27", 2026: "2026-11-26", 2027: "2027-11-25", 2029: "2029-11-22", 2030: "2030-11-28"} {
		if e := Thanksgiving(y).Format("2006-01-02"); e != want {
			t.Error(y, e)
		}
	}
}

func TestToday(t *testing.T) {
	all := Holidays{On: true, Seasons: true}
	south := Holidays{On: true, Seasons: true, South: true}
	for _, c := range []struct {
		day  string
		h    Holidays
		want string
	}{
		{"2026-10-31", Holidays{}, ""}, // off is no change
		{"2026-10-23", all, "autumn"},
		{"2026-10-24", all, "halloween"},
		{"2026-10-31", all, "halloween"},
		{"2026-11-01", all, "autumn"},
		{"2026-10-31", Holidays{On: true}, "halloween"},
		{"2026-11-01", Holidays{On: true}, ""}, // no seasons
		{"2026-10-31", Holidays{On: true, Seasons: true, Off: []string{"halloween"}}, "autumn"},
		{"2026-12-30", all, "winterholidays"},
		{"2026-12-31", all, "newyear"},
		{"2027-01-02", all, "newyear"},
		{"2027-01-03", all, "winter"},
		{"2027-01-03", south, "summer"},
		{"2026-12-14", south, "summer"},
		{"2026-07-01", all, "summer"},
		{"2026-07-01", south, "winter"},
		{"2026-04-01", all, "spring"},
		{"2026-04-01", south, "autumn"},
		{"2026-10-01", south, "spring"},
		{"2026-02-28", all, "winter"},
		{"2026-03-01", all, "spring"},
		{"2026-03-01", Holidays{On: true, Seasons: true, Off: []string{"spring"}}, ""},
		{"2026-02-12", all, "valentine"},
		{"2026-02-15", all, "winter"},
		{"2026-03-17", all, "stpatrick"},
		{"2026-04-02", all, "spring"}, // Good Friday is 3 April in 2026
		{"2026-04-03", all, "easter"},
		{"2026-04-06", all, "easter"},
		{"2026-04-07", all, "spring"},
		{"2027-03-26", all, "easter"},
		{"2026-11-22", all, "autumn"}, // Thanksgiving is 26 November in 2026
		{"2026-11-23", all, "thanksgiving"},
		{"2026-11-29", all, "thanksgiving"},
		{"2026-11-30", all, "autumn"},
		{"2026-11-26", south, "thanksgiving"}, // holidays don't move
	} {
		if got := Today(day(c.day), c.h); got != c.want {
			t.Errorf("%s %+v: %q, not %q", c.day, c.h, got, c.want)
		}
	}
}

func TestHolidayChoice(t *testing.T) {
	_, names := built(t)
	b := &Book{File: filepath.Join(t.TempDir(), "themes.toml"), Built: names, Persist: func() error { return nil }}
	for _, bad := range []Holidays{{On: true, Off: []string{"christmas"}}, {Off: []string{"easter", "easter"}}, {Off: slices.Repeat([]string{"x"}, 20)}} {
		c := Usual
		if c.Holidays = bad; b.Set("anna", c) == nil {
			t.Error(bad, "was taken")
		}
	}
	mine, all := Usual, Usual
	mine.Holidays = Holidays{On: true, Seasons: true, South: true, Off: []string{"thanksgiving"}, Bare: true}
	all.Holidays = Holidays{On: true}
	if err := errors.Join(b.Set("anna", mine), b.Set("", all)); err != nil {
		t.Fatal(err)
	}
	o := &Book{File: b.File, Built: names, Persist: b.Persist}
	if err := o.Load(); err != nil {
		t.Fatal(err)
	}
	if h := o.Of("anna").Holidays; !h.On || !h.Seasons || !h.South || !slices.Equal(h.Off, []string{"thanksgiving"}) || !h.Bare {
		t.Error(h)
	}
	if h := o.Of("ben").Holidays; !h.On || h.Seasons || h.Bare {
		t.Error(h)
	}
	// What was kept before there were holidays has them off.
	os.WriteFile(b.File, []byte("[people.carl]\nmode = \"auto\"\nlight = \"ArkNAS light\"\ndark = \"ArkNAS dark\"\n"), 0o600)
	if err := o.Load(); err != nil || o.Of("carl").Holidays.On || o.Of("carl").Holidays.Bare || o.Of("carl").Light != "ArkNAS light" {
		t.Error(err, o.Of("carl"))
	}
}

// The pages choose as this does, every day up to 2040, where Node is there to run them.
func TestPagesAgree(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no Node")
	}
	kinds := []Holidays{{On: true, Seasons: true}, {On: true, Seasons: true, South: true}, {On: true}, {On: true, Seasons: true, Off: []string{"easter", "winter", "newyear"}}}
	k, _ := json.Marshal(kinds)
	src, _ := filepath.Abs("../../web/ui/src")
	r := api.Build(api.BuildOptions{Stdin: &api.StdinOptions{ResolveDir: src, Loader: api.LoaderTS, Contents: `import { today } from "./holidays";
const out = [];
for (const h of ` + string(k) + `) for (let d = new Date(2026, 0, 1); d.getFullYear() <= 2040; d.setDate(d.getDate() + 1)) out.push(today(d, h)?.day.id ?? "");
console.log(out.join(","));`}, Bundle: true, Format: api.FormatIIFE, Platform: api.PlatformNode})
	if len(r.Errors) > 0 {
		t.Fatal(r.Errors[0].Text)
	}
	c := exec.Command(node, "-")
	c.Stdin = strings.NewReader(string(r.OutputFiles[0].Contents))
	b, err := c.Output()
	if err != nil {
		t.Fatal(err)
	}
	got, i := strings.Split(strings.TrimSpace(string(b)), ","), 0
	for _, h := range kinds {
		for d := day("2026-01-01"); d.Year() <= 2040; d = d.AddDate(0, 0, 1) {
			if want := Today(d, h); i >= len(got) || got[i] != want {
				t.Fatalf("%s %+v: the pages have %q, not %q", d.Format("2006-01-02"), h, got[min(i, len(got)-1)], want)
			}
			i++
		}
	}
}

// shapes are the pairs that are hard to read where a shape is behind them: on the page it's
// the colour of the shapes, and under glass that shines through.
func shapes(x Theme) (out []string) {
	share := PatternShare[0]
	if x.Dark {
		share = PatternShare[1]
	}
	c, g := mix(x.Colours["page"], x.Colours["accent"], share), float64(x.Glass)/100
	for _, p := range Pairs {
		var on []string
		switch p[1] {
		case "page":
			on = []string{c}
		case "card", "sunk":
			if g > 0 {
				m := mix(x.Colours[p[1]], c, .5*g)
				on = []string{m, mix(m, "#ffffff", .06*g)}
			}
		}
		for _, b := range on {
			if n := Contrast(x.Colours[p[0]], b); n < 4.5 {
				out = append(out, fmt.Sprintf("%s on %s: %.2f", p[0], p[1], n))
			}
		}
	}
	return out
}
