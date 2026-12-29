package array

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/fsprobe"
	"arrayinspect/internal/luks"
	"arrayinspect/internal/recrypt"
)

// mapped is the name of an unlocked disk.
func mapped(slot int) string { return fmt.Sprintf("arknas-disk%d", slot) }

// node is the device with the filesystem: what is inside an unlocked disk, or else
// the array's own device.
func node(slot int) string {
	if unlocked(slot) {
		return "/dev/mapper/" + mapped(slot)
	}
	return device(slot)
}

// unlocked also makes sure that the mapping belongs to this disk.
func unlocked(slot int) bool {
	p, err := os.Readlink("/dev/mapper/" + mapped(slot))
	if err != nil {
		return false
	}
	return recrypt.Under(filepath.Base(p), filepath.Base(device(slot)))
}

var cryptsetup = luks.Run

// raw is where a disk's encrypted contents can be read, whether the array runs or not.
func raw(s *driver.Status, slot int) (string, error) {
	if s.State == driver.Started {
		return device(slot), nil
	}
	if n := s.Slot[slot].MemberName; n != "" && s.Slot[slot].MemberKB != 0 {
		return "/dev/" + n, nil
	}
	return "", fmt.Errorf("%s isn't connected", SlotName(slot))
}

var luksMagic = []byte("LUKS\xba\xbe")

func (y *System) Vaults(s *driver.Status) (out []Vault, err error) {
	for i, d := range s.Slot {
		if isParity(i) || d.State&active == 0 || d.SizeKB == 0 {
			continue
		}
		if s.State == driver.Started {
			if k := y.look(i, int64(d.SizeKB)<<10); k.vault {
				out = append(out, Vault{Slot: i, Open: unlocked(i), Damaged: k.broken})
			}
			continue
		}
		dev, err := raw(s, i)
		if err != nil {
			continue
		}
		v, broken, err := vaulted(dev)
		if err != nil {
			return nil, err
		}
		if v {
			out = append(out, Vault{Slot: i, Damaged: broken})
		}
	}
	return out, nil
}

// vaulted reports whether a device is or was encrypted. LUKS 2 keeps a second header,
// so a damaged first one can still be recognised.
func vaulted(dev string) (is, broken bool, err error) {
	f, err := os.Open(dev)
	if err != nil {
		return false, false, err
	}
	defer f.Close()
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return false, false, err
	}
	// What is at the start looks like a filesystem then, but only a part of it can be read.
	if s := recrypt.Look(f, size); s.Tail && s.Moving {
		return true, false, nil
	}
	b := make([]byte, 512)
	if _, err := f.ReadAt(b, 0); err != nil {
		return false, false, err
	}
	if bytes.HasPrefix(b, luksMagic) {
		return true, cryptsetup(nil, "isLuks", dev) != nil, nil
	}
	for at := int64(16 << 10); at <= 4<<20; at *= 2 { // the places the format allows
		if _, err := f.ReadAt(b, at); err == nil && bytes.HasPrefix(b, []byte("SKUL\xba\xbe")) {
			return true, true, nil
		}
	}
	return false, false, nil
}

func (y *System) Try(s *driver.Status, slot int, key Secret) error {
	dev, err := raw(s, slot)
	if err != nil {
		return err
	}
	return recrypt.Test(dev, key)
}

func (y *System) Hold(k Secret) {
	y.mu.Lock()
	defer y.mu.Unlock()
	y.kept = len(k) == 0
	if len(k) == 0 {
		for _, k := range y.keys {
			k.Wipe()
		}
		y.keys = nil
		return
	}
	// The latest one is the last: new disks get it.
	y.keys = slices.DeleteFunc(y.keys, func(x Secret) bool { return bytes.Equal(x, k) })
	y.keys = append(y.keys, bytes.Clone(k))
}

// KeptLocked reports whether someone locked the disks on purpose. They aren't unlocked
// by themselves then.
func (y *System) KeptLocked() bool { y.mu.Lock(); defer y.mu.Unlock(); return y.kept }

func (y *System) Keys() (out []Secret) {
	y.mu.Lock()
	defer y.mu.Unlock()
	for _, k := range y.keys {
		out = append(out, bytes.Clone(k))
	}
	return out
}

// open unlocks one disk with any of the keys in memory.
func (y *System) open(slot int, k *seen, ro bool) error {
	if unlocked(slot) {
		return nil
	}
	if !k.vault || k.broken {
		return errors.New("it isn't encrypted, or its header is damaged")
	}
	err := ErrLocked
	for _, key := range y.Keys() {
		if err = recrypt.Open(device(slot), mapped(slot), key, ro, false); err == nil {
			y.unknow(slot)
			if !unlocked(slot) {
				return errors.New("Linux doesn't show the unlocked disk")
			}
			return nil
		} else if !errors.Is(err, ErrKey) {
			return err
		}
	}
	return err
}

// unknow makes the next look read a disk again.
func (y *System) unknow(slot int) { y.mu.Lock(); delete(y.known, slot); y.mu.Unlock() }

// shut locks a disk again. Nothing happens if it isn't unlocked.
func (y *System) shut(slot int) error {
	if !unlocked(slot) {
		return nil
	}
	y.halt(slot)
	var err error
	for range 50 {
		if err = cryptsetup(nil, "close", mapped(slot)); err == nil {
			y.unknow(slot)
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("%s can't be locked: %w", SlotName(slot), err)
}

// unlockAll opens every encrypted disk that a key in memory opens.
func (y *System) unlockAll(s *driver.Status) {
	if len(y.Keys()) == 0 {
		return
	}
	y.mu.Lock()
	ro := y.readonly
	y.mu.Unlock()
	for i, d := range s.Slot {
		if isParity(i) || d.State&active == 0 || d.SizeKB == 0 {
			continue
		}
		k := y.look(i, int64(d.SizeKB)<<10)
		if !k.vault || k.broken || unlocked(i) {
			continue
		}
		if err := y.open(i, k, ro); err != nil {
			y.mu.Lock()
			if x := y.known[i]; x != nil && errors.Is(err, ErrKey) {
				x.why = "Encrypted. The key in memory doesn't open this disk."
			} else if x != nil {
				x.why = "Encrypted. It can't be unlocked: " + err.Error()
			}
			y.mu.Unlock()
		}
	}
}

func (y *System) AddKey(s *driver.Status, slot int, old, new Secret) error {
	if s.State != driver.Started {
		return errors.New("the array isn't started")
	}
	err := cryptsetup([]Secret{old, new}, "luksAddKey", "--key-file", "KEY0", device(slot), "KEY1")
	return errors.Join(err, tool("blockdev", "--flushbufs", device(slot)))
}

func (y *System) DropKey(s *driver.Status, slot int, key Secret) error {
	if s.State != driver.Started {
		return errors.New("the array isn't started")
	}
	err := cryptsetup([]Secret{key}, "luksRemoveKey", device(slot), "KEY0")
	return errors.Join(err, tool("blockdev", "--flushbufs", device(slot)))
}

func (y *System) Header(s *driver.Status, slot int) ([]byte, string, error) {
	dev, err := raw(s, slot)
	if err != nil {
		return nil, "", err
	}
	if err := os.MkdirAll(y.Run, 0o755); err != nil { // in memory, not on the stick
		return nil, "", err
	}
	dir, err := os.MkdirTemp(y.Run, "header-")
	if err != nil {
		return nil, "", err
	}
	defer os.RemoveAll(dir)
	f := filepath.Join(dir, "header")
	if err := cryptsetup(nil, "luksHeaderBackup", dev, "--header-backup-file", f); err != nil {
		return nil, "", err
	}
	for _, k := range y.Keys() {
		if err = cryptsetup([]Secret{k}, "open", "--test-passphrase", "--type", "luks", "--key-file", "KEY0", f); !errors.Is(err, ErrKey) {
			break
		}
	}
	if err != nil && !errors.Is(err, ErrKey) {
		return nil, "", fmt.Errorf("the backup can't be used: %w", err)
	}
	b, err := os.ReadFile(f)
	return b, label(b), err
}

// label is the UUID in a header. It's at the same place in both versions.
func label(b []byte) string {
	if len(b) < 208 || !bytes.HasPrefix(b, luksMagic) {
		return ""
	}
	return string(bytes.TrimRight(b[168:208], "\x00"))
}

// spill puts a header into a file in memory, because cryptsetup takes only files.
func (y *System) spill(b []byte) (string, func(), error) {
	if err := os.MkdirAll(y.Run, 0o755); err != nil {
		return "", nil, err
	}
	f, err := os.CreateTemp(y.Run, "header-") // only root may read it
	if err != nil {
		return "", nil, err
	}
	_, err = f.Write(b)
	end := func() { os.Remove(f.Name()) }
	if err = errors.Join(err, f.Close()); err != nil {
		end()
		return "", nil, err
	}
	return f.Name(), end, nil
}

func (y *System) Fits(s *driver.Status, slot int, b []byte, key Secret) (fs, name string, err error) {
	if unlocked(slot) {
		return "", "", errors.New("the disk is unlocked and works")
	}
	dev, err := protected(s, slot)
	if err != nil {
		return "", "", err
	}
	file, end, err := y.spill(b)
	if err != nil {
		return "", "", err
	}
	defer end()
	if cryptsetup(nil, "isLuks", file) != nil {
		return "", "", errors.New("that isn't a backup of a header, or it's damaged")
	}
	trial := mapped(slot) + "-try"
	if err := cryptsetup([]Secret{key}, "open", "--type", "luks", "--readonly", "--header", file, "--key-file", "KEY0", dev, trial); err != nil {
		return "", "", err
	}
	defer func() {
		for range 50 {
			e := cryptsetup(nil, "close", trial)
			if e == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
			if _, gone := os.Lstat("/dev/mapper/" + trial); gone != nil {
				return
			}
		}
		err = errors.Join(err, errors.New("the trial couldn't be ended"))
	}()
	i, err := probe("/dev/mapper/" + trial)
	if err != nil || i.State == fsprobe.Empty {
		return "", label(b), err
	}
	return i.Type, label(b), nil
}

func (y *System) PutHeader(s *driver.Status, slot int, b []byte) error {
	if unlocked(slot) {
		return untouched{errors.New("the disk is unlocked and works")}
	}
	dev, err := protected(s, slot)
	if err != nil {
		return untouched{err}
	}
	file, end, err := y.spill(b)
	if err != nil {
		return untouched{err}
	}
	defer end()
	defer y.unknow(slot)
	err = cryptsetup(nil, "luksHeaderRestore", dev, "--header-backup-file", file)
	return errors.Join(err, tool("blockdev", "--flushbufs", dev), cryptsetup(nil, "isLuks", dev))
}

// probe reads what is on a device.
func probe(dev string) (fsprobe.Info, error) {
	f, err := os.Open(dev)
	if err != nil {
		return fsprobe.Info{}, err
	}
	defer f.Close()
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return fsprobe.Info{}, err
	}
	return fsprobe.Probe(io.NewSectionReader(f, 0, size), size)
}

// encrypt makes an empty encrypted disk and unlocks it.
func (y *System) encrypt(slot int, key Secret) error {
	if len(key) == 0 {
		return untouched{errors.New("there is no key")}
	}
	if err := cryptsetup([]Secret{key}, "luksFormat", "--type", "luks2", "--key-file", "KEY0", device(slot)); err != nil {
		return err
	}
	y.unknow(slot)
	return y.open(slot, y.look(slot, 0), false)
}

// inside is the size of an unlocked disk. It's a little smaller than the disk itself,
// and as large as it can be, because disks are unlocked anew after every rebuild.
func inside(slot int) int64 {
	f, err := os.Open(node(slot))
	if err != nil {
		return 0
	}
	defer f.Close()
	n, _ := f.Seek(0, io.SeekEnd)
	return n
}
