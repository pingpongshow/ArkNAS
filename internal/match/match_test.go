package match

import (
	"testing"

	"arrayinspect/internal/disk"
)

func TestSame(t *testing.T) {
	sata := &disk.Disk{Model: "WDC WD40EFRX-68N32N0", Serial: "WD-WCC7K1234567"}
	nvme := &disk.Disk{Model: "PC SN810 NVMe WDC 1024GB", Serial: "21AB12345678"}
	sas := &disk.Disk{Model: "MZILS15THMLS", Serial: "S3XXNX0K100001", WWN: "5002538a00000010"}
	for _, c := range []struct {
		id   string
		d    *disk.Disk
		want bool
	}{
		{"WDC_WD40EFRX-68N32N0_WD-WCC7K1234567", sata, true},
		{"WDC_WD40EFRX-68N32N0_WD-WCC7K1234568", sata, false},
		{"WDC_WD40EFRX-68N32N0_WD-WCC7K12345678", sata, false}, // longer serial
		{"OTHER_MODEL_WD-WCC7K1234567", sata, false},
		{"PC_SN810_NVMe_WDC_1024GB_21AB12345678", nvme, true},
		{"MZILS15THMLS_S3XXNX0K100001_35002538a00000010", sas, true},
		{"MZILS15THMLS_S3XXNX0K100001", sas, true},
		{"MZILS15THMLS_S3XXNX0K100002_35002538a00000020", sas, false},
		{"", sata, false},
		{"USB_Disk_1", &disk.Disk{Model: "USB Disk", Serial: "1"}, false}, // serial too short to trust
	} {
		if got := Same(c.id, c.d); got != c.want {
			t.Errorf("%q: got %v", c.id, got)
		}
	}
}
