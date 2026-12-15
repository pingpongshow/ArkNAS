package mnt

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestStraight(t *testing.T) {
	d := t.TempDir()
	os.MkdirAll(d+"/pool/a/b", 0o755)
	os.Mkdir(d+"/secret", 0o700)
	os.Symlink(d+"/secret", d+"/pool/a/link")
	if f, err := Straight(d + "/pool/a/b"); err != nil {
		t.Error(err)
	} else {
		f.Close()
	}
	for _, p := range []string{"/pool/a/link", "/pool/a/link/x"} {
		if _, err := Straight(d + p); !errors.Is(err, errLink) {
			t.Error(p, err)
		}
	}
	if os.Getuid() != 0 {
		t.Skip("the rest needs root")
	}
	f, err := MakeFolder(d, d+"/pool/new/deep")
	if err != nil {
		t.Fatal(err)
	}
	g, err := MakeFile(f, "x", 0o660)
	if err != nil {
		t.Fatal(err)
	}
	g.Close()
	if s, err := os.Stat(d + "/pool/new/deep/x"); err != nil || s.Mode().Perm() != 0o660 {
		t.Error(s, err)
	}
	if _, err := MakeFile(f, "x", 0o660); !os.IsExist(err) {
		t.Error("made twice", err)
	}
	for _, p := range []string{"/pool/a/link/x", "/nothing/x", "/../x"} {
		if _, err := MakeFolder(d, filepath.Join(d, p)); err == nil {
			t.Error(p)
		}
	}
	if l, _ := os.ReadDir(d + "/secret"); len(l) != 0 {
		t.Error("a link was followed")
	}
}
