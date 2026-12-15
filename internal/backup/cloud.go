package backup

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// In a cloud each piece of a file is kept once, under its checksum, and each version has a list
// that says which pieces it consists of. So names, owners, rights and times can be anything, and
// a file that was moved isn't sent again. A job's folder looks like this:
//
//	README.txt, get-back.py, arknas-backup.json   how to read it, also without ArkNAS
//	data/                                         encrypted, if the owner wants it
//	  index.txt                                   the versions, for people
//	  files/ab/abcd…                              pieces of files
//	  about/versions/TIME.json                    written last: what isn't here is no version
//	  about/lists/TIME.gz                         everything in a version, one thing in each line
//	  about/changes/TIME.BEFORE.gz                which pieces came and went since the version before
//	  about/unfinished/…                          pieces that a run has sent so far
//	  about/broken                                pieces that have to be sent again

const (
	pieceSize  = 64 << 20
	cloudMark  = "arknas-backup.json"
	batchBytes = 512 << 20
	batchFiles = 2000
)

// cloudTrace lets the tests end it at certain points.
var cloudTrace = func(string) {}

// cloudAbout is the mark of a job's folder in a cloud.
type cloudAbout struct {
	mark
	Format    int    `json:"format"`
	Encrypted bool   `json:"encrypted"`
	Key       string `json:"key_check,omitempty"` // tells a wrong key from the right one
	Piece     int64  `json:"piece_bytes"`
}

func keyCheck(job, key string) string {
	if key == "" {
		return ""
	}
	s := sha256.Sum256([]byte("arknas-backup\n" + job + "\n" + key))
	return hex.EncodeToString(s[:8])
}

// leaf is one line of a list: a file, a folder or something else.
type leaf struct {
	Path  string            `json:"path,omitempty"`
	Raw   []byte            `json:"path_raw,omitempty"` // instead, if the name isn't proper text
	Kind  string            `json:"kind,omitempty"`     // "" is a file, or "folder", "link", "pipe", "char", "block"
	Size  int64             `json:"size,omitempty"`
	Time  int64             `json:"mtime_ns"`
	Mode  string            `json:"mode"`
	UID   uint32            `json:"uid"`
	GID   uint32            `json:"gid"`
	Parts []sum             `json:"parts,omitempty"`
	To    []byte            `json:"to,omitempty"`      // where a link leads
	Same  []byte            `json:"same_as,omitempty"` // another name of the same file, which came before
	Many  bool              `json:"more_names,omitempty"`
	Dev   uint64            `json:"device,omitempty"`
	Extra map[string][]byte `json:"attributes,omitempty"`
}

func (l *leaf) name() string {
	if l.Raw != nil {
		return string(l.Raw)
	}
	return l.Path
}

func (l *leaf) setName(s string) {
	if l.Path, l.Raw = s, nil; !utf8.ValidString(s) {
		l.Path, l.Raw = "", []byte(s)
	}
}

func (l *leaf) folder() bool { return l.Kind == "folder" }

// part says how large a piece of it is.
func (l *leaf) part(i int) int64 { return min(pieceSize, l.Size-int64(i)*pieceSize) }

// order compares two paths as they follow each other in a list: a folder, what is in it, and
// then the next name.
func order(a, b string) int {
	for i := range min(len(a), len(b)) {
		if x, y := a[i], b[i]; x != y {
			if x == '/' {
				x = 0
			}
			if y == '/' {
				y = 0
			}
			return int(x) - int(y)
		}
	}
	return len(a) - len(b)
}

// reading goes through a list from its beginning.
type reading struct {
	f    *os.File
	d    *json.Decoder
	next *leaf
}

func openList(file string) (*reading, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	z, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
	if err != nil {
		f.Close()
		return nil, err
	}
	r := &reading{f: f, d: json.NewDecoder(bufio.NewReaderSize(z, 256<<10))}
	return r, r.step()
}

func (r *reading) Close() { r.f.Close() }

func (r *reading) step() error {
	r.next = nil
	l := &leaf{}
	if err := r.d.Decode(l); err == io.EOF {
		return nil
	} else if err != nil {
		return fmt.Errorf("a list in the cloud is damaged: %w", err)
	}
	r.next = l
	return nil
}

// at gives what the list has at a path. Paths have to come in their order.
func (r *reading) at(p string) (*leaf, error) {
	for r.next != nil && order(r.next.name(), p) < 0 {
		if err := r.step(); err != nil {
			return nil, err
		}
	}
	if r.next != nil && r.next.name() == p {
		return r.next, nil
	}
	return nil, nil
}

// each goes through a whole list.
func each(ctx context.Context, file string, f func(*leaf) error) error {
	r, err := openList(file)
	if err != nil {
		return err
	}
	defer r.Close()
	for n := 0; r.next != nil; n++ {
		if n%1024 == 0 && ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if err := f(r.next); err != nil {
			return err
		}
		if err := r.step(); err != nil {
			return err
		}
	}
	return nil
}

// packed writes a file that is compressed.
type packed struct {
	f *os.File
	z *gzip.Writer
	*bufio.Writer
}

func pack(file string) (*packed, error) {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	z := gzip.NewWriter(f)
	return &packed{f, z, bufio.NewWriterSize(z, 256<<10)}, nil
}

func (p *packed) Close() error { return errors.Join(p.Flush(), p.z.Close(), p.f.Close()) }

// --- What came and went ---

type sums map[sum]struct{}

// change is what is different between two versions that follow each other.
type change struct{ came, went sums }

func writeChange(file string, c change) error {
	p, err := pack(file)
	if err != nil {
		return err
	}
	for s := range c.came {
		p.WriteString("+" + s.String() + "\n")
	}
	for s := range c.went {
		p.WriteString("-" + s.String() + "\n")
	}
	return p.Close()
}

func readChange(file string) (c change, err error) {
	c = change{sums{}, sums{}}
	f, err := os.Open(file)
	if err != nil {
		return c, err
	}
	defer f.Close()
	z, err := gzip.NewReader(bufio.NewReader(f))
	if err != nil {
		return c, err
	}
	for s := bufio.NewScanner(z); ; {
		if !s.Scan() {
			return c, s.Err()
		}
		l := s.Text()
		if len(l) < 2 {
			return c, errors.New("a file in the cloud is damaged")
		}
		h, err := parseSum(l[1:])
		if err != nil {
			return c, err
		}
		if l[0] == '+' {
			c.came[h] = struct{}{}
		} else {
			c.went[h] = struct{}{}
		}
	}
}

// with adds a later change.
func (c change) with(d change) {
	for s := range d.came {
		if _, ok := c.went[s]; ok {
			delete(c.went, s)
		} else {
			c.came[s] = struct{}{}
		}
	}
	for s := range d.went {
		if _, ok := c.came[s]; ok {
			delete(c.came, s)
		} else {
			c.went[s] = struct{}{}
		}
	}
}

// unused finds pieces that no version needs any more when some versions go. changes[i] leads
// from chain[i] to chain[i+1], and stay says which of them stay. Pieces in extra were sent, but
// may not be part of any version. One that isn't in any change is in all versions, or in none.
func unused(chain []string, changes []change, stay map[string]bool, extra sums) sums {
	type seen struct{ kept, gone bool }
	var kept, gone []int // how many of the first i versions stay or go
	k, g := 0, 0
	for _, v := range chain {
		kept, gone = append(kept, k), append(gone, g)
		if stay[v] {
			k++
		} else {
			g++
		}
	}
	kept, gone = append(kept, k), append(gone, g)
	since, at := map[sum]int{}, map[sum]*seen{} // since when it's there without a break
	during := func(s sum, from, to int) {
		x := at[s]
		if x == nil {
			x = &seen{}
			at[s] = x
		}
		x.kept = x.kept || kept[to] > kept[from]
		x.gone = x.gone || gone[to] > gone[from]
	}
	for i, c := range changes {
		for s := range c.went {
			from := since[s] // 0: it was there from the beginning
			during(s, from, i+1)
			delete(since, s)
		}
		for s := range c.came {
			since[s] = i + 1
			if at[s] == nil {
				at[s] = &seen{}
			}
		}
	}
	for s, from := range since {
		during(s, from, len(chain))
	}
	out := sums{}
	for s, x := range at {
		_, e := extra[s]
		if !x.kept && (x.gone || e) {
			out[s] = struct{}{}
		}
	}
	for s := range extra {
		if at[s] == nil {
			out[s] = struct{}{}
		}
	}
	return out
}

// --- The folder of a job ---

type cloud struct {
	*rclone
	w      *work
	at     string // "far:" and the folder of the job
	key    string
	access map[string]string
	about  *cloudAbout // or nil, if nothing is there yet
	shelf
}

// shelf is what there is, by names only.
type shelf struct {
	versions   []string // complete ones, the oldest first
	lists      []string
	pairs      []string // the files with changes. There may be more than needed
	unfinished []string
	broken     bool
}

func (w *work) cloud(ctx context.Context) (c *cloud, err error) {
	access := w.m.access(w.place.ID)
	r, err := w.m.reach(ctx, w.place, access, w.meterer())
	if err != nil {
		return nil, err
	}
	c = &cloud{rclone: r, w: w, at: joinCloud(r.base, w.job.Dir()), access: access}
	defer func() {
		if err != nil { // c is nil then
			r.Close()
		}
	}()
	if cloudKind(w.place.Cloud).Path == "bucket" && w.place.Path == "" {
		return nil, errors.New("choose a bucket on the page Destinations")
	}
	if w.place.Encrypt {
		if c.key = w.m.secret(w.place.ID, "key"); c.key == "" {
			return nil, errors.New("the key of this destination is missing. Give it on the page Destinations")
		}
	}
	if err := c.data(ctx, joinCloud(c.at, "data"), c.key); err != nil {
		return nil, err
	}
	b, err := c.text(ctx, joinCloud(c.at, cloudMark))
	if errors.Is(err, errCloudNone) {
		return c, nil
	} else if err != nil {
		return nil, err
	}
	x := &cloudAbout{}
	if json.Unmarshal(b, x) != nil || x.Job != w.job.ID {
		return nil, fmt.Errorf("%s in the cloud belongs to another backup (%s), so nothing is done there", w.job.Dir(), x.Name)
	}
	if x.Format != 1 || x.Piece != pieceSize {
		return nil, errors.New("this backup was made by a newer ArkNAS. Update this one first")
	}
	if x.Encrypted != (c.key != "") {
		return nil, errors.New("this backup is " + map[bool]string{true: "encrypted", false: "not encrypted"}[x.Encrypted] + ", and the destination is set up differently")
	}
	if x.Key != keyCheck(x.Job, c.key) {
		return nil, errors.New("this isn't the key with which this backup was made")
	}
	c.about = x
	return c, nil
}

func (c *cloud) Close() {
	if err := c.w.m.renewed(c.w.place, c.rclone, c.access); err != nil && c.w.m.Log != nil {
		c.w.m.Log("backup: the access to a cloud can't be saved: " + err.Error())
	}
	c.rclone.Close()
	if c.w.run != nil {
		c.w.run.Sent += c.m.total()
	}
}

// look finds out what is there.
func (c *cloud) look(ctx context.Context) error {
	c.shelf = shelf{}
	all, err := c.list(ctx, "data:about", "-R", "--files-only")
	if err != nil {
		return err
	}
	slices.Sort(all)
	for _, p := range all {
		n := path.Base(p)
		switch path.Dir(p) {
		case "versions":
			if v, ok := strings.CutSuffix(n, ".json"); ok {
				if _, err := when(v); err == nil {
					c.versions = append(c.versions, v)
				}
			}
		case "lists":
			c.lists = append(c.lists, strings.TrimSuffix(n, ".gz"))
		case "changes":
			c.pairs = append(c.pairs, n)
		case "unfinished":
			c.unfinished = append(c.unfinished, n)
		case ".":
			c.broken = c.broken || n == "broken"
		}
	}
	return nil
}

func pairName(v, before string) string { return v + "." + before + ".gz" }

// own makes sure that the folder is this job's, and puts there how to read it.
func (c *cloud) own(ctx context.Context) error {
	if c.about != nil {
		return nil
	}
	l, err := c.list(ctx, c.at)
	if err != nil {
		return err
	}
	if len(l) > 0 {
		return fmt.Errorf("%s in the cloud has something in it that isn't from this backup, so nothing is written there", c.w.job.Dir())
	}
	x := &cloudAbout{mark: mark{c.w.job.ID, c.w.job.Name, c.w.m.Now().UTC()}, Format: 1, Encrypted: c.key != "", Key: keyCheck(c.w.job.ID, c.key), Piece: pieceSize}
	b, err := json.MarshalIndent(x, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Join(c.dir, "top")
	if err := errors.Join(os.MkdirAll(dir, 0o700), os.WriteFile(filepath.Join(dir, "get-back.py"), getBack, 0o600), os.WriteFile(filepath.Join(dir, "README.txt"), []byte(c.guide()), 0o600)); err != nil {
		return err
	}
	if err := c.do(ctx, nil, nil, "copy", dir, c.at); err != nil {
		return err
	}
	f := filepath.Join(c.dir, "mark")
	if err := errors.Join(os.WriteFile(f, b, 0o600), c.do(ctx, nil, nil, "copyto", f, joinCloud(c.at, cloudMark))); err != nil {
		return err
	}
	c.about = x
	return nil
}

//go:embed get-back.py
var getBack []byte

//go:embed get-back.txt
var getBackText string

func (c *cloud) guide() string {
	k := cloudKind(c.w.place.Cloud)
	var known strings.Builder
	fmt.Fprintf(&known, "    kind of storage: %s\n", c.w.place.Cloud)
	for _, f := range k.Fields {
		if f.Kind != "secret" && c.access[f.Name] != "" && (f.Name == "url" || f.Name == "endpoint" || f.Name == "region" || f.Name == "provider" || f.Name == "host" || f.Name == "port" || f.Name == "vendor") {
			fmt.Fprintf(&known, "    %s: %s\n", f.Name, c.access[f.Name])
		}
	}
	key := "The files aren't encrypted."
	if c.key != "" {
		key = "The files are encrypted. The script asks for the key, which you saved when you set up\nthe backup. Without it nobody can read them, not even the makers of ArkNAS."
	}
	return strings.NewReplacer("{{name}}", c.w.job.Name, "{{place}}", known.String(), "{{path}}", strings.TrimPrefix(c.at, "far:"), "{{key}}", key).Replace(getBackText)
}

// --- Lists that were loaded ---

const mostLists = 200 << 20 // bytes in memory

// errList means that the list of one version can't be read any more, while the cloud itself works.
var errList = errors.New("can't be read any more")

// loaded gives the list of a version. A list never changes, so it's kept for a while.
func (c *cloud) loaded(ctx context.Context, version string) (string, error) {
	dir := filepath.Join(c.w.m.Temp, "lists")
	f := filepath.Join(dir, c.w.place.ID+"-"+c.w.job.ID+"-"+version+".gz")
	if _, err := os.Stat(f); err == nil {
		os.Chtimes(f, time.Now(), time.Now())
		return f, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	part := filepath.Join(c.dir, "list-"+version)
	if err := c.do(ctx, nil, nil, "copyto", "data:about/lists/"+version+".gz", part); errors.Is(err, errCloudNone) {
		return "", fmt.Errorf("the list of the version %s %w: it's missing in the cloud", human(version), errList)
	} else if err != nil {
		var no errRefused
		if c.key != "" && c.torn(ctx, joinCloud(c.at, "data"), "about/lists/"+version+".gz", err) || ctx.Err() == nil && strings.Contains(err.Error(), "failed to authenticate decrypted block") && !errors.As(err, &no) {
			return "", fmt.Errorf("the list of the version %s %w: it's damaged in the cloud", human(version), errList)
		}
		return "", err
	}
	if whole(part) != nil {
		os.Remove(part)
		return "", fmt.Errorf("the list of the version %s %w: it's damaged in the cloud", human(version), errList)
	}
	if err := os.Rename(part, f); err != nil {
		return "", err
	}
	tidyLists(dir, f)
	return f, nil
}

// whole reads a packed file to its end, where its checksum is.
func whole(file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
	if err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, z)
	return err
}

// pieces gives what a version consists of, also if its list can't be read any more: then from the
// one before it and what came and went since. If that isn't there either, it's less than it was.
func (c *cloud) pieces(ctx context.Context, i int) (sums, error) {
	out := sums{}
	f, err := c.loaded(ctx, c.versions[i])
	if err == nil {
		return out, each(ctx, f, func(l *leaf) error {
			for _, s := range l.Parts {
				out[s] = struct{}{}
			}
			return nil
		})
	}
	if !errors.Is(err, errList) || i == 0 {
		return out, ifNot(err, errList)
	}
	name := pairName(c.versions[i], c.versions[i-1])
	if !slices.Contains(c.pairs, name) {
		return out, nil
	}
	if err := c.loadChanges(ctx); err != nil {
		return nil, err
	}
	x, err := readChange(filepath.Join(c.dir, "changes", name))
	if err != nil {
		return out, nil
	}
	if out, err = c.pieces(ctx, i-1); err != nil {
		return nil, err
	}
	for s := range x.went {
		delete(out, s)
	}
	maps.Copy(out, x.came)
	return out, nil
}

// ifNot gives an error, unless it's this one.
func ifNot(err, this error) error {
	if errors.Is(err, this) {
		return nil
	}
	return err
}

func tidyLists(dir, not string) {
	type old struct {
		f string
		n int64
		t time.Time
	}
	var all []old
	sum := int64(0)
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		if i, err := e.Info(); err == nil {
			all = append(all, old{filepath.Join(dir, e.Name()), i.Size(), i.ModTime()})
			sum += i.Size()
		}
	}
	slices.SortFunc(all, func(a, b old) int { return a.t.Compare(b.t) })
	for _, o := range all {
		if o.f != not && (sum > mostLists || time.Since(o.t) > time.Hour) {
			os.Remove(o.f)
			sum -= o.n
		}
	}
}

// infos reads what is known about all versions.
func (c *cloud) infos(ctx context.Context) (map[string]*Version, error) {
	out := map[string]*Version{}
	if len(c.versions) == 0 {
		return out, nil
	}
	dir := filepath.Join(c.dir, "versions")
	if err := c.do(ctx, nil, nil, "copy", "data:about/versions", dir, "--transfers=16"); err != nil {
		return nil, err
	}
	for _, n := range c.versions {
		v := &Version{}
		if b, err := os.ReadFile(filepath.Join(dir, n+".json")); err != nil || json.Unmarshal(b, v) != nil {
			v = &Version{}
		}
		v.Name = n
		out[n] = v
	}
	return out, nil
}

// --- Removing ---

// pair gives what came and went between two versions, from its file or from both lists.
func (c *cloud) pair(ctx context.Context, v, before string) (change, error) {
	f := filepath.Join(c.dir, "changes", pairName(v, before))
	if _, err := os.Stat(f); err == nil {
		return readChange(f)
	}
	x := change{sums{}, sums{}}
	a, e1 := c.loaded(ctx, before)
	b, e2 := c.loaded(ctx, v)
	if err := errors.Join(e1, e2); err != nil {
		return x, err
	}
	old := sums{}
	err := errors.Join(each(ctx, a, func(l *leaf) error {
		for _, s := range l.Parts {
			old[s] = struct{}{}
			x.went[s] = struct{}{}
		}
		return nil
	}), each(ctx, b, func(l *leaf) error {
		for _, s := range l.Parts {
			if _, ok := old[s]; ok {
				delete(x.went, s)
			} else {
				x.came[s] = struct{}{}
			}
		}
		return nil
	}))
	return x, err
}

func (c *cloud) loadChanges(ctx context.Context) error {
	if len(c.pairs) == 0 {
		return nil
	}
	return c.do(ctx, nil, nil, "copy", "data:about/changes", filepath.Join(c.dir, "changes"), "--transfers=16")
}

// prune removes versions, and pieces that nothing needs any more. extra are pieces that were
// sent and may not be part of a version. If it's killed at any point, mend does the rest.
func (c *cloud) prune(ctx context.Context, drop []string, extra sums) error {
	stay := map[string]bool{}
	var left []string
	for _, v := range c.versions {
		if !slices.Contains(drop, v) {
			stay[v] = true
			left = append(left, v)
		}
	}
	if len(left) == 0 {
		return errors.New("the last version is never removed")
	}
	if err := c.loadChanges(ctx); err != nil {
		return err
	}
	// The versions that stay get the changes between them, before anything goes.
	var changes []change
	sum, last := change{sums{}, sums{}}, ""
	out := filepath.Join(c.dir, "new-changes")
	os.RemoveAll(out)
	some := false
	for i, v := range c.versions {
		if i > 0 {
			x, err := c.pair(ctx, v, c.versions[i-1])
			if err != nil {
				return err
			}
			changes = append(changes, x)
			sum.with(x)
		}
		if !stay[v] {
			continue
		}
		if last != "" && !slices.Contains(c.pairs, pairName(v, last)) {
			some = true
			if err := writeChange(filepath.Join(out, pairName(v, last)), sum); err != nil {
				return err
			}
			c.pairs = append(c.pairs, pairName(v, last))
		}
		last, sum = v, change{sums{}, sums{}}
	}
	dead := unused(c.versions, changes, stay, extra)
	if some {
		if err := c.do(ctx, nil, nil, "copy", out, "data:about/changes", "--no-traverse"); err != nil {
			return err
		}
	}
	cloudTrace("pairs")
	if len(drop) > 0 {
		if err := c.remove(ctx, "data:about/versions", suffixed(drop, ".json")); err != nil {
			return err
		}
		cloudTrace("unlisted")
		if err := c.remove(ctx, "data:about/lists", suffixed(drop, ".gz")); err != nil {
			return err
		}
	}
	c.versions = left
	return c.sweep(ctx, dead)
}

func suffixed(l []string, s string) []string {
	out := slices.Clone(l)
	for i := range out {
		out[i] += s
	}
	return out
}

// sweep removes pieces, and then the changes that aren't needed any more. What a run has sent
// counts as there until its notes are gone, so these go first.
func (c *cloud) sweep(ctx context.Context, dead sums) error {
	if len(c.unfinished) > 0 {
		if err := c.remove(ctx, "data:about/unfinished", c.unfinished); err != nil {
			return err
		}
		c.unfinished = nil
	}
	cloudTrace("notes")
	var names []string
	for s := range dead {
		names = append(names, s.at())
	}
	slices.Sort(names)
	if err := c.remove(ctx, "data:files", names); err != nil {
		return err
	}
	cloudTrace("pieces")
	need := map[string]bool{}
	for i, v := range c.versions {
		if i > 0 {
			need[pairName(v, c.versions[i-1])] = true
		}
	}
	var old []string
	c.pairs = slices.DeleteFunc(c.pairs, func(n string) bool {
		if !need[n] {
			old = append(old, n)
		}
		return !need[n]
	})
	return c.remove(ctx, "data:about/changes", old)
}

// mend completes a removal that was interrupted, before anything else is done.
func (c *cloud) mend(ctx context.Context) error {
	stay := map[string]bool{}
	for _, v := range c.versions {
		stay[v] = true
	}
	var lone []string
	for _, v := range c.lists {
		if !stay[v] {
			lone = append(lone, v)
		}
	}
	if err := c.remove(ctx, "data:about/lists", suffixed(lone, ".gz")); err != nil {
		return err
	}
	need := map[string]bool{}
	for i, v := range c.versions {
		if i > 0 {
			need[pairName(v, c.versions[i-1])] = true
		}
	}
	if !slices.ContainsFunc(c.pairs, func(n string) bool { return !need[n] }) {
		return nil
	}
	if err := c.loadChanges(ctx); err != nil {
		return err
	}
	chain := slices.Clone(c.versions)
	for _, n := range c.pairs {
		v, before, _ := strings.Cut(strings.TrimSuffix(n, ".gz"), ".")
		chain = append(chain, v, before)
	}
	slices.Sort(chain)
	chain = slices.Compact(chain)
	var changes []change
	dead := sums{}
	for i, v := range chain {
		if i == 0 {
			continue
		}
		if !slices.Contains(c.pairs, pairName(v, chain[i-1])) {
			changes = nil // some of it is gone, which is done after the pieces: so these are gone too
			break
		}
		x, err := readChange(filepath.Join(c.dir, "changes", pairName(v, chain[i-1])))
		if err != nil {
			return err
		}
		changes = append(changes, x)
	}
	if len(changes) > 0 && len(changes) == len(chain)-1 && len(c.versions) > 0 {
		dead = unused(chain, changes, stay, nil)
	}
	// What a run has sent by then may be used by the next one.
	sent, err := c.notes(ctx)
	if err != nil {
		return err
	}
	for s := range sent {
		delete(dead, s)
	}
	keep := c.unfinished
	c.unfinished = nil
	err = c.sweep(ctx, dead)
	c.unfinished = keep
	return err
}

// notes reads which pieces a run has sent that isn't complete.
func (c *cloud) notes(ctx context.Context) (sums, error) {
	out := sums{}
	if len(c.unfinished) == 0 {
		return out, nil
	}
	dir := filepath.Join(c.dir, "unfinished")
	if err := c.do(ctx, nil, nil, "copy", "data:about/unfinished", dir, "--transfers=16"); err != nil {
		return nil, err
	}
	for _, n := range c.unfinished {
		x, err := readChange(filepath.Join(dir, n))
		if err != nil {
			continue // it was being written when that run ended
		}
		for s := range x.came {
			out[s] = struct{}{}
		}
	}
	return out, nil
}

// brokenOnes reads which pieces are damaged there.
func (c *cloud) brokenOnes(ctx context.Context) (sums, error) {
	if !c.broken {
		return sums{}, nil
	}
	b, err := c.text(ctx, "data:about/broken")
	if err != nil && !errors.Is(err, errCloudNone) {
		return nil, err
	}
	out := sums{}
	for _, h := range strings.Fields(string(b)) {
		if s, err := parseSum(h); err == nil {
			out[s] = struct{}{}
		}
	}
	return out, nil
}

func (c *cloud) setBroken(ctx context.Context, s sums) error {
	if len(s) == 0 {
		if !c.broken {
			return nil
		}
		c.broken = false
		return c.do(ctx, nil, nil, "deletefile", "data:about/broken")
	}
	var b strings.Builder
	for x := range s {
		b.WriteString(x.String() + "\n")
	}
	c.broken = true
	f := filepath.Join(c.dir, "broken")
	return errors.Join(os.WriteFile(f, []byte(b.String()), 0o600), c.do(ctx, nil, nil, "copyto", f, "data:about/broken", "--ignore-times"))
}

// --- A run ---

func (w *work) toCloud(ctx context.Context, units []Unit) error {
	w.phase("connects to the cloud")
	c, err := w.cloud(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.own(ctx); err != nil {
		return err
	}
	if err := c.look(ctx); err != nil {
		return err
	}
	if err := c.mend(ctx); err != nil {
		return err
	}
	infos, err := c.infos(ctx)
	if err != nil {
		return err
	}
	var was *Version
	before, last := "", ""
	var had sums // if there's no list
	if n := len(c.versions); n > 0 {
		before = c.versions[n-1]
		was = infos[before]
		w.m.step(w.g, func(n *Now) { n.OfAll = was.Bytes })
		w.phase("loads the list of the last version")
		if last, err = c.loaded(ctx, before); errors.Is(err, errList) {
			w.note(err.Error() + ". So this version can't be brought back, and all files are read again for a new one. What is in the cloud already isn't sent again")
			if had, err = c.pieces(ctx, n-1); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
	}
	if !w.sure {
		if err := empty(units, was); err != nil {
			return err
		}
	}
	sent, err := c.notes(ctx)
	if err != nil {
		return err
	}
	broken, err := c.brokenOnes(ctx)
	if err != nil {
		return err
	}
	units = slices.Clone(units)
	slices.SortFunc(units, func(a, b Unit) int { return order(a.Name, b.Name) })
	w.phase("copies")
	s := &shelving{w: w, c: c, units: units, was: was, had: had, sent: sent, broken: broken}
	v, err := s.make(ctx, last)
	if err != nil {
		return err
	}
	for t := w.m.Now(); v.Name == "" || slices.Contains(c.versions, v.Name) || slices.Contains(c.lists, v.Name); t = t.Add(time.Second) {
		v.Name = t.Format(nameForm)
	}
	v.Ended = w.m.Now().UTC()
	// First all that describes the version, and then its name.
	w.phase("writes the list")
	out := filepath.Join(c.dir, "out")
	defer os.RemoveAll(out)
	infos[v.Name] = v
	all := append(slices.Clone(c.versions), v.Name)
	err = errors.Join(os.MkdirAll(filepath.Join(out, "about", "lists"), 0o700), os.Rename(s.file, filepath.Join(out, "about", "lists", v.Name+".gz")), os.WriteFile(filepath.Join(out, "index.txt"), []byte(index(w.job.Name, all, infos)), 0o600))
	if before != "" {
		err = errors.Join(err, writeChange(filepath.Join(out, "about", "changes", pairName(v.Name, before)), s.change))
		c.pairs = append(c.pairs, pairName(v.Name, before))
	}
	if err != nil {
		return err
	}
	if err := c.do(ctx, nil, nil, "copy", out, "data:", "--ignore-times", "--no-traverse"); err != nil {
		return err
	}
	cloudTrace("described")
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	f := filepath.Join(c.dir, "version")
	if err := errors.Join(os.WriteFile(f, b, 0o600), c.do(ctx, nil, nil, "copyto", f, "data:about/versions/"+v.Name+".json")); err != nil {
		return err
	}
	cloudTrace("complete")
	c.versions = all
	w.add(v)
	if len(broken) > 0 {
		for x := range s.again {
			delete(broken, x)
		}
		if err := c.setBroken(ctx, broken); err != nil {
			return err
		}
	}
	if !w.sure && was != nil {
		if a := brake(was, v, int64(w.rules.Brake)); a != nil {
			return a
		}
	}
	extra := sums{}
	for x := range sent {
		if !s.used(x) {
			extra[x] = struct{}{}
		}
	}
	if drop := spare(w.job.Keep, c.versions); len(drop) > 0 || len(extra) > 0 {
		w.phase("removes versions that aren't needed any more")
		if err := c.prune(ctx, drop, extra); ctx.Err() != nil {
			return context.Cause(ctx)
		} else if err != nil {
			w.note(fmt.Sprintf("old versions can't be removed: %v", err))
		}
	} else if err := c.sweep(ctx, nil); err != nil && ctx.Err() == nil {
		w.note(fmt.Sprintf("what was left over can't be removed: %v", err))
	}
	if !w.rules.Reread || ctx.Err() != nil {
		return nil
	}
	w.phase("reads a part of it again")
	w.m.mu.Lock()
	k := w.m.kept(w.job.ID)
	turn := k.Turn
	k.Turn++
	w.m.mu.Unlock()
	list, err := c.loaded(ctx, v.Name)
	if err != nil {
		return nil
	}
	p, err := c.sample(ctx, list, turn)
	if err != nil || p.Files == 0 {
		return nil // the version is complete. Reading again is for another time
	}
	w.m.mu.Lock()
	w.m.kept(w.job.ID).Proof = &Proven{At: w.m.Now().UTC(), Version: v.Name, Proof: p}
	w.m.mu.Unlock()
	if n := len(p.Damaged); n > 0 {
		w.note(fmt.Sprintf("%d files in the cloud aren't the same any more as when they were sent, such as %s. The next run sends them again", n, p.Damaged[0]))
	}
	return nil
}

// index is for people who look into the folder.
func index(name string, all []string, infos map[string]*Version) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Backup “%s”, made by ArkNAS\n\nVersion            Files      Bytes             What\n", name)
	for _, n := range slices.Backward(all) {
		v := infos[n]
		var of []string
		for _, u := range v.Units {
			of = append(of, u.Name)
		}
		fmt.Fprintf(&b, "%s  %-9d  %-16d  %s\n", n, v.Files, v.Bytes, strings.Join(of, ", "))
	}
	b.WriteString("\nEach version is complete. What is in it stands in about/lists. README.txt says how to get files back.\n")
	return b.String()
}

// --- Looking into it ---

// lookCloud opens a cloud for reading.
func (w *work) lookCloud(ctx context.Context) (*cloud, error) {
	c, err := w.cloud(ctx)
	if err != nil {
		return nil, err
	}
	if c.about != nil {
		if err := c.look(ctx); err != nil {
			c.Close()
			return nil, err
		}
	}
	return c, nil
}

func (w *work) cloudVersions(ctx context.Context) ([]VersionSeen, error) {
	c, err := w.lookCloud(ctx)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	infos, err := c.infos(ctx)
	if err != nil {
		return nil, err
	}
	out := []VersionSeen{}
	for _, n := range c.versions {
		v := infos[n]
		t, _ := when(n)
		x := VersionSeen{Name: n, Made: t, Files: v.Files, Bytes: v.Bytes, Copied: v.Moved, Units: v.Units, Notes: len(v.Notes) + v.More}
		if x.Units == nil {
			x.Units = []Unit{}
		}
		out = append(out, x)
	}
	return out, nil
}

// listOf gives the list of a version. If it was loaded before, the cloud isn't asked.
func (w *work) listOf(ctx context.Context, version string) (string, error) {
	if _, err := when(version); err != nil {
		return "", errors.New("there is no such version")
	}
	f := filepath.Join(w.m.Temp, "lists", w.place.ID+"-"+w.job.ID+"-"+version+".gz")
	if _, err := os.Stat(f); err == nil {
		return f, nil
	}
	c, err := w.lookCloud(ctx)
	if err != nil {
		return "", err
	}
	defer c.Close()
	if !slices.Contains(c.versions, version) {
		return "", errors.New("this version isn't there any more")
	}
	return c.loaded(ctx, version)
}

func (w *work) cloudList(ctx context.Context, version, p string) ([]Item, error) {
	f, err := w.listOf(ctx, version)
	if err != nil {
		return nil, err
	}
	out, found := []Item{}, p == ""
	inner := map[string]bool{} // folders around units, such as "pool" of "pool/work"
	err = each(ctx, f, func(l *leaf) error {
		n := l.name()
		if n == p {
			if !l.folder() {
				return errors.New("this isn't a folder")
			}
			found = true
			return nil
		}
		rest := n
		if p != "" {
			var ok bool
			if rest, ok = strings.CutPrefix(n, p+"/"); !ok {
				return nil
			}
		}
		first, more, _ := strings.Cut(rest, "/")
		if more != "" {
			if !inner[first] {
				inner[first] = true
				if !slices.ContainsFunc(out[max(0, len(out)-1):], func(i Item) bool { return i.Name == first }) {
					found = true
					out = append(out, Item{Name: first, Kind: "folder"})
				}
			}
			return nil
		}
		inner[first] = true
		x := Item{Name: first, Kind: "other", Time: time.Unix(0, l.Time).UTC()}
		switch l.Kind {
		case "":
			x.Kind, x.Bytes = "file", l.Size
		case "folder", "link":
			x.Kind = l.Kind
		}
		out = append(out, x)
		return nil
	})
	if err == nil && !found {
		err = errors.New("this isn't in the version")
	}
	return out, err
}

// cloudFind looks for files by a part of their name, in all versions.
func (w *work) cloudFind(ctx context.Context, text string) (out []Found, more bool, err error) {
	c, err := w.lookCloud(ctx)
	if err != nil {
		return nil, false, err
	}
	defer c.Close()
	out = []Found{}
	at := map[string]int{}
	for _, v := range slices.Backward(c.versions) {
		f, err := c.loaded(ctx, v)
		if err != nil {
			return out, more, err
		}
		err = each(ctx, f, func(l *leaf) error {
			n := l.name()
			if l.Kind != "" || !strings.Contains(strings.ToLower(path.Base(n)), text) {
				return nil
			}
			i, ok := at[n]
			if !ok {
				if len(out) >= 300 {
					more = true
					return nil
				}
				i = len(out)
				at[n] = i
				out = append(out, Found{Path: n})
			}
			out[i].In = append(out[i].In, v)
			return nil
		})
		if err != nil {
			return out, more, err
		}
	}
	return out, more, nil
}

// get loads pieces into a folder, where they have their checksums as names. Some may be missing
// afterwards: these are missing or damaged in the cloud.
func (c *cloud) get(ctx context.Context, want []sum, dir string) error {
	var names []string
	for _, s := range want {
		names = append(names, s.at())
	}
	slices.Sort(names)
	names = slices.Compact(names)
	f, err := c.names(names)
	if err != nil {
		return err
	}
	for try := 0; ; try++ {
		err := c.do(ctx, nil, nil, "copy", "data:files", dir, "--files-from-raw="+f, "--no-traverse", "--size-only", "--transfers=8", "--checkers=16", "--multi-thread-streams=0")
		if err == nil || ctx.Err() != nil || errors.Is(err, ErrFull) {
			return err
		}
		if try == 2 {
			var no errRefused
			if errors.As(err, &no) {
				return err
			}
			if !errors.Is(err, errNet) {
				return nil // the caller sees what is missing
			}
			// One that is cut off in the cloud must not keep the others from coming.
			for _, n := range names {
				if _, e := os.Stat(filepath.Join(dir, n)); e == nil {
					continue
				}
				e := c.do(ctx, nil, nil, "copyto", "data:files/"+n, filepath.Join(dir, n), "--multi-thread-streams=0")
				if errors.Is(e, errNet) && (c.key == "" || !c.torn(ctx, joinCloud(c.at, "data"), "files/"+n, e)) {
					return e
				}
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-time.After(2 * time.Second):
		}
	}
}

// right reads a piece that was loaded.
func right(dir string, s sum, n int64) bool {
	f, err := os.Open(filepath.Join(dir, s.at()))
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	m, err := io.Copy(h, f)
	return err == nil && m == n && sum(h.Sum(nil)) == s
}

const mostOpen = 1 << 30 // of a file that is opened right from the cloud. It's in memory meanwhile

// cloudFetch lets f read one file of a version.
func (w *work) cloudFetch(ctx context.Context, version, p string, f func(name string, t time.Time, r io.ReadSeeker) error) error {
	list, err := w.listOf(ctx, version)
	if err != nil {
		return err
	}
	var x *leaf
	stop := errors.New("found")
	err = each(ctx, list, func(l *leaf) error {
		if l.name() == p {
			x = l
			return stop
		}
		return nil
	})
	if err != nil && err != stop {
		return err
	}
	if x == nil {
		return errors.New("this isn't in the version")
	}
	if x.Kind != "" {
		return errors.New("this isn't a file")
	}
	if x.Size > mostOpen {
		return errors.New("this file is large. Bring it back into a folder first")
	}
	c, err := w.cloud(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	dir := filepath.Join(c.dir, "get")
	t, err := os.OpenFile(filepath.Join(c.dir, "whole"), os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer t.Close()
	for i := 0; i < len(x.Parts); i++ { // one after the other, so that little memory is needed
		if err := c.get(ctx, x.Parts[i:i+1], dir); err != nil {
			return err
		}
		if !right(dir, x.Parts[i], x.part(i)) {
			return errors.New("this file is damaged in the cloud. Take it from another version")
		}
		g, err := os.Open(filepath.Join(dir, x.Parts[i].at()))
		if err != nil {
			return err
		}
		_, err = io.Copy(t, g)
		g.Close()
		os.Remove(g.Name())
		if err != nil {
			return err
		}
	}
	if _, err := t.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return f(path.Base(p), time.Unix(0, x.Time), t)
}

// --- Reading again ---

// sample loads a few pieces again and compares them.
func (c *cloud) sample(ctx context.Context, list string, turn uint32) (p Proof, err error) {
	var files []*leaf
	left, seen := int64(8<<20), 0
	err = each(ctx, list, func(l *leaf) error {
		if l.Kind != "" || len(l.Parts) == 0 {
			return nil
		}
		// Other ones each time. All of it is for the whole check.
		if h := l.Parts[0]; (uint32(h[0])<<8|uint32(h[1]))%64 == turn%64 || seen == 0 {
			if n := l.part(0); n <= left && len(files) < 50 {
				left -= n
				files = append(files, l)
			}
		}
		seen++
		return nil
	})
	if err != nil || len(files) == 0 {
		return p, err
	}
	var want []sum
	for _, l := range files {
		want = append(want, l.Parts[0])
	}
	dir := filepath.Join(c.dir, "again")
	defer os.RemoveAll(dir)
	if err := c.get(ctx, want, dir); err != nil {
		return p, err
	}
	bad := sums{}
	for _, l := range files {
		p.Files++
		p.Bytes += l.part(0)
		if !right(dir, l.Parts[0], l.part(0)) {
			bad[l.Parts[0]] = struct{}{}
			p.Damaged = append(p.Damaged, l.name())
		}
	}
	if len(bad) > 0 {
		old, err := c.brokenOnes(ctx)
		if err != nil {
			return p, err
		}
		for s := range bad {
			old[s] = struct{}{}
		}
		return p, c.setBroken(ctx, old)
	}
	return p, nil
}

// checkCloud loads all of the newest version again and compares it. Of the others it looks
// whether all pieces are there and as large as they should be. What nothing needs is removed.
func (w *work) checkCloud(ctx context.Context) (p Proof, version string, err error) {
	w.phase("connects to the cloud")
	c, err := w.lookCloud(ctx)
	if err != nil {
		return p, "", err
	}
	defer c.Close()
	if len(c.versions) == 0 {
		return p, "", nil
	}
	if err := c.mend(ctx); err != nil {
		return p, "", err
	}
	version = c.versions[len(c.versions)-1]
	w.phase("looks what is there")
	there := map[sum]int64{}
	err = c.do(ctx, nil, func(l string) {
		n, at, _ := strings.Cut(l, ";")
		if s, err := parseSum(path.Base(at)); err == nil {
			there[s], _ = strconv.ParseInt(n, 10, 64)
		}
	}, "lsf", "data:files", "-R", "--files-only", "--format=sp")
	if err != nil && !errors.Is(err, errCloudNone) {
		return p, version, err
	}
	bad, good, needed := sums{}, sums{}, sums{}
	damaged := func(s string) {
		if len(p.Damaged) < 1000 {
			p.Damaged = append(p.Damaged, s)
		}
	}
	var batch []*leaf
	bytes, step := int64(0), Step{}
	dir := filepath.Join(c.dir, "again")
	flush := func() error {
		defer os.RemoveAll(dir)
		// Large files come in parts, so that little memory is needed.
		size := map[sum]int64{}
		var want []sum
		load := func() error {
			if len(want) == 0 {
				return nil
			}
			if err := c.get(ctx, want, dir); err != nil {
				return err
			}
			for _, s := range want {
				if right(dir, s, size[s]) {
					good[s] = struct{}{}
				} else {
					bad[s] = struct{}{}
				}
				step.Moved += size[s]
			}
			want = nil
			w.step(step)
			return os.RemoveAll(dir)
		}
		n := int64(0)
		for _, l := range batch {
			for i, s := range l.Parts {
				_, g := good[s]
				_, b := bad[s]
				if _, q := size[s]; g || b || q {
					continue
				}
				if x, ok := there[s]; !ok || x != l.part(i) {
					bad[s] = struct{}{}
					continue
				}
				size[s] = l.part(i)
				want = append(want, s)
				if n += l.part(i); n >= 4*pieceSize {
					n = 0
					if err := load(); err != nil {
						return err
					}
				}
			}
		}
		if err := load(); err != nil {
			return err
		}
		for _, l := range batch {
			p.Files++
			p.Bytes += l.Size
			if slices.ContainsFunc(l.Parts, func(s sum) bool { _, b := bad[s]; return b }) {
				damaged(l.name())
			}
		}
		step.What, step.Files, step.Bytes = batch[len(batch)-1].name(), p.Files, p.Bytes
		batch, bytes = nil, 0
		return nil
	}
	unread := false
	for i, v := range slices.Backward(c.versions) {
		list, err := c.loaded(ctx, v)
		if errors.Is(err, errList) {
			unread = true
			damaged("everything of " + human(v) + ", as its list is gone")
			continue
		} else if err != nil {
			return p, version, err
		}
		newest := i == len(c.versions)-1
		if newest {
			w.phase("loads it again and compares")
		}
		err = each(ctx, list, func(l *leaf) error {
			broken := false
			for i, s := range l.Parts {
				needed[s] = struct{}{}
				if x, ok := there[s]; !newest && (!ok || x != l.part(i)) {
					if _, known := bad[s]; !known {
						bad[s] = struct{}{}
						broken = true
					}
				}
			}
			if broken {
				damaged(l.name() + " (" + human(v) + ")")
			}
			if !newest || l.Kind != "" {
				return nil
			}
			batch = append(batch, l)
			if bytes += l.Size; bytes >= 4*pieceSize || len(batch) >= batchFiles {
				return flush()
			}
			return nil
		})
		if err == nil && len(batch) > 0 {
			err = flush()
		}
		if err != nil {
			return p, version, err
		}
	}
	if err := c.setBroken(ctx, bad); err != nil {
		return p, version, err
	}
	if len(c.unfinished) == 0 && !unread {
		dead := sums{}
		for s := range there {
			if _, ok := needed[s]; !ok {
				dead[s] = struct{}{}
			}
		}
		if err := c.sweep(ctx, dead); err != nil {
			return p, version, err
		}
	}
	return p, version, nil
}
