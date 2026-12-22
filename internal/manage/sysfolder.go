package manage

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/sysdir"
)

// SystemPlace is the system folder on the running server: where ArkNAS keeps what it makes
// and adds to itself, so that nothing of it wears the boot stick.
type SystemPlace interface {
	Folder() (string, error) // made if it's missing
	Found() string           // as it was found last, without looking
	Hold(why string)         // makes it unusable while it's moved; "" ends that
	Make(dir string) error   // makes a folder for it, for root only
}

// SystemFolder is the administrator's choice of the folder.
type SystemFolder struct {
	File    string
	Persist func() error
	Place   SystemPlace
	Said    string        // a file in memory that names the folder for other programs, or ""
	Docker  func() string // the pool with Docker's files, or ""

	mu     sync.Mutex
	said   string
	set    SystemSettings
	moving bool
	failed string
}

// SystemSettings say where the folder is. Empty finds it: a folder "system" on a pool.
type SystemSettings struct {
	Schema int    `toml:"schema" json:"-"`
	Folder string `toml:"folder,omitempty" json:"folder"`
}

// SystemItem is one thing in the folder.
type SystemItem struct {
	Name  string `json:"name"`
	What  string `json:"what"`
	Bytes int64  `json:"bytes"`
}

// SystemFolderView is for the page.
type SystemFolderView struct {
	SystemSettings
	Now    string       `json:"now"`           // where it is
	Why    string       `json:"why,omitempty"` // why it can't be used now
	Pools  []string     `json:"pools"`         // the open ones, which can have it
	Items  []SystemItem `json:"items"`
	Moving bool         `json:"moving"`
	Failed string       `json:"failed,omitempty"` // why the last move failed
}

// filesBelow counts the files below a folder on its own filesystem, so not what is mounted there,
// such as a disk image that is mounted.
func filesBelow(top string) (n int64) {
	st, err := os.Lstat(top)
	if err != nil {
		return 0
	}
	dev := device(st)
	filepath.WalkDir(top, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		i, err := d.Info()
		if err != nil {
			return nil
		}
		if d.IsDir() && device(i) != dev {
			return fs.SkipDir
		}
		if d.Type().IsRegular() {
			n += i.Size()
		}
		return nil
	})
	return n
}

func device(i fs.FileInfo) uint64 {
	if st, ok := i.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev)
	}
	return 0
}

// ours says whether ArkNAS keeps something of this name in the folder. Others belong to
// somebody else, and stay where they are.
func ours(name string) bool { return whats[name] != "" || strings.HasSuffix(name, ".update") }

// others are what a move leaves: what isn't ArkNAS's, and Python's libraries, which are made
// anew.
func others(dir string) []string {
	out := []string{"python"}
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		if !ours(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out
}

// whats say what ArkNAS keeps in the folder.
var whats = map[string]string{
	"packages": "Drivers and tools", "python": "Libraries for Python", "history": "History of the dashboard",
	"drives": "Health history of the drives", "logs": "Logs", sysdir.Readme: "What this folder is",
}

const movingWhy = "the system folder is being moved"

func (k *SystemFolder) Load() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.set = SystemSettings{Schema: 1}
	b, err := os.ReadFile(k.File)
	if os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if _, err := toml.Decode(string(b), &k.set); err != nil {
		k.set = SystemSettings{Schema: 1}
		return fmt.Errorf("%s can't be read: %w", k.File, err)
	}
	return nil
}

// Chosen is the folder the administrator chose, or "".
func (k *SystemFolder) Chosen() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.set.Folder
}

func (k *SystemFolder) save(x SystemSettings) error {
	x.Schema = 1
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).Encode(x); err != nil {
		return err
	}
	if err := os.WriteFile(k.File, b.Bytes(), 0o644); err != nil {
		return err
	}
	k.mu.Lock()
	k.set = x
	k.mu.Unlock()
	if k.Persist != nil {
		return k.Persist()
	}
	return nil
}

// SystemDir is the system folder, made if it's missing.
func (s *Server) SystemDir() (string, error) {
	if s.System == nil || s.System.Place == nil {
		return "", errors.New("there is no system folder")
	}
	d, err := s.System.Place.Folder()
	if err == nil && d != "" {
		s.System.told(d)
	}
	return d, err
}

// told writes down the system folder for the program that keeps the log at a shutdown.
func (f *SystemFolder) told(d string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.said == d || f.Said == "" {
		return
	}
	if err := os.WriteFile(f.Said+".new", []byte(d+"\n"), 0o644); err == nil && os.Rename(f.Said+".new", f.Said) == nil {
		f.said = d
	}
}

func (s *Server) openPools() []string {
	out := []string{}
	var ps []api.Pool
	if s.api != nil && s.api.Do("GET", "/pools", nil, &ps) == nil {
		for _, p := range ps {
			if p.Known && p.State == "open" && p.Mounted == "/mnt/"+p.Name {
				out = append(out, p.Name)
			}
		}
	}
	return out
}

func (s *Server) systemView() SystemFolderView {
	k := s.System
	k.mu.Lock()
	v := SystemFolderView{SystemSettings: k.set, Moving: k.moving, Failed: k.failed, Items: []SystemItem{}}
	k.mu.Unlock()
	v.Pools = s.openPools()
	if v.Moving {
		v.Now = k.Place.Found()
		return v
	}
	dir, err := s.SystemDir()
	v.Now = dir
	if err != nil {
		v.Why = err.Error()
		return v
	}
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		x := SystemItem{Name: e.Name(), What: whats[e.Name()]}
		if strings.HasSuffix(x.Name, ".update") {
			x.What = "Update of ArkNAS"
		}
		x.Bytes = filesBelow(filepath.Join(dir, x.Name))
		v.Items = append(v.Items, x)
	}
	return v
}

// moveSystem takes what is in the folder to another one, and then uses that. While it's
// moved, nothing writes there: the history and the logs wait in memory. Libraries for Python
// aren't moved, because they know their place; they're made anew there.
func (s *Server) moveSystem(from, to string, x SystemSettings) {
	k := s.System
	s.FlushHistory()
	k.Place.Hold(movingWhy)
	var moved []string
	err := func() (err error) {
		if err := k.Place.Make(to); err != nil {
			return err
		}
		if from == "" {
			return nil
		}
		moved, err = sysdir.Move(from, to, others(from))
		if err != nil && len(moved) > 0 { // what was moved goes back, so that nothing is in two places
			if e := sysdir.Back(to, from, moved); e != nil {
				err = fmt.Errorf("%w, and what was moved couldn't be moved back: %v", err, e)
			}
		}
		return err
	}()
	k.mu.Lock()
	same := k.set.Folder == x.Folder // as when it's moved by itself: nothing to write to the stick
	k.mu.Unlock()
	if err == nil && !same {
		if err = k.save(x); err != nil && from != "" {
			if e := sysdir.Back(to, from, moved); e != nil {
				err = fmt.Errorf("%w, and what was moved couldn't be moved back: %v", err, e)
			}
		}
	}
	if err == nil && from != "" {
		os.RemoveAll(filepath.Join(from, "python"))
		os.Remove(filepath.Join(from, sysdir.Readme))
		os.Remove(from) // only if nothing else is left
	}
	k.Place.Hold("")
	if s.Graphs != nil && s.Graphs.Store != nil {
		s.Graphs.Store.Moved()
	}
	if s.Python != nil {
		s.Python.Again("")
	}
	k.mu.Lock()
	k.moving, k.failed = false, ""
	if err != nil {
		k.failed = err.Error()
		log.Printf("the system folder couldn't be moved to %s: %v", to, err)
	} else {
		log.Printf("the system folder is now %s", to)
	}
	k.mu.Unlock()
}

// Moving says whether the folder is being moved.
func (k *SystemFolder) Moving() bool { k.mu.Lock(); defer k.mu.Unlock(); return k.moving }

// SettleSystem moves the folder from a disk of the array to a pool, once there is one, if the
// administrator didn't choose it. It got there when the array started before any pool was
// made; written to now and then, it would keep that disk and parity awake. What isn't
// ArkNAS's stays on the disk. After a failed move it waits for the administrator.
func (s *Server) SettleSystem() {
	k := s.System
	if k == nil || k.Place == nil {
		return
	}
	k.mu.Lock()
	idle := k.set.Folder == "" && !k.moving && k.failed == ""
	k.mu.Unlock()
	if from := k.Place.Found(); idle && sysdir.OnArray(from) {
		s.settle(from, s.openPools(), "/mnt")
	}
}

// settle moves the folder from the array to one of the open pools below top, and says whether
// it began.
func (s *Server) settle(from string, open []string, top string) bool {
	k := s.System
	docker := ""
	if k.Docker != nil {
		docker = k.Docker()
	}
	pool := sysdir.PoolFor(open, docker)
	if pool == "" {
		return false
	}
	to := filepath.Join(top, pool, sysdir.Name)
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.set.Folder != "" || k.moving || k.failed != "" {
		return false
	}
	if es, err := os.ReadDir(to); err == nil && slices.ContainsFunc(es, func(e fs.DirEntry) bool { return e.Name() != sysdir.Readme && ours(e.Name()) }) {
		k.failed = fmt.Sprintf("it stays on the array: %s has files of ArkNAS in it already", to)
		log.Printf("the system folder %s isn't moved: %s has files of ArkNAS in it already", from, to)
		return false
	}
	log.Printf("the system folder is moved from the array to the pool %s", pool)
	k.moving = true
	go s.moveSystem(from, to, SystemSettings{})
	return true
}

func systemRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	read, change := Right{Group: "system"}, Right{Group: "system", Change: true, Admin: true}
	return []Route{
		r("GET", "/system/folder", "The system folder: where ArkNAS keeps what it makes and adds to itself, and what is in it.", read, nil, SystemFolderView{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if s.System == nil {
				return nil, errors.New("there is no system folder")
			}
			return s.systemView(), nil
		}),
		r("PUT", "/system/folder", "Chooses the system folder: /mnt/<pool>/system, or empty to find it. What ArkNAS has in the old one is moved there.", change, SystemSettings{}, SystemFolderView{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x SystemSettings
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			k := s.System
			if k == nil {
				return nil, errors.New("there is no system folder")
			}
			k.mu.Lock()
			busy := k.moving
			k.mu.Unlock()
			if busy {
				return nil, rest.Invalid("it's being moved now")
			}
			x.Folder = strings.TrimSuffix(strings.TrimSpace(x.Folder), "/")
			if x.Folder == "" { // found as before, where it is now
				if err := k.save(x); err != nil {
					return nil, err
				}
				return s.systemView(), nil
			}
			if err := sysdir.Check(x.Folder, s.openPools()); err != nil {
				return nil, rest.Invalid("%s", err.Error())
			}
			from, err := s.SystemDir()
			if err != nil {
				from = "" // there is nothing to move
			}
			if from == x.Folder {
				if err := k.save(x); err != nil {
					return nil, err
				}
				return s.systemView(), nil
			}
			if es, err := os.ReadDir(x.Folder); err == nil && slices.ContainsFunc(es, func(e fs.DirEntry) bool { return e.Name() != sysdir.Readme && ours(e.Name()) }) {
				return nil, rest.Invalid("%s has files of ArkNAS in it already. Delete them first, or choose another pool", x.Folder)
			}
			k.mu.Lock()
			k.moving, k.failed = true, ""
			k.mu.Unlock()
			go s.moveSystem(from, x.Folder, x)
			return s.systemView(), nil
		}),
	}
}

var updateFile = regexp.MustCompile(`^arknas-[0-9A-Za-z.+~-]+-([0-9]+)\.update$`)

// TidyUpdates deletes update files in the system folder of the running build and older ones,
// once the running version works: the boot stick keeps both versions, so they aren't needed.
// Newer ones, put there for later, stay.
func (s *Server) TidyUpdates(build int64) {
	dir, err := s.SystemDir()
	if err != nil {
		return
	}
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		m := updateFile.FindStringSubmatch(e.Name())
		if m == nil || !e.Type().IsRegular() {
			continue
		}
		if n, err := strconv.ParseInt(m[1], 10, 64); err == nil && n <= build {
			if err := os.Remove(filepath.Join(dir, e.Name())); err == nil {
				log.Printf("%s was deleted: it's installed, and the version works", e.Name())
			}
		}
	}
}
