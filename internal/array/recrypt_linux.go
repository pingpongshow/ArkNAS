package array

import (
	"errors"
	"fmt"
	"os"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/recrypt"
)

func (y *System) size(slot int) (int64, error) {
	f, err := os.Open(device(slot))
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return f.Seek(0, 2)
}

func (y *System) mountedFS(slot int) (dir, fs string, err error) {
	dir = y.folder(slot)
	if !y.mounted(slot) {
		return "", "", fmt.Errorf("%s isn't mounted", SlotName(slot))
	}
	return dir, fsAt(dir), nil
}

func (y *System) Shrink(_ *driver.Status, slot int) error {
	dir, fs, err := y.mountedFS(slot)
	if err != nil {
		return err
	}
	n, err := y.size(slot)
	if err != nil {
		return err
	}
	return recrypt.Shrink(fs, dir, 1, n)
}

func (y *System) Widen(_ *driver.Status, slot int) error {
	dir, fs, err := y.mountedFS(slot)
	if err != nil {
		return err
	}
	return recrypt.Grow(fs, dir, 1)
}

// alone does something with a disk that nothing else uses.
func (y *System) alone(slot int, f func(d recrypt.Device, size int64) error) error {
	if err := y.shut(slot); err != nil {
		return err
	}
	defer y.unknow(slot)
	return recrypt.With(device(slot), f)
}

func (y *System) Stow(_ *driver.Status, slot int, encrypt bool) error {
	return y.alone(slot, func(d recrypt.Device, size int64) error {
		if !encrypt {
			if err := recrypt.Ready(d, size); err != nil {
				return err
			}
		}
		return recrypt.Save(d, size, encrypt)
	})
}

func (y *System) Turn(_ *driver.Status, slot int, encrypt bool, key Secret) error {
	defer y.unknow(slot)
	if err := os.MkdirAll(y.Run, 0o755); err != nil {
		return err
	}
	return recrypt.Turn(device(slot), y.Run, encrypt, key)
}

func (y *System) Undo(_ *driver.Status, slot int, encrypt bool) error {
	return y.alone(slot, func(d recrypt.Device, size int64) error { return recrypt.Undo(d, size, encrypt) })
}

func (y *System) Tidy(_ *driver.Status, slot int) error {
	return y.alone(slot, func(d recrypt.Device, size int64) error {
		if s := recrypt.Look(d, size); s.Moving {
			return errors.New("it isn't finished")
		} else if !s.Tail {
			return nil
		}
		return recrypt.Wipe(d, size)
	})
}

func converter(slot int) string { return fmt.Sprintf("arknas-crypt-disk%d", slot) }

func (y *System) Convert(_ *driver.Status, slot int, encrypt bool, key Secret) error {
	if on, _, err := recrypt.Running(converter(slot), y.Run); on || err != nil {
		return err
	}
	if s, _, err := recrypt.See(device(slot)); err != nil || !s.Moving {
		return err
	}
	if !unlocked(slot) {
		return fmt.Errorf("%s: %w", SlotName(slot), ErrLocked)
	}
	return recrypt.Start(converter(slot), y.Run, [][2]string{{device(slot), mapped(slot)}}, encrypt, key)
}

func (y *System) Converted(_ *driver.Status, slot int, encrypt bool) (t Turned, err error) {
	if t.Running, t.Why, err = recrypt.Running(converter(slot), y.Run); err != nil {
		return t, err
	}
	s, _, err := recrypt.See(device(slot))
	if err != nil {
		return t, err
	}
	t.Percent = int(s.Share * 100)
	if !encrypt {
		t.Percent = 100 - t.Percent
	}
	if t.Percent = min(99, t.Percent); !t.Running && !s.Moving {
		t.Done, t.Percent, t.Why = true, 100, ""
	}
	return t, nil
}

// halt ends the long part. It goes on later from where it was.
func (y *System) halt(slot int) {
	if on, _, _ := recrypt.Running(converter(slot), y.Run); on {
		recrypt.Stop(converter(slot))
	}
}
