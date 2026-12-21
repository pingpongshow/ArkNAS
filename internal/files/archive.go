package files

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// Archives other than ZIP are read and written by bsdtar from libarchive. It only ever turns one
// stream into another: it gets the archive as its input and gives the files as a tar stream,
// which is unpacked here with the same care as a ZIP archive. So it never touches a folder, and it
// runs as nobody.

// Inside is what an archive holds.
type Inside struct {
	Kind    string        `json:"kind"` // "zip" or "other"
	Entries []InsideEntry `json:"entries"`
	More    int           `json:"more,omitempty"` // so many others aren't listed
	Locked  bool          `json:"locked,omitempty"`
}

// InsideEntry is one thing in an archive. Its name is its whole path in the archive.
type InsideEntry struct {
	Name   string    `json:"name"`
	Kind   string    `json:"kind"` // "folder", "file", "link" or "other"
	Bytes  int64     `json:"bytes"`
	Time   time.Time `json:"time,omitzero"`
	Locked bool      `json:"locked,omitempty"` // it's protected with a password
}

const insideMost = 20000

// archiveEnds are the archives that can be unpacked.
var archiveEnds = []string{".zip", ".7z", ".rar", ".tar", ".tar.gz", ".tgz", ".tar.bz2", ".tbz2", ".tbz", ".tar.xz", ".txz", ".tar.zst", ".tzst", ".tar.lz4", ".iso", ".cab", ".cpio", ".xar"}

// packEnds are the archives that can be made, and how bsdtar makes them.
var packEnds = map[string][]string{".zip": nil, ".tar": nil, ".7z": {"--format", "7zip"}, ".tar.gz": {"--format", "pax", "-z"}, ".tgz": {"--format", "pax", "-z"}, ".tar.xz": {"--format", "pax", "-J"}, ".tar.zst": {"--format", "pax", "--zstd"}}

// IsArchive says whether a name is that of an archive that can be unpacked.
func IsArchive(name string) bool { return archiveEnd(name, archiveEnds) != "" }

func archiveEnd(name string, ends []string) string {
	low, best := strings.ToLower(name), ""
	for _, e := range ends {
		if strings.HasSuffix(low, e) && len(e) > len(best) && len(low) > len(e) {
			best = e
		}
	}
	return best
}

func packEnd(name string) string {
	ends := make([]string, 0, len(packEnds))
	for e := range packEnds {
		ends = append(ends, e)
	}
	return archiveEnd(name, ends)
}

// Without the end that says what it is: "a.tar.gz" is "a".
func ArchiveBase(name string) string {
	if e := archiveEnd(name, archiveEnds); e != "" {
		return name[:len(name)-len(e)]
	}
	return name
}

var bsdtar = sync.OnceValue(func() string {
	for _, p := range []string{"/usr/bin/bsdtar", "/bin/bsdtar"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	p, _ := exec.LookPath("bsdtar")
	return p
})

var errNoTool = errors.New("the program that reads such archives isn't there")

// tool starts bsdtar. Its error output is kept short.
func tool(ctx context.Context, args ...string) (*exec.Cmd, *bytes.Buffer, error) {
	p := bsdtar()
	if p == "" {
		return nil, nil, errNoTool
	}
	c := exec.CommandContext(ctx, p, args...)
	c.Dir, c.Env = "/", []string{"PATH=/usr/bin:/bin", "LC_ALL=C.UTF-8"}
	if os.Geteuid() == 0 {
		c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65534, Gid: 65534}}
	}
	var e bytes.Buffer
	c.Stderr = &short{b: &e}
	c.WaitDelay = 5 * time.Second
	return c, &e, nil
}

type short struct{ b *bytes.Buffer }

func (s *short) Write(p []byte) (int, error) {
	if s.b.Len() < 4096 {
		s.b.Write(p[:min(len(p), 4096-s.b.Len())])
	}
	return len(p), nil
}

// why puts what bsdtar said into words.
func why(e *bytes.Buffer) error {
	s := strings.ToLower(e.String())
	switch {
	case strings.Contains(s, "encrypt") || strings.Contains(s, "passphrase") || strings.Contains(s, "password"):
		return errors.New("it's protected with a password. That isn't possible here")
	case strings.Contains(s, "unrecognized archive format") || strings.Contains(s, "not supported") || strings.Contains(s, "unsupported"):
		return errors.New("this kind of archive can't be read")
	}
	return errors.New("this isn't an archive, or it's damaged")
}

func isZip(f *os.File) bool {
	b := make([]byte, 4)
	n, _ := f.ReadAt(b, 0)
	return n == 4 && string(b) == "PK\x03\x04" || n == 4 && string(b) == "PK\x05\x06"
}

// Look lists what an archive holds, without unpacking it.
func (m *Manager) Look(ctx context.Context, p string) (*Inside, error) {
	f, err := m.Open(ctx, p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	v := &Inside{Kind: "zip", Entries: []InsideEntry{}}
	if isZip(f.File) {
		z, err := zip.NewReader(f.File, f.Size)
		if err != nil {
			return nil, errors.New("this isn't a ZIP archive, or it's damaged")
		}
		for _, x := range z.File {
			name := x.Name
			if x.NonUTF8 || !utf8.ValidString(name) {
				name = western(name)
			}
			e := InsideEntry{Name: strings.ReplaceAll(name, "\\", "/"), Kind: "file", Bytes: int64(min(x.UncompressedSize64, 1<<62)), Time: x.Modified, Locked: x.Flags&1 != 0}
			switch {
			case strings.HasSuffix(e.Name, "/") || x.Mode().IsDir():
				e.Kind, e.Bytes = "folder", 0
			case x.Mode()&os.ModeSymlink != 0:
				e.Kind = "link"
			case !x.Mode().IsRegular():
				e.Kind = "other"
			}
			v.add(e)
		}
		return v.done(), nil
	}
	v.Kind = "other"
	c, e, err := tool(ctx, "-cf", "-", "--format", "mtree", "@-")
	if err != nil {
		return nil, err
	}
	c.Stdin = f.File
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := c.Start(); err != nil {
		return nil, err
	}
	r := bufio.NewReaderSize(out, 64<<10)
	for {
		line, err := r.ReadString('\n')
		if x, ok := mtree(strings.TrimRight(line, "\n")); ok {
			v.add(x)
		}
		if err != nil {
			break
		}
	}
	if err := c.Wait(); err != nil && len(v.Entries) == 0 {
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		return nil, why(e)
	}
	v.Locked = v.Locked || strings.Contains(strings.ToLower(e.String()), "encrypt")
	return v.done(), nil
}

func (v *Inside) add(e InsideEntry) {
	e.Name = strings.TrimPrefix(strings.TrimSuffix(path.Clean("/"+e.Name), "/"), "/")
	if e.Name == "" || e.Name == "." {
		return
	}
	if e.Locked {
		v.Locked = true
	}
	if len(v.Entries) >= insideMost {
		v.More++
		return
	}
	v.Entries = append(v.Entries, e)
}

// done adds the folders that are only named in the paths of what is in them.
func (v *Inside) done() *Inside {
	have := map[string]bool{}
	for _, e := range v.Entries {
		have[e.Name] = true
	}
	for _, e := range v.Entries {
		for d := path.Dir(e.Name); d != "." && d != "/" && !have[d]; d = path.Dir(d) {
			have[d] = true
			if len(v.Entries) < insideMost {
				v.Entries = append(v.Entries, InsideEntry{Name: d, Kind: "folder"})
			}
		}
	}
	return v
}

// mtree reads one line of an mtree list: a path, and words such as type=file size=12.
func mtree(line string) (InsideEntry, bool) {
	if line == "" || line[0] == '#' || line[0] == '/' {
		return InsideEntry{}, false
	}
	words := strings.Fields(line)
	e := InsideEntry{Name: unvis(words[0]), Kind: "other"}
	for _, w := range words[1:] {
		k, x, _ := strings.Cut(w, "=")
		switch k {
		case "type":
			e.Kind = map[string]string{"file": "file", "dir": "folder", "link": "link"}[x]
			if e.Kind == "" {
				e.Kind = "other"
			}
		case "size":
			e.Bytes, _ = strconv.ParseInt(x, 10, 64)
		case "time":
			s, n, _ := strings.Cut(x, ".")
			a, _ := strconv.ParseInt(s, 10, 64)
			b, _ := strconv.ParseInt((n + "000000000")[:9], 10, 64)
			if a > 0 {
				e.Time = time.Unix(a, b).UTC()
			}
		}
	}
	if e.Kind == "folder" {
		e.Bytes = 0
	}
	return e, true
}

// unvis undoes how mtree writes odd letters: as a backslash and three octal digits.
func unvis(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// piece is one thing in an archive, to be unpacked.
type piece struct {
	name         string
	folder, file bool
	locked       bool
	size         int64
	exec         bool
	time         time.Time
	open         func() (io.ReadCloser, error)
}

// unpackOther unpacks an archive that isn't a ZIP archive.
func (r *run) unpackOther(f *os.File, size int64, to *os.File, take func(string) (string, bool)) error {
	c, e, err := tool(r.ctx, "-cf", "-", "--format", "pax", "@-")
	if err != nil {
		return err
	}
	c.Stdin = f
	out, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return err
	}
	// How far it is, as far as it read the archive.
	r.note(func(j *Job) { j.AllBytes += size })
	base := r.j.Bytes
	stop := make(chan struct{})
	defer close(stop)
	if runtime.GOOS == "linux" {
		go func() {
			t := time.NewTicker(time.Second)
			defer t.Stop()
			for {
				select {
				case <-stop:
					return
				case <-t.C:
					if n := position(c.Process.Pid); n > 0 {
						r.note(func(j *Job) { j.Bytes = base + min(n, size) })
					}
				}
			}
		}()
	}
	tr, seen := tar.NewReader(out), 0
	var bad error
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			bad = errors.New("the archive is damaged")
			break
		}
		if err := r.over(); err != nil {
			c.Process.Kill()
			c.Wait()
			return err
		}
		seen++
		name, ok := take(strings.TrimPrefix(h.Name, "./"))
		if !ok {
			continue
		}
		x := piece{name: name, folder: h.Typeflag == tar.TypeDir, file: h.Typeflag == tar.TypeReg, size: h.Size, exec: h.Mode&0o100 != 0, time: h.ModTime,
			open: func() (io.ReadCloser, error) { return io.NopCloser(tr), nil }}
		r.note(func(j *Job) { j.All++ })
		if err := r.unpackFile(x, to); err != nil {
			if err := r.bad(name, err); err != nil {
				c.Process.Kill()
				c.Wait()
				return err
			}
			continue
		}
		r.step(name, 0)
	}
	io.Copy(io.Discard, out)
	err = c.Wait()
	r.note(func(j *Job) { j.Bytes = base + size })
	if err := r.over(); err != nil {
		return err
	}
	switch {
	case err != nil && seen == 0:
		return why(e)
	case err != nil:
		return r.bad(path.Base(f.Name()), why(e))
	}
	return bad
}

// position is how far a program read its input.
func position(pid int) int64 {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/fdinfo/0", pid))
	if err != nil {
		return 0
	}
	for l := range strings.SplitSeq(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "pos:"); ok {
			n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			return n
		}
	}
	return 0
}

// chooser says whether a name in an archive is taken, and under which name: only the chosen
// ones, and without the folder in the archive that they're in.
func chooser(only []string, inside string) func(string) (string, bool) {
	inside = strings.Trim(inside, "/")
	return func(n string) (string, bool) {
		clean := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(n, "\\", "/")), "/")
		if len(only) > 0 {
			ok := false
			for _, o := range only {
				o = strings.Trim(o, "/")
				if clean == o || strings.HasPrefix(clean, o+"/") {
					ok = true
					break
				}
			}
			if !ok {
				return "", false
			}
		}
		if inside != "" {
			rest, ok := strings.CutPrefix(clean, inside+"/")
			if !ok {
				return "", false
			}
			if strings.HasSuffix(n, "/") {
				rest += "/"
			}
			return rest, true
		}
		return n, true
	}
}

// packOther writes a tar stream of the chosen ones and lets bsdtar turn it into another kind
// of archive. It's written into t.
func (r *run) packOther(t *os.File, end string) error {
	if packEnds[end] == nil {
		return r.tar(t, r.j.From)
	}
	// Written to "-", the last block is filled up with zeros, which zstd can't read. So it gets
	// the name of the file, which nobody may open while it's made.
	c, e, err := tool(r.ctx, append([]string{"-cf", "/dev/stdout"}, append(packEnds[end], "@-")...)...)
	if err != nil {
		return err
	}
	if c.SysProcAttr != nil {
		if err := t.Chown(65534, 65534); err != nil {
			return err
		}
	}
	c.Stdout = t
	in, err := c.StdinPipe()
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return err
	}
	err = r.tar(in, r.j.From)
	in.Close()
	if werr := c.Wait(); err == nil && werr != nil {
		if r.over() != nil {
			return r.over()
		}
		return fmt.Errorf("the archive couldn't be made: %s", strings.TrimSpace(firstLine(e.String())))
	}
	return err
}

func firstLine(s string) string { l, _, _ := strings.Cut(s, "\n"); return l }

// tar writes a tar stream. Links are left out, as in ZIP archives.
func (r *run) tar(w io.Writer, in []string) error {
	t := tar.NewWriter(w)
	err := r.walk(in, func(rel string, s stat, f *os.File) error {
		h := &tar.Header{Name: rel, ModTime: s.Time, Mode: int64(s.Mode & 0o777), Format: tar.FormatPAX, Uname: "", Gname: ""}
		if f == nil {
			h.Typeflag, h.Name = tar.TypeDir, rel+"/"
			if err := t.WriteHeader(h); err != nil {
				return err
			}
			r.step(rel, 0)
			return nil
		}
		h.Typeflag, h.Size = tar.TypeReg, s.Size
		if err := t.WriteHeader(h); err != nil {
			return err
		}
		// It may have changed meanwhile: what was said is written, no more and no less.
		n, err := io.Copy(t, io.LimitReader(&File{File: f, ctx: r.ctx}, s.Size))
		if err == nil && n < s.Size {
			_, err = io.CopyN(t, blank{}, s.Size-n)
		}
		r.step(rel, n)
		return err
	})
	if err != nil {
		return err
	}
	return t.Close()
}

type blank struct{}

func (blank) Read(b []byte) (int, error) { clear(b); return len(b), nil }
