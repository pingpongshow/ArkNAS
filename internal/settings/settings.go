// Package settings keeps the server's settings on the boot stick so that a power
// cut or a pulled stick can never lose them.
//
// There are two copies at fixed places. Each save goes over the older copy, so
// the newest good copy is never touched until its replacement is complete and
// has been read back. Each copy is an ordinary tar file followed by a 512-byte
// seal with a counter and checksum, so any computer can open it.
package settings

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Size is the size of each copy. Copies start on separate 4 MB boundaries,
// because a cheap stick may garble everything near a write that was cut short.
const Size = 8 << 20

// Paths are the two copies on the stick.
var Paths = [2]string{"config/settings-a.tar", "config/settings-b.tar"}

const sealSize = 512

var magic = []byte("ArkNAS settings 1\n")

// Device is one copy's place on the stick.
type Device interface {
	io.ReaderAt
	io.WriterAt
	Sync() error
}

var ErrNone = errors.New("no saved settings")

func seal(seq uint64, data []byte) []byte {
	b := make([]byte, sealSize)
	n := copy(b, magic)
	binary.LittleEndian.PutUint64(b[n:], seq)
	binary.LittleEndian.PutUint64(b[n+8:], uint64(len(data)))
	h := sha256.Sum256(data)
	copy(b[n+16:], h[:])
	h = sha256.Sum256(b[:n+48])
	copy(b[n+48:], h[:])
	return b
}

func load(d io.ReaderAt) (uint64, []byte, error) {
	s := make([]byte, sealSize)
	if _, err := d.ReadAt(s, Size-sealSize); err != nil {
		return 0, nil, err
	}
	n := len(magic)
	h := sha256.Sum256(s[:n+48])
	if !bytes.HasPrefix(s, magic) || !bytes.Equal(h[:], s[n+48:n+80]) {
		return 0, nil, ErrNone
	}
	size := binary.LittleEndian.Uint64(s[n+8:])
	if size > Size-sealSize {
		return 0, nil, ErrNone
	}
	data := make([]byte, size)
	if _, err := d.ReadAt(data, 0); err != nil {
		return 0, nil, err
	}
	h = sha256.Sum256(data)
	if !bytes.Equal(h[:], s[n+16:n+48]) {
		return 0, nil, ErrNone
	}
	return binary.LittleEndian.Uint64(s[n:]), data, nil
}

// Load returns the newest good copy, its number, and which copy it was.
func Load(d [2]Device) (seq uint64, data []byte, which int, err error) {
	which = -1
	var failed error
	for i := range d {
		s, b, e := load(d[i])
		if e != nil {
			if !errors.Is(e, ErrNone) {
				failed = e
			}
			continue
		}
		if which < 0 || s > seq {
			seq, data, which = s, b, i
		}
	}
	if which < 0 {
		if failed != nil {
			return 0, nil, -1, failed
		}
		return 0, nil, -1, ErrNone
	}
	return seq, data, which, nil
}

// Save stores data over the older copy and reads it back.
func Save(d [2]Device, data []byte) (uint64, error) {
	if len(data) > Size-sealSize {
		return 0, fmt.Errorf("the settings are too large: %d bytes", len(data))
	}
	seq, old, which, err := Load(d)
	if err != nil && !errors.Is(err, ErrNone) {
		return 0, err // an unreadable stick might hold newer settings
	}
	if which >= 0 && bytes.Equal(old, data) {
		return seq, nil
	}
	t := d[0]
	if which == 0 {
		t = d[1]
	}
	// The body is padded with zeros to whole sectors. Its old seal no longer
	// matches as soon as the body changes, and the new seal goes on last.
	body := make([]byte, (len(data)+511)/512*512)
	copy(body, data)
	if _, err := t.WriteAt(body, 0); err != nil {
		return 0, err
	}
	if err := t.Sync(); err != nil {
		return 0, err
	}
	if _, err := t.WriteAt(seal(seq+1, data), Size-sealSize); err != nil {
		return 0, err
	}
	if err := t.Sync(); err != nil {
		return 0, err
	}
	s, got, err := load(t)
	if err != nil || s != seq+1 || !bytes.Equal(got, data) {
		return 0, errors.New("the stick didn't keep what was written; replace it soon")
	}
	return seq + 1, nil
}

// Forget writes zeros over the older copy, so that only the newest is left.
func Forget(d [2]Device) error {
	_, _, which, err := Load(d)
	if err != nil {
		return err
	}
	if _, err := d[1-which].WriteAt(make([]byte, Size), 0); err != nil {
		return err
	}
	return d[1-which].Sync()
}

// Pack turns a folder into a tar file. The same contents always give the same bytes.
func Pack(dir string) ([]byte, error) {
	var names []string
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != dir && (e.IsDir() || e.Type().IsRegular()) && !strings.HasPrefix(e.Name(), ".tmp-") {
			names = append(names, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, p := range names {
		st, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		rel, _ := filepath.Rel(dir, p)
		h := &tar.Header{Name: filepath.ToSlash(rel), Mode: int64(st.Mode().Perm()), ModTime: time.Unix(0, 0), Format: tar.FormatPAX}
		if st.IsDir() {
			h.Typeflag, h.Name = tar.TypeDir, h.Name+"/"
			if err := w.WriteHeader(h); err != nil {
				return nil, err
			}
			continue
		}
		c, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		h.Typeflag, h.Size = tar.TypeReg, int64(len(c))
		if err := w.WriteHeader(h); err != nil {
			return nil, err
		}
		if _, err := w.Write(c); err != nil {
			return nil, err
		}
	}
	err = w.Close()
	return b.Bytes(), err
}

// Unpack writes a packed folder out again. Names that would land outside dir,
// and anything that isn't a plain file or folder, are refused.
func Unpack(data []byte, dir string) error {
	r := tar.NewReader(bytes.NewReader(data))
	for {
		h, err := r.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(h.Name, "/")
		if name == "" || path.Clean(name) != name || path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
			return fmt.Errorf("unsafe name in the settings: %q", h.Name)
		}
		p, mode := filepath.Join(dir, filepath.FromSlash(name)), fs.FileMode(h.Mode)&0o777
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(p, mode|0o700); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			c, err := io.ReadAll(r)
			if err != nil {
				return err
			}
			if err := os.WriteFile(p, c, mode); err != nil {
				return err
			}
			if err := os.Chmod(p, mode); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unexpected entry in the settings: %q", h.Name)
		}
	}
}
