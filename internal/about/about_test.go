package about

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// table makes one as a BIOS does. vals are put at their places.
func table(kind byte, size int, vals map[int]any, words ...string) []byte {
	b := make([]byte, size)
	b[0], b[1] = kind, byte(size)
	for at, v := range vals {
		switch v := v.(type) {
		case int:
			b[at] = byte(v)
		case uint16:
			binary.LittleEndian.PutUint16(b[at:], v)
		case uint32:
			binary.LittleEndian.PutUint32(b[at:], v)
		case uint64:
			binary.LittleEndian.PutUint64(b[at:], v)
		}
	}
	for _, w := range words {
		b = append(append(b, w...), 0)
	}
	if len(words) == 0 {
		b = append(b, 0)
	}
	return append(b, 0)
}

func TestLook(t *testing.T) {
	root := t.TempDir()
	put := func(f, s string) {
		f = filepath.Join(root, f)
		os.MkdirAll(filepath.Dir(f), 0o755)
		if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const d = "sys/class/dmi/id/"
	put(d+"sys_vendor", "To Be Filled By O.E.M.\n")
	put(d+"product_name", "Example 100\n")
	put(d+"board_vendor", "Example  Boards\n")
	put(d+"board_name", "B1\n")
	put(d+"board_version", "Default string\n")
	put(d+"board_serial", "EX-1\n")
	put(d+"bios_vendor", "Example BIOS\n")
	put("proc/cpuinfo", "processor : 0\nmodel name : Example CPU\nphysical id : 0\ncore id : 0\nflags : fpu vmx aes\n\nprocessor : 1\nphysical id : 0\ncore id : 0\nflags : fpu vmx\n")
	put("proc/meminfo", "MemTotal: 1024 kB\n")
	put("dev/kvm", "")
	put("sys/devices/cpu_core/cpus", "0\n")
	put("sys/devices/cpu_atom/cpus", "1\n")
	for _, c := range []string{"cpu0", "cpu1"} {
		at := "sys/devices/system/cpu/" + c
		put(at+"/cpufreq/cpuinfo_max_freq", "5000000\n")
		put(at+"/cache/index0/level", "1\n")
		put(at+"/cache/index0/type", "Data\n")
		put(at+"/cache/index0/size", "48K\n")
		put(at+"/cache/index0/shared_cpu_list", c[3:]+"\n")
		put(at+"/cache/index3/level", "3\n")
		put(at+"/cache/index3/type", "Unified\n")
		put(at+"/cache/index3/size", "30M\n")
		put(at+"/cache/index3/shared_cpu_list", "0-1\n")
	}
	put("sys/class/net/eth0/device/x", "")
	put("sys/class/net/eth0/operstate", "up\n")
	put("sys/class/net/eth0/mtu", "1500\n")
	put("sys/class/net/eth0/speed", "-1\n")
	put("sys/class/net/bond0/bonding/mode", "active-backup 1\n")
	put("sys/class/net/bond0/bonding/slaves", "eth0 eth1\n")
	put("sys/class/net/bond0/mtu", "9000\n")
	put("sys/class/net/veth1/mtu", "1500\n")

	x := Look(root)
	if x.Maker != "" || x.Model != "Example 100" || x.Board != (Board{"Example Boards", "B1", "", "EX-1"}) || x.BIOS.Maker != "Example BIOS" {
		t.Errorf("%+v", x)
	}
	if !reflect.DeepEqual(x.CPU, CPU{"Example CPU", 1, 2, 0, 5000, []Cache{{1, "data", 96 << 10}, {3, "", 30 << 20}}, 1, 1, true}) || !x.Virtual || x.IOMMU {
		t.Errorf("%+v", x.CPU)
	}
	if !reflect.DeepEqual(x.Cards, []Card{{"bond0", false, 9000, 0, "active-backup", []string{"eth0", "eth1"}}, {"eth0", true, 1500, 0, "", nil}}) {
		t.Errorf("%+v", x.Cards)
	}
	if x.Memory.Bytes != 1<<20 || x.Memory.Most != 0 || x.Memory.Modules == nil {
		t.Errorf("%+v", x.Memory)
	}

	b := table(4, 0x30, map[int]any{0x16: uint16(3400)})
	b = append(b, table(16, 0x17, map[int]any{5: 3, 6: 5, 7: uint32(0x80000000), 0xd: uint16(4), 0xf: uint64(192 << 30)})...)
	b = append(b, table(17, 0x22, map[int]any{0xc: uint16(0x7fff), 0x10: 1, 0x12: 0x22, 0x15: uint16(5600), 0x17: 2, 0x1a: 3, 0x1c: uint32(48 << 10), 0x20: uint16(5200)}, "DIMM A1", "Example", "EX48")...)
	b = append(b, table(17, 0x22, map[int]any{0x10: 1}, "DIMM A2")...) // nothing is in this one
	b = append(b, table(17, 0x15, map[int]any{0xc: uint16(16 << 10), 0x10: 1, 0x12: 0x22, 0x17 - 8: 0}, "DIMM B1")...)
	b = append(b, table(127, 4, nil)...)
	put("sys/firmware/dmi/tables/DMI", string(b))
	put("sys/class/iommu/dmar0", "")
	x = Look(root)
	if want := (Memory{64 << 30, "DDR5", true, 192 << 30, 4, []Module{{"DIMM A1", 48 << 30, "DDR5", 5200, "Example", "EX48", 5600}, {"DIMM B1", 16 << 30, "DDR5", 0, "", "", 0}}, []string{"DIMM A2"}}); !reflect.DeepEqual(x.Memory, want) || x.CPU.Base != 3400 || !x.IOMMU {
		t.Errorf("%+v", x)
	}
	// What was cut off doesn't end the service.
	for i := range b {
		new(Info).tables(b[:i])
	}
}
