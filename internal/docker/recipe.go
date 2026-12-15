package docker

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/BurntSushi/toml"
)

// Our own template is a container's description as it's kept with the settings, without its
// secrets and without what belongs to one server. The list of programs has the same form.

const recipeHead = `# A template for a container on ArkNAS. Add it under Docker, Add, Template.
# The words for each setting are explained in docs/apps.md.
`

// Template writes it.
func (a App) Template() (string, error) {
	a = *Gone{App: &a}.forget().App
	a.Address, a.MAC, a.Group, a.From, a.Recipe, a.TailExit, a.TailHome = "", "", "", "", "", "", false
	a.Links = append([]Link{}, a.Links...)
	for i := range a.Links {
		a.Links[i].Address = ""
	}
	for i, v := range a.Vars {
		if v.Secret {
			a.Vars[i].Required = true // whoever uses it has to give one of their own
		}
	}
	b, err := toml.Marshal(a)
	return recipeHead + string(b), err
}

// FromTemplate understands our own templates, and those for Unraid.
func FromTemplate(b []byte) (App, []string, error) {
	b = bytes.TrimSpace(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")))
	if len(b) == 0 {
		return App{}, nil, errors.New("there is nothing in this template")
	}
	if b[0] == '<' {
		return FromUnraid(b)
	}
	a := New("")
	m, err := toml.Decode(string(b), &a)
	if err != nil || a.Image == "" {
		return App{}, nil, errors.New("this isn't a container's template")
	}
	var notes []string
	for _, k := range m.Undecoded() {
		notes = append(notes, fmt.Sprintf("This version doesn't know the setting %q, so it's left out", k.String()))
	}
	a.From, a.Recipe, a.Pages = "", "", Pages{page(a.Pages.Project), page(a.Pages.Support), page(a.Pages.More), page(a.Pages.Registry), page(a.Pages.Donate)}
	a.clean()
	for _, v := range a.Vars {
		if v.Required && v.Value == "" {
			notes = append(notes, fmt.Sprintf("%s has to be filled in", or(v.Title, v.Name)))
		}
	}
	if err := a.Valid(); err != nil {
		notes = append(notes, "This has to be corrected before it can be used: "+err.Error())
	}
	return a, notes, nil
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
