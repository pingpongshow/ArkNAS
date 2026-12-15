package home

import (
	"path/filepath"
	"testing"
)

func TestLook(t *testing.T) {
	good := Look{On: true, Dark: true, Back: "gradient", One: "#102030", Two: "#304050", Angle: 135, Accent: "#4cc0ae", Tiles: "glass", Round: 12}
	b := Book{File: filepath.Join(t.TempDir(), "home.toml"), Persist: func() error { return nil }}
	s := Usual
	for _, l := range []Look{{}, good} {
		if s.Look = l; b.Set(s) != nil {
			t.Error("refused", l)
		}
		if err := b.Load(); err != nil || b.Settings().Look != l {
			t.Error(err, b.Settings().Look)
		}
	}
	for name, do := range map[string]func(*Look){
		"no colour":       func(l *Look) { l.One = "red" },
		"more than one":   func(l *Look) { l.Accent = "#4cc0ae;background:url(x)" },
		"half a gradient": func(l *Look) { l.Two = "" },
		"a background":    func(l *Look) { l.Back = "url(x)" },
		"tiles":           func(l *Look) { l.Tiles = "" },
		"an angle":        func(l *Look) { l.Angle = 361 },
		"blur":            func(l *Look) { l.Blur = 1000 },
		"a clock":         func(l *Look) { l.Clock = "x" },
	} {
		l := good
		do(&l)
		if s.Look = l; b.Set(s) == nil {
			t.Error("allowed:", name)
		}
	}
}
