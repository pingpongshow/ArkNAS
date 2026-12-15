// Package test runs the inspector against the standard arrays, then against
// deliberately broken copies. Set ARRAYS to a folder made by cmd/mkarray.
package test

import (
	"crypto/sha256"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"arrayinspect/internal"
	"arrayinspect/internal/disk"
	"arrayinspect/internal/report"
	"arrayinspect/internal/superblock"
)

func root(t *testing.T) string {
	r := os.Getenv("ARRAYS")
	if r == "" {
		t.Skip("ARRAYS not set")
	}
	return r
}

func inspect(t *testing.T, dir string, change func([]*disk.Disk) []*disk.Disk) *report.Report {
	t.Helper()
	ds, err := disk.Manifest(filepath.Join(dir, "disks.json"))
	if err != nil {
		t.Fatal(err)
	}
	if change != nil {
		ds = change(ds)
	}
	defer func() {
		for _, d := range ds {
			d.Close()
		}
	}()
	return internal.Run(&internal.Options{ConfigDir: filepath.Join(dir, "config"), Disks: ds, Samples: 1000})
}

func has(r *report.Report, l report.Level, s string) bool {
	for _, f := range r.Findings {
		if f.Level == l && strings.Contains(f.Title+" "+f.Detail, s) {
			return true
		}
	}
	return false
}

func sum(t *testing.T, p string) [32]byte {
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	io.Copy(h, f)
	return [32]byte(h.Sum(nil))
}

func TestStandardArrays(t *testing.T) {
	dirs, _ := filepath.Glob(filepath.Join(root(t), "[0-9][0-9]-*"))
	if len(dirs) != 12 {
		t.Fatalf("found %d arrays, want 12", len(dirs))
	}
	for _, d := range dirs {
		t.Run(filepath.Base(d), func(t *testing.T) {
			imgs, _ := filepath.Glob(d + "/*.img")
			before := map[string][32]byte{}
			for _, i := range imgs {
				before[i] = sum(t, i)
			}
			var want string
			b, _ := os.ReadFile(d + "/expect.json")
			json.Unmarshal(b, &want)
			r := inspect(t, d, nil)
			if r.Verdict != want {
				t.Errorf("verdict %s, want %s: %+v", r.Verdict, want, r.Findings)
			}
			if !strings.Contains(d, "no-parity") && !has(r, report.OK, "match") {
				t.Errorf("parity not proven: %+v", r.Findings)
			}
			for _, i := range imgs {
				if sum(t, i) != before[i] {
					t.Errorf("%s changed", i)
				}
			}
		})
	}
}

// clone copies an array so a test can break it.
func clone(t *testing.T, name string) string {
	src, dst := filepath.Join(root(t), name), t.TempDir()
	if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	return dst
}

func editSuper(t *testing.T, dir string, f func(*superblock.Superblock)) {
	p := filepath.Join(dir, "config", "super.dat")
	b, _ := os.ReadFile(p)
	s, err := superblock.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	f(s)
	os.WriteFile(p, s.Encode(), 0o644)
}

func poke(t *testing.T, path string, off int64, b []byte) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteAt(b, off); err != nil {
		t.Fatal(err)
	}
}

const std = "03-two-parity-gpt"

func TestFaults(t *testing.T) {
	root(t)
	for _, c := range []struct {
		name, array string
		do          func(t *testing.T, dir string) func([]*disk.Disk) []*disk.Disk
		level       report.Level
		want        string
	}{
		{"missing disk", std, func(*testing.T, string) func([]*disk.Disk) []*disk.Disk {
			return func(d []*disk.Disk) []*disk.Disk { return d[1:] }
		}, report.Stop, "not found"},
		{"duplicate serial", std, func(*testing.T, string) func([]*disk.Disk) []*disk.Disk {
			return func(d []*disk.Disk) []*disk.Disk { c := *d[0]; return append(d, &c) }
		}, report.Stop, "same ID"},
		{"swapped serials", std, func(*testing.T, string) func([]*disk.Disk) []*disk.Disk {
			return func(d []*disk.Disk) []*disk.Disk { d[0].Serial, d[1].Serial = d[1].Serial, d[0].Serial; return d }
		}, report.Stop, "size mismatch"},
		{"resized", std, func(t *testing.T, dir string) func([]*disk.Disk) []*disk.Disk {
			editSuper(t, dir, func(s *superblock.Superblock) { s.Disks[2].SizeKB -= 4 })
			return nil
		}, report.Stop, "size mismatch"},
		{"order swapped", "04-old-sector-63", func(t *testing.T, dir string) func([]*disk.Disk) []*disk.Disk {
			editSuper(t, dir, func(s *superblock.Superblock) {
				s.Disks[1].ID, s.Disks[2].ID = s.Disks[2].ID, s.Disks[1].ID
			})
			return nil
		}, report.Stop, "different order"},
		{"one sector off", "01-one-parity-mbr", func(t *testing.T, dir string) func([]*disk.Disk) []*disk.Disk {
			poke(t, dir+"/slot01.img", 446+8, []byte{65})        // start one sector late
			poke(t, dir+"/slot01.img", 446+12, []byte{0xc0 - 8}) // and keep the length plausible
			editSuper(t, dir, func(s *superblock.Superblock) { s.Disks[1].SizeKB -= 4 })
			return nil
		}, report.Stop, "Parity doesn't match"},
		{"stale parity", std, func(t *testing.T, dir string) func([]*disk.Disk) []*disk.Disk {
			poke(t, dir+"/slot00.img", 64*512+100, []byte{0xAA})
			return nil
		}, report.Warn, "out of date"},
		{"disabled disk", std, func(t *testing.T, dir string) func([]*disk.Disk) []*disk.Disk {
			editSuper(t, dir, func(s *superblock.Superblock) { s.Disks[1].State = 4 })
			return nil
		}, report.Stop, "disabled"},
		{"damaged array file", std, func(t *testing.T, dir string) func([]*disk.Disk) []*disk.Disk {
			poke(t, dir+"/config/super.dat", 200, []byte{9})
			return nil
		}, report.Stop, "damaged"},
		{"damaged filesystem", std, func(t *testing.T, dir string) func([]*disk.Disk) []*disk.Disk {
			poke(t, dir+"/slot01.img", 64*512+60, []byte{0xEE})
			return nil
		}, report.Stop, "checksum is wrong"},
		{"wiped partition table", std, func(t *testing.T, dir string) func([]*disk.Disk) []*disk.Disk {
			poke(t, dir+"/slot01.img", 0, make([]byte, 512))
			return nil
		}, report.Stop, "no partition table"},
		{"main GPT copy damaged", std, func(t *testing.T, dir string) func([]*disk.Disk) []*disk.Disk {
			poke(t, dir+"/slot01.img", 512, make([]byte, 512)) // the backup copy is used
			return nil
		}, report.OK, "All 5 array disks"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := clone(t, c.array)
			r := inspect(t, dir, c.do(t, dir))
			if !has(r, c.level, c.want) {
				t.Errorf("expected %s containing %q, got %s: %+v", c.level, c.want, r.Verdict, r.Findings)
			}
		})
	}
}
