//go:build linux

// Command arknas-system looks after the boot stick: loading a checked system into
// memory, keeping drives locked, saving settings, and installing updates.
package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"arrayinspect/internal/bootopt"
	"arrayinspect/internal/bundle"
	"arrayinspect/internal/disk"
	"arrayinspect/internal/guard"
	"arrayinspect/internal/journal"
	"arrayinspect/internal/settings"
	"arrayinspect/internal/spare"
	"arrayinspect/internal/stick"
	"arrayinspect/internal/update"
)

const (
	configDir = "/etc/arknas"
	runDir    = "/run/arknas"
	shareDir  = "/usr/share/arknas"
)

func usage() {
	fmt.Fprint(os.Stderr, `Usage: arknas-system COMMAND

  status                   Show the running system, the two copies and the settings
  settings save            Save the settings to the stick now
  settings save --soon     Leave it to the watcher, which saves a few changes together, if
                           it runs and the stick is there. Else save now
  settings watch           Save the settings whenever they change (runs as a service)
  update status            Show both copies, for programs
  update install FILE      Install a signed update; it starts on trial at the next restart
                           With - it's read while it arrives
  update rollback          Go back to the other copy at the next restart
  update forget            Stay with the copy that is known to work
  update keep              Keep the settings that are read beside the copy that isn't running
  update kept              Show the settings kept beside the running copy
  options status           Show the own boot options, for programs
  options menu SECONDS normal|safe  How long the start menu waits, and what it starts then
  options try [OPTION...]  Use these at the next start. If it doesn't work, the former ones return
  health                   Check the running system and confirm a copy on trial
  disks list               List drives and whether they are locked
  disks release NAME...    Let drives be written
  disks lock NAME          Make a drive read-only (used when a drive is plugged in)

Used while starting:
  log save                 Keep the log of this run on the stick, if that's wanted
  boot find ID             Print the stick's disk name
  boot lock DISK           Make every drive except the stick read-only
  boot load FOLDER FILE    Check a system copy and load it into memory
  boot settings DISK DIR   Restore the settings
`)
	os.Exit(2)
}

func main() {
	a := os.Args[1:]
	arg := func(i int) string {
		if i >= len(a) {
			usage()
		}
		return a[i]
	}
	var err error
	switch arg(0) {
	case "status":
		err = status()
	case "health":
		err = health()
	case "settings":
		switch arg(1) {
		case "save":
			if len(a) > 2 && a[2] == "--soon" {
				err = saveSoon()
			} else if len(a) > 2 {
				usage()
			} else {
				_, err = save()
			}
		case "watch":
			watch()
		default:
			usage()
		}
	case "log":
		if arg(1) != "save" {
			usage()
		}
		err = keepLog()
	case "update":
		switch arg(1) {
		case "install":
			err = install(arg(2), len(a) > 3 && a[3] == "-allow-older")
		case "rollback":
			err = rollback()
		case "status":
			err = copies()
		case "forget":
			err = forget()
		case "keep":
			err = keepSettings()
		case "kept":
			err = keptSettings()
		default:
			usage()
		}
	case "options":
		switch arg(1) {
		case "status":
			err = options()
		case "try":
			var disk string
			if disk, err = stick.Find(option("id")); err == nil {
				err = stick.TryOptions(disk, strings.Join(a[2:], " "))
			}
		case "menu":
			var disk string
			n, e := strconv.Atoi(arg(2))
			if e != nil || n < 1 || n > 600 || arg(3) != "normal" && arg(3) != "safe" {
				usage()
			}
			if disk, err = stick.Find(option("id")); err == nil {
				err = stick.WriteMenu(disk, n, strings.TrimPrefix(arg(3), "normal"))
			}
		default:
			usage()
		}
	case "start":
		switch arg(1) {
		case "status":
			err = started()
		case "copy":
			err = startCopy(arg(2), arg(3))
		case "others":
			err = startOthers()
		case "list":
			err = startList()
		case "sync":
			err = syncSpare()
		case "alone":
			err = forgetSpare(false)
		case "stay":
			err = forgetSpare(true)
		default:
			usage()
		}
	case "disks":
		switch arg(1) {
		case "list":
			err = list()
		case "lock":
			err = lockOne(arg(2))
		case "release":
			arg(2)
			for _, n := range a[2:] {
				if err = release(n); err != nil {
					break
				}
			}
		default:
			usage()
		}
	case "boot":
		switch arg(1) {
		case "find":
			var d string
			if d, err = stick.Find(arg(2)); err == nil {
				fmt.Println(d)
			}
		case "lock":
			err = lockAll(arg(2))
		case "load":
			err = load(arg(2), arg(3))
		case "settings":
			err = restore(arg(2), arg(3))
		default:
			usage()
		}
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "arknas-system:", err)
		os.Exit(1)
	}
}

// option reads a value the boot menu passed to the kernel.
func option(name string) string {
	b, _ := os.ReadFile("/proc/cmdline")
	v := ""
	for _, f := range strings.Fields(string(b)) {
		if x, ok := strings.CutPrefix(f, "arknas."+name+"="); ok {
			v = x
		}
	}
	return v
}

func trust() (bundle.Trust, error) {
	var t bundle.Trust
	b, err := os.ReadFile(shareDir + "/trust.json")
	if err == nil {
		err = json.Unmarshal(b, &t)
	}
	return t, err
}

// ---- drives

func physical() []string {
	var out []string
	d, _ := os.ReadDir("/sys/block")
	for _, e := range d {
		n := e.Name()
		if strings.HasPrefix(n, "sr") || strings.HasPrefix(n, "fd") {
			continue
		}
		if b, _ := os.ReadFile("/sys/block/" + n + "/hidden"); strings.TrimSpace(string(b)) == "1" {
			continue // a second way to an NVMe drive, which nobody can open
		}
		if _, err := os.Stat("/sys/block/" + n + "/device"); err == nil {
			out = append(out, n)
		}
	}
	return out
}

func lockAll(except string) error {
	var names []string
	for _, n := range physical() {
		if n != except {
			names = append(names, n)
		}
	}
	_, err := guard.Lock(names)
	if err == nil {
		fmt.Printf("%d drives locked against writing\n", len(names))
	}
	return err
}

// serial names a drive by its own ID, so a release never passes to another
// drive that is given the same name later.
func serial(name string) string {
	for _, f := range []string{"wwid", "device/wwid", "device/serial"} {
		if b, err := os.ReadFile("/sys/block/" + name + "/" + f); err == nil && len(bytes.TrimSpace(b)) > 0 {
			return strings.Map(func(r rune) rune {
				if r == '/' || r < '!' {
					return '_'
				}
				return r
			}, strings.TrimSpace(string(b)))
		}
	}
	return ""
}

func lockOne(name string) error {
	if strings.ContainsAny(name, "/.") {
		return errors.New("give a drive name such as sdb")
	}
	if _, err := os.Stat("/sys/block/" + name + "/device"); err != nil {
		return nil // not a physical drive
	}
	if stick.IsOurs(name, option("id")) {
		return nil
	}
	if s := serial(name); s != "" {
		if _, err := os.Stat(runDir + "/released/" + s); err == nil {
			return nil
		}
	}
	return guard.LockNew(name)
}

func release(name string) error {
	if strings.ContainsAny(name, "/.") {
		return errors.New("give a drive name such as sdb")
	}
	if stick.IsOurs(name, "") {
		return errors.New("that is the ArkNAS stick")
	}
	if err := guard.Unlock(name); err != nil {
		return err
	}
	if s := serial(name); s != "" {
		if err := os.MkdirAll(runDir+"/released", 0o755); err != nil {
			return err
		}
		return os.WriteFile(runDir+"/released/"+s, nil, 0o644)
	}
	return nil
}

func list() error {
	for _, n := range physical() {
		ro, _ := os.ReadFile("/sys/block/" + n + "/ro")
		s := "can be written"
		if strings.TrimSpace(string(ro)) == "1" {
			s = "locked"
		}
		if stick.IsOurs(n, option("id")) {
			s = "ArkNAS stick"
		}
		fmt.Printf("%-10s %s\n", n, s)
	}
	return nil
}

// ---- loading the system

func readMeta(dir string) (*bundle.Manifest, error) {
	t, err := trust()
	if err != nil {
		return nil, err
	}
	m, err := os.ReadFile(filepath.Join(dir, bundle.ManifestName))
	if err != nil {
		return nil, err
	}
	s, err := os.ReadFile(filepath.Join(dir, bundle.SigName))
	if err != nil {
		return nil, err
	}
	return bundle.Verify(m, s, t)
}

// load copies the system into memory and checks it on the way. Everything that
// runs afterwards comes from this checked copy.
func load(dir, to string) error {
	m, err := readMeta(dir)
	if err != nil {
		return err
	}
	in, err := os.Open(filepath.Join(dir, "system.squashfs"))
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o400)
	if err != nil {
		return err
	}
	if err := m.Copy(out, in, "system.squashfs"); err != nil {
		out.Close()
		os.Remove(to)
		return err
	}
	b, _ := json.Marshal(m)
	if err := os.WriteFile(runDir+"/manifest.json", b, 0o644); err != nil {
		return err
	}
	fmt.Printf("ArkNAS %s (build %d)\n", m.Version, m.Build)
	return out.Close()
}

// ---- settings

func openSettings(disk string, write bool) ([2]settings.Device, func(), error) {
	var d [2]settings.Device
	var open []*stick.Region
	done := func() {
		for _, r := range open {
			r.Close()
		}
	}
	for i, p := range settings.Paths {
		r, err := stick.OpenRegion(disk, p, write)
		if err != nil {
			done()
			return d, nil, err
		}
		open = append(open, r)
		if r.Size() != settings.Size {
			done()
			return d, nil, fmt.Errorf("%s has the wrong size", p)
		}
		d[i] = r
	}
	return d, done, nil
}

func restore(disk, to string) error {
	d, done, err := openSettings(disk, false)
	if err != nil {
		return err
	}
	defer done()
	seq, data, _, err := settings.Load(d)
	if errors.Is(err, settings.ErrNone) {
		fmt.Println("No saved settings: starting with a new server")
		return nil
	}
	if err != nil {
		return err
	}
	data = newest(disk, data)
	if err := settings.Unpack(data, to); err != nil {
		return err
	}
	did, err := settings.Swap(to)
	if err != nil { // the present ones are still there
		fmt.Println("The settings of the backup can't be used: ", err)
	}
	said, err := settings.Open(to, runDir)
	if err != nil { // nothing of them is used, and nothing is written over them
		if errors.Is(err, settings.ErrNewer) {
			os.WriteFile(runDir+"/settings-newer", []byte(err.Error()+"\n"), 0o644)
		}
		es, _ := os.ReadDir(to)
		for _, e := range es {
			os.RemoveAll(filepath.Join(to, e.Name()))
		}
		return err
	}
	fmt.Printf("Settings restored (save %d)\n", seq)
	if did {
		fmt.Println("They were replaced with those of a backup")
	}
	if said != "" {
		fmt.Println(said)
	}
	return nil
}

// otherFormat is the format of settings that the other copy on the stick reads. It is kept in
// runDir, and install writes it there. A copy that can't be read counts as the oldest.
func otherFormat(disk string) int {
	if settings.Current() == 1 {
		return 1
	}
	f := runDir + "/other-format"
	if b, err := os.ReadFile(f); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
			return n
		}
	}
	n := 1
	withSlot(disk, stick.Other(option("slot")), false, func(dir string) error {
		m, err := readMeta(dir)
		if err == nil {
			n = max(m.Settings, 1)
			os.WriteFile(f, []byte(strconv.Itoa(n)), 0o644)
		}
		return err
	})
	return n
}

// save writes the settings to the stick, unless the last save wrote the same already.
func save() (uint64, error) { return saving(false) }

// saveAll writes them also if they are the same, as for a spare stick or another copy's format.
func saveAll() (uint64, error) { return saving(true) }

func saving(always bool) (uint64, error) {
	// The watcher and the storage daemon may both save. Two saves at once could
	// choose the same copy and leave neither whole.
	l, err := os.OpenFile(runDir+"/settings.lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return 0, err
	}
	defer l.Close()
	if err := syscall.Flock(int(l.Fd()), syscall.LOCK_EX); err != nil {
		return 0, err
	}
	disk, err := stick.Find(option("id"))
	if err != nil {
		return 0, err
	}
	packed, packErr := settings.Pack(configDir) // before the copy is made, so that a change meanwhile is saved again
	format := otherFormat(disk)
	mark := settings.Mark(packed, format, disk)
	if old, e := os.ReadFile(savedSum); !always && packErr == nil && e == nil && string(old) == mark {
		return 0, nil // the stick has these already
	}
	// In the format of the other copy on the stick, if that is older, so that it can start with them.
	b, err := settings.ForStick(configDir, format, runDir)
	if err != nil {
		return 0, err
	}
	d, done, err := openSettings(disk, true)
	if err != nil {
		return 0, err
	}
	defer done()
	n, err := settings.Save(d, b)
	if fresh := filepath.Join(configDir, settings.Fresh); err == nil {
		if _, e := os.Stat(fresh); e == nil { // everything was erased, so the copy from before goes too
			if err = settings.Forget(d); err == nil {
				err = os.Remove(fresh)
			}
			if err == nil {
				b, err = settings.ForStick(configDir, otherFormat(disk), runDir)
			}
			if err == nil {
				n, err = settings.Save(d, b)
			}
		}
	}
	if c, e := os.ReadFile(runDir + "/start-copy"); err == nil && e == nil { // until the restart, the new drive gets them too
		if err := saveTo(string(c), b); err != nil {
			fmt.Println("the copy on the other drive doesn't have the newest settings:", err)
		}
	}
	if err == nil {
		if _, e := mirror(b); errors.Is(e, errWriting) {
			fmt.Println("the spare is being written just now; it gets the newest settings at the end of that, or with the next save")
		} else if e != nil && !errors.Is(e, stick.ErrAbsent) && !errors.Is(e, errNewer) {
			fmt.Println("the spare doesn't have the newest settings:", e)
		}
	}
	if err == nil && packErr == nil {
		os.WriteFile(savedSum, []byte(mark), 0o600) // so that the same isn't saved again
	}
	return n, err
}

// watching holds the process ID of the watcher while it runs.
const watching = runDir + "/settings.watcher"

// saveSoon leaves a change to the watcher, so that a burst of them, such as containers made
// one after another, is one save. A crash loses at most 2 minutes of them. Without a watcher,
// or without the stick, it saves at once, so that the caller hears of a failure.
func saveSoon() error {
	if b, err := os.ReadFile(watching); err == nil {
		if _, err := os.Stat("/proc/" + strings.TrimSpace(string(b))); err == nil {
			if _, err := stick.Find(option("id")); err == nil {
				return nil
			}
		}
	}
	_, err := save()
	return err
}

// savedSum is the checksum of the settings that were saved last, by anyone.
const savedSum = runDir + "/settings.saved"

// keepLog writes the log of this run to the system folder. It's called when the server is shut down,
// after all services have ended.
func keepLog() error {
	ctx, stop := context.WithTimeout(context.Background(), 80*time.Second)
	defer stop()
	start, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return err
	}
	place := func() (string, error) { // as the manager found it last
		b, err := os.ReadFile(journal.SystemPlace)
		if err != nil {
			return "", errors.New("the system folder isn't known")
		}
		dir := strings.TrimSpace(string(b))
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			return "", fmt.Errorf("the system folder %s can't be used", dir)
		}
		return dir, nil
	}
	m := &journal.Manager{File: configDir + "/log.toml", Runs: journal.InSystem(strings.TrimSpace(string(start)), place)}
	if err := m.Load(); err != nil { // it's kept as usual then
		fmt.Println(err)
	}
	return m.Shut(ctx)
}

// saveTo writes settings to another one of our drives, named by its number.
func saveTo(id string, b []byte) error {
	disk, err := other(id)
	if err != nil {
		return err
	}
	return tryParts(disk, []int{1}, func() error {
		d, done, err := openSettings(disk, true)
		if err != nil {
			return err
		}
		defer done()
		_, err = settings.Save(d, b)
		return err
	})
}

// other finds one of our drives that isn't the one from which the server was started.
func other(id string) (string, error) {
	for _, n := range physical() {
		if stick.IsOurs(n, id) {
			return n, nil
		}
	}
	return "", stick.ErrAbsent
}

// started writes from which drive the server was started.
func started() error {
	id := option("id")
	disk, err := stick.Find(id)
	if err != nil {
		return err
	}
	c, _ := os.ReadFile(runDir + "/start-copy")
	_, moved := os.Stat(runDir + "/start-moved")
	var s *spare.State
	if p, ok := spare.Read(configDir); ok {
		o := p.Other(id)
		s = &spare.State{Name: o.Name, State: "", Seen: o.Seen, Takes: id == p.Spare.ID}
		if b, err := os.ReadFile(runDir + "/spare.json"); err == nil {
			json.Unmarshal(b, s)
		}
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"device": disk, "inside": stick.Inside() != "", "bytes": stick.Bytes(disk), "copied": len(c) > 0, "uefi": uefi(), "name": nameOf(disk), "moved": moved == nil, "spare": s})
}

func uefi() bool { _, err := os.Stat("/sys/firmware/efi"); return err == nil }

// startCopy makes another drive one to start from. With "first" the computer is told to take
// that one from now on, if it has such a list.
func startCopy(disk, how string) error {
	if strings.ContainsAny(disk, "/.") {
		return errors.New("give a drive name such as sdb")
	}
	id := option("id")
	now, err := stick.Find(id)
	if err != nil {
		return err
	}
	if disk == now || stick.IsOurs(disk, id) {
		return errors.New("the server was started from this drive")
	}
	b, err := stick.ReadBoot(now)
	if err != nil {
		return err
	}
	o, _, _, err := stick.ReadOptions(now)
	if err == nil && (b.Next != "" || b.Good != option("slot") || o.New != "") {
		err = errors.New("an update or new boot options wait for a restart. Restart first, and wait until they're confirmed")
	}
	if err != nil {
		return err
	}
	os.Remove(runDir + "/start-copy")
	// The new drive stays locked like any other, except while it's written here.
	return writeAll(disk, func() error { return copyStart(disk, how, id, now) })
}

// copyStart writes the new drive, while it can be written.
func copyStart(disk, how, id, now string) error {
	said := -1
	fresh, err := stick.Copy(now, disk, func() (func(), error) {
		l, err := os.OpenFile(runDir+"/settings.lock", os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		return func() { l.Close() }, syscall.Flock(int(l.Fd()), syscall.LOCK_EX)
	}, func(done, all int64) {
		if p := int(done * 100 / all); p != said {
			said = p
			fmt.Printf("{\"percent\":%d}\n", p)
		}
	})
	if err != nil {
		return err
	}
	if err := cleanFlag(disk); err != nil { // the copy has the flag of the boot drive
		fmt.Printf("{\"note\":%q}\n", "The flag that the drive wasn't closed stays: "+err.Error())
	}
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return err
	}
	if how == "spare" {
		p, _ := spare.Read(configDir)
		t := time.Now().UTC().Truncate(time.Second)
		if err := spare.Write(configDir, spare.Pair{Epoch: p.Epoch + 1, Lead: id, Main: spare.Drive{ID: id, Name: nameOf(now)}, Spare: spare.Drive{ID: fresh, Name: nameOf(disk), Seen: t}}); err != nil {
			return err
		}
		if uefi() {
			if err := addEntry(disk, false); err != nil {
				fmt.Printf("{\"note\":%q}\n", "The spare is ready, but the computer's own list of drives couldn't be changed. Put the spare behind the boot drive there, in the BIOS. "+err.Error())
			}
		}
		return syncSpare()
	}
	// The copy gets the settings once more when they change. And it knows the stick, so that
	// it can tell it later that its settings are old.
	if err := os.WriteFile(runDir+"/start-copy", []byte(fresh), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(configDir+"/former-start", []byte(id+"\n"), 0o600); err != nil {
		return err
	}
	if _, err := saveAll(); err != nil {
		return err
	}
	if how == "first" && uefi() {
		if err := addEntry(disk, true); err != nil {
			fmt.Printf("{\"note\":%q}\n", "The drive is ready, but the computer's own list of drives couldn't be changed. Choose it in the BIOS. "+err.Error())
		}
	}
	return nil
}

// startOthers lists drives with ArkNAS besides the one in use, such as a copy made before. It reads all drives.
func startOthers() error {
	id := option("id")
	out := []map[string]any{}
	ds, err := disk.Scan("/sys")
	if err != nil {
		return err
	}
	for _, d := range ds {
		if d.Serial != "" && stick.IsOurs(d.Name, "") && !stick.IsOurs(d.Name, id) {
			out = append(out, map[string]any{"serial": d.Serial, "model": d.Model, "device": d.Name, "bytes": d.Bytes, "holds": []string{"another copy of ArkNAS with its settings"}})
		}
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}

// age tells the drive from which the server was started before that its settings are old now.
// Otherwise somebody who starts from it later would get an array that doesn't exist any more.
func age() {
	f := configDir + "/former-start"
	b, err := os.ReadFile(f)
	id := strings.TrimSpace(string(b))
	if err != nil || id == option("id") {
		return
	}
	os.WriteFile(runDir+"/start-moved", nil, 0o600) // the page says that it worked
	disk, err := other(id)
	if err != nil {
		return // it isn't plugged in
	}
	// Like every drive that isn't used, it can't be written until then.
	if err := writeParts(disk, []int{1}, func() error { formerAged(disk, f); return nil }); err != nil {
		fmt.Println("the former start drive can't be written:", err)
	}
}

// formerAged marks the settings on the former start drive as old, while it can be written.
func formerAged(disk, f string) {
	dir, err := os.MkdirTemp(runDir, "former")
	if err != nil {
		return
	}
	defer os.RemoveAll(dir)
	d, done, err := openSettings(disk, true)
	if err != nil {
		return
	}
	defer done()
	_, data, _, err := settings.Load(d)
	if err == nil {
		err = settings.Unpack(data, dir)
	}
	if err == nil {
		err = os.WriteFile(dir+"/restored", []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600)
	}
	if err == nil {
		data, err = settings.Pack(dir)
	}
	if err == nil {
		_, err = settings.Save(d, data)
	}
	if err == nil {
		err = os.Remove(f)
	}
	if err != nil {
		fmt.Println("the former start drive still has its old settings:", err)
	}
}

func note(saved bool, text string) {
	b, _ := json.Marshal(map[string]any{"saved": saved, "detail": text, "time": time.Now().UTC().Format(time.RFC3339)})
	tmp := runDir + "/.settings.json"
	if os.WriteFile(tmp, b, 0o644) == nil {
		os.Rename(tmp, runDir+"/settings.json")
	}
}

// watch saves changes, a few together to spare the stick: once nothing has changed for
// 15 s, and at most 2 minutes after the first change. When the server shuts down it saves
// at once. If the stick is missing, changes stay in memory and are saved when it returns.
// "arknas-system settings save" saves at once, without the watcher.
func watch() {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	said := ""
	var n uint64
	b := &settings.Batch{Quiet: 15 * time.Second, Most: 2 * time.Minute,
		Pack: func() ([]byte, error) { return settings.Pack(configDir) },
		Save: func() (err error) {
			n, err = save()
			return err
		},
		Saved: func(p []byte) bool {
			s, err := os.ReadFile(savedSum)
			return err == nil && settings.Unchanged(string(s), p)
		},
	}
	tell := func(did bool, err error) {
		if !did && err == nil {
			return
		}
		msg := fmt.Sprintf("settings saved (save %d)", n)
		if err != nil {
			msg = "SETTINGS NOT SAVED: " + err.Error()
		}
		note(err == nil, msg)
		if msg != said {
			fmt.Println(msg)
			said = msg
		}
	}
	os.WriteFile(watching, []byte(strconv.Itoa(os.Getpid())), 0o644)
	defer os.Remove(watching)
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		tell(b.Look(time.Now()))
		select {
		case <-stop:
			os.Remove(watching) // from now on, others save at once
			tell(b.Now())
			return
		case <-t.C:
		}
	}
}

// ---- updates

func current() (*bundle.Manifest, error) {
	var m bundle.Manifest
	b, err := os.ReadFile(runDir + "/manifest.json")
	if err == nil {
		err = json.Unmarshal(b, &m)
	}
	return &m, err
}

func slotPartition(disk, slot string) (string, error) {
	n := 2
	if slot == "b" {
		n = 3
	}
	return stick.Partition(disk, n)
}

// sweepSlots unmounts the copies that programs mounted and couldn't unmount, because
// they ended before. A mount is named after its program; one without a number is from
// an older version, which no longer runs.
func sweepSlots() {
	b, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return
	}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) < 5 || !strings.HasPrefix(f[4], runDir+"/slot-") {
			continue
		}
		at := f[4]
		if pid, ok := slotOwner(filepath.Base(at)); ok {
			if _, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); err == nil {
				continue
			}
		}
		if syscall.Unmount(at, syscall.MNT_DETACH) == nil {
			os.Remove(at)
		}
	}
}

// slotOwner reads the program's number from a name such as slot-1234-5678.
func slotOwner(name string) (int, bool) {
	f := strings.Split(strings.TrimPrefix(name, "slot-"), "-")
	if len(f) != 2 {
		return 0, false
	}
	n, err := strconv.Atoi(f[0])
	return n, err == nil && n > 0
}

func withSlot(disk, slot string, write bool, do func(dir string) error) error {
	p, err := slotPartition(disk, slot)
	if err != nil {
		return err
	}
	sweepSlots()
	// A stop while the copy is mounted would leave it mounted, and then it can't be
	// written. So the work is finished first; a killed process is swept up later.
	// Other handlers, such as the watcher's, still get the signal.
	held := make(chan os.Signal, 1)
	signal.Notify(held, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer signal.Stop(held)
	dir, err := os.MkdirTemp(runDir, fmt.Sprintf("slot-%d-", os.Getpid()))
	if err != nil {
		return err
	}
	defer os.Remove(dir)
	flags := uintptr(syscall.MS_NOATIME | syscall.MS_NODEV | syscall.MS_NOEXEC | syscall.MS_NOSUID)
	if !write {
		flags |= syscall.MS_RDONLY
	}
	if err := syscall.Mount("/dev/"+p, dir, "vfat", flags, ""); err != nil {
		return fmt.Errorf("copy %s can't be opened: %w", slot, err)
	}
	err = do(dir)
	syscall.Sync()
	if e := syscall.Unmount(dir, 0); err == nil {
		err = e
	}
	return err
}

// checkSlot reads a whole copy back from the stick and checks every file.
func checkSlot(disk, slot string) (*bundle.Manifest, error) {
	p, err := slotPartition(disk, slot)
	if err != nil {
		return nil, err
	}
	if f, err := os.Open("/dev/" + p); err == nil { // forget what is cached
		syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), 0x1261, 0)
		f.Close()
	}
	var m *bundle.Manifest
	err = withSlot(disk, slot, false, func(dir string) error {
		var err error
		if m, err = readMeta(dir); err != nil {
			return err
		}
		for n := range m.Files {
			f, err := os.Open(filepath.Join(dir, n))
			if err != nil {
				return err
			}
			err = m.Copy(io.Discard, f, n)
			f.Close()
			if err != nil {
				return err
			}
		}
		return nil
	})
	return m, err
}

// syncFile is a file on the stick. Memory would take a whole update at once, and the stick much
// longer. So it waits for the stick every few megabytes, and whoever sends the update sees how
// far it really is.
type syncFile struct {
	f    *os.File // not embedded, as io.Copy would write past Write
	wait int
}

const syncEvery = 16 << 20

func (s *syncFile) Write(b []byte) (int, error) {
	n, err := s.f.Write(b)
	if s.wait += n; err == nil && s.wait >= syncEvery {
		s.wait, err = 0, s.f.Sync()
	}
	return n, err
}

func (s *syncFile) Close() error { return errors.Join(s.f.Sync(), s.f.Close()) }

func install(file string, older bool) error {
	t, err := trust()
	if err != nil {
		return err
	}
	f := os.Stdin
	if file != "-" {
		if f, err = os.Open(file); err != nil {
			return err
		}
		defer f.Close()
	}
	r, err := bundle.NewReader(f, t)
	if err != nil {
		return err
	}
	now, err := current()
	if err != nil {
		return err
	}
	if r.Manifest.Build <= now.Build && !older {
		return fmt.Errorf("build %d isn't newer than the running build %d", r.Manifest.Build, now.Build)
	}
	disk, err := stick.Find(option("id"))
	if err != nil {
		return err
	}
	b, err := stick.ReadBoot(disk)
	if err != nil {
		return err
	}
	if running := option("slot"); running != b.Good {
		return errors.New("the running copy hasn't been confirmed yet; try again in a few minutes")
	}
	slot := stick.Other(b.Good)
	// From here the spare copy is unusable, so make sure it can't be chosen.
	if err := stick.WriteBoot(disk, stick.Boot{Good: b.Good}); err != nil {
		return err
	}
	if err := os.WriteFile(runDir+"/other-format", []byte(strconv.Itoa(max(r.Manifest.Settings, 1))), 0o644); err != nil {
		return err
	}
	if err := format(disk, slot); err != nil {
		return err
	}
	fmt.Printf("Writing ArkNAS %s (build %d) to copy %s\n", r.Manifest.Version, r.Manifest.Build, slot)
	err = withSlot(disk, slot, true, func(dir string) error {
		if err := r.Each(func(n string, _ int64) (io.WriteCloser, error) {
			w, err := os.Create(filepath.Join(dir, n))
			return &syncFile{f: w}, err
		}); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, bundle.SigName), r.RawSig, 0o644); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, bundle.ManifestName), r.RawManifest, 0o644)
	})
	if err != nil {
		return err
	}
	if _, err := checkSlot(disk, slot); err != nil {
		return fmt.Errorf("the update didn't read back correctly, so it won't be used: %w", err)
	}
	if max(r.Manifest.Settings, 1) < settings.Current() { // an older version: the stick gets settings that it reads
		if _, err := saveAll(); err != nil {
			return fmt.Errorf("the settings couldn't be saved for the older version, so it isn't used: %w", err)
		}
	}
	n, err := stick.Boot{Good: b.Good}.Trial(slot)
	if err != nil {
		return err
	}
	if err := stick.WriteBoot(disk, n); err != nil {
		return err
	}
	fmt.Println("Installed. Restart to try it. If it doesn't work, the current version comes back by itself.")
	return nil
}

// copies writes what is known about both copies.
func copies() error {
	x := update.Copies{Slot: option("slot"), Trial: option("trial") == "1"}
	m, err := current()
	if err != nil {
		return err
	}
	x.Running = update.Of(m)
	disk, err := stick.Find(option("id"))
	if err != nil {
		return err
	}
	b, err := stick.ReadBoot(disk)
	if err != nil {
		return err
	}
	o := stick.Other(x.Slot)
	x.Next, x.Failed, x.Confirmed = b.Next == o || b.Next == "" && b.Good == o, b.Bad == o, b.Good == x.Slot
	// A copy that was only written in part can't be read here, so there is none.
	withSlot(disk, o, false, func(dir string) error {
		m, err := readMeta(dir)
		if err == nil {
			c := update.Of(m)
			x.Other = &c
		}
		return err
	})
	withSlot(disk, x.Slot, false, func(dir string) error {
		st, err := os.Stat(filepath.Join(dir, keptName))
		if err == nil {
			x.Kept = st.ModTime().UTC()
		}
		return nil
	})
	return json.NewEncoder(os.Stdout).Encode(x)
}

// keptName is a file beside a copy of the system: the settings as they were before it ran.
const keptName = "settings-before.tar"

func keepSettings() error {
	b, err := io.ReadAll(io.LimitReader(os.Stdin, settings.Size+1))
	if err != nil {
		return err
	}
	if len(b) == 0 || len(b) > settings.Size {
		return errors.New("these aren't settings")
	}
	disk, err := stick.Find(option("id"))
	if err != nil {
		return err
	}
	return withSlot(disk, stick.Other(option("slot")), true, func(dir string) error {
		tmp := filepath.Join(dir, keptName+".new")
		f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		_, err = f.Write(b)
		if err = errors.Join(err, (&syncFile{f: f}).Close()); err != nil {
			os.Remove(tmp)
			return err
		}
		return os.Rename(tmp, filepath.Join(dir, keptName))
	})
}

func keptSettings() error {
	disk, err := stick.Find(option("id"))
	if err != nil {
		return err
	}
	return withSlot(disk, option("slot"), false, func(dir string) error {
		b, err := os.ReadFile(filepath.Join(dir, keptName))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err == nil {
			_, err = os.Stdout.Write(b)
		}
		return err
	})
}

// options writes what is known about the owner's own boot options.
func options() error {
	disk, err := stick.Find(option("id"))
	if err != nil {
		return err
	}
	o, used, next, err := stick.ReadOptions(disk)
	if err != nil {
		return err
	}
	x := bootopt.State{Used: used, Failed: o.Bad, Trial: option("opts") == "1" && o.New != "" && !o.Try}
	if o.New != "" {
		x.Next = &next
	}
	if wait, usual, memory, known, err := stick.ReadMenu(disk); err == nil && known {
		x.Menu = &bootopt.Menu{Wait: wait, Usual: usual, Memory: memory}
	}
	return json.NewEncoder(os.Stdout).Encode(x)
}

func forget() error {
	disk, err := stick.Find(option("id"))
	if err != nil {
		return err
	}
	b, err := stick.ReadBoot(disk)
	if err != nil {
		return err
	}
	if b.Good != option("slot") {
		return errors.New("the running copy isn't known to work yet")
	}
	return stick.WriteBoot(disk, stick.Boot{Good: b.Good, Bad: b.Bad})
}

func rollback() error {
	disk, err := stick.Find(option("id"))
	if err != nil {
		return err
	}
	b, err := stick.ReadBoot(disk)
	if err != nil {
		return err
	}
	to := stick.Other(option("slot"))
	m, err := checkSlot(disk, to)
	if err != nil {
		return fmt.Errorf("there is no usable other copy: %w", err)
	}
	if to == b.Good {
		b = stick.Boot{Good: to}
	} else if b, err = b.Trial(to); err != nil {
		return err
	}
	if err := stick.WriteBoot(disk, b); err != nil {
		return err
	}
	fmt.Printf("ArkNAS %s (build %d) starts at the next restart\n", m.Version, m.Build)
	return nil
}

// ---- health

func checks() error {
	for _, m := range []string{"md_nonraid"} {
		if out, err := exec.Command("modprobe", "-n", strings.ReplaceAll(m, "_", "-")).CombinedOutput(); err != nil {
			return fmt.Errorf("the array driver is missing: %s", bytes.TrimSpace(out))
		}
	}
	for _, u := range []string{"arknas-settings.service", "arknas-storage.service", "arknas-manager.service", "arknas-web.service", "systemd-networkd.service", "systemd-udevd.service", "dbus.service"} {
		if err := exec.Command("systemctl", "is-active", "--quiet", u).Run(); err != nil {
			return fmt.Errorf("%s isn't running", u)
		}
	}
	if err := pages(); err != nil {
		return err
	}
	// Extra checks shipped with a release.
	hooks, _ := filepath.Glob("/usr/lib/arknas/health.d/*")
	for _, h := range hooks {
		if out, err := exec.Command(h).CombinedOutput(); err != nil {
			return fmt.Errorf("%s: %s", filepath.Base(h), bytes.TrimSpace(out))
		}
	}
	return nil
}

// pages asks for the server's pages as a browser would. Without them its owner couldn't even
// go back to the old version.
func pages() error {
	local := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", "/run/arknas/manager/manager.sock")
	}}}
	r, err := local.Get("http://arknas/ports")
	if err != nil {
		return errors.New("the management service doesn't answer")
	}
	defer r.Body.Close()
	var p struct {
		Secure      bool
		HTTPS, HTTP int
	}
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil || p.HTTPS == 0 && p.HTTP == 0 {
		return errors.New("the management service doesn't say where the pages are")
	}
	// The pages are where a browser finds them: with https:// only if that's switched on.
	at := fmt.Sprintf("http://127.0.0.1:%d", p.HTTP)
	if p.Secure || p.HTTP == 0 {
		at = fmt.Sprintf("https://127.0.0.1:%d", p.HTTPS)
	}
	// It's this computer, so it doesn't matter whose certificate it is.
	web := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	for _, path := range []string{"/", "/api/v1/auth"} {
		q, err := web.Get(at + path)
		if err != nil {
			return errors.New("the server's pages don't answer")
		}
		q.Body.Close()
		if q.StatusCode != 200 {
			return fmt.Errorf("the server's pages answer with an error (%d)", q.StatusCode)
		}
	}
	return nil
}

// announce writes to the server's screen and its log.
func announce(s string) {
	fmt.Println(s)
	os.WriteFile("/dev/kmsg", []byte("<3>ArkNAS: "+s+"\n"), 0)
}

// health needs three good results in a row within the time limit, five minutes
// unless the image sets another. A copy on trial
// that fails is restarted; after three failures the boot menu returns to the old one.
func health() error {
	version := option("trial") == "1"
	trial := version || option("opts") == "1" // of a version, or of boot options
	limit := 5 * time.Minute
	if n, e := strconv.Atoi(option("health_seconds")); e == nil && n >= 30 {
		limit = time.Duration(n) * time.Second
	}
	err := errors.New("not checked")
	good := 0
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(5 * time.Second) {
		if err = checks(); err != nil {
			good = 0
			continue
		}
		if good++; good < 3 {
			continue
		}
		age()
		if !trial {
			fmt.Println("healthy")
			return nil
		}
		var disk string
		var b stick.Boot
		if disk, err = stick.Find(option("id")); err != nil {
			continue
		}
		if b, err = stick.ReadBoot(disk); err != nil {
			continue
		}
		if version {
			if err = stick.WriteBoot(disk, b.Confirm(option("slot"))); err != nil {
				continue
			}
			announce("this version works and is confirmed")
		} else if err = stick.KeepOptions(disk); err != nil {
			continue
		} else {
			announce("the new boot options work and are kept")
		}
		syncLater()
		return nil
	}
	if trial && !version {
		announce(fmt.Sprintf("with the new boot options something isn't working, so the server restarts now with the former ones: %v", err))
		exec.Command("systemctl", "reboot", "--force").Run()
	} else if trial {
		// The former version tells its owner why. Its settings are the same ones.
		if m, e := current(); e == nil {
			b, _ := json.Marshal(update.Failure{Build: m.Build, Why: err.Error(), At: time.Now().UTC()})
			if e = os.WriteFile(configDir+"/"+update.FailedFile, b, 0o600); e == nil {
				_, e = saveAll()
			}
			if e != nil {
				announce("the reason can't be kept: " + e.Error())
			}
		}
		announce(fmt.Sprintf("this version is on trial and isn't working, so the server restarts now: %v", err))
		exec.Command("systemctl", "reboot", "--force").Run()
	}
	return err
}

// syncLater gives the spare what was just confirmed, without waiting for the hourly look. It
// runs on its own, because copying a version takes minutes.
func syncLater() {
	if _, ok := spare.Read(configDir); !ok {
		return
	}
	self, err := os.Executable()
	if err != nil {
		return
	}
	if out, err := exec.Command("systemd-run", "--no-block", "--collect", "--quiet", "--unit", "arknas-spare-sync", self, "start", "sync").CombinedOutput(); err != nil {
		fmt.Println("the spare gets this version with the next hourly look:", strings.TrimSpace(string(out)))
	}
}

func status() error {
	if m, err := current(); err == nil {
		fmt.Printf("Running    ArkNAS %s (build %s), copy %s\n", m.Version, strconv.FormatInt(m.Build, 10), option("slot"))
	}
	if b, err := os.ReadFile(runDir + "/settings.json"); err == nil {
		fmt.Printf("Settings   %s\n", b)
	}
	disk, err := stick.Find(option("id"))
	if err != nil {
		fmt.Printf("Stick      %v\n", err)
		return nil
	}
	b, err := stick.ReadBoot(disk)
	if err != nil {
		return err
	}
	fmt.Printf("Stick      %s; good copy %s", disk, b.Good)
	if b.Next != "" {
		fmt.Printf("; copy %s on trial, %d tries left", b.Next, b.Tries)
	}
	if b.Bad != "" {
		fmt.Printf("; copy %s failed its trial", b.Bad)
	}
	fmt.Println()
	return nil
}
