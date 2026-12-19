// Package zfs is for the datasets of ZFS pools and their snapshots, also by a schedule. The
// pools themselves belong to the storage service.
package zfs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/BurntSushi/toml"
)

// Dataset is a part of a pool with settings of its own.
type Dataset struct {
	Name      string `json:"name"` // "fast/Films"
	Volume    bool   `json:"volume"`
	Used      uint64 `json:"used_bytes"` // with everything below it, and its snapshots
	Free      uint64 `json:"free_bytes"`
	Own       uint64 `json:"own_bytes"`      // what is in it now
	Snaps     uint64 `json:"snapshot_bytes"` // what would be free without its snapshots
	Count     int    `json:"snapshots"`
	Newest    string `json:"newest,omitempty"`
	Where     string `json:"where,omitempty"` // the folder, if it's open
	Locked    bool   `json:"locked,omitempty"`
	Encrypted bool   `json:"encrypted,omitempty"`
	Root      string `json:"key_of,omitempty"`       // the dataset whose password also opens this one, or itself
	Form      string `json:"key_form,omitempty"`     // "passphrase", "hex" or "raw"
	Origin    string `json:"origin,omitempty"`       // the snapshot that it was made from, and still needs
	Ratio     string `json:"ratio"`                  // "1.32": how much smaller it is
	Share     string `json:"share,omitempty"`        // which share is in it
	System    bool   `json:"system,omitempty"`       // Docker's. They are never touched here
	Hidden    bool   `json:"hidden,omitempty"`       // somebody doesn't want to see it
	Remind    *int   `json:"remind_days,omitempty"`  // its own choice, see Choices, also for all in it
	Alone     int    `json:"days_without,omitempty"` // days without a snapshot, if that is longer than wanted
	Rule      *Rule  `json:"rule,omitempty"`         // its schedule
	From      string `json:"from,omitempty"`         // the dataset whose schedule is used for this one too
	Copy      string `json:"backup_of,omitempty"`    // the backup job that made it as a copy
	Why       string `json:"why,omitempty"`          // why the last snapshot by schedule wasn't made
	Settings  `json:"settings"`
}

// Settings can be changed at any time. They hold for what is written from then on.
type Settings struct {
	Compression string `json:"compression"`       // "off", "on", "lz4", "zstd" …
	Quota       uint64 `json:"quota_bytes"`       // 0 is no limit
	Record      uint64 `json:"record_size_bytes"` // the largest part that is read or written at once
}

// Snapshot is how a dataset was at a time.
type Snapshot struct {
	Name  string    `json:"name"` // "fast/Films@before"
	Made  time.Time `json:"made"`
	Alone uint64    `json:"alone_bytes"` // only in this one, so it would be free without it
	Bytes uint64    `json:"bytes"`       // what was in the dataset
	Auto  bool      `json:"auto"`        // by schedule. The schedule also removes it
	Held  bool      `json:"held,omitempty"`
	Sent  bool      `json:"backup,omitempty"` // a backup needs it, and removes it itself
	Ours  bool      `json:"ours,omitempty"`   // ArkNAS made it
	Where string    `json:"where,omitempty"`  // the folder in which its files are
}

// Rule is a schedule: how many to keep of one for each hour, day, week and month.
type Rule struct {
	ID       string `toml:"id" json:"-"` // of the dataset, so that the schedule follows it when it gets another name
	Hours    int    `toml:"hours" json:"hours"`
	Days     int    `toml:"days" json:"days"`
	Weeks    int    `toml:"weeks" json:"weeks"`
	Months   int    `toml:"months" json:"months"`
	Years    int    `toml:"years,omitempty" json:"years,omitempty"`
	Children bool   `toml:"children" json:"children"` // also for all datasets in it that have none of their own
}

func (r Rule) Valid() error {
	for _, x := range []struct {
		n, most int
		what    string
	}{{r.Hours, 500, "hours"}, {r.Days, 400, "days"}, {r.Weeks, 260, "weeks"}, {r.Months, 240, "months"}, {r.Years, 50, "years"}} {
		if x.n < 0 || x.n > x.most {
			return fmt.Errorf("the number of %s has to be from 0 to %d", x.what, x.most)
		}
	}
	if r.Hours+r.Days+r.Weeks+r.Months+r.Years == 0 {
		return errors.New("say how many snapshots to keep")
	}
	return nil
}

// Manager does the work.
type Manager struct {
	File    string // the schedules
	Root    string // "/mnt"
	Persist func() error
	Log     func(string)
	Run     func(ctx context.Context, program string, a ...string) (string, error) // replaced in tests
	Now     func() time.Time

	// What is needed to turn folders into datasets, and to see what is in use; see folder.go.
	Uses    func(ctx context.Context) ([]Use, error)
	Files   func(dir string, writing bool, like string) []string // which are open
	Mounted func(dataset string) string                          // where, or ""
	Keyed   func(ctx context.Context, key []byte, program string, a ...string) (string, error)
	Pools   func() []string // without asking a drive
	Temp    string          // a folder of its own in memory
	// Trial says that Unraid may use the pools again. Then only ArkNAS's own snapshots are
	// removed, held or gone back to.
	Trial func() bool

	mu        sync.Mutex // rules, why, tried, now, held, end
	rules     map[string]Rule
	like      Choices
	known     map[string]time.Time // pools by their number, and since when they are here
	why       map[string]string
	tried     map[string]string // which hour or day was looked at last, so that nothing is asked again and again
	work      sync.Mutex        // one change at a time
	conv      sync.Mutex        // one folder at a time
	now       string            // the dataset that is being made from a folder
	held      int
	end       context.CancelFunc
	unsettled atomic.Bool // old files are left
}

const auto = "auto-"

// Mark is a property of the snapshots that ArkNAS makes. Like each property with a colon, it
// needs no feature of the pool, so another system with ZFS reads the pool as before.
const Mark = "arknas:made"

// snap are the words that make snapshots with the mark.
var snap = []string{"snapshot", "-o", Mark + "=yes"}

func (m *Manager) trying() bool { return m.Trial != nil && m.Trial() }

// theirs refuses snapshots that ArkNAS didn't make, during a trial.
func (m *Manager) theirs(all []Snapshot, names ...string) error {
	if !m.trying() {
		return nil
	}
	for _, n := range names {
		if i := slices.IndexFunc(all, func(s Snapshot) bool { return s.Name == n }); i >= 0 && !all[i].Ours {
			return fmt.Errorf("%s wasn't made by ArkNAS. In trial mode, only ArkNAS's own snapshots can be removed, held or gone back to", n)
		}
	}
	return nil
}

// Tool runs a program of ZFS.
func Tool(ctx context.Context, program string, a ...string) (string, error) {
	return Keyed(ctx, nil, program, a...)
}

// Keyed runs a program of ZFS that reads a key from its input, so that the key isn't in
// any list of programs, and in no file.
func Keyed(ctx context.Context, key []byte, program string, a ...string) (string, error) {
	ctx, stop := context.WithTimeout(ctx, 5*time.Minute)
	defer stop()
	c := exec.CommandContext(ctx, program, a...)
	if key != nil {
		c.Stdin = bytes.NewReader(key)
	}
	c.WaitDelay = 5 * time.Second
	c.Env = append(os.Environ(), "LC_ALL=C")
	var out, bad bytes.Buffer
	c.Stdout, c.Stderr = &out, &bad
	if err := c.Run(); err != nil {
		if s := strings.Join(strings.Fields(bad.String()), " "); s != "" {
			return "", errors.New(s[:min(len(s), 500)])
		}
		return "", err
	}
	return out.String(), nil
}

// Load reads the schedules.
func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rules, m.why, m.tried = map[string]Rule{}, map[string]string{}, map[string]string{}
	var f struct {
		Choices  *Choices             `toml:"choices"`
		Pools    map[string]time.Time `toml:"pools"`
		Datasets map[string]Rule      `toml:"datasets"`
	}
	m.like, m.known = usual, map[string]time.Time{}
	if _, err := toml.DecodeFile(m.File, &f); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("the schedules of snapshots can't be read: %w", err)
	}
	var bad error
	if f.Choices != nil {
		if bad = f.Choices.Valid(); bad == nil {
			m.like = *f.Choices
		}
	}
	for k, v := range f.Pools {
		m.known[k] = v
	}
	for n, r := range f.Datasets {
		if err := errors.Join(good(n), r.Valid()); err != nil {
			bad = errors.Join(bad, fmt.Errorf("the schedule of %q: %w", n, err))
			continue
		}
		m.rules[n] = r
	}
	return bad
}

func (m *Manager) save() error { // with mu
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).Encode(map[string]any{"choices": m.like, "pools": m.known, "datasets": m.rules}); err != nil {
		return err
	}
	tmp := m.File + ".new"
	if err := os.WriteFile(tmp, b.Bytes(), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, m.File); err != nil {
		return err
	}
	return m.Persist()
}

var (
	datasetName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9 _.:-]*(/[A-Za-z0-9 _.:-]+)*$`)
	partName    = regexp.MustCompile(`^[A-Za-z0-9_.:][A-Za-z0-9 _.:-]*$`)
)

func good(name string) error {
	if len(name) > 200 || !datasetName.MatchString(name) || strings.Contains("/"+name+"/", "/../") || strings.Contains("/"+name+"/", "/./") {
		return fmt.Errorf("%q isn't the name of a dataset", name)
	}
	return nil
}

func part(name string) error {
	if len(name) > 100 || !partName.MatchString(name) || name == "." || name == ".." || strings.HasSuffix(name, " ") {
		return errors.New("a name can have letters from a to z, digits, spaces and the characters _ . : -")
	}
	return nil
}

// system are Docker's datasets: one for each layer of an image.
func system(name string) bool {
	_, rest, ok := strings.Cut(name, "/")
	return ok && (rest == "arknas-docker" || strings.HasPrefix(rest, "arknas-docker/"))
}

func size(s string) uint64 { n, _ := strconv.ParseUint(s, 10, 64); return n }

// Look lists all datasets of all pools that are open for use.
func (m *Manager) Look(ctx context.Context) ([]Dataset, error) {
	out, err := m.Run(ctx, "zpool", "list", "-H", "-o", "name,altroot,readonly")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || strings.Contains(err.Error(), "modules are not loaded") {
			return []Dataset{}, nil
		}
		return nil, err
	}
	var pools []string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		// While the storage service only looks at a pool, it isn't for use.
		if f := strings.Split(l, "\t"); len(f) == 3 && f[2] != "on" && (f[1] == "-" || f[1] == "/" || strings.HasPrefix(f[1]+"/", m.Root+"/")) {
			pools = append(pools, f[0])
		}
	}
	list := []Dataset{}
	if len(pools) == 0 {
		return list, nil
	}
	out, err = m.Run(ctx, "zfs", append([]string{"list", "-Hp", "-r", "-t", "filesystem,volume", "-o", "name,type,used,available,referenced,usedbysnapshots,mounted,mountpoint,compression,compressratio,quota,recordsize,encryption,keystatus,guid,encryptionroot,keyformat,origin,creation," + hide + "," + remind + "," + copied}, pools...)...)
	if err != nil {
		return nil, err
	}
	at, ids, since := map[string]int{}, map[string]string{}, map[string]time.Time{}
	for _, l := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		f := strings.Split(l, "\t")
		if len(f) != 22 || fresh(f[0]) {
			continue
		}
		d := Dataset{Name: f[0], Volume: f[1] == "volume", Used: size(f[2]), Free: size(f[3]), Own: size(f[4]), Snaps: size(f[5]), Ratio: strings.TrimSuffix(f[9], "x"), Encrypted: f[12] != "off" && f[12] != "-", Locked: f[13] == "unavailable", System: system(f[0]),
			Settings: Settings{Compression: f[8], Quota: size(f[10]), Record: size(f[11])}}
		if d.Encrypted {
			d.Root, d.Form = f[15], f[16]
		}
		if f[17] != "-" {
			d.Origin = f[17]
		}
		since[d.Name], d.Hidden = time.Unix(int64(size(f[18])), 0), f[19] == "on"
		if n, err := strconv.Atoi(f[20]); err == nil && n >= 0 {
			d.Remind = &n
		}
		if f[21] != "-" {
			d.Copy = f[21]
		}
		if f[6] == "yes" {
			d.Where = f[7]
		}
		if in, ok := strings.CutPrefix(d.Where, m.Root+"/"); ok {
			if p := strings.Split(in, "/"); len(p) == 2 && !strings.HasPrefix(p[1], ".") {
				d.Share = p[1]
			}
		}
		at[d.Name], ids[f[14]] = len(list), d.Name
		list = append(list, d)
	}
	// Counting them says also which one is the newest, because ZFS lists them by age.
	out, err = m.Run(ctx, "zfs", append([]string{"list", "-Hp", "-r", "-t", "snapshot", "-o", "name,creation", "-s", "createtxg"}, pools...)...)
	if err != nil {
		return nil, err
	}
	for _, l := range strings.Split(out, "\n") {
		n, when, _ := strings.Cut(l, "\t")
		d, _, ok := strings.Cut(n, "@")
		if i, there := at[d]; ok && there {
			list[i].Count++
			t := time.Unix(int64(size(when)), 0)
			list[i].Newest, since[d] = t.UTC().Format(time.RFC3339), t
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for n, r := range m.rules {
		if _, there := at[n]; !there && ids[r.ID] != "" && m.rules[ids[r.ID]] == (Rule{}) {
			delete(m.rules, n)
			m.rules[ids[r.ID]] = r
			if err := m.save(); err != nil {
				return nil, err
			}
			break // the next one at the next look
		}
	}
	first := map[string]time.Time{} // a pool that has just come isn't blamed for what was before
	for id, n := range ids {
		if strings.Contains(n, "/") {
			continue
		}
		if m.known[id].IsZero() {
			m.known[id] = m.Now().UTC().Truncate(time.Second)
			if err := m.save(); err != nil {
				return nil, err
			}
		}
		first[n] = m.known[id]
	}
	for i := range list {
		d := &list[i]
		d.Alone = m.like.alone(*d, since[d.Name], first[strings.Split(d.Name, "/")[0]], m.Now())
		if r, ok := m.rules[d.Name]; ok {
			d.Rule = &r
		} else if d.From = m.above(d.Name); d.System || d.Copy != "" {
			d.From = ""
		}
		if d.Copy != "" { // a snapshot by somebody else would end the backup
			d.Rule, d.Alone = nil, 0
		}
		d.Why = m.why[d.Name]
	}
	return list, nil
}

// above is the dataset whose schedule holds for this one too.
func (m *Manager) above(name string) string { // with mu
	for i := strings.LastIndex(name, "/"); i > 0; i = strings.LastIndex(name[:i], "/") {
		if r, ok := m.rules[name[:i]]; ok {
			if r.Children {
				return name[:i]
			}
			return ""
		}
	}
	return ""
}

func (m *Manager) find(ctx context.Context, name string) (Dataset, error) {
	if err := good(name); err != nil {
		return Dataset{}, err
	}
	all, err := m.Look(ctx)
	if err != nil {
		return Dataset{}, err
	}
	i := slices.IndexFunc(all, func(d Dataset) bool { return d.Name == name })
	if i < 0 {
		return Dataset{}, fmt.Errorf("there is no dataset %s in an open pool", name)
	}
	if all[i].System {
		return Dataset{}, errors.New("this one belongs to Docker")
	}
	return all[i], nil
}

// own is like find, for what changes something. Copies that a backup made have to stay as they are.
func (m *Manager) own(ctx context.Context, name string) (Dataset, error) {
	d, err := m.find(ctx, name)
	if err == nil && d.Copy != "" {
		return d, errors.New("a backup made this copy, and needs it unchanged")
	}
	return d, err
}

// Snapshots lists those of a dataset, the newest first.
func (m *Manager) Snapshots(ctx context.Context, name string) ([]Snapshot, error) {
	d, err := m.find(ctx, name)
	if err != nil {
		return nil, err
	}
	return m.snapshots(ctx, d)
}

func (m *Manager) snapshots(ctx context.Context, d Dataset) ([]Snapshot, error) {
	out, err := m.Run(ctx, "zfs", "list", "-Hp", "-d", "1", "-t", "snapshot", "-o", "name,creation,used,referenced,userrefs,"+Mark, "-S", "createtxg", d.Name)
	if err != nil {
		return nil, err
	}
	list := []Snapshot{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Split(l, "\t")
		if len(f) != 6 {
			continue
		}
		_, n, _ := strings.Cut(f[0], "@")
		s := Snapshot{Name: f[0], Made: time.Unix(int64(size(f[1])), 0).UTC(), Alone: size(f[2]), Bytes: size(f[3]), Auto: strings.HasPrefix(n, auto), Sent: strings.HasPrefix(n, "arknas-send-"), Held: size(f[4]) > 0}
		s.Ours = f[5] == "yes" || s.Sent // a backup's are named after it
		if d.Where != "" {
			s.Where = filepath.Join(d.Where, ".zfs/snapshot", n)
		}
		list = append(list, s)
	}
	return list, nil
}

// Compressions are those that make sense to choose from. The others are for experts, and a
// dataset that has one keeps it.
var Compressions = []string{"off", "lz4", "zstd", "zstd-fast", "gzip"}

func (x Settings) options(old Settings) (a []string, err error) {
	if x.Compression != "" && x.Compression != old.Compression {
		if !slices.Contains(Compressions, x.Compression) {
			return nil, fmt.Errorf("there is no compression %q", x.Compression)
		}
		a = append(a, "compression="+x.Compression)
	}
	if x.Quota != old.Quota {
		if x.Quota != 0 && x.Quota < 1<<20 {
			return nil, errors.New("the limit has to be 1 MB or more")
		}
		v := strconv.FormatUint(x.Quota, 10)
		if x.Quota == 0 {
			v = "none"
		}
		a = append(a, "quota="+v)
	}
	if x.Record != 0 && x.Record != old.Record {
		if x.Record < 4<<10 || x.Record > 1<<20 || x.Record&(x.Record-1) != 0 {
			return nil, errors.New("the size of records has to be 4, 8, 16 … or 1024 KB")
		}
		a = append(a, "recordsize="+strconv.FormatUint(x.Record, 10))
	}
	return a, nil
}

// Make adds a dataset in another one. With a password it's encrypted, and closed after each
// start of the server until somebody opens it.
func (m *Manager) Make(ctx context.Context, in, name string, x Settings, password string) error {
	m.work.Lock()
	defer m.work.Unlock()
	d, err := m.own(ctx, in)
	if err != nil {
		return err
	}
	if err := part(name); err != nil {
		return err
	}
	where, err := m.free(d, name)
	if err != nil {
		return err
	}
	if password != "" {
		if !strings.Contains(in, "/") {
			return errors.New("a dataset directly in a pool is a share, and a share that is locked after each start would seem to be empty. Make it in a share instead")
		}
		if len(password) < 8 || len(password) > 512 {
			return errors.New("the password has to have 8 to 512 characters")
		}
	}
	o, err := x.options(d.Settings)
	if err != nil {
		return err
	}
	a := []string{"create"}
	for _, v := range o {
		a = append(a, "-o", v)
	}
	if password == "" {
		_, err = m.Run(ctx, "zfs", append(a, d.Name+"/"+name)...)
	} else {
		_, err = m.Keyed(ctx, []byte(password), "zfs", append(a, "-o", "encryption=on", "-o", "keyformat=passphrase", "-o", "keylocation=prompt", d.Name+"/"+name)...)
	}
	if err != nil {
		return err
	}
	return errors.Join(os.Chown(where, 99, 100), os.Chmod(where, 0o777))
}

// free is the place of a new dataset in another one.
func (m *Manager) free(d Dataset, name string) (string, error) {
	if d.Volume || d.Where == "" || d.Where != filepath.Join(m.Root, d.Name) {
		return "", fmt.Errorf("%s has no folder in which another one could be", d.Name)
	}
	where := filepath.Join(d.Where, name)
	if _, err := os.Lstat(where); err == nil {
		return "", fmt.Errorf("there is already something with the name %s. Choose another one", name)
	}
	return where, nil
}

// Change sets what can be changed later.
func (m *Manager) Change(ctx context.Context, name string, x Settings) error {
	m.work.Lock()
	defer m.work.Unlock()
	d, err := m.own(ctx, name)
	if err != nil {
		return err
	}
	if d.Volume {
		x.Quota, x.Record = d.Quota, d.Record
	}
	if x.Quota != 0 && x.Quota != d.Quota && x.Quota < d.Used {
		return errors.New("it already has more than this limit")
	}
	o, err := x.options(d.Settings)
	if err != nil || len(o) == 0 {
		return err
	}
	_, err = m.Run(ctx, "zfs", append(append([]string{"set"}, o...), name)...)
	return err
}

// Remove deletes a dataset with everything in it, and its snapshots.
func (m *Manager) Remove(ctx context.Context, name string) error {
	m.work.Lock()
	defer m.work.Unlock()
	d, err := m.find(ctx, name)
	if err != nil {
		return err
	}
	if !strings.Contains(name, "/") {
		return errors.New("this is the whole pool")
	}
	if err := m.converting(name); err != nil {
		return err
	}
	if d.Share != "" {
		return fmt.Errorf("this is a part of the share %s. Remove the share on the page Shares", d.Share)
	}
	if out, err := m.Run(ctx, "zfs", "list", "-H", "-d", "1", "-t", "filesystem,volume", "-o", "name", name); err != nil {
		return err
	} else if len(strings.Split(strings.TrimSpace(out), "\n")) > 1 {
		return errors.New("other datasets are in it. Remove them first")
	}
	if _, err := m.Run(ctx, "zfs", "destroy", "-r", name); err != nil { // without -R, so nothing elsewhere goes with it
		return busy(err)
	}
	if d.Where != "" {
		os.Remove(d.Where) // the empty folder, if it's still there
	}
	return m.Plan(ctx, name, nil)
}

func busy(err error) error {
	if strings.Contains(err.Error(), "busy") {
		return errors.New("something still uses it. Stop the containers and machines that have files in it, and try again")
	}
	if strings.Contains(err.Error(), "held") {
		return errors.New("it's protected. End its protection first")
	}
	if strings.Contains(err.Error(), "dependent clones") {
		return errors.New("another dataset was made from one of its snapshots, so it has to stay")
	}
	return err
}

// Take makes a snapshot, if wanted of all datasets in it too, at the same moment.
func (m *Manager) Take(ctx context.Context, dataset, name string, children bool) error {
	m.work.Lock()
	defer m.work.Unlock()
	if err := part(name); err != nil {
		return err
	}
	if strings.HasPrefix(name, auto) {
		return fmt.Errorf("names with %q are for the schedule, which removes them later", auto)
	}
	d, err := m.own(ctx, dataset)
	if err != nil {
		return err
	}
	all := []string{d.Name + "@" + name}
	if children {
		list, err := m.Look(ctx)
		if err != nil {
			return err
		}
		for _, c := range list {
			if strings.HasPrefix(c.Name, d.Name+"/") && !c.System {
				all = append(all, c.Name+"@"+name)
			}
		}
	}
	if _, err = m.Run(ctx, "zfs", append(slices.Clone(snap), all...)...); err != nil && strings.Contains(err.Error(), "already exists") {
		return fmt.Errorf("there is already a snapshot %s", name)
	}
	return err
}

// split reads the name of a snapshot.
func split(s string) (dataset, name string, err error) {
	d, n, ok := strings.Cut(s, "@")
	if !ok || good(d) != nil || part(n) != nil {
		return "", "", fmt.Errorf("%q isn't a snapshot", s)
	}
	return d, n, nil
}

// Drop removes snapshots. The dataset itself stays as it is.
func (m *Manager) Drop(ctx context.Context, names []string) error {
	m.work.Lock()
	defer m.work.Unlock()
	by := map[string][]string{}
	for _, s := range names {
		d, n, err := split(s)
		if err != nil {
			return err
		}
		by[d] = append(by[d], n)
	}
	for d, ns := range by { // all are known before the first one goes
		set, err := m.own(ctx, d)
		if err != nil {
			return err
		}
		if m.trying() {
			all, err := m.snapshots(ctx, set)
			if err != nil {
				return err
			}
			for _, n := range ns {
				if err := m.theirs(all, d+"@"+n); err != nil {
					return err
				}
			}
		}
	}
	return m.drop(ctx, by)
}

func (m *Manager) drop(ctx context.Context, by map[string][]string) error {
	var bad error
	for d, ns := range by {
		for part := range slices.Chunk(ns, 100) { // a command can't be endless
			if _, err := m.Run(ctx, "zfs", "destroy", d+"@"+strings.Join(part, ",")); err != nil {
				bad = errors.Join(bad, busy(err))
			}
		}
	}
	return bad
}

// Newer counts the snapshots after this one. Going back to it removes them.
func (m *Manager) newer(ctx context.Context, d Dataset, name string) (int, error) {
	all, err := m.snapshots(ctx, d)
	if err != nil {
		return 0, err
	}
	i := slices.IndexFunc(all, func(s Snapshot) bool { return s.Name == d.Name+"@"+name })
	if i < 0 {
		return 0, fmt.Errorf("there is no snapshot %s", name)
	}
	return i, nil
}

// ErrNewer says that newer snapshots would go.
var ErrNewer = errors.New("newer snapshots would be gone")

// Back makes a dataset as it was. Everything since then is gone, and also the newer
// snapshots, which has to be allowed.
func (m *Manager) Back(ctx context.Context, snapshot string, newer bool) error {
	m.work.Lock()
	defer m.work.Unlock()
	ds, n, err := split(snapshot)
	if err != nil {
		return err
	}
	d, err := m.own(ctx, ds)
	if err != nil {
		return err
	}
	if err := m.converting(ds); err != nil {
		return err
	}
	k, err := m.newer(ctx, d, n)
	if err != nil {
		return err
	}
	if m.trying() { // the newer ones go too
		all, err := m.snapshots(ctx, d)
		if err != nil {
			return err
		}
		for _, s := range all[:k+1] {
			if err := m.theirs(all, s.Name); err != nil {
				return err
			}
		}
	}
	a := []string{"rollback"}
	if k > 0 {
		if !newer {
			return fmt.Errorf("%w: %d", ErrNewer, k)
		}
		a = append(a, "-r")
	}
	_, err = m.Run(ctx, "zfs", append(a, snapshot)...)
	return busy2(err)
}

func busy2(err error) error {
	if err == nil {
		return nil
	}
	return busy(err)
}

// Plan sets a schedule, or ends it. What was made stays until it's removed by hand.
func (m *Manager) Plan(ctx context.Context, dataset string, r *Rule) error {
	if err := good(dataset); err != nil {
		return err
	}
	if r != nil {
		if err := r.Valid(); err != nil {
			return err
		}
		if _, err := m.own(ctx, dataset); err != nil {
			return err
		}
		id, err := m.Run(ctx, "zfs", "get", "-Hp", "-o", "value", "guid", dataset)
		if err != nil {
			return err
		}
		r.ID = strings.TrimSpace(id)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	old, had := m.rules[dataset]
	if r == nil {
		if !had {
			return nil
		}
		delete(m.rules, dataset)
	} else {
		m.rules[dataset] = *r
	}
	clear(m.why)
	clear(m.tried)
	if err := m.save(); err != nil {
		if delete(m.rules, dataset); had {
			m.rules[dataset] = old
		}
		return err
	}
	return nil
}

// Faults says which schedules don't work.
func (m *Manager) Faults() map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]string{}
	for k, v := range m.why {
		out[k] = v
	}
	return out
}

// Loaded are the pools that ZFS has open, as its kernel part says. No drive is asked.
func Loaded() []string {
	at, _ := filepath.Glob("/proc/spl/kstat/zfs/*/state")
	var out []string
	for _, p := range at {
		out = append(out, filepath.Base(filepath.Dir(p)))
	}
	slices.Sort(out)
	return out
}
