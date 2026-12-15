// Package report turns the checks into a verdict and a readable page.
package report

import (
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"time"
)

type Level int

const (
	OK Level = iota
	Note
	Warn
	Stop
)

func (l Level) String() string { return [...]string{"ok", "note", "warning", "stop"}[l] }

func (l Level) MarshalText() ([]byte, error) { return []byte(l.String()), nil }

type Finding struct {
	Level  Level
	Area   string
	Title  string
	Detail string `json:",omitempty"`
	Action string `json:",omitempty"`
}

type DiskRow struct {
	Role, Model, Serial, Size, Filesystem, State string
	Level                                        Level
}

type PluginRow struct{ Name, Replacement string }

type ShareRow struct{ Name, Placement string }

type Report struct {
	Created   time.Time
	Tool      string
	Redacted  bool
	Server    string `json:",omitempty"`
	Unraid    string `json:",omitempty"`
	Verdict   string // ready, warnings or not-ready
	Headline  string
	NextSteps string
	Findings  []Finding
	Disks     []DiskRow
	Shares    []ShareRow
	Plugins   []PluginRow
	Facts     [][2]string
}

func (r *Report) Add(l Level, area, title, detail, action string) {
	r.Findings = append(r.Findings, Finding{l, area, title, detail, action})
}

func (r *Report) Max() Level {
	m := OK
	for _, f := range r.Findings {
		m = max(m, f.Level)
	}
	return m
}

// Finish sorts findings by importance and sets the verdict.
func (r *Report) Finish() {
	var s []Finding
	for l := Stop; l >= OK; l-- {
		for _, f := range r.Findings {
			if f.Level == l {
				s = append(s, f)
			}
		}
	}
	r.Findings = s
	switch r.Max() {
	case Stop:
		r.Verdict, r.Headline = "not-ready", "Not ready to move"
		r.NextSteps = "Something below must be fixed first. Keep using Unraid, fix the items marked Stop, then run this check again."
	case Warn:
		r.Verdict, r.Headline = "warnings", "Ready, with warnings"
		r.NextSteps = "Nothing found here would prevent a move, but read each warning first. Make sure you have a backup of anything you can't replace."
	default:
		r.Verdict, r.Headline = "ready", "Ready to move"
		r.NextSteps = "Every check passed. Make sure you have a backup of anything you can't replace."
	}
}

func (r *Report) JSON(w io.Writer) error {
	e := json.NewEncoder(w)
	e.SetIndent("", "  ")
	return e.Encode(r)
}

//go:embed page.html
var page embed.FS

var tpl = template.Must(template.New("page.html").Funcs(template.FuncMap{
	"label": func(l Level) string { return [...]string{"Passed", "Note", "Warning", "Stop"}[l] },
}).ParseFS(page, "page.html"))

func (r *Report) HTML(w io.Writer) error { return tpl.Execute(w, r) }

// Size formats bytes the way drive makers do.
func Size(n int64) string {
	switch {
	case n >= 1e12:
		return fmt.Sprintf("%.1f TB", float64(n)/1e12)
	case n >= 1e9:
		return fmt.Sprintf("%.0f GB", float64(n)/1e9)
	}
	return fmt.Sprintf("%.0f MB", float64(n)/1e6)
}
