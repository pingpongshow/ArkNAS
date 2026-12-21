package files

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// Query says what is looked for below a folder. Everything that is given has to fit.
type Query struct {
	Path  string    `json:"path"`
	Name  string    `json:"name,omitempty"` // all these words are in it, or it fits to a pattern such as *.mkv
	Kind  string    `json:"kind,omitempty"` // "folder", "file", "picture", "film", "music", "text" or "archive"
	Least int64     `json:"least_bytes,omitempty"`
	Most  int64     `json:"most_bytes,omitempty"`
	Since time.Time `json:"since,omitzero"` // changed after this
	Until time.Time `json:"until,omitzero"`
	// Text is in the file. Only files with text are read, up to 64 MB. Case doesn't count.
	Text string `json:"text,omitempty"`
}

// Hit is something that was found.
type Hit struct {
	Path  string    `json:"path"`
	Kind  string    `json:"kind"`
	Bytes int64     `json:"bytes"`
	Time  time.Time `json:"time"`
	Line  string    `json:"line,omitempty"`    // where the text is, for a search for text
	At    int       `json:"line_at,omitempty"` // the number of that line
}

// Hits is how far a search is.
type Hits struct {
	ID   string `json:"id"`
	Busy bool   `json:"busy"`
	Why  string `json:"why,omitempty"` // it ended before the end
	Seen int64  `json:"seen"`          // so many things were looked at
	From int    `json:"from"`          // the number of the first one in the list
	List []Hit  `json:"list"`
	Full bool   `json:"full,omitempty"` // there are too many, so it stopped
}

const hitsMost = 3000

type find struct {
	id    string
	stop  context.CancelCauseFunc
	asked time.Time
	ended bool
	why   string
	seen  int64
	list  []Hit
	full  bool
}

var ends = map[string]string{
	"picture": " .jpg .jpeg .png .gif .webp .bmp .tif .tiff .heic .heif .avif .svg .raw .cr2 .cr3 .nef .arw .dng ",
	"film":    " .mkv .mp4 .m4v .avi .mov .wmv .webm .mpg .mpeg .ts .m2ts .vob .flv .iso ",
	"music":   " .mp3 .flac .m4a .aac .ogg .opus .wav .wma .aiff .alac .ape .m4b ",
	"text":    " .pdf .txt .md .doc .docx .odt .xls .xlsx .ods .ppt .pptx .odp .rtf .csv .epub ",
	"archive": " .zip .rar .7z .tar .gz .tgz .bz2 .xz .zst ",
}

func (x *Query) fits(name string, s stat) bool {
	k := s.kind()
	switch x.Kind {
	case "":
	case "folder", "file":
		if k != x.Kind {
			return false
		}
	default:
		if e := strings.ToLower(path.Ext(name)); k != "file" || e == "" || !strings.Contains(ends[x.Kind], " "+e+" ") {
			return false
		}
	}
	if (x.Least > 0 || x.Most > 0) && (k != "file" || s.Size < x.Least || x.Most > 0 && s.Size > x.Most) {
		return false
	}
	if !x.Since.IsZero() && s.Time.Before(x.Since) || !x.Until.IsZero() && s.Time.After(x.Until) {
		return false
	}
	low, want := strings.ToLower(name), strings.ToLower(strings.TrimSpace(x.Name))
	if strings.ContainsAny(want, "*?") {
		ok, _ := path.Match(want, low)
		return ok
	}
	for _, w := range strings.Fields(want) {
		if !strings.Contains(low, w) {
			return false
		}
	}
	return true
}

// Find begins to search. It ends by itself if nobody asks for the results.
func (m *Manager) Find(x Query) (Hits, error) {
	in, err := m.Clean(x.Path)
	if err != nil {
		return Hits{}, err
	}
	if many(in) {
		return Hits{}, errors.New("open the shares, a disk or a pool first. Everything would be found twice here")
	}
	if strings.ContainsAny(x.Name, "*?") {
		if _, err := path.Match(strings.ToLower(x.Name), ""); err != nil {
			return Hits{}, errors.New("this pattern can't be used")
		}
	}
	if x.Kind != "" && x.Kind != "folder" && x.Kind != "file" && ends[x.Kind] == "" {
		return Hits{}, errors.New("this kind isn't known")
	}
	if len(x.Text) > 1000 {
		return Hits{}, errors.New("the text is too long")
	}
	if x.Text = strings.TrimSpace(x.Text); x.Text != "" && x.Kind == "folder" {
		return Hits{}, errors.New("folders have no text")
	}
	if strings.TrimSpace(x.Name) == "" && x.Text == "" && x.Kind == "" && x.Least <= 0 && x.Most <= 0 && x.Since.IsZero() && x.Until.IsZero() {
		return Hits{}, errors.New("say what to look for")
	}
	ctx, done, err := m.begin(context.Background(), in)
	if err != nil {
		return Hits{}, err
	}
	ctx, stop := context.WithCancelCause(ctx)
	m.mu.Lock()
	m.found++
	f := &find{id: strconv.Itoa(m.found), stop: stop, asked: time.Now()}
	m.finds = append(m.finds, f)
	if len(m.finds) > 5 {
		m.finds[0].stop(errStop)
		m.finds = m.finds[1:]
	}
	m.mu.Unlock()
	go func() {
		defer done()
		defer stop(nil)
		err := m.search(ctx, f, &x, in)
		m.mu.Lock()
		f.ended = true
		if err != nil {
			f.why = err.Error()
		}
		m.mu.Unlock()
	}()
	return m.Hits(f.id, 0)
}

var errIdle = errors.New("nobody looked at the results any more")

// search goes through the folders that are closest first.
func (m *Manager) search(ctx context.Context, f *find, x *Query, in string) error {
	queue := []string{in}
	for first := true; len(queue) > 0; first = false {
		at := queue[0]
		queue = queue[1:]
		d, err := m.folder(at)
		if err != nil {
			if first {
				return err
			}
			continue
		}
		var hits []Hit
		var seen int64
		err = each(d, func(n string) error {
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			if _, rest := parts(at); len(rest) == 0 && strings.HasPrefix(n, ".arknas") {
				return nil
			}
			s, err := lstat(d, n)
			if err != nil {
				return nil
			}
			seen++
			if s.kind() == "folder" {
				queue = append(queue, at+"/"+n)
			}
			if x.fits(n, s) {
				h := Hit{Path: path.Join(m.Root, at, n), Kind: s.kind(), Bytes: s.Size, Time: s.Time.UTC()}
				if h.Kind == "folder" {
					h.Bytes = 0
				}
				if x.Text != "" {
					if h.Kind != "file" || !textual(n, s.Size) {
						return nil
					}
					if h.At, h.Line = grep(ctx, d, n, x.Text); h.At == 0 {
						return nil
					}
				}
				hits = append(hits, h)
			}
			return nil
		})
		d.Close()
		m.mu.Lock()
		f.seen += seen
		f.list = append(f.list, hits...)
		if len(f.list) >= hitsMost {
			f.list, f.full = f.list[:hitsMost], true
		}
		idle, full := time.Since(f.asked) > 30*time.Second, f.full
		m.mu.Unlock()
		switch {
		case ctx.Err() != nil:
			return context.Cause(ctx)
		case err != nil && first:
			return say(err)
		case idle:
			return errIdle
		case full:
			return nil
		}
	}
	return nil
}

// Hits gives the results from a number on.
func (m *Manager) Hits(id string, from int) (Hits, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, f := range m.finds {
		if f.id == id {
			f.asked = time.Now()
			from = max(0, min(from, len(f.list)))
			return Hits{id, !f.ended, f.why, f.seen, from, append([]Hit{}, f.list[from:]...), f.full}, nil
		}
	}
	return Hits{}, errors.New("this search isn't there any more")
}

// StopFind ends a search. What was found stays.
func (m *Manager) StopFind(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, f := range m.finds {
		if f.id == id {
			f.stop(errStop)
		}
	}
}

// These never have text that could be found.
var noText = " .jpg .jpeg .png .gif .webp .bmp .tif .tiff .heic .heif .avif .raw .cr2 .cr3 .nef .arw .dng .mkv .mp4 .m4v .avi .mov .wmv .webm .mpg .mpeg .ts .m2ts .vob .flv .iso .img .qcow2 .vmdk .vdi .mp3 .flac .m4a .aac .ogg .opus .wav .wma .aiff .ape .m4b .zip .rar .7z .tar .gz .tgz .bz2 .xz .zst .pdf .doc .docx .xls .xlsx .ppt .pptx .odt .ods .odp .epub .exe .dll .so .bin .db .sqlite .pyc .class .jar .woff .woff2 .ttf .otf "

const grepMost = 64 << 20

func textual(name string, size int64) bool {
	e := strings.ToLower(path.Ext(name))
	return size > 0 && size <= grepMost && (e == "" || !strings.Contains(noText, " "+e+" "))
}

// grep says in which line a text is first, and gives that line. Files with zeros in their
// beginning aren't text.
func grep(ctx context.Context, d *os.File, name, text string) (int, string) {
	f, err := at(int(d.Fd()), name, unix.O_RDONLY|unix.O_NONBLOCK)
	if err != nil {
		return 0, ""
	}
	defer f.Close()
	want := []byte(strings.ToLower(text))
	r := bufio.NewReaderSize(&File{File: f, ctx: ctx}, 64<<10)
	if b, _ := r.Peek(8 << 10); bytes.IndexByte(b, 0) >= 0 {
		return 0, ""
	}
	for n := 1; ; n++ {
		line, err := r.ReadSlice('\n')
		for err == bufio.ErrBufferFull { // a very long line: what doesn't fit is looked at on its own
			if bytes.Contains(lower(line), want) {
				return n, around(line, want)
			}
			line, err = r.ReadSlice('\n')
		}
		if bytes.Contains(lower(line), want) {
			return n, around(line, want)
		}
		if err != nil {
			return 0, ""
		}
	}
}

func lower(b []byte) []byte {
	for _, c := range b {
		if c >= 0x80 || 'A' <= c && c <= 'Z' {
			return bytes.ToLower(b)
		}
	}
	return b
}

// around gives some of a line, with the text in it.
func around(line, want []byte) string {
	s := strings.TrimSpace(strings.ToValidUTF8(string(line), "\uFFFD"))
	if len(s) <= 200 {
		return s
	}
	i := max(0, strings.Index(strings.ToLower(s), string(want))-60)
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	end := min(len(s), i+200)
	for end < len(s) && !utf8.RuneStart(s[end]) {
		end++
	}
	out := s[i:end]
	if i > 0 {
		out = "… " + out
	}
	if end < len(s) {
		out += " …"
	}
	return out
}
