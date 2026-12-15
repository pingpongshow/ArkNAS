// Package about reads what a computer says about its parts: the tables that its BIOS leaves
// in memory (SMBIOS), and what the kernel found out. What isn't told stays empty.
package about

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Info is what people see under "System information".
type Info struct {
	Maker   string `json:"maker,omitempty"` // of the whole computer
	Model   string `json:"model,omitempty"`
	Board   Board  `json:"board"`
	BIOS    BIOS   `json:"bios"`
	CPU     CPU    `json:"cpu"`
	Virtual bool   `json:"virtual"` // virtual machines can use the processor itself (HVM)
	IOMMU   bool   `json:"iommu"`   // devices can be given to them
	Memory  Memory `json:"memory"`
	Cards   []Card `json:"networks"`
	Kernel  string `json:"kernel"`
	OpenSSL string `json:"openssl,omitempty"`
}

// Board is the motherboard. Its serial number is only for administrators.
type Board struct {
	Maker   string `json:"maker,omitempty"`
	Model   string `json:"model,omitempty"`
	Version string `json:"version,omitempty"`
	Serial  string `json:"serial,omitempty"`
}

// BIOS is what starts the computer.
type BIOS struct {
	Maker   string `json:"maker,omitempty"`
	Version string `json:"version,omitempty"`
	Date    string `json:"date,omitempty"`
}

// CPU is the processor. Its speeds are in MHz.
type CPU struct {
	Model   string  `json:"model,omitempty"`
	Cores   int     `json:"cores"`
	Threads int     `json:"threads"`
	Base    int     `json:"base_mhz,omitempty"`
	Most    int     `json:"most_mhz,omitempty"`
	Caches  []Cache `json:"caches"`
	Strong  int     `json:"strong_cores,omitempty"` // if it has two kinds of cores
	Small   int     `json:"small_cores,omitempty"`
	AES     bool    `json:"aes,omitempty"` // encryption costs it nearly nothing
}

// Cache is all of one kind together.
type Cache struct {
	Level int    `json:"level"`
	Kind  string `json:"kind,omitempty"` // "data" or "instructions", or empty for both
	Bytes uint64 `json:"bytes"`
}

// Memory is what is built in, and what would fit.
type Memory struct {
	Bytes   uint64   `json:"bytes"` // of all modules, or what the kernel uses if they aren't told
	Kind    string   `json:"kind,omitempty"`
	ECC     bool     `json:"ecc,omitempty"`
	Most    uint64   `json:"most_bytes,omitempty"`
	Slots   int      `json:"slots,omitempty"`
	Modules []Module `json:"modules"`
	Free    []string `json:"free_slots,omitempty"` // the names of those with nothing in them
}

// Module is one that is built in.
type Module struct {
	Slot  string `json:"slot,omitempty"`
	Bytes uint64 `json:"bytes"`
	Kind  string `json:"kind,omitempty"`
	Speed int    `json:"speed,omitempty"` // as it's used, in millions of transfers a second
	Maker string `json:"maker,omitempty"`
	Part  string `json:"part,omitempty"`
	Rated int    `json:"rated_speed,omitempty"` // what it could do
}

// Card is a network card, or a bond of several.
type Card struct {
	Name string   `json:"name"`
	Up   bool     `json:"up"`
	MTU  int      `json:"mtu"`
	Mbit int      `json:"mbit,omitempty"`
	Bond string   `json:"bond,omitempty"` // how it shares the work
	Of   []string `json:"of,omitempty"`   // the cards in it
}

// Makers leave such words in their tables when they had nothing to say.
var empty = []string{"to be filled by o.e.m.", "to be filled by o.e.m", "default string", "not specified", "not applicable", "not available", "system manufacturer", "system product name", "system version", "system serial number", "base board serial number", "base board version", "type2 - board serial number", "o.e.m.", "oem", "none", "n/a", "unknown", "undefined", "empty", "no dimm", "0123456789", "123456789", "x.x", "-"}

func clean(s string) string {
	s = strings.Join(strings.Fields(strings.ToValidUTF8(s, "")), " ")
	if slices.Contains(empty, strings.ToLower(s)) || strings.Trim(s, "0. xX") == "" {
		return ""
	}
	return s
}

// Look reads all of it. root is "", or a folder in a test.
func Look(root string) Info {
	text := func(f string) string {
		b, _ := os.ReadFile(root + f)
		return strings.TrimSpace(strings.ReplaceAll(string(b), "\x00", ""))
	}
	number := func(f string) int { n, _ := strconv.Atoi(text(f)); return max(n, 0) }
	const d = "/sys/class/dmi/id/"
	x := Info{Maker: clean(text(d + "sys_vendor")), Model: clean(text(d + "product_name")), Kernel: text("/proc/sys/kernel/osrelease"),
		Board: Board{clean(text(d + "board_vendor")), clean(text(d + "board_name")), clean(text(d + "board_version")), clean(text(d + "board_serial"))},
		BIOS:  BIOS{clean(text(d + "bios_vendor")), clean(text(d + "bios_version")), clean(text(d + "bios_date"))}}

	// The processor.
	cores, chip, can := map[string]bool{}, "", false
	for _, l := range strings.Split(text("/proc/cpuinfo"), "\n") {
		k, v, _ := strings.Cut(l, ":")
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "model name":
			x.CPU.Model = v
		case "processor":
			x.CPU.Threads++
		case "physical id":
			chip = v
		case "core id":
			cores[chip+"/"+v] = true
		case "flags":
			f := strings.Fields(v)
			can = can || slices.Contains(f, "vmx") || slices.Contains(f, "svm")
			x.CPU.AES = x.CPU.AES || slices.Contains(f, "aes")
		}
	}
	x.CPU.Cores = max(len(cores), min(x.CPU.Threads, 1))
	_, err := os.Stat(root + "/dev/kvm")
	x.Virtual = can && err == nil
	units, _ := os.ReadDir(root + "/sys/class/iommu")
	x.IOMMU = len(units) > 0
	x.CPU.Caches = caches(root)
	x.CPU.Strong, x.CPU.Small = coresOf(root, "cpu_core"), coresOf(root, "cpu_atom")
	if x.CPU.Strong == 0 || x.CPU.Small == 0 {
		x.CPU.Strong, x.CPU.Small = 0, 0
	}
	fs, _ := filepath.Glob(root + "/sys/devices/system/cpu/cpu[0-9]*/cpufreq")
	for _, f := range fs { // fast and efficient cores differ
		f = strings.TrimPrefix(f, root)
		x.CPU.Base = max(x.CPU.Base, number(f+"/base_frequency")/1000)
		x.CPU.Most = max(x.CPU.Most, number(f+"/cpuinfo_max_freq")/1000)
	}

	b, _ := os.ReadFile(root + "/sys/firmware/dmi/tables/DMI")
	x.tables(b)
	if x.Memory.Modules == nil {
		x.Memory.Modules = []Module{}
	}
	if x.Memory.Bytes == 0 {
		for _, l := range strings.Split(text("/proc/meminfo"), "\n") {
			if f := strings.Fields(l); len(f) > 1 && f[0] == "MemTotal:" {
				n, _ := strconv.ParseUint(f[1], 10, 64)
				x.Memory.Bytes = n << 10
			}
		}
	}

	x.Cards = []Card{}
	ns, _ := os.ReadDir(root + "/sys/class/net")
	for _, n := range ns {
		at := "/sys/class/net/" + n.Name()
		_, real := os.Stat(root + at + "/device")
		_, bond := os.Stat(root + at + "/bonding")
		if real != nil && bond != nil {
			continue
		}
		c := Card{Name: n.Name(), Up: text(at+"/operstate") == "up", MTU: number(at + "/mtu"), Mbit: number(at + "/speed")}
		if c.Mbit > 10_000_000 { // "unknown" as a number without a sign
			c.Mbit = 0
		}
		if bond == nil {
			c.Bond, _, _ = strings.Cut(text(at+"/bonding/mode"), " ")
			c.Of = strings.Fields(text(at + "/bonding/slaves"))
		}
		x.Cards = append(x.Cards, c)
	}
	slices.SortStableFunc(x.Cards, func(a, b Card) int { // bonds first, then what is connected
		rank := func(c Card) int {
			switch {
			case c.Bond != "":
				return 0
			case c.Up:
				return 1
			}
			return 2
		}
		return rank(a) - rank(b)
	})
	return x
}

// coresOf counts the cores of one kind, if the processor has two.
func coresOf(root, kind string) int {
	b, _ := os.ReadFile(root + "/sys/devices/" + kind + "/cpus")
	seen := map[string]bool{}
	for _, p := range strings.Split(strings.TrimSpace(string(b)), ",") {
		a, c, two := strings.Cut(p, "-")
		x, err := strconv.Atoi(a)
		y := x
		if two {
			y, _ = strconv.Atoi(c)
		}
		if err != nil || y > 4095 {
			continue
		}
		for ; x <= y; x++ {
			t, err := os.ReadFile(root + "/sys/devices/system/cpu/cpu" + strconv.Itoa(x) + "/topology/thread_siblings_list")
			if err != nil {
				t = []byte(strconv.Itoa(x))
			}
			seen[string(t)] = true
		}
	}
	return len(seen)
}

// caches adds up what the cores have. Those that several share are counted once.
func caches(root string) []Cache {
	out, seen := []Cache{}, map[string]bool{}
	fs, _ := filepath.Glob(root + "/sys/devices/system/cpu/cpu[0-9]*/cache/index[0-9]*")
	for _, f := range fs {
		get := func(n string) string { b, _ := os.ReadFile(f + "/" + n); return strings.TrimSpace(string(b)) }
		c := Cache{Kind: map[string]string{"Data": "data", "Instruction": "instructions"}[get("type")]}
		c.Level, _ = strconv.Atoi(get("level"))
		key := get("level") + get("type") + " " + get("shared_cpu_list")
		size, shift := get("size"), 0
		if s, ok := strings.CutSuffix(size, "K"); ok {
			size, shift = s, 10
		} else if s, ok := strings.CutSuffix(size, "M"); ok {
			size, shift = s, 20
		}
		n, _ := strconv.ParseUint(size, 10, 32)
		if c.Level == 0 || n == 0 || seen[key] {
			continue
		}
		seen[key] = true
		c.Bytes = n << shift
		if i := slices.IndexFunc(out, func(o Cache) bool { return o.Level == c.Level && o.Kind == c.Kind }); i >= 0 {
			out[i].Bytes += c.Bytes
		} else {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b Cache) int {
		if a.Level != b.Level {
			return a.Level - b.Level
		}
		return strings.Compare(a.Kind, b.Kind)
	})
	return out
}

var kinds = map[byte]string{0x12: "DDR", 0x13: "DDR2", 0x18: "DDR3", 0x1a: "DDR4", 0x1b: "LPDDR", 0x1c: "LPDDR2", 0x1d: "LPDDR3", 0x1e: "LPDDR4", 0x20: "HBM", 0x21: "HBM2", 0x22: "DDR5", 0x23: "LPDDR5"}

// tables reads the BIOS's own, as https://www.dmtf.org/standards/smbios describes them. Each
// has a head of four bytes with its kind and length, its values, and its texts.
func (x *Info) tables(b []byte) {
	for len(b) >= 4 && int(b[1]) >= 4 && int(b[1]) <= len(b) {
		t := b[:b[1]]
		end := bytes.Index(b[len(t):], []byte{0, 0})
		if end < 0 {
			return
		}
		words := strings.Split(string(b[len(t):len(t)+end]), "\x00")
		b = b[len(t)+end+2:]
		num := func(at, size int) uint64 {
			if at+size > len(t) {
				return 0
			}
			var n [8]byte
			copy(n[:], t[at:at+size])
			return binary.LittleEndian.Uint64(n[:])
		}
		word := func(at int) string {
			if n := int(num(at, 1)); n > 0 && n <= len(words) {
				return clean(words[n-1])
			}
			return ""
		}
		switch t[0] {
		case 4:
			if x.CPU.Base == 0 {
				x.CPU.Base = int(num(0x16, 2))
			}
		case 16:
			if num(5, 1) != 3 { // not the computer's main memory
				continue
			}
			most := num(7, 4) << 10
			if num(7, 4) == 0x80000000 {
				most = num(0xf, 8)
			}
			x.Memory.Most += most
			x.Memory.Slots += int(num(0xd, 2))
			x.Memory.ECC = x.Memory.ECC || num(6, 1) == 5 || num(6, 1) == 6
		case 17:
			n := num(0xc, 2)
			m := Module{Slot: word(0x10), Kind: kinds[byte(num(0x12, 1))], Speed: int(num(0x20, 2)), Maker: word(0x17), Part: word(0x1a)}
			switch {
			case n == 0 || n == 0xffff:
				x.Memory.Free = append(x.Memory.Free, word(0x10))
				continue
			case n == 0x7fff:
				m.Bytes = num(0x1c, 4) & 0x7fffffff << 20
			case n&0x8000 != 0:
				m.Bytes = n & 0x7fff << 10
			default:
				m.Bytes = n << 20
			}
			m.Rated = int(num(0x15, 2)) % 0xffff
			if m.Speed == 0 || m.Speed == 0xffff {
				m.Speed = m.Rated
			}
			x.Memory.Modules = append(x.Memory.Modules, m)
			x.Memory.Bytes += m.Bytes
			if x.Memory.Kind == "" {
				x.Memory.Kind = m.Kind
			}
		case 127:
			return
		}
	}
}
