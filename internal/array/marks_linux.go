package array

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"log"
	"os"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/driver"
)

// Marks reads where each kind of filesystem notes that it was used: XFS in its first
// sector, Btrfs at 64 KB, and ZFS in the 128 KB after 128 KB.
func (y *System) Marks(s *driver.Status) map[int]string {
	ms, err := y.Members()
	if err != nil {
		return nil
	}
	out := map[int]string{}
	for i, m := range ms {
		if isParity(i) || m.ID != s.Slot[i].ID {
			continue
		}
		h, err := markOf("/dev/" + m.Device)
		if err != nil {
			log.Printf("%s can't be compared at the next start: %v", SlotName(i), err)
			continue
		}
		out[i] = h
	}
	return out
}

func markOf(dev string) (string, error) {
	f, err := os.Open(dev)
	if err != nil {
		return "", err
	}
	defer f.Close()
	disk.Fresh(f) // the array writes past what the kernel remembers of the partition
	b := make([]byte, 256<<10)
	if _, err := f.ReadAt(b, 0); err != nil {
		return "", err
	}
	// Of an encrypted one, only the contents count. Its header changes with its keys.
	if string(b[:6]) == "LUKS\xba\xbe" {
		at := int64(16 << 20)
		if binary.BigEndian.Uint16(b[6:]) == 1 {
			at = int64(binary.BigEndian.Uint32(b[104:])) * 512
		}
		if _, err := f.ReadAt(b, at); err != nil {
			return "", err
		}
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:12]), nil
}
