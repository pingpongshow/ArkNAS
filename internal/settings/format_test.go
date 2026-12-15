package settings_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"arrayinspect/internal/settings"
	"arrayinspect/internal/users"
)

// A made-up format 2, of the kind that needs a step: users.toml becomes people.toml, and gets a key
// that version 1 would refuse, since it reads that file strictly.
var step = settings.Step{
	Up: func(dir string) error {
		if err := os.Rename(filepath.Join(dir, "users.toml"), filepath.Join(dir, "people.toml")); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	},
	Down: func(dir string) error {
		b, err := os.ReadFile(filepath.Join(dir, "people.toml"))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		var keep []string
		for _, l := range strings.SplitAfter(string(b), "\n") {
			if !strings.HasPrefix(l, "two_factor") {
				keep = append(keep, l)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "users.toml"), []byte(strings.Join(keep, "")), 0o600); err != nil {
			return err
		}
		return os.Remove(filepath.Join(dir, "people.toml"))
	},
}

// as runs code as version 1 or 2 would.
func as(version int, do func()) {
	old := settings.Steps
	defer func() { settings.Steps = old }()
	settings.Steps = nil
	if version == 2 {
		settings.Steps = []settings.Step{step}
	}
	do()
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// start unpacks what is on the stick and opens it, as the server does when it starts.
func start(t *testing.T, stick []byte) (string, string, error) {
	dir, work := t.TempDir(), t.TempDir()
	must(t, settings.Unpack(stick, dir))
	said, err := settings.Open(dir, work)
	return dir, said, err
}

// people reads the users' file with the code of today, which is version 1 here.
func people(t *testing.T, dir string) *users.Manager {
	t.Helper()
	m := &users.Manager{Dir: dir}
	must(t, m.Load())
	return m
}

func TestToday(t *testing.T) {
	dir := t.TempDir()
	m := &users.Manager{Dir: dir}
	must(t, m.Load())
	must(t, m.Set("anna", users.Change{Role: "admin", Password: "long enough"}))
	before, err := settings.Pack(dir)
	must(t, err)
	// Settings from before the format was counted open as they are, and get the number.
	got, said, err := start(t, before)
	if err != nil || said != "" || read(t, got, settings.FormatFile) == "" || !people(t, got).Check("anna", "long enough") {
		t.Fatal(said, err)
	}
	// With one format, the stick gets them as they are, whatever the other copy is.
	for _, other := range []int{0, 1, 2} {
		a, err := settings.ForStick(got, other, t.TempDir())
		b, _ := settings.Pack(got)
		if err != nil || string(a) != string(b) {
			t.Error(other, err)
		}
	}
}

func TestUpAndDown(t *testing.T) {
	// Version 1 makes its settings with the real code.
	dir := t.TempDir()
	m := &users.Manager{Dir: dir}
	must(t, m.Load())
	must(t, m.Set("anna", users.Change{Role: "admin", Password: "long enough"}))
	must(t, m.SetLeast(12))
	must(t, os.WriteFile(filepath.Join(dir, "hostname"), []byte("tower\n"), 0o644))
	stick, err := settings.Pack(dir)
	must(t, err)

	// Version 2 is installed beside it, and starts.
	var two string
	as(2, func() {
		var said string
		two, said, err = start(t, stick)
		must(t, err)
		if !strings.Contains(said, "from format 1 to 2") || read(t, two, settings.FormatFile) != "# The format of these settings. Older versions of ArkNAS read only those they know.\nformat = 2\n" {
			t.Fatal(said)
		}
		if _, err := os.Stat(filepath.Join(two, "users.toml")); err == nil {
			t.Fatal("not converted")
		}
		// It changes something that only it knows, and saves, while version 1 is the other copy.
		p := read(t, two, "people.toml")
		must(t, os.WriteFile(filepath.Join(two, "people.toml"), []byte("two_factor = true\n"+p), 0o600))
		must(t, os.WriteFile(filepath.Join(two, "only-two.toml"), []byte("x = 1\n"), 0o644))
		stick, err = settings.ForStick(two, 1, t.TempDir())
		must(t, err)
	})

	// Version 1 can start from them at any time: a failed trial, the other copy in the boot menu, or going back.
	var one string
	as(1, func() {
		one, _, err = start(t, stick)
		must(t, err)
		u := people(t, one) // reads strictly: it would refuse two_factor
		if u.Least() != 12 || !u.Check("anna", "long enough") || read(t, one, "hostname") != "tower\n" {
			t.Fatal("version 1 doesn't find its settings")
		}
		if _, err := os.Stat(filepath.Join(one, settings.NewerFile)); err != nil {
			t.Fatal("the copy of version 2 is gone")
		}
		// It changes the name, and saves. The other copy is version 2 now.
		must(t, os.WriteFile(filepath.Join(one, "hostname"), []byte("cellar\n"), 0o644))
		stick, err = settings.ForStick(one, 2, t.TempDir())
		must(t, err)
	})
	untouched := stick

	// A version from before the format was counted only unpacks them. It finds what it knows too.
	old := t.TempDir()
	must(t, settings.Unpack(stick, old))
	if people(t, old).Least() != 12 {
		t.Error("a version without formats misreads them")
	}

	// Version 2 again: what only it knows is back, and so is the change of version 1.
	as(2, func() {
		got, said, err := start(t, stick)
		must(t, err)
		if !strings.Contains(said, "what the older version changed") || read(t, got, "hostname") != "cellar\n" || !strings.HasPrefix(read(t, got, "people.toml"), "two_factor = true\n") || read(t, got, "only-two.toml") != "x = 1\n" {
			t.Fatal(said)
		}
		if _, err := os.Stat(filepath.Join(got, settings.NewerFile)); err == nil {
			t.Error("the copy stays")
		}
	})

	// If version 1 changed the users' file, its change counts. What only version 2 had in it is lost.
	as(1, func() {
		one, _, err = start(t, untouched)
		must(t, err)
		must(t, people(t, one).SetLeast(16))
		stick, err = settings.ForStick(one, 2, t.TempDir())
		must(t, err)
	})
	as(2, func() {
		got, _, err := start(t, stick)
		must(t, err)
		p := read(t, got, "people.toml")
		if !strings.Contains(p, "least_password = 16") || strings.Contains(p, "two_factor") || read(t, got, "only-two.toml") != "x = 1\n" {
			t.Error(p)
		}
	})

	// Settings of version 2 without a copy for version 1, such as from a stick without it, are refused.
	var newer []byte
	as(2, func() {
		newer, err = settings.ForStick(two, 2, t.TempDir())
		must(t, err)
	})
	as(1, func() {
		if _, _, err := start(t, newer); !errors.Is(err, settings.ErrNewer) {
			t.Error("version 1 opens settings of version 2:", err)
		}
		// Nor do they come in as a backup.
		dir := t.TempDir()
		must(t, os.WriteFile(filepath.Join(dir, "hostname"), []byte("present\n"), 0o644))
		must(t, settings.Stage(dir, newer, nil))
		if did, err := settings.Swap(dir); did || !errors.Is(err, settings.ErrNewer) || read(t, dir, "hostname") != "present\n" {
			t.Error("a backup of version 2 replaced the settings:", did, err)
		}
	})
}

func TestDamagedCopy(t *testing.T) {
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, settings.NewerFile), []byte("not gzip"), 0o600))
	must(t, os.WriteFile(filepath.Join(dir, "hostname"), []byte("tower\n"), 0o644))
	as(2, func() {
		if _, err := settings.Open(dir, t.TempDir()); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, "people.toml")); err == nil {
			t.Error("a made-up users' file")
		}
		if _, err := os.Stat(filepath.Join(dir, settings.NewerFile)); err == nil || read(t, dir, "hostname") != "tower\n" {
			t.Error("the damaged copy stays, or the rest is gone")
		}
	})
}
