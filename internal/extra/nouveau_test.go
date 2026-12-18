package extra

import (
	"bytes"
	"crypto/ed25519"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"arrayinspect/internal/bundle"
)

// card makes a device of a fake /sys, with the driver that has it, or none.
func card(t *testing.T, sys, at, vendor, driver string) {
	t.Helper()
	d := filepath.Join(sys, "bus/pci/devices", at)
	os.MkdirAll(d, 0o755)
	os.WriteFile(filepath.Join(d, "vendor"), []byte(vendor+"\n"), 0o644)
	if driver != "" {
		to := filepath.Join(sys, "bus/pci/drivers", driver)
		os.MkdirAll(to, 0o755)
		if err := os.Symlink(to, filepath.Join(d, "driver")); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHeld(t *testing.T) {
	sys := t.TempDir()
	card(t, sys, "0000:01:00.0", "0x10de", "nouveau")
	card(t, sys, "0000:01:00.1", "0x10de", "snd_hda_intel")
	card(t, sys, "0000:02:00.0", "0x10de", "vfio-pci") // kept for a machine
	card(t, sys, "0000:03:00.0", "0x10de", "")
	card(t, sys, "0000:04:00.0", "0x1002", "nouveau") // not Nvidia's, whatever it says
	if h := Held(sys); !slices.Equal(h, []string{"0000:01:00.0"}) {
		t.Error(h)
	}
	if h := Held(filepath.Join(sys, "none")); h != nil {
		t.Error(h)
	}
}

func TestAway(t *testing.T) {
	root, rel := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32)), ed25519.NewKeyFromSeed(bytes.Repeat([]byte{2}, 32))
	cert := bundle.Certify(root, 1, rel.Public().(ed25519.PublicKey))
	trust := func() (bundle.Trust, error) {
		return bundle.Trust{Root: root.Public().(ed25519.PublicKey), MinSerial: 1}, nil
	}
	good, err := pkg(bundle.Package{Name: "nvidia", Title: "Nvidia's driver", Version: "1", Kernel: "6.18-test", Modules: []string{"x"}}, func(p bundle.Package) ([]byte, error) { return bundle.SignPackage(p, rel, 1, cert) }, []byte("the files"))
	if err != nil {
		t.Fatal(err)
	}
	h, dir, sys := &pc{dir: t.TempDir()}, t.TempDir(), t.TempDir()
	card(t, sys, "0000:01:00.0", "0x10de", "nouveau")
	a := &Away{Flag: filepath.Join(dir, "etc/nouveau-off"), Conf: filepath.Join(dir, "run/modprobe.d/arknas-nouveau.conf"), Sys: sys}
	os.MkdirAll(filepath.Dir(a.Flag), 0o755)
	kept := 0
	m := &Manager{Name: Nvidia, What: "the driver", Run: filepath.Join(h.dir, "run"), Trust: trust, Host: h, File: filepath.Join(h.dir, "extra.toml"), Persist: func() error { kept++; return nil }, From: func() string { return "" }, Away: a}
	on := func() bool { return exists(a.Flag) && exists(a.Conf) }
	off := func() bool { return !exists(a.Flag) && !exists(a.Conf) }

	// Nothing installed: nouveau may have the card, and nothing is said about it.
	if m.Tick(); !off() || m.View().Nouveau != nil {
		t.Error("nouveau is kept away without a package")
	}
	if err := m.Install(bytes.NewReader(good)); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(a.Conf)
	if !on() || string(b) != "blacklist nouveau\noptions nouveau modeset=0\n" || kept != 1 {
		t.Errorf("%q %d", b, kept)
	}
	if v := m.View(); !slices.Equal(v.Nouveau, []string{"0000:01:00.0"}) {
		t.Error(v.Nouveau)
	}
	if m.Tick(); kept != 1 {
		t.Error("it was kept again without a change")
	}
	if err := m.Remove(); err != nil {
		t.Fatal(err)
	}
	if !off() || kept != 2 || m.View().Nouveau != nil {
		t.Error("nouveau isn't back after the package was removed", kept)
	}
	// A package that was installed by a version without this, or a flag that stayed after the
	// package was deleted by hand, is set right as soon as storage is open.
	os.WriteFile(filepath.Join(h.dir, "nvidia-6.18-test.pkg"), good, 0o600)
	m = &Manager{Name: Nvidia, What: "the driver", Run: filepath.Join(h.dir, "run"), Trust: trust, Host: h, File: filepath.Join(h.dir, "extra.toml"), Persist: func() error { kept++; return nil }, From: func() string { return "" }, Away: a}
	if m.Tick(); !on() || kept != 3 {
		t.Error("an installed package doesn't keep nouveau away", kept)
	}
	os.Remove(filepath.Join(h.dir, "nvidia-6.18-test.pkg"))
	m.mu.Lock()
	m.now = nil
	m.mu.Unlock()
	if m.Tick(); !off() || kept != 4 {
		t.Error("the flag stayed without a package", kept)
	}
	// Other packages leave nouveau alone.
	o := &Manager{Name: Intel, What: "tools", Host: h, Persist: func() error { kept++; return nil }}
	o.Tick()
	if kept != 4 {
		t.Error(kept)
	}
}
