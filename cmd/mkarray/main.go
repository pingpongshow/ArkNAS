// Command mkarray builds the 12 standard test arrays as disk image files. It
// needs Linux with xfsprogs, btrfs-progs and cryptsetup, but no real disks.
package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/parity"
	"arrayinspect/internal/parttable"
	"arrayinspect/internal/superblock"
)

type dataDisk struct {
	slot int
	mb   int64
	fs   string
}

type array struct {
	Name   string
	P, Q   bool
	Table  string
	Start  int64
	Data   []dataDisk
	Expect string // the verdict a correct inspector gives
}

func xfs(slot int, mb int64) dataDisk { return dataDisk{slot, mb, "xfs"} }

func arrays() []array {
	var many []dataDisk
	for i := 1; i <= 28; i++ {
		many = append(many, dataDisk{i, 130 + int64(i%3)*8, "btrfs"})
	}
	return []array{
		{"01-one-parity-mbr", true, false, "mbr", 64, []dataDisk{xfs(1, 400), xfs(2, 400)}, "ready"},
		{"02-mixed-sizes-gpt", true, false, "gpt", 64, []dataDisk{xfs(1, 400), xfs(2, 352), xfs(3, 320)}, "ready"},
		{"03-two-parity-gpt", true, true, "gpt", 64, []dataDisk{xfs(1, 400), xfs(2, 352), xfs(3, 320)}, "ready"},
		{"04-old-sector-63", true, true, "mbr", 63, []dataDisk{xfs(1, 352), xfs(2, 352)}, "ready"},
		{"05-btrfs", true, true, "gpt", 2048, []dataDisk{{1, 300, "btrfs"}, {2, 260, "btrfs"}}, "ready"},
		{"06-encrypted-luks2", true, false, "gpt", 64, []dataDisk{{1, 360, "luks2"}, xfs(2, 400)}, "warnings"},
		{"07-encrypted-luks1", true, true, "gpt", 64, []dataDisk{{1, 360, "luks1"}, {2, 360, "luks1"}}, "warnings"},
		{"08-reiserfs", true, false, "mbr", 64, []dataDisk{{1, 360, "reiserfs"}, xfs(2, 400)}, "not-ready"},
		{"09-no-parity", false, false, "gpt", 64, []dataDisk{xfs(1, 400), xfs(2, 352)}, "warnings"},
		{"10-gaps-in-slots", true, true, "gpt", 64, []dataDisk{xfs(1, 352), xfs(4, 400), xfs(9, 320)}, "ready"},
		{"11-second-parity-only", false, true, "gpt", 64, []dataDisk{xfs(1, 352), xfs(2, 400)}, "ready"},
		{"12-thirty-disks", true, true, "gpt", 64, many, "ready"},
	}
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "mkarray:", err)
		os.Exit(1)
	}
}

func sh(stdin []byte, name string, args ...string) {
	c := exec.Command(name, args...)
	c.Stdin = bytes.NewReader(stdin)
	if o, err := c.CombinedOutput(); err != nil {
		must(fmt.Errorf("%s: %v\n%s", name, err, o))
	}
}

// makeFS creates a filesystem of exactly n bytes holding random files.
func makeFS(path, kind string, n int64) {
	f, err := os.Create(path)
	must(err)
	must(f.Truncate(n))
	must(f.Close())
	tmp, err := os.MkdirTemp("", "fill")
	must(err)
	defer os.RemoveAll(tmp)
	fill := n * 35 / 100
	if kind == "btrfs" {
		fill = n / 8 // small Btrfs filesystems need room for their own records
	}
	junk := make([]byte, fill)
	rand.Read(junk)
	must(os.WriteFile(tmp+"/data.bin", junk, 0o644))
	switch kind {
	case "xfs":
		proto := tmp + ".proto"
		must(os.WriteFile(proto, []byte("/\n0 0\nd--755 0 0\ndata.bin ---644 0 0 "+tmp+"/data.bin\n$\n"), 0o644))
		defer os.Remove(proto)
		sh(nil, "mkfs.xfs", "-q", "-f", "-p", proto, path)
	case "btrfs":
		sh(nil, "mkfs.btrfs", "-q", "-f", "-m", "single", "-d", "single", "--rootdir", tmp, path)
	case "luks1", "luks2":
		sh([]byte("test"), "cryptsetup", "luksFormat", "-q", "--type", kind, "--pbkdf", "pbkdf2", "--pbkdf-force-iterations", "1000", path, "-")
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		must(err)
		_, err = f.WriteAt(junk, 32<<20) // encrypted contents look random
		must(err)
		must(f.Close())
	case "reiserfs":
		sh(nil, "mkfs.reiserfs", "-q", "-f", "-f", path)
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		must(err)
		_, err = f.WriteAt(junk, n/2)
		must(err)
		must(f.Close())
	}
	// Some tools quietly enlarge the file when the contents don't fit.
	if s, err := os.Stat(path); err != nil || s.Size() != n {
		must(fmt.Errorf("the %s filesystem came out the wrong size", kind))
	}
}

func build(root string, a array) {
	dir := filepath.Join(root, a.Name)
	must(os.MkdirAll(filepath.Join(dir, "config"), 0o755))
	sb := &superblock.Superblock{Minor: 9, Patch: 35, Created: time.Unix(1700000000, 0), Updated: time.Unix(1700001000, 0),
		Events: 10, Clean: true, NumDisks: uint32(len(a.Data) + 2), Label: "TEST-ONLY"}
	for i := range sb.Disks {
		sb.Disks[i].Slot = i
	}
	var disks []*disk.Disk
	var big int64

	make1 := func(slot int, bytes int64) (*disk.Disk, *os.File, parttable.Part) {
		ser := fmt.Sprintf("T%sS%02d", a.Name[:2], slot)
		d := &disk.Disk{Path: filepath.Join(dir, fmt.Sprintf("slot%02d.img", slot)), Model: "QEMU HARDDISK", Serial: ser, Sector: 512, Transport: "sata"}
		f, err := os.Create(d.Path)
		must(err)
		must(f.Truncate(bytes))
		w := parttable.WriteGPT
		if a.Table == "mbr" {
			w = parttable.WriteMBR
		}
		p, err := w(f, bytes, a.Start)
		must(err)
		sb.Disks[slot] = superblock.Disk{Slot: slot, State: 7, SizeKB: uint64(p.Bytes / 4096 * 4), ID: "QEMU_HARDDISK_" + ser}
		disks = append(disks, d)
		return d, f, p
	}
	type col struct {
		f *os.File
		p parttable.Part
	}
	cols := map[int]col{}
	width := 0
	for _, x := range a.Data {
		_, f, p := make1(x.slot, x.mb<<20)
		n := p.Bytes / 4096 * 4096
		tmp := filepath.Join(dir, "fs.tmp")
		makeFS(tmp, x.fs, n)
		src, err := os.Open(tmp)
		must(err)
		_, err = io.Copy(io.NewOffsetWriter(f, p.Start), src)
		must(err)
		src.Close()
		os.Remove(tmp)
		cols[x.slot-1] = col{f, parttable.Part{Start: p.Start, Bytes: n}}
		width, big = max(width, x.slot), max(big, x.mb)
	}
	var pf, qf *os.File
	var pp parttable.Part
	if a.P {
		_, pf, pp = make1(superblock.SlotP, (big+16)<<20)
	}
	if a.Q {
		_, qf, pp = make1(superblock.SlotQ, (big+16)<<20)
	}
	if pf != nil || qf != nil {
		const block = 1 << 20
		size := pp.Bytes / 4096 * 4096
		store := make([][]byte, width)
		for off := int64(0); off < size; off += block {
			bufs := make([][]byte, width)
			for i, c := range cols {
				if off >= c.p.Bytes {
					continue
				}
				if store[i] == nil {
					store[i] = make([]byte, block)
				}
				clear(store[i])
				_, err := c.f.ReadAt(store[i][:min(block, c.p.Bytes-off)], c.p.Start+off)
				must(err)
				bufs[i] = store[i]
			}
			p, q := parity.Compute(bufs, block)
			n := min(block, size-off)
			if pf != nil {
				_, err := pf.WriteAt(p[:n], pp.Start+off)
				must(err)
			}
			if qf != nil {
				_, err := qf.WriteAt(q[:n], pp.Start+off)
				must(err)
			}
		}
	}
	must(os.WriteFile(filepath.Join(dir, "config", "super.dat"), sb.Encode(), 0o644))
	must(os.WriteFile(filepath.Join(dir, "config", "disk.cfg"), []byte("startArray=\"yes\"\r\n"), 0o644))
	must(disk.SaveManifest(filepath.Join(dir, "disks.json"), disks))
	b, _ := json.Marshal(a.Expect)
	must(os.WriteFile(filepath.Join(dir, "expect.json"), b, 0o644))
	fmt.Println("built", a.Name)
}

func main() {
	if len(os.Args) != 2 {
		must(fmt.Errorf("usage: mkarray FOLDER"))
	}
	for _, a := range arrays() {
		build(os.Args[1], a)
	}
}
