//go:build linux

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The test program itself plays the service when it's called with this in its environment.
func TestMain(m *testing.M) {
	if a, ok := os.LookupEnv("ARKNAS_WORDS"); ok {
		os.Args = append([]string{"arknas-manager"}, strings.Fields(a)...)
		main()
		return
	}
	os.Exit(m.Run())
}

func TestWords(t *testing.T) {
	for _, w := range []string{"help", "--help", "-h", "status", "wifi", "docker-layer", "fans now", "firewall-off please"} {
		c := exec.Command(os.Args[0])
		c.Env = append(os.Environ(), "ARKNAS_WORDS="+w)
		out, err := c.CombinedOutput()
		var x *exec.ExitError
		if !errors.As(err, &x) || x.ExitCode() != 2 || !strings.Contains(string(out), "systemctl restart arknas-manager") {
			t.Errorf("%q: %v %s", w, err, out)
		}
	}
}

func TestAlone(t *testing.T) {
	f := filepath.Join(t.TempDir(), "lock")
	l, err := alone(f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := alone(f); err == nil || !strings.Contains(err.Error(), "running already") {
		t.Fatalf("a second one: %v", err)
	}
	l.Close()
	if l, err = alone(f); err != nil { // the file of the one before stays, and is no hindrance
		t.Fatal(err)
	}
	l.Close()
}
