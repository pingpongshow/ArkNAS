// Command privacycheck blocks a push or release that contains private details.
//
// It looks in three places: project files, the whole Git history (including
// author names and messages), and any built files or folders named as arguments.
// It uses general patterns plus a private word list that is never committed.
//
// Matches are reported by file, line and kind. The matching text itself is not
// printed, because automated test logs are public.
package main

import (
	"bufio"
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

type rule struct {
	name string
	re   *regexp.Regexp
	text bool // only meaningful in text files; too many chance hits in binaries
}

var rules = []rule{
	{"private network address", regexp.MustCompile(`\b(10\.\d{1,3}|192\.168|172\.(1[6-9]|2\d|3[01]))\.\d{1,3}\.\d{1,3}\b`), true},
	{"email address", regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+\.[A-Za-z]{2,}`), true},
	{"hardware (MAC) address", regexp.MustCompile(`\b([0-9A-Fa-f]{2}:){5}[0-9A-Fa-f]{2}\b`), true},
	{"drive world-wide name", regexp.MustCompile(`\b(0x|3|naa\.)?5[0-9a-f]{15}\b`), true},
	{"unique ID (UUID)", regexp.MustCompile(`\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b`), true},
	{"boot stick or licence ID", regexp.MustCompile(`\b[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{12}\b`), false},
	{"private key", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----\s*\n[A-Za-z0-9+/=]{20}`), false},
	{"password hash", regexp.MustCompile(`\$(1|5|6|y|2[aby])\$[./A-Za-z0-9$=,]{20,}`), false},
	{"access token", regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,}|tskey-[A-Za-z0-9-]{15,}|AKIA[A-Z0-9]{16})\b`), false},
	{"personal folder path", regexp.MustCompile(`(/Users/|/home/)[a-z][a-z0-9._-]+/`), false},
}

// Planning papers, sample pages and screenshots are for building only. They are
// refused by name, by type, and by a marker inside the plan in case it is
// copied or renamed. A picture or PDF made for the project can be allowed by
// listing its exact path in privacy-allow.txt.
var (
	planning   = regexp.MustCompile(`(?i)(^|/)(plan[^/]*\.(md|txt|html|docx?)|planning|reference|screenshots?)(/|$)`)
	media      = regexp.MustCompile(`(?i)\.(pdf|png|jpe?g|heic|gif|webp|tiff?|bmp|mov|mp4)$`)
	planMarker = []byte("internal-planning-" + "do-not-publish")
)

// Files taken from a server must never be in the project at all.
var banned = regexp.MustCompile(`(?i)(^|/)(super\.dat|shadow|passwd|smbpasswd|secrets\.tdb|[^/]+\.key|ident\.cfg|network\.cfg)$|^private/`)

type checker struct {
	terms [][]byte
	allow map[string]bool
	hits  int
	// upstream matches files written by other projects. Only the private list
	// applies to them.
	upstream *regexp.Regexp
}

func (c *checker) hit(where string, line int, kind string) {
	c.hits++
	if line > 0 {
		where = fmt.Sprintf("%s:%d", where, line)
	}
	fmt.Printf("  FOUND  %s  %s\n", where, kind)
}

func isBinary(b []byte) bool { return bytes.IndexByte(b[:min(len(b), 8000)], 0) >= 0 }

var ipv4 = regexp.MustCompile(`^(\d{1,3}\.){3}\d{1,3}$`)

// find returns where term occurs in b, or -1. A network address must match
// whole, so that 192.0.2.2 isn't found inside 192.0.2.20.
func find(b, term []byte) int {
	if !ipv4.Match(term) {
		return bytes.Index(b, term)
	}
	digit := func(i int) bool { return i >= 0 && i < len(b) && b[i] >= '0' && b[i] <= '9' }
	for from := 0; ; {
		i := bytes.Index(b[from:], term)
		if i < 0 {
			return -1
		}
		i += from
		if !digit(i-1) && !digit(i+len(term)) {
			return i
		}
		from = i + 1
	}
}

func (c *checker) scan(where string, b []byte) {
	bin := isBinary(b)
	lineOf := func(i int) int {
		if bin {
			return 0
		}
		return bytes.Count(b[:i], []byte("\n")) + 1
	}
	low := bytes.ToLower(b)
	if i := bytes.Index(low, planMarker); i >= 0 {
		c.hit(where, lineOf(i), "planning document")
	}
	for _, t := range c.terms {
		if i := find(low, t); i >= 0 {
			c.hit(where, lineOf(i), "private list entry")
		}
	}
	if c.upstream != nil && c.upstream.MatchString(where) {
		return // other projects' licence texts rightly name their authors
	}
	for _, r := range rules {
		if r.text && bin {
			continue
		}
		for _, m := range r.re.FindAllIndex(b, -1) {
			// A line that Git's history adds or removes begins with + or -, which an email address may contain too.
			if f := string(b[m[0]:m[1]]); !c.allow[f] && !c.allow[strings.TrimLeft(f, "+-")] {
				c.hit(where, lineOf(m[0]), r.name)
				if bin {
					break
				}
			}
		}
	}
}

func lines(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	for s := bufio.NewScanner(f); s.Scan(); {
		if t := strings.TrimSpace(s.Text()); t != "" && !strings.HasPrefix(t, "#") {
			out = append(out, t)
		}
	}
	return out
}

// read returns a small file whole. A large one, such as a disk image, goes to
// each in overlapping parts so it never has to fit in memory.
func read(name string, each func([]byte)) ([]byte, error) {
	const part, overlap = 64 << 20, 4 << 10
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || st.Size() <= part {
		b, e := io.ReadAll(f)
		return b, errors.Join(err, e)
	}
	b := make([]byte, part)
	for keep := 0; ; {
		n, err := io.ReadFull(f, b[keep:])
		each(b[:keep+n])
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		keep = copy(b, b[part-overlap:])
	}
}

func git(args ...string) ([]byte, error) { return exec.Command("git", args...).Output() }

func main() {
	list := flag.String("list", "private/terms.txt", "private word list")
	needList := flag.Bool("require-list", false, "fail if the private word list is missing")
	up := flag.String("upstream", "", "pattern for built files that other projects wrote: check these against the private list only")
	flag.Parse()
	c := &checker{allow: map[string]bool{}}
	if *up != "" {
		c.upstream = regexp.MustCompile(*up)
	}
	for _, t := range lines(*list) {
		if len(t) >= 4 {
			c.terms = append(c.terms, bytes.ToLower([]byte(t)))
		}
	}
	for _, a := range lines("privacy-allow.txt") {
		c.allow[a] = true
	}
	fmt.Printf("Private list: %d entries\n", len(c.terms))
	if *needList && len(c.terms) == 0 {
		fmt.Println("FAILED: the private list is missing. A release must be checked on a machine that has it.")
		os.Exit(2)
	}

	var files []string
	_, err := git("rev-parse", "--git-dir")
	inGit := err == nil
	if inGit {
		out, err := git("ls-files", "-z", "--cached", "--others", "--exclude-standard")
		if err != nil {
			fmt.Println("FAILED: could not list project files:", err)
			os.Exit(2)
		}
		for _, f := range strings.Split(strings.Trim(string(out), "\x00"), "\x00") {
			files = append(files, f)
		}
	} else {
		filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (p == "private" || p == "out" || p == "bin" || p == "planning" || p == "reference" || p == "screenshots" || p == "test/os/debs") {
				return filepath.SkipDir
			}
			if d.Type().IsRegular() && p != "PLAN.md" && p != "test/os/backup.test" { // Git ignores the plan and these folders
				files = append(files, p)
			}
			return nil
		})
	}
	checkName := func(f, where string) {
		switch {
		case banned.MatchString(f):
			c.hit(where, 0, "this kind of file must not be published")
		case planning.MatchString(f):
			c.hit(where, 0, "planning material must not be published")
		case media.MatchString(f) && !c.allow[f]:
			c.hit(where, 0, "picture or PDF that hasn't been approved")
		}
	}
	check := func(f string) {
		b, err := read(f, func(part []byte) { c.scan(f, part) })
		if os.IsNotExist(err) {
			return
		}
		if err != nil {
			c.hit(f, 0, "could not be read, so it could not be checked")
			return
		}
		checkName(f, f)
		for _, t := range c.terms {
			if bytes.Contains(bytes.ToLower([]byte(f)), t) {
				c.hit("(a file name)", 0, "private list entry")
			}
		}
		c.scan(f, b)
	}
	for _, f := range files {
		check(f)
	}
	fmt.Printf("Project files checked: %d\n", len(files))

	n := 0
	for _, a := range flag.Args() {
		if err := filepath.WalkDir(a, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Type().IsRegular() {
				check(p)
				n++
			}
			return nil
		}); err != nil {
			c.hit(a, 0, "could not be read, so it could not be checked")
		}
	}
	fmt.Printf("Built files checked: %d\n", n)

	if inGit {
		if h, err := git("log", "--all", "-p", "--no-color", "--format=%H%n%an%n%ae%n%cn%n%ce%n%B"); err == nil {
			c.scan("(Git history)", h)
			names, err := git("log", "--all", "-m", "-z", "--name-only", "--format=")
			if err != nil {
				c.hit("(Git history)", 0, "file names could not be read, so they could not be checked")
			}
			seen := map[string]bool{}
			for _, f := range strings.Split(string(names), "\x00") {
				if f = strings.TrimSpace(f); f != "" && !seen[f] {
					seen[f] = true
					checkName(f, "(Git history) "+f)
				}
			}
			fmt.Println("Git history checked")
		} else {
			fmt.Println("Git history: no commits yet")
		}
	}
	if c.hits > 0 {
		fmt.Printf("FAILED: %d possible private details. Nothing should be pushed or released.\n", c.hits)
		os.Exit(1)
	}
	fmt.Println("PASSED")
}
