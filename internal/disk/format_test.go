package disk

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadFormat(t *testing.T) {
	shelf := "Read Capacity results:\n   Protection: prot_en=0, p_type=0, p_i_exponent=0\n   Last LBA=7814037167 (0x1d1c0beaf), Number of logical blocks=7814037168\n   Logical block length=520 bytes\n"
	f, err := ReadFormat(shelf)
	if err != nil || f.Block != 520 || f.Blocks != 7814037168 || f.Protection != 0 || f.Target() != 512 || f.Bytes() != 7814037168*512 {
		t.Fatalf("%+v %v", f, err)
	}
	if f.Why() == "" {
		t.Error("no reason")
	}
	f, _ = ReadFormat("   Protection: prot_en=1, p_type=1, p_i_exponent=0\n   Number of logical blocks=100\n   Logical block length=512 bytes\n")
	if f.Protection != 2 || f.Target() != 512 {
		t.Errorf("type 2: %+v", f)
	}
	if f, _ := ReadFormat("Logical block length=4160 bytes"); f.Target() != 4096 {
		t.Errorf("large sectors: %+v", f)
	}
	if _, err := ReadFormat("nothing"); err == nil {
		t.Error("nothing was read")
	}
	if ReadProgress("Progress indication: 22.95% done\n") != 22.95 || ReadProgress("") != -1 {
		t.Error("progress")
	}
}

func TestUnready(t *testing.T) {
	sys := t.TempDir()
	put := func(dev, file, s string) {
		p := filepath.Join(sys, "block", dev, file)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(s+"\n"), 0o644)
	}
	put("sdb", "size", "0")
	put("sdb", "device/type", "0")
	put("sdb", "device/model", "HUS726040ALS210")
	put("sdb", "device/serial", "K4K1ABCD")
	put("sdc", "size", "0") // an empty card reader
	put("sdc", "removable", "1")
	put("sdc", "device/type", "0")
	put("sdd", "size", "7814037168") // a usual drive
	put("sdd", "device/type", "0")
	put("sde", "size", "0") // a tape or changer isn't a disk
	put("sde", "device/type", "8")
	got := Unready(sys)
	if len(got) != 1 || got[0].Name != "sdb" || got[0].Serial != "K4K1ABCD" || got[0].Model != "HUS726040ALS210" {
		t.Fatalf("%+v", got)
	}
}
