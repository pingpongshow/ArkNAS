package appstore

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"arrayinspect/internal/docker"
)

// byFrom finds the entry that something was made from, such as "arknas/komga".
func byFrom(from string) (entry, bool) {
	es, err := all()
	if err != nil {
		return entry{}, false
	}
	i := slices.IndexFunc(es, func(e entry) bool { return e.From() == from })
	if i < 0 {
		return entry{}, false
	}
	return es[i], true
}

// filler fills in what is known when a program is installed: its folder, the server, its values
// and the secrets that they got, and hashes of them.
func (e entry) filler(root string, a Around, values map[string]string) (func(string) string, *secrets) {
	forms, _ := e.forms()
	made := &secrets{named: map[string]string{}, forms: forms, dry: a.Dry}
	tmpl := map[string]string{}
	for _, v := range e.App.Vars {
		tmpl[v.Name] = v.Value
	}
	for l := range strings.Lines(e.Group.Env) {
		if n, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
			tmpl[n] = v
		}
	}
	for n, v := range tmpl {
		if s := alone(v); s != "" && values[n] != "" {
			made.named[s] = values[n]
		}
	}
	return func(s string) string {
		s = strings.NewReplacer("{data}", root, "{zone}", a.Zone, "{host}", a.Host).Replace(s)
		s = envMark.ReplaceAllStringFunc(s, func(m string) string { return values[envMark.FindStringSubmatch(m)[1]] })
		s, err := Hashes(made.fill(s), values)
		made.err = errors.Join(made.err, err)
		return s
	}, made
}

// envMark is the value of one of a program's variables, in a file: {env:NAME}.
var envMark = regexp.MustCompile(`\{env:([A-Za-z_][A-Za-z0-9_]*)\}`)

// Lay puts the files of a program from a list into its own folder, and gives its folders their
// owners. It's for one that was just installed under this name, with these values (its
// variables, or the values of a group). Only what isn't there yet is made, and nothing outside
// its own folder.
func Lay(from, name string, a Around, values map[string]string) error {
	e, ok := byFrom(from)
	if !ok || len(e.Files) == 0 && len(e.Owners) == 0 {
		return nil
	}
	root := path.Join(a.data(), name)
	fill, made := e.filler(root, a, values)
	owners := map[string]string{".": ""}
	maps.Copy(owners, e.Owners)
	var errs []error
	for _, p := range slices.Sorted(maps.Keys(owners)) {
		errs = append(errs, folder(root, p, owners))
	}
	for _, f := range e.Files {
		if err := folder(root, path.Dir(f.Path), owners); err != nil {
			errs = append(errs, err)
			continue
		}
		who := f.Owner
		for d := path.Dir(f.Path); who == ""; d = path.Dir(d) {
			who = owners[d]
			if d == "." {
				break
			}
		}
		errs = append(errs, put1(filepath.Join(root, filepath.FromSlash(f.Path)), fill(f.Text), who, f.perm()))
	}
	return errors.Join(append(errs, made.err)...)
}

// folder makes the folder p below root, and those above it, if they aren't there. A new one gets
// its owner. A link isn't followed.
func folder(root, p string, owners map[string]string) error {
	at := root
	if err := os.MkdirAll(filepath.Dir(root), 0o777); err != nil {
		return err
	}
	parts := []string{"."}
	if p != "." {
		parts = append(parts, strings.Split(p, "/")...)
	}
	for i, x := range parts {
		if x != "." {
			at = filepath.Join(at, x)
		}
		s, err := os.Lstat(at)
		switch {
		case err == nil && !s.IsDir():
			return fmt.Errorf("%s isn't a folder", at)
		case err == nil:
			continue
		case !errors.Is(err, fs.ErrNotExist):
			return err
		}
		if err := os.Mkdir(at, 0o755); err != nil {
			return err
		}
		if err := chown(at, owners[path.Join(parts[:i+1]...)]); err != nil {
			return err
		}
	}
	return nil
}

// put1 writes a file that isn't there.
func put1(f, text, who string, mode os.FileMode) error {
	w, err := os.OpenFile(f, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = w.WriteString(text)
	if err = errors.Join(err, w.Chmod(mode), w.Close()); err != nil {
		os.Remove(f)
		return err
	}
	return chown(f, who)
}

func chown(f, who string) error {
	if who == "" {
		return nil
	}
	u, g, two := strings.Cut(who, ":")
	if !two {
		g = u
	}
	uid, _ := strconv.Atoi(u)
	gid, _ := strconv.Atoi(g)
	return os.Lchown(f, uid, gid)
}

// Values are what a container's variables are, by their names.
func Values(a docker.App) map[string]string {
	out := map[string]string{}
	for _, v := range a.Vars {
		out[v.Name] = v.Value
	}
	return out
}
