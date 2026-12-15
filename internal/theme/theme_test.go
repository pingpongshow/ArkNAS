package theme

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func built(t *testing.T) (ts []Theme, names []string) {
	b, err := os.ReadFile("../../web/ui/src/themes.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &ts); err != nil {
		t.Fatal(err)
	}
	for _, x := range ts {
		names = append(names, x.Name)
	}
	return ts, names
}

// Every theme that comes with the system is readable.
func TestBuilt(t *testing.T) {
	ts, names := built(t)
	for _, x := range ts {
		least := 4.5
		if strings.HasPrefix(x.Name, "High") {
			least = 7
		}
		if err := x.Valid(); err != nil {
			t.Error(x.Name, err)
		}
		if p := x.Poor(least); len(p) > 0 {
			t.Error(x.Name, p)
		}
	}
	if err := Usual.valid(names); err != nil {
		t.Error(err)
	}
	if strings.Join(names, ",") != strings.Join(Built, ",") {
		t.Error("the list of names is another one", names)
	}
}

func TestBook(t *testing.T) {
	ts, names := built(t)
	b := &Book{File: filepath.Join(t.TempDir(), "themes.toml"), Built: names, Persist: func() error { return nil }}
	if err := b.Load(); err != nil || b.Of("anna").Light != "ArkNAS light" {
		t.Fatal(err)
	}
	mine := func(f func(*Theme)) Choice {
		x := ts[0]
		x.Name, x.Colours = "Mine", maps.Clone(x.Colours)
		f(&x)
		return Choice{Mode: "light", Light: x.Name, Dark: "Black", Own: []Theme{x}}
	}
	for what, f := range map[string]func(*Theme){
		"a link":      func(x *Theme) { x.Colours["page"] = "url(https://example.org/x)" },
		"code":        func(x *Theme) { x.Colours["page"] = "#fff;} body{display:none" },
		"a variable":  func(x *Theme) { x.Colours["page"] = "var(--x)" },
		"one more":    func(x *Theme) { x.Colours["x"] = "#ffffff" },
		"one less":    func(x *Theme) { delete(x.Colours, "ink") },
		"huge":        func(x *Theme) { x.Text = 900 },
		"a used name": func(x *Theme) { x.Name = "black" },
		"no name":     func(x *Theme) { x.Name = "" },
		"lines":       func(x *Theme) { x.Name = "a\nb" },
	} {
		if err := b.Set("anna", mine(f)); err == nil {
			t.Error(what, "was taken")
		}
	}
	if err := errors.Join(b.Set("anna", mine(func(*Theme) {})), b.Set("", Choice{Mode: "dark", Light: "Compact light", Dark: "Black"})); err != nil {
		t.Fatal(err)
	}
	o := &Book{File: b.File, Built: names, Persist: b.Persist}
	if err := o.Load(); err != nil || o.Of("anna").Light != "Mine" || o.Of("ben").Dark != "Black" || o.Of("").Mode != "dark" || o.Of("ben").Own == nil {
		t.Error(err, o.Of("anna"), o.Of("ben"))
	}
	if err := o.Set("anna", Choice{Mode: "light", Light: "Gone", Dark: "Black"}); err == nil {
		t.Error("a theme that isn't there")
	}
	os.WriteFile(b.File, []byte("x = ["), 0o600)
	if err := o.Load(); err == nil || o.Set("anna", Usual) == nil {
		t.Error("broken settings are overwritten")
	}
}

// What is chosen once for the server applies to whoever has chosen nothing.
func TestCommon(t *testing.T) {
	_, names := built(t)
	b := &Book{File: filepath.Join(t.TempDir(), "themes.toml"), Built: names, Persist: func() error { return nil }}
	for _, bad := range []Common{{Language: "../x"}, {Dates: "x"}, {Clock: "25"}} {
		if b.SetCommon(bad) == nil {
			t.Error(bad, "was taken")
		}
	}
	mine := Usual
	mine.Language, mine.Size, mine.Gauge, mine.Common = "en", "large", "none", Common{Language: "xx"}
	for _, bad := range []func(*Choice){func(c *Choice) { c.Size = "huge" }, func(c *Choice) { c.Gauge = "x" }, func(c *Choice) { c.Units = "1000" }, func(c *Choice) { c.Users = "x" }, func(c *Choice) { c.Devices = "x" }} {
		x := mine
		if bad(&x); b.Set("anna", x) == nil {
			t.Error("was taken", x)
		}
	}
	all := Usual
	all.Dates, all.Dark = "dots", "Black"
	if err := errors.Join(b.SetCommon(Common{Language: "de", Clock: "24"}), b.Set("anna", mine), b.Set("", all)); err != nil {
		t.Fatal(err)
	}
	o := &Book{File: b.File, Built: names, Persist: b.Persist}
	if err := o.Load(); err != nil {
		t.Fatal(err)
	}
	want := Common{Language: "de", Dates: "dots", Clock: "24"}
	if a := o.Of("anna"); a.Language != "en" || a.Size != "large" || a.Common != want {
		t.Error(a)
	}
	if n := o.Of("ben"); n.Language != "" || n.Dates != "" || n.Dark != "Black" || n.Common != want {
		t.Error(n)
	}
}
