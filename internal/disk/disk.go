// Package disk describes the server's drives. Nothing here opens a drive for
// writing.
package disk

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"arrayinspect/internal/parttable"
)

type Disk struct {
	Name      string // sda, nvme0n1, or a test image name
	Path      string
	Model     string
	Serial    string
	WWN       string // without any "naa." or "0x" prefix
	Bytes     int64
	Sector    int64
	Removable bool
	Transport string

	Table    parttable.Table
	TableErr error
	R        io.ReaderAt
	f        *os.File
}

// Open opens the drive read-only and reads its partition table.
func (d *Disk) Open() error {
	f, err := os.OpenFile(d.Path, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	Fresh(f)
	d.f, d.R = f, f
	if d.Bytes == 0 {
		n, err := f.Seek(0, io.SeekEnd)
		if err != nil {
			return err
		}
		d.Bytes = n
	}
	if d.Sector == 0 {
		d.Sector = 512
	}
	d.Table, d.TableErr = parttable.Read(f, d.Bytes, d.Sector)
	return nil
}

func (d *Disk) Close() {
	if d.f != nil {
		d.f.Close()
	}
}

// DataPart returns the partition Unraid would use: the first one.
func (d *Disk) DataPart() (parttable.Part, bool) {
	for _, p := range d.Table.Parts {
		if p.Number == 1 {
			return p, true
		}
	}
	return parttable.Part{}, false
}

// Section reads one partition as though it were a file.
func (d *Disk) Section(p parttable.Part) *io.SectionReader {
	return io.NewSectionReader(d.R, p.Start, p.Bytes)
}

type manifestDisk struct {
	File, Model, Serial, WWN, Transport string
	Sector                              int64
}

// Manifest lists disk images instead of real drives. Tests use it.
func Manifest(path string) ([]*Disk, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m []manifestDisk
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	var out []*Disk
	for _, x := range m {
		out = append(out, &Disk{Name: x.File, Path: filepath.Join(filepath.Dir(path), x.File), Model: x.Model,
			Serial: x.Serial, WWN: x.WWN, Sector: x.Sector, Transport: x.Transport})
	}
	return out, nil
}

// SaveManifest writes the list Manifest reads.
func SaveManifest(path string, ds []*Disk) error {
	var m []manifestDisk
	for _, d := range ds {
		m = append(m, manifestDisk{filepath.Base(d.Path), d.Model, d.Serial, d.WWN, d.Transport, d.Sector})
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	return os.WriteFile(path, b, 0o644)
}
