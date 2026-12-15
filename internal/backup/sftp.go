package backup

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"time"

	"golang.org/x/crypto/ssh"
)

// sftp speaks the few words of the file protocol of SSH that are needed here. Names are sent as
// they are: no shell ever sees them.
type sftp struct {
	s  *ssh.Session
	w  io.WriteCloser
	r  io.Reader
	id uint32
}

type remoteInfo struct {
	Name string
	Size int64
	Mode uint32
	Time time.Time
}

func (i remoteInfo) dir() bool  { return i.Mode&0o170000 == 0o040000 }
func (i remoteInfo) link() bool { return i.Mode&0o170000 == 0o120000 }
func (i remoteInfo) file() bool { return i.Mode&0o170000 == 0o100000 }

func newSFTP(c *ssh.Client) (*sftp, error) {
	s, err := c.NewSession()
	if err != nil {
		return nil, err
	}
	w, e1 := s.StdinPipe()
	r, e2 := s.StdoutPipe()
	if err := errors.Join(e1, e2, s.RequestSubsystem("sftp")); err != nil {
		s.Close()
		return nil, fmt.Errorf("the other server has no SFTP: %w", err)
	}
	f := &sftp{s: s, w: w, r: r}
	if err := f.send(1, binary.BigEndian.AppendUint32(nil, 3)); err != nil {
		s.Close()
		return nil, err
	}
	if kind, _, err := f.recv(); err != nil || kind != 2 {
		s.Close()
		return nil, errors.New("the other server's SFTP doesn't answer")
	}
	return f, nil
}

func (f *sftp) Close() { f.w.Close(); f.s.Close() }

func (f *sftp) send(kind byte, b []byte) error {
	p := binary.BigEndian.AppendUint32(nil, uint32(len(b)+1))
	_, err := f.w.Write(append(append(p, kind), b...))
	return err
}

func (f *sftp) recv() (byte, []byte, error) {
	var h [4]byte
	if _, err := io.ReadFull(f.r, h[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(h[:])
	if n == 0 || n > 1<<20 {
		return 0, nil, errors.New("the other server sent something that isn't SFTP")
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(f.r, b); err != nil {
		return 0, nil, err
	}
	return b[0], b[1:], nil
}

func str(b []byte, s string) []byte {
	return append(binary.BigEndian.AppendUint32(b, uint32(len(s))), s...)
}

// parse reads an answer.
type parse struct {
	b   []byte
	bad bool
}

func (p *parse) u32() uint32 {
	if len(p.b) < 4 {
		p.bad = true
		return 0
	}
	n := binary.BigEndian.Uint32(p.b)
	p.b = p.b[4:]
	return n
}

func (p *parse) u64() uint64 { return uint64(p.u32())<<32 | uint64(p.u32()) }

func (p *parse) str() string {
	n := int(p.u32())
	if n < 0 || n > len(p.b) {
		p.bad = true
		return ""
	}
	s := string(p.b[:n])
	p.b = p.b[n:]
	return s
}

func (p *parse) info() (i remoteInfo) {
	flags := p.u32()
	if flags&1 != 0 {
		i.Size = int64(p.u64())
	}
	if flags&2 != 0 {
		p.u64()
	}
	if flags&4 != 0 {
		i.Mode = p.u32()
	}
	if flags&8 != 0 {
		p.u32()
		i.Time = time.Unix(int64(p.u32()), 0)
	}
	if flags&0x80000000 != 0 {
		for n := p.u32(); n > 0 && !p.bad; n-- {
			p.str()
			p.str()
		}
	}
	return i
}

// ask sends one request and waits for its answer.
func (f *sftp) ask(kind, want byte, body []byte) (*parse, error) {
	f.id++
	if err := f.send(kind, append(binary.BigEndian.AppendUint32(nil, f.id), body...)); err != nil {
		return nil, err
	}
	got, b, err := f.recv()
	if err != nil {
		return nil, err
	}
	p := &parse{b: b}
	if p.u32() != f.id || p.bad {
		return nil, errors.New("the other server sent something that isn't SFTP")
	}
	if got == 101 {
		switch code := p.u32(); code {
		case 0:
			if want == 101 {
				return p, nil
			}
			return nil, errors.New("the other server sent something unexpected")
		case 1:
			return nil, io.EOF
		case 2:
			return nil, fs.ErrNotExist
		case 3:
			return nil, fs.ErrPermission
		default:
			return nil, fmt.Errorf("the other server says: %.200s", p.str())
		}
	}
	if got != want {
		return nil, errors.New("the other server sent something unexpected")
	}
	return p, nil
}

func (f *sftp) Stat(path string) (remoteInfo, error) { // of a link, not of what it leads to
	p, err := f.ask(7, 105, str(nil, path))
	if err != nil {
		return remoteInfo{}, err
	}
	return p.info(), nil
}

func (f *sftp) List(path string) ([]remoteInfo, error) {
	p, err := f.ask(11, 102, str(nil, path))
	if err != nil {
		return nil, err
	}
	h := p.str()
	defer f.ask(4, 101, str(nil, h))
	var out []remoteInfo
	for {
		p, err := f.ask(12, 104, str(nil, h))
		if err == io.EOF {
			return out, nil
		} else if err != nil {
			return nil, err
		}
		for n := p.u32(); n > 0; n-- {
			name := p.str()
			p.str()
			i := p.info()
			if p.bad {
				return nil, errors.New("the other server sent something that isn't SFTP")
			}
			if i.Name = name; name != "." && name != ".." {
				out = append(out, i)
			}
		}
	}
}

func (f *sftp) simple(kind byte, body []byte) error { _, err := f.ask(kind, 101, body); return err }

func (f *sftp) Mkdir(path string, mode uint32) error {
	b := binary.BigEndian.AppendUint32(str(nil, path), 4)
	return f.simple(14, binary.BigEndian.AppendUint32(b, mode))
}

// MkdirAll makes a folder and those around it.
func (f *sftp) MkdirAll(path string, mode uint32) error {
	if i, err := f.Stat(path); err == nil {
		if i.dir() || i.link() {
			return nil
		}
		return fmt.Errorf("%s isn't a folder on the other server", path)
	}
	for i := len(path) - 1; i > 0; i-- {
		if path[i] == '/' {
			if err := f.MkdirAll(path[:i], mode); err != nil {
				return err
			}
			break
		}
	}
	return f.Mkdir(path, mode)
}

func (f *sftp) Remove(path string) error     { return f.simple(13, str(nil, path)) }
func (f *sftp) Rmdir(path string) error      { return f.simple(15, str(nil, path)) }
func (f *sftp) Rename(from, to string) error { return f.simple(18, str(str(nil, from), to)) }

func (f *sftp) Read(path string, most int) ([]byte, error) {
	b := binary.BigEndian.AppendUint32(str(nil, path), 1)
	p, err := f.ask(3, 102, binary.BigEndian.AppendUint32(b, 0))
	if err != nil {
		return nil, err
	}
	h := p.str()
	defer f.ask(4, 101, str(nil, h))
	var out []byte
	for len(out) < most {
		b := binary.BigEndian.AppendUint64(str(nil, h), uint64(len(out)))
		p, err := f.ask(5, 103, binary.BigEndian.AppendUint32(b, 32<<10))
		if err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		out = append(out, p.str()...)
	}
	return out, nil
}

// Write makes a file, or adds to its end.
func (f *sftp) Write(path string, data []byte, mode uint32, add bool) error {
	var at uint64
	flags := uint32(2 | 8 | 16) // write, make, empty
	if add {
		flags = 2 | 8
		if i, err := f.Stat(path); err == nil {
			at = uint64(i.Size)
		}
	}
	b := binary.BigEndian.AppendUint32(str(nil, path), flags)
	b = binary.BigEndian.AppendUint32(b, 4)
	p, err := f.ask(3, 102, binary.BigEndian.AppendUint32(b, mode))
	if err != nil {
		return err
	}
	h := p.str()
	for len(data) > 0 {
		n := min(len(data), 32<<10)
		b := binary.BigEndian.AppendUint64(str(nil, h), at)
		if err := f.simple(6, str(b, string(data[:n]))); err != nil {
			f.ask(4, 101, str(nil, h))
			return err
		}
		data, at = data[n:], at+uint64(n)
	}
	return f.simple(4, str(nil, h))
}

func (f *sftp) Home() (string, error) {
	p, err := f.ask(16, 104, str(nil, "."))
	if err != nil {
		return "", err
	}
	p.u32()
	return p.str(), nil
}

// Room says how much is free there, if the other server can tell.
func (f *sftp) Room(path string) (free, size int64) {
	p, err := f.ask(200, 201, str(str(nil, "statvfs@openssh.com"), path))
	if err != nil {
		return 0, 0
	}
	p.u64()
	unit := int64(p.u64())
	blocks := int64(p.u64())
	p.u64()
	avail := int64(p.u64())
	if p.bad {
		return 0, 0
	}
	return avail * unit, blocks * unit
}

func missing(err error) bool { return errors.Is(err, os.ErrNotExist) }
