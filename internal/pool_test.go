package internal

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/parttable"
	"arrayinspect/internal/report"
)

// A tiny encoder for the label format ZFS stores on each pool device.
type enc struct{ bytes.Buffer }

func (e *enc) u32(v uint32) { binary.Write(e, binary.BigEndian, v) }
func (e *enc) str(s string) {
	e.u32(uint32(len(s)))
	e.WriteString(s)
	e.Write(make([]byte, (4-len(s)%4)%4))
}

type pair struct {
	k string
	v any
}

func list(ps ...pair) []byte {
	var e enc
	e.u32(0)
	e.u32(1)
	for _, p := range ps {
		var b enc
		b.str(p.k)
		switch v := p.v.(type) {
		case uint64:
			b.u32(8)
			b.u32(1)
			binary.Write(&b, binary.BigEndian, v)
		case string:
			b.u32(9)
			b.u32(1)
			b.str(v)
		case bool:
			b.u32(1)
			b.u32(0)
		case []byte:
			b.u32(19)
			b.u32(1)
			b.Write(v)
		case [][]byte:
			b.u32(20)
			b.u32(uint32(len(v)))
			for _, x := range v {
				b.Write(x)
			}
		}
		e.u32(uint32(b.Len() + 8))
		e.u32(uint32(b.Len() + 8))
		e.Write(b.Bytes())
	}
	e.u32(0)
	e.u32(0)
	return e.Bytes()
}

// device builds a drive holding one member of a two-way mirror.
func device(i int, pool, state, tops uint64, feature string) *disk.Disk {
	const size = 4 << 20
	leaf := func(n int) []byte { return list(pair{"type", "disk"}, pair{"guid", uint64(100 + n)}) }
	label := list(pair{"name", "tank"}, pair{"state", state}, pair{"txg", uint64(9)}, pair{"pool_guid", pool},
		pair{"top_guid", uint64(50)}, pair{"guid", uint64(100 + i)}, pair{"vdev_children", tops},
		pair{"vdev_tree", list(pair{"type", "mirror"}, pair{"guid", uint64(50)}, pair{"children", [][]byte{leaf(1), leaf(2)}})},
		pair{"features_for_read", list(pair{feature, true})})
	img := make([]byte, size+1<<20)
	for _, o := range []int{0, 256 << 10, size - 512<<10, size - 256<<10} {
		copy(img[1<<20+o+16<<10:], append([]byte{1, 1, 0, 0}, label...))
	}
	return &disk.Disk{Name: fmt.Sprint("d", i), Model: "TEST SSD", Serial: fmt.Sprintf("SER%05d", i), Bytes: int64(len(img)), R: bytes.NewReader(img),
		Table: parttable.Table{Kind: "gpt", Parts: []parttable.Part{{Number: 1, Start: 1 << 20, Bytes: size}}}}
}

func TestZFSPools(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "pools"), 0o755)
	os.WriteFile(filepath.Join(dir, "pools", "secretname.cfg"), []byte("diskFsType=\"zfs\"\ndiskUUID=\"77\"\ndiskId=\"TEST_SSD_SER00001\"\ndiskId.1=\"TEST_SSD_SER00002\"\n"), 0o644)
	const known = "org.illumos:lz4_compress"
	for _, c := range []struct {
		name  string
		disks []*disk.Disk
		level report.Level
		want  string
	}{
		{"good", []*disk.Disk{device(1, 77, 1, 1, known), device(2, 77, 1, 1, known)}, report.OK, "all 2 ZFS drives"},
		{"still in use", []*disk.Disk{device(1, 77, 0, 1, known), device(2, 77, 0, 1, known)}, report.Warn, "wasn't closed cleanly"},
		{"one drive gone", []*disk.Disk{device(1, 77, 1, 1, known)}, report.Stop, "drive not found"},
		{"log device gone", []*disk.Disk{device(1, 77, 1, 2, known), device(2, 77, 1, 2, known)}, report.Stop, "part of the ZFS pool is missing"},
		{"another pool's drive", []*disk.Disk{device(1, 77, 1, 1, known), device(2, 78, 1, 1, known)}, report.Stop, "don't belong together"},
		{"pool was replaced", []*disk.Disk{device(1, 78, 1, 1, known), device(2, 78, 1, 1, known)}, report.Stop, "different pool"},
		{"newer feature", []*disk.Disk{device(1, 77, 1, 1, "org.future:magic"), device(2, 77, 1, 1, "org.future:magic")}, report.Stop, "org.future:magic"},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, redact := range []bool{false, true} {
				r := Run(&Options{ConfigDir: dir, Disks: c.disks, Redact: redact})
				ok := false
				for _, f := range r.Findings {
					ok = ok || f.Level == c.level && strings.Contains(f.Title+f.Detail, c.want)
				}
				if !ok {
					t.Errorf("want %s %q: %+v", c.level, c.want, r.Findings)
				}
				var b bytes.Buffer
				r.JSON(&b)
				r.HTML(&b)
				if redact && (strings.Contains(b.String(), "secretname") || strings.Contains(b.String(), "SER0000")) {
					t.Error("the shareable report contains private names")
				}
			}
		})
	}
}
