package vm

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// OwnDrive is a whole drive that a machine could have for itself.
type OwnDrive struct {
	File  string `json:"file"` // "/dev/disk/by-id/…", which stays the same
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
	By    string `json:"by,omitempty"` // the machine that has it
}

// FreeDrives are those that the server doesn't use. sys is /sys, and dev is /dev. disks are the
// kernel's names of all that the server uses.
func FreeDrives(sys, dev string, disks []string) []OwnDrive {
	out, best := []OwnDrive{}, map[string]string{}
	ls, _ := os.ReadDir(filepath.Join(dev, "disk/by-id"))
	rank := func(n string) int {
		for i, p := range []string{"ata-", "nvme-", "scsi-", "usb-", "virtio-"} {
			if strings.HasPrefix(n, p) && !strings.HasPrefix(n, "nvme-eui") && !strings.HasPrefix(n, "nvme-nvme.") {
				return i
			}
		}
		return 9
	}
	for _, l := range ls {
		at, err := filepath.EvalSymlinks(filepath.Join(dev, "disk/by-id", l.Name()))
		if err != nil || rank(l.Name()) == 9 {
			continue
		}
		k := filepath.Base(at)
		if Whole(sys, k) != k || slices.ContainsFunc(disks, func(d string) bool { return Shared(sys, d, k) }) {
			continue
		}
		if o, ok := best[k]; !ok || rank(l.Name()) < rank(o) || rank(l.Name()) == rank(o) && len(l.Name()) < len(o) {
			best[k] = l.Name()
		}
	}
	for k, l := range best {
		p := filepath.Join(sys, "class/block", k)
		n, _ := strconv.ParseInt(word(p+"/size"), 10, 64)
		if n == 0 || strings.HasPrefix(k, "sr") || strings.HasPrefix(k, "zd") || strings.HasPrefix(k, "dm-") {
			continue
		}
		name := strings.Join(strings.Fields(word(p+"/device/vendor")+" "+word(p+"/device/model")), " ")
		out = append(out, OwnDrive{File: "/dev/disk/by-id/" + l, Name: strings.TrimPrefix(name, "ATA "), Bytes: n * 512})
	}
	slices.SortFunc(out, func(a, b OwnDrive) int { return strings.Compare(a.File, b.File) })
	return out
}
