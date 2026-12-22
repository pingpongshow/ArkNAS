package array

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReformat(t *testing.T) {
	sys := t.TempDir()
	for f, v := range map[string]string{"size": "0", "device/type": "0", "device/model": "HUS726040ALS210", "device/serial": "K4K1ABCD"} {
		p := filepath.Join(sys, "block", "sdb", f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(v+"\n"), 0o644)
	}
	active, locked := false, true
	var started []string
	oldSys, oldRun, oldUnlock, oldRelock, oldMay := sysRoot, formatRun, unlock, relock, mayUse
	defer func() { sysRoot, formatRun, unlock, relock, mayUse = oldSys, oldRun, oldUnlock, oldRelock, oldMay }()
	sysRoot = sys
	formatWait = 0
	said := ""
	unlock = func(string) error { locked = false; return nil }
	relock = func(string) error { locked = true; return nil }
	mayUse = func(string) error { return nil }
	formatRun = func(name string, a ...string) ([]byte, error) {
		switch name {
		case "systemctl":
			if active {
				return nil, nil
			}
			return nil, errors.New("inactive")
		case "sg_requests":
			if active {
				return []byte("Progress indication: 41.5% done\n"), nil
			}
			return []byte("No sense\n"), nil
		case "journalctl":
			return []byte(said), nil
		case "sg_readcap":
			return []byte("   Protection: prot_en=0, p_type=0\n   Number of logical blocks=7814037168\n   Logical block length=520 bytes\n"), nil
		case "systemd-run":
			started = a
			return nil, nil
		}
		return nil, errors.New("unknown " + name)
	}
	y := &System{}
	l := y.Unready()
	if len(l) != 1 || l[0].Reformat != 512 || l[0].Bytes != 7814037168*512 || l[0].Formatting != nil || !strings.Contains(l[0].Refuse[0], "520 bytes") {
		t.Fatalf("%+v", l)
	}
	if y.Reformat("K4K1ABCD", "") == nil || y.Reformat("K4K1ABCD", "wrong") == nil || y.Reformat("NOPE", "NOPE") == nil || started != nil {
		t.Fatal("it began without the serial number repeated")
	}
	if err := y.Reformat("K4K1ABCD", " k4k1abcd "); err != nil {
		t.Fatal(err)
	}
	cmd := strings.Join(started, " ")
	if locked || !strings.Contains(cmd, "--unit arknas-format-sdb") || !strings.Contains(cmd, "sg_format --format --quick --size=512 --fmtpinfo=0 /dev/sdb") || !strings.Contains(cmd, "/sys/block/sdb/device/rescan") || !strings.Contains(cmd, "blockdev --setro /dev/sdb") {
		t.Errorf("%v %s", locked, cmd)
	}
	said = "Started x\nsg_format failed: Illegal request, Invalid field in parameter list\n"
	if err := y.Reformat("K4K1ABCD", "K4K1ABCD"); err == nil || !strings.Contains(err.Error(), "Illegal request, Invalid field") {
		t.Errorf("a refusal isn't told: %v", err)
	}
	if refused(said+"Started x\n") != "" {
		t.Error("an earlier refusal counts")
	}
	active = true
	if l := y.Unready(); len(l) != 1 || l[0].Formatting == nil || *l[0].Formatting != 41.5 || l[0].Reformat != 0 {
		t.Errorf("while it runs: %+v", l)
	}
	if y.Reformat("K4K1ABCD", "K4K1ABCD") == nil {
		t.Error("it began twice")
	}
	// It finished while nothing watched, as after a restart: it's read again.
	active, block, again := false, "512", ""
	oldReread := reread
	defer func() { reread = oldReread }()
	reread = func(n string) { again = n }
	formatRun = func(name string, a ...string) ([]byte, error) {
		if name == "sg_readcap" {
			return []byte("Number of logical blocks=7814037168\nLogical block length=" + block + " bytes\n"), nil
		}
		return nil, errors.New("no")
	}
	if l := y.Unready(); again != "sdb" || l[0].Reformat != 0 {
		t.Errorf("not read again: %q %+v", again, l)
	}
}
