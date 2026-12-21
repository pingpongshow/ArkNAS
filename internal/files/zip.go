package files

import (
	"archive/zip"
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// Folder says whether a path is one, and not a file.
func (m *Manager) Folder(p string) (bool, error) {
	in, err := m.Clean(p)
	if err != nil {
		return false, err
	}
	f, err := m.get(in, unix.O_RDONLY)
	if err != nil {
		return false, err
	}
	defer f.Close()
	s, err := fstat(f)
	return s.kind() == "folder", err
}

// Zip writes files and folders as one archive, without making them smaller: most large files
// are already. Links are left out. Once something was written, an error can only be seen by
// the archive having no end.
func (m *Manager) Zip(ctx context.Context, w io.Writer, all []string) error {
	var in []string
	for _, p := range all {
		x, err := m.Clean(p)
		if err != nil {
			return err
		}
		if many(x) {
			return errors.New("choose what it's about")
		}
		in = append(in, x)
	}
	ctx, done, err := m.begin(ctx, in...)
	if err != nil {
		return err
	}
	defer done()
	return (&run{m: m, ctx: ctx}).zip(w, in, false, func(string, int64) {})
}

// walk goes through what was chosen, folders before what is in them. Links are left out. A
// folder is given without a file.
func (r *run) walk(in []string, put func(rel string, s stat, f *os.File) error) error {
	var add func(d *os.File, name, rel string) error
	add = func(d *os.File, name, rel string) error {
		if err := r.over(); err != nil {
			return err
		}
		if strings.HasPrefix(name, ".arknas-part-") {
			return nil
		}
		s, err := lstat(d, name)
		if err != nil {
			return nil
		}
		switch s.kind() {
		case "folder":
			if err := put(rel, s, nil); err != nil {
				return err
			}
			f, err := at(int(d.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY)
			if err != nil {
				return err
			}
			defer f.Close()
			return each(f, func(n string) error { return add(f, n, rel+"/"+n) })
		case "file":
			f, err := at(int(d.Fd()), name, unix.O_RDONLY|unix.O_NONBLOCK)
			if err != nil {
				return err
			}
			defer f.Close()
			return put(rel, s, f)
		}
		return nil
	}
	for _, x := range in {
		d, err := r.parent(x)
		if err != nil {
			return err
		}
		err = add(d, path.Base(x), path.Base(x))
		d.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// zip writes an archive. With “press”, what can become smaller does.
func (r *run) zip(w io.Writer, in []string, press bool, step func(rel string, n int64)) error {
	z := zip.NewWriter(w)
	err := r.walk(in, func(rel string, s stat, f *os.File) error {
		h := &zip.FileHeader{Name: rel, Modified: s.Time, Method: zip.Store}
		if f == nil {
			h.Name = rel + "/"
			h.SetMode(os.ModeDir | os.FileMode(s.Mode&0o777))
			if _, err := z.CreateHeader(h); err != nil {
				return err
			}
			step(rel, 0)
			return nil
		}
		if press && !packed[strings.ToLower(path.Ext(rel))] {
			h.Method = zip.Deflate
		}
		h.SetMode(os.FileMode(s.Mode & 0o777))
		to, err := z.CreateHeader(h)
		if err != nil {
			return err
		}
		n, err := io.Copy(to, &File{File: f, ctx: r.ctx})
		step(rel, n)
		return err
	})
	if err != nil {
		return err
	}
	return z.Close()
}

// These are small already.
var packed = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".heic": true, ".avif": true, ".mp3": true, ".m4a": true, ".aac": true, ".flac": true, ".ogg": true, ".opus": true, ".mp4": true, ".m4v": true, ".mkv": true, ".mov": true, ".avi": true, ".webm": true, ".zip": true, ".rar": true, ".7z": true, ".gz": true, ".tgz": true, ".xz": true, ".bz2": true, ".zst": true, ".docx": true, ".xlsx": true, ".pptx": true, ".odt": true, ".epub": true}

// pack makes an archive in a folder: its name says which kind. It only gets its name when all
// of it is there.
func (r *run) pack() (err error) {
	for _, in := range r.j.From {
		d, err := r.parent(in)
		if err != nil {
			return err
		}
		err = r.count(d, path.Base(in))
		d.Close()
		if err != nil {
			return err
		}
	}
	to, err := r.m.folder(r.j.To)
	if err != nil {
		return err
	}
	defer to.Close()
	t, tmp, err := part(to)
	if err != nil {
		return say(err)
	}
	defer func() {
		t.Close()
		if err != nil {
			unix.Unlinkat(int(to.Fd()), tmp, 0)
		}
	}()
	if end := packEnd(r.j.name); end == ".zip" {
		err = r.zip(t, r.j.From, true, r.step)
	} else {
		err = r.packOther(t, end)
	}
	if err != nil {
		return say(err)
	}
	t.Chown(nobody, users)
	if err = errors.Join(unix.Fchmod(int(t.Fd()), 0o666), t.Sync()); err != nil {
		return say(err)
	}
	name := r.j.name
	if _, e := lstat(to, name); e == nil {
		name = another(to, name)
	}
	return say(unix.Renameat(int(to.Fd()), tmp, int(to.Fd()), name))
}

// unpack takes everything out of archives, or only what was chosen. Nothing can end up outside
// of the folder: names that lead out of it are refused, and links are neither made nor followed.
func (r *run) unpack() error {
	to, err := r.m.folder(r.j.To)
	if err != nil {
		return err
	}
	defer to.Close()
	if r.j.name != "" {
		if err := mkdir(to, r.j.name, nobody, users, 0o777); err != nil && !errors.Is(err, unix.EEXIST) {
			return say(err)
		}
		f, err := at(int(to.Fd()), r.j.name, unix.O_RDONLY|unix.O_DIRECTORY)
		if err != nil {
			return say(err)
		}
		defer f.Close()
		to = f
	}
	take := chooser(r.j.only, r.j.inside)
	for _, in := range r.j.From {
		if err := r.unpackOne(in, to, take); err != nil {
			return err
		}
	}
	return nil
}

func (r *run) unpackOne(in string, to *os.File, take func(string) (string, bool)) error {
	d, err := r.parent(in)
	if err != nil {
		return err
	}
	defer d.Close()
	f, err := at(int(d.Fd()), path.Base(in), unix.O_RDONLY|unix.O_NONBLOCK)
	if err != nil {
		return say(err)
	}
	defer f.Close()
	s, err := fstat(f)
	if err != nil || s.kind() != "file" {
		return errors.New("this isn't a file")
	}
	if !isZip(f) {
		return r.unpackOther(f, s.Size, to, take)
	}
	z, err := zip.NewReader(f, s.Size)
	if err != nil {
		return errors.New("this isn't a ZIP archive, or it's damaged")
	}
	var sum uint64
	var chosen []*zip.File
	var names []string
	for _, x := range z.File {
		name := x.Name
		if x.NonUTF8 || !utf8.ValidString(name) {
			name = western(name)
		}
		if name, ok := take(strings.ReplaceAll(name, "\\", "/")); ok {
			chosen, names, sum = append(chosen, x), append(names, name), sum+x.UncompressedSize64
		}
	}
	var room unix.Statfs_t
	if unix.Fstatfs(int(to.Fd()), &room) == nil && sum > uint64(room.Bavail)*uint64(room.Bsize) {
		return errors.New("there isn't enough room for everything that is in it")
	}
	r.note(func(j *Job) { j.All, j.AllBytes = j.All+int64(len(chosen)), j.AllBytes+int64(min(sum, 1<<62)) })
	for i, x := range chosen {
		if err := r.over(); err != nil {
			return err
		}
		name := names[i]
		p := piece{name: name, folder: strings.HasSuffix(name, "/"), file: x.Mode().IsRegular(), locked: x.Flags&1 != 0, size: int64(min(x.UncompressedSize64, 1<<62)), exec: x.Mode()&0o100 != 0, time: x.Modified, open: func() (io.ReadCloser, error) { return x.Open() }}
		if err := r.unpackFile(p, to); err != nil {
			if err := r.bad(name, err); err != nil {
				return err
			}
			continue
		}
		r.step(name, p.size)
	}
	return nil
}

func (r *run) unpackFile(x piece, to *os.File) (err error) {
	folder, name := x.folder, path.Clean(x.name)
	if !filepath.IsLocal(name) || strings.ContainsRune(name, 0) || name == "." && !folder {
		return errors.New("this name leads out of the folder, so it was left out")
	}
	if strings.HasPrefix(name, ".arknas") {
		return errors.New("this name belongs to the system, so it was left out")
	}
	if name == "." {
		return nil
	}
	if !folder && !x.file {
		return errors.New("this is neither a file nor a folder, so it was left out")
	}
	if x.locked {
		return errors.New("it's protected with a password. That isn't possible here")
	}
	words := strings.Split(name, "/")
	if len(words) > 200 || len(name) > 4000 {
		return errors.New("it has too many folders inside each other, so it was left out")
	}
	if !folder {
		words = words[:len(words)-1]
	}
	d := to
	for _, w := range words {
		if err := mkdir(d, w, nobody, users, 0o777); err != nil && !errors.Is(err, unix.EEXIST) {
			return err
		}
		f, err := at(int(d.Fd()), w, unix.O_RDONLY|unix.O_DIRECTORY)
		if err != nil {
			return err
		}
		defer f.Close()
		d = f
	}
	if folder {
		return nil
	}
	into := path.Base(name)
	if old, err := lstat(d, into); err == nil {
		switch clash := cmp.Or(r.j.each[x.name], r.j.each[name], r.j.Clash); {
		case clash == "both":
			into = another(d, into)
		case clash != "replace":
			r.note(func(j *Job) { j.Skipped++ })
			return nil
		case old.kind() != "file":
			return errors.New("a file can't take the place of a folder or a link")
		}
	}
	from, err := x.open()
	if err != nil {
		return errors.New("it's packed in a way that isn't known here")
	}
	defer from.Close()
	t, tmp, err := part(d)
	if err != nil {
		return err
	}
	defer func() {
		t.Close()
		if err != nil {
			unix.Unlinkat(int(d.Fd()), tmp, 0)
		}
	}()
	// It may not become larger than it says.
	n, err := io.Copy(t, &until{io.LimitReader(from, x.size+1), r})
	if err != nil {
		if errors.Is(err, zip.ErrChecksum) || errors.Is(err, io.ErrUnexpectedEOF) {
			return errors.New("it's damaged in the archive")
		}
		return err
	}
	if n != x.size {
		return errors.New("it's damaged in the archive")
	}
	t.Chown(nobody, users)
	mode := uint32(0o666)
	if x.exec {
		mode = 0o777
	}
	if err = unix.Fchmod(int(t.Fd()), mode); err != nil {
		return err
	}
	if !x.time.IsZero() {
		when(d, tmp, stat{Time: x.time})
	}
	return unix.Renameat(int(d.Fd()), tmp, int(d.Fd()), into)
}

// until ends reading when the work is stopped.
type until struct {
	io.Reader
	r *run
}

func (u *until) Read(b []byte) (int, error) {
	if err := u.r.over(); err != nil {
		return 0, err
	}
	return u.Reader.Read(b)
}

const dos = "ÇüéâäàåçêëèïîìÄÅÉæÆôöòûùÿÖÜ¢£¥₧ƒáíóúñÑªº¿⌐¬½¼¡«»░▒▓│┤╡╢╖╕╣║╗╝╜╛┐└┴┬├─┼╞╟╚╔╩╦╠═╬╧╨╤╥╙╘╒╓╫╪┘┌█▄▌▐▀αßΓπΣσµτΦΘΩδ∞φε∩≡±≥≤⌠⌡÷≈°∙·√ⁿ²■\u00a0"

// western reads a name in the way of old programs, unless it's written in today's way anyway.
func western(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	high, out := []rune(dos), []rune{}
	for _, b := range []byte(s) {
		if b < 128 {
			out = append(out, rune(b))
		} else {
			out = append(out, high[b-128])
		}
	}
	return string(out)
}
