package pool

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"arrayinspect/internal/fsprobe"
	"arrayinspect/internal/guard"
	"arrayinspect/internal/luks"
	"arrayinspect/internal/recrypt"
)

func (l *Linux) Opens(d Device, k luks.Secret) error {
	return recrypt.Test("/dev/"+d.Node, k)
}

// writable lets a header be written. A pool that is closed has read-only drives.
func writable(drive, node string, f func() error) error {
	if opened(node) && !readonly(node) {
		return f()
	}
	if err := guard.UnlockPart(drive, node); err != nil {
		return err
	}
	err := f()
	_, e := tool("blockdev", "--flushbufs", "/dev/"+node)
	return errors.Join(err, e, guard.LockNew(drive))
}

func (l *Linux) AddKey(d Device, old, new luks.Secret) error {
	return writable(d.Drive, d.Node, func() error {
		return luks.Run([]luks.Secret{old, new}, "luksAddKey", "--key-file", "KEY0", "/dev/"+d.Node, "KEY1")
	})
}

func (l *Linux) DropKey(d Device, k luks.Secret) error {
	return writable(d.Drive, d.Node, func() error {
		return luks.Run([]luks.Secret{k}, "luksRemoveKey", "/dev/"+d.Node, "KEY0")
	})
}

func (l *Linux) Header(d Device) ([]byte, error) {
	if s, _, err := recrypt.See("/dev/" + d.Node); err != nil || s.Moving {
		return nil, errors.Join(errors.New("its encryption is being changed. Wait for the end, because a backup from now would be useless then"), err)
	}
	if err := os.MkdirAll(l.Run, 0o755); err != nil { // in memory, not on the stick
		return nil, err
	}
	dir, err := os.MkdirTemp(l.Run, "header-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	f := filepath.Join(dir, "header")
	if err := luks.Run(nil, "luksHeaderBackup", "/dev/"+d.Node, "--header-backup-file", f); err != nil {
		return nil, err
	}
	return os.ReadFile(f)
}

// PutHeader tries a header without changing anything. fs is what appears inside then.
func (l *Linux) PutHeader(id string, b []byte, k luks.Secret) (fs string, put func() error, err error) {
	d, err := l.where(id)
	if err != nil {
		return "", nil, err
	}
	node := d.Node
	if opened(node) {
		return "", nil, fmt.Errorf("%s is unlocked and works", id)
	}
	if err := os.MkdirAll(l.Run, 0o755); err != nil {
		return "", nil, err
	}
	spill := func(use func(file string) error) error {
		f, err := os.CreateTemp(l.Run, "header-")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		_, err = f.Write(b)
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
		return use(f.Name())
	}
	b = bytes.Clone(b)
	err = spill(func(file string) error {
		if luks.Run(nil, "isLuks", file) != nil {
			return errors.New("that isn't a backup of a header, or it's damaged")
		}
		name := "arknas-try-" + node
		if err := luks.Run([]luks.Secret{k}, "open", "--type", "luks", "--readonly", "--header", file, "--key-file", "KEY0", "/dev/"+node, name); err != nil {
			return err
		}
		i, err := lookAt("/dev/mapper/" + name)
		if err == nil && pooled(i) {
			fs = i.Type
		}
		for range 50 {
			e := luks.Run(nil, "close", name)
			if e == nil {
				return err
			}
			time.Sleep(100 * time.Millisecond)
		}
		return errors.Join(err, errors.New("the trial couldn't be ended"))
	})
	return fs, func() error {
		return spill(func(file string) error {
			return writable(d.Drive, node, func() error {
				return errors.Join(luks.Run(nil, "luksHeaderRestore", "/dev/"+node, "--header-backup-file", file), luks.Run(nil, "isLuks", "/dev/"+node))
			})
		})
	}, err
}

func lookAt(dev string) (fsprobe.Info, error) {
	f, err := os.Open(dev)
	if err != nil {
		return fsprobe.Info{}, err
	}
	defer f.Close()
	n, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return fsprobe.Info{}, err
	}
	return fsprobe.Probe(io.NewSectionReader(f, 0, n), n)
}
