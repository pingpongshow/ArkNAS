package stick

import (
	"encoding/binary"
	"os"
	"strings"
	"testing"
)

func TestLead(t *testing.T) {
	by := map[string]string{"/sys/devices/pci0000:00/0000:00:1f.2": "ahci", "/sys/devices/pci0000:00/0000:00:1f.2/ata1/host0/target0:0:0/0:0:0:0": "sd_mod", "/sys/devices/pci0000:00/0000:00:0e.0": "vmd", "/sys/devices/pci0000:00/0000:00:0e.0/pci10000:e0/10000:e0:1b.0": "nvme"}
	m := func(d string) string {
		if by[d] == "" {
			return "."
		}
		return by[d]
	}
	if s, err := lead("/sys/devices/pci0000:00/0000:00:1f.2/ata1/host0/target0:0:0/0:0:0:0/block/sda", m); err != nil || s != "ahci" {
		t.Error(s, err)
	}
	if s, err := lead("/sys/devices/pci0000:00/0000:00:0e.0/pci10000:e0/10000:e0:1b.0/nvme/nvme0/nvme0n1", m); err != nil || s != "vmd,nvme" {
		t.Error(s, err)
	}
	if s, err := lead("/sys/devices/pci0000:00/0000:00:03.0/host1/sdb", m); err == nil {
		t.Error("an unknown controller is accepted", s)
	}
}

func TestRename(t *testing.T) {
	b, err := os.ReadFile("../../os/image/grub.cfg")
	if err != nil {
		t.Fatal(err)
	}
	stick := []byte(strings.Replace(string(b), "@ID@", "0badcafe", 1))
	in, err := rename(stick, "12345678", "vmd,nvme")
	if err != nil || !strings.Contains(string(in), " arknas.id=12345678 arknas.from=vmd,nvme $arknas_args") || strings.Contains(string(in), "0badcafe") {
		t.Error(err, string(in))
	}
	out, err := rename(in, "0badcafe", "")
	if err != nil || string(out) != string(stick) {
		t.Error("a stick made from an internal drive has another menu", err)
	}
	if _, err := rename(b, "1", ""); err == nil {
		t.Error("a menu without a number is accepted")
	}
}

func TestNeed(t *testing.T) {
	m := make([]byte, 512)
	for i, p := range [][2]uint32{{2048, 1000}, {3048, 5000}, {8048, 5000}} {
		binary.LittleEndian.PutUint32(m[446+16*i+8:], p[0])
		binary.LittleEndian.PutUint32(m[446+16*i+12:], p[1])
	}
	if need(m) != 13048*512 {
		t.Error(need(m))
	}
}
