package stick

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Drivers are those that early startup has for internal drives. The image is built with the
// same list.
var Drivers = []string{"ahci", "nvme", "vmd", "mmc_block", "sdhci_pci", "sdhci_acpi", "mpt3sas", "megaraid_sas", "virtio_pci", "virtio_blk", "virtio_scsi", "ata_piix"}

// from names the drivers that lead to a drive, or nothing for USB. Only with them can early
// startup reach it.
func from(disk string) (string, error) {
	if usb(disk) {
		return "", nil
	}
	at, err := filepath.EvalSymlinks("/sys/block/" + disk)
	if err != nil {
		return "", err
	}
	return lead(at, func(dir string) string {
		m, _ := filepath.EvalSymlinks(dir + "/driver/module")
		return filepath.Base(m)
	})
}

// lead goes up from a drive to the board.
func lead(at string, module func(dir string) string) (string, error) {
	var out []string
	for d := at; strings.Contains(d, "/devices/"); d = filepath.Dir(d) {
		if m := module(d); slices.Contains(Drivers, m) && !slices.Contains(out, m) {
			out = append([]string{m}, out...)
		}
	}
	if len(out) == 0 {
		return "", errors.New("ArkNAS can't start from a drive at this controller")
	}
	return strings.Join(out, ","), nil
}

// Need is how much room a drive has to have, from the list of partitions of the present one.
func need(mbr []byte) int64 {
	end := int64(0)
	for i := range 3 {
		p := mbr[446+16*i:]
		end = max(end, int64(binary.LittleEndian.Uint32(p[8:]))+int64(binary.LittleEndian.Uint32(p[12:])))
	}
	return end * 512
}

var named = regexp.MustCompile(`arknas\.id=[0-9a-f]{8}( arknas\.from=[a-z0-9_,]+)?`)

// rename gives a boot menu the number of its new drive, and the way to it.
func rename(menu []byte, id, from string) ([]byte, error) {
	if len(named.FindAll(menu, -1)) != 1 {
		return nil, errors.New("the boot menu isn't as expected")
	}
	s := "arknas.id=" + id
	if from != "" {
		s += " arknas.from=" + from
	}
	return named.ReplaceAllLiteral(menu, []byte(s)), nil
}

// Copy makes another drive one from which this server can start, with everything that is on
// the present one: the system and the settings. What was on it is lost. hold is called before
// the part with the settings is read, so that nobody changes them meanwhile, and gives a
// function that ends this. The first sector is written last, so an unfinished copy never starts.
func Copy(present, to string, hold func() (func(), error), tell func(done, all int64)) (id string, err error) {
	way, err := from(to)
	if err != nil {
		return "", err
	}
	src, err := os.Open("/dev/" + present)
	if err != nil {
		return "", err
	}
	defer src.Close()
	dst, err := os.OpenFile("/dev/"+to, os.O_RDWR|syscall.O_EXCL, 0)
	if err != nil {
		return "", fmt.Errorf("the drive is in use: %w", err)
	}
	defer dst.Close()
	mbr := make([]byte, 512)
	if _, err := src.ReadAt(mbr, 0); err != nil {
		return "", err
	}
	all := need(mbr)
	size, err := dst.Seek(0, io.SeekEnd)
	if err != nil {
		return "", err
	}
	if size < all+1<<20 {
		return "", fmt.Errorf("the drive is too small. It needs %d MB", all>>20+1)
	}
	blank := make([]byte, 1<<20)
	if _, err := dst.WriteAt(blank, 0); err != nil {
		return "", err
	}
	if _, err := dst.WriteAt(blank, size-1<<20); err != nil { // where other kinds of lists of partitions have a copy
		return "", err
	}
	done := int64(0)
	buf := make([]byte, 4<<20)
	part := func(a, b int64) error {
		for at := a; at < b; {
			n := min(int64(len(buf)), b-at)
			if _, err := src.ReadAt(buf[:n], at); err != nil {
				return fmt.Errorf("the present drive can't be read: %w", err)
			}
			if _, err := dst.WriteAt(buf[:n], at); err != nil {
				return fmt.Errorf("the new drive can't be written: %w", err)
			}
			at, done = at+n, done+n
			tell(done, 2*all)
		}
		return dst.Sync()
	}
	second := int64(binary.LittleEndian.Uint32(mbr[446+16+8:])) * 512
	if err := part(second, all); err != nil {
		return "", err
	}
	free, err := hold()
	if err != nil {
		return "", err
	}
	defer free()
	syscall.Syscall(syscall.SYS_IOCTL, src.Fd(), 0x1261, 0) // BLKFLSBUF, because the settings are written past the cache
	if err := part(512, second); err != nil {
		return "", err
	}
	// Read both again from the drives themselves.
	for _, f := range []*os.File{src, dst} {
		syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), 0x1261, 0)
	}
	again := make([]byte, len(buf))
	for at := int64(512); at < all; {
		n := min(int64(len(buf)), all-at)
		_, e1 := src.ReadAt(buf[:n], at)
		_, e2 := dst.ReadAt(again[:n], at)
		if err := errors.Join(e1, e2); err != nil {
			return "", err
		}
		if !bytes.Equal(buf[:n], again[:n]) {
			return "", errors.New("the new drive gives back something else than was written. It may be broken")
		}
		at, done = at+n, done+n
		tell(min(done, 2*all), 2*all)
	}
	rand.Read(mbr[440:444])
	id = hex.EncodeToString([]byte{mbr[443], mbr[442], mbr[441], mbr[440]})
	if way != "" {
		mbr[446+4] = 0xef // by which computers find the boot menu on internal drives
	}
	if _, err := dst.WriteAt(mbr, 0); err != nil {
		return "", err
	}
	if err := errors.Join(dst.Sync(), dst.Close()); err != nil {
		return "", err
	}
	spoil := func(err error) (string, error) { // nobody should start from half a copy
		if f, e := os.OpenFile("/dev/"+to, os.O_WRONLY, 0); e == nil {
			f.WriteAt(blank[:512], 0)
			f.Sync()
			f.Close()
		}
		return "", err
	}
	if out, err := exec.Command("blockdev", "--rereadpt", "/dev/"+to).CombinedOutput(); err != nil {
		return spoil(fmt.Errorf("the new drive can't be read again: %s", bytes.TrimSpace(out)))
	}
	p := ""
	for range 50 {
		if p, err = Partition(to, 1); err == nil {
			if _, err = os.Stat("/dev/" + p); err == nil {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		return spoil(err)
	}
	exec.Command("udevadm", "settle", "-t", "10").Run()
	// What the array was doing belongs to the present drive.
	r, err := OpenRegion(to, "config/journal.bin", true)
	if err != nil {
		return spoil(err)
	}
	for at := int64(0); at < r.Size() && err == nil; at += 1 << 20 {
		_, err = r.WriteAt(blank[:min(1<<20, r.Size()-at)], at)
	}
	err = errors.Join(err, r.Sync(), r.Close())
	if err == nil {
		err = setMenu(p, id, way)
	}
	if err != nil {
		return spoil(err)
	}
	return id, nil
}

func setMenu(part, id, way string) error {
	dir, err := os.MkdirTemp("/run", "arknas-copy")
	if err != nil {
		return err
	}
	defer os.Remove(dir)
	if err := syscall.Mount("/dev/"+part, dir, "vfat", syscall.MS_NOSUID|syscall.MS_NODEV|syscall.MS_NOEXEC, ""); err != nil {
		return err
	}
	f := dir + "/boot/grub/grub.cfg"
	b, err := os.ReadFile(f)
	if err == nil {
		b, err = rename(b, id, way)
	}
	if err == nil {
		var w *os.File
		if w, err = os.Create(f); err == nil {
			_, err = w.Write(b)
			err = errors.Join(err, w.Sync(), w.Close())
		}
	}
	return errors.Join(err, syscall.Unmount(dir, 0))
}

// Inside says whether the server was started from an internal drive, and its number.
func Inside() (id string) {
	b, _ := os.ReadFile("/proc/cmdline")
	in := false
	for _, f := range strings.Fields(string(b)) {
		if x, ok := strings.CutPrefix(f, "arknas.id="); ok {
			id = x
		}
		in = in || strings.HasPrefix(f, "arknas.from=")
	}
	if !in {
		return ""
	}
	return id
}

// Bytes is the size of a drive.
func Bytes(disk string) int64 {
	b, _ := os.ReadFile("/sys/block/" + disk + "/size")
	n, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return n * 512
}
