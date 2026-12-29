package recrypt

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"arrayinspect/internal/luks"
)

// Encryption passes on which space is free only if that is wanted.
func TestTrimThrough(t *testing.T) {
	if os.Getenv("GUARD_LOOP") == "" {
		t.Skip("needs loop devices; test/run.sh has them")
	}
	f := filepath.Join(t.TempDir(), "drive")
	run := func(a ...string) string {
		t.Helper()
		b, err := exec.Command(a[0], a[1:]...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v: %s", a, err, b)
		}
		return strings.TrimSpace(string(b))
	}
	run("truncate", "-s", "64M", f)
	dev := run("losetup", "-f", "--show", f)
	defer exec.Command("losetup", "-d", dev).Run()
	run("blockdev", "--setrw", dev)
	key, name := luks.Secret("a key for this test"), "arknas-test-trim"
	if err := luks.Run([]luks.Secret{key}, "luksFormat", "--type", "luks2", "--pbkdf", "pbkdf2", "--pbkdf-force-iterations", "1000", "--key-file", "KEY0", dev); err != nil {
		t.Fatal(err)
	}
	for _, trim := range []bool{true, false} {
		if err := Open(dev, name, key, false, trim); err != nil {
			t.Fatal(err)
		}
		got := strings.Contains(run("dmsetup", "table", name), "allow_discards")
		err := exec.Command("blkdiscard", "/dev/mapper/"+name).Run()
		if e := luks.Run(nil, "close", name); e != nil {
			t.Fatal(e)
		}
		if got != trim || (err == nil) != trim {
			t.Errorf("wanted %v, the mapping says %v, and a drive that is told answers %v", trim, got, err)
		}
	}
}
