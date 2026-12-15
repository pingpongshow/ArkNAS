package backup

import (
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Sum is the attribute in which each copy carries the checksum of its contents.
const Sum = "user.arknas.sha256"

const (
	working  = ".inprogress"      // a version that isn't complete
	removing = ".arknas-removing" // what is being deleted begins with this
	markFile = ".arknas-backup"
	infoFile = "arknas-version.json"
	listFile = "arknas-checksums.txt.gz"
)

// Unit is one tree in a version, such as a share.
type Unit struct {
	Name string `json:"name"`           // its folder in the version, such as "Photos" or "pool/work"
	From string `json:"from"`           // where it's read now, which may be a snapshot
	Of   string `json:"of"`             // where it belongs
	Flat bool   `json:"flat,omitempty"` // only the files in it. Its folders are units of their own
	// How many files were in it, and how many of those that were there before had changed or were gone.
	Files   int64 `json:"files"`
	Bytes   int64 `json:"bytes"`
	Changed int64 `json:"changed,omitempty"`
	Gone    int64 `json:"gone,omitempty"`
	fresh   int64 // weren't there before
	// Other places where folders in it are read: a snapshot doesn't contain the datasets below.
	Within map[string]string `json:"-"`
}

// Version says what is in one.
type Version struct {
	Name    string    `json:"name"`
	Began   time.Time `json:"began"`
	Ended   time.Time `json:"ended"`
	Files   int64     `json:"files"`
	Bytes   int64     `json:"bytes"`
	Copied  int64     `json:"copied_files"` // that were new or had changed
	Moved   int64     `json:"copied_bytes"`
	Links   bool      `json:"links,omitempty"` // some files have more than one name
	Units   []Unit    `json:"units"`
	Notes   []string  `json:"notes,omitempty"`
	More    int       `json:"more_notes,omitempty"`
	Damaged []string  `json:"damaged,omitempty"` // were found to be different from what was copied
	Proved  time.Time `json:"proved,omitzero"`   // when all of it was read and compared
}

const mostNotes = 100

func (v *Version) note(s string) {
	if len(v.Notes) < mostNotes {
		v.Notes = append(v.Notes, s)
	} else {
		v.More++
	}
}

// Step tells how far it is.
type Step struct {
	What  string // the file
	Files int64  // looked at
	Bytes int64  // looked at
	Moved int64  // really copied
}

// ErrFull means that there's no room left at the destination.
var ErrFull = errors.New("there is no room left at the destination")

// leaves says whether a pattern leaves this out. A pattern without a slash is for names
// everywhere, one with a slash for a path in the unit, and one that ends with it for folders.
func leaves(patterns []string, rel string, dir bool) bool {
	name := path.Base(rel)
	for _, p := range patterns {
		if strings.HasSuffix(p, "/") {
			if p = strings.TrimSuffix(p, "/"); !dir {
				continue
			}
		}
		on := name
		if strings.Contains(p, "/") {
			p, on = strings.TrimPrefix(p, "/"), rel
		}
		if ok, _ := path.Match(p, on); ok {
			return true
		}
	}
	return false
}

// checkPattern says whether it can be used.
func checkPattern(p string) error {
	if _, err := path.Match(strings.Trim(p, "/"), "x"); err != nil || strings.Trim(p, "/") == "" {
		return errors.New("“" + p + "” isn't a pattern such as *.tmp")
	}
	return nil
}

// Proof is the result of reading a version again.
type Proof struct {
	Files   int64    `json:"files"`
	Bytes   int64    `json:"bytes"`
	Without int64    `json:"without"` // have no checksum, because another program copied them
	Damaged []string `json:"damaged,omitempty"`
}

// Back brings something back from a version.
type Back struct {
	From, To string
	Replace  bool // files that are different there. Otherwise they stay
	Links    bool // files in the version may have more than one name
	Step     func(Step)
}

// Result says what was brought back.
type Result struct {
	Files int64    `json:"files"` // that were copied
	Bytes int64    `json:"bytes"`
	Same  int64    `json:"same"` // were there already
	Left  int64    `json:"left"` // are different there, and stayed
	Notes []string `json:"notes,omitempty"`
}

// ReadVersion says what is in a version. One that another program made has no description.
func ReadVersion(dir string) (*Version, error) {
	v := &Version{Name: filepath.Base(dir)}
	b, err := os.ReadFile(filepath.Join(dir, infoFile))
	if os.IsNotExist(err) {
		if _, err := os.Stat(dir); err != nil {
			return nil, err
		}
		return v, nil
	} else if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return &Version{Name: filepath.Base(dir)}, nil
	}
	v.Name = filepath.Base(dir)
	return v, nil
}

func writeInfo(dir string, v *Version) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	p := filepath.Join(dir, infoFile)
	f, err := os.OpenFile(p+".new", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, e1 := f.Write(b)
	if err := errors.Join(e1, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(p+".new", p)
}
