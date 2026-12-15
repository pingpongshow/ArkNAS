package health

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/guard"
	"arrayinspect/internal/stick"
)

// Linux is the computer we run on.
type Linux struct {
	File string // where the notes are kept
	// Persist copies the settings folder to the boot stick and waits for it.
	Persist func() error

	mu    sync.Mutex
	stuck map[string]bool   // drives that haven't answered yet, long after we gave up
	how   map[string]string // the way smartctl has to talk to a drive, by ID
	solid map[string]bool   // drives that said they don't spin, by ID
	boot  map[string]bool   // is it a boot stick?
	asks  map[string]string // the same, as the owner says it. It goes first
}

// Talk says how smartctl has to talk to single drives, by ID.
func (l *Linux) Talk(how map[string]string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.asks = how
}

// Drives reads only what the kernel found out when a drive was connected.
func (l *Linux) Drives() ([]Drive, error) {
	ds, err := disk.Scan("/sys")
	if err != nil {
		return nil, err
	}
	var out []Drive
	count := map[string]int{}
	for _, d := range ds {
		id := strings.Join(strings.Fields(d.Model+" "+d.Serial), "_")
		if d.Serial == "" {
			id = strings.Join(strings.Fields(d.Model+" "+d.WWN+" "+d.Name), "_")
		}
		x := Drive{Name: d.Name, ID: id, WWN: d.WWN, Kind: SSD}
		b, _ := os.ReadFile("/sys/block/" + d.Name + "/queue/rotational")
		switch {
		case d.Transport == "nvme":
			x.Kind = NVMe
		case strings.TrimSpace(string(b)) == "1" && !l.said(id):
			x.Kind = HDD
		}
		x.Keep = d.Transport == "usb" && (d.Removable || l.bootStick(d.Name, id))
		count[id]++
		out = append(out, x)
	}
	for i, x := range out {
		if count[x.ID] > 1 { // some USB cases give every drive the same number
			out[i].ID += "_" + x.Name
		}
	}
	return out, nil
}

// bootStick reads the drive, but only once.
func (l *Linux) bootStick(name, id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	is, ok := l.boot[id]
	if !ok {
		is = stick.IsOurs(name, "")
		if l.boot == nil {
			l.boot = map[string]bool{}
		}
		l.boot[id] = is
	}
	return is
}

// Count adds up finished requests of every sort. Questions about a drive's health
// and the command to sleep aren't among them.
func (l *Linux) Count(name string) (uint64, bool, error) {
	b, err := os.ReadFile("/sys/block/" + name + "/stat")
	if err != nil {
		return 0, false, err
	}
	return counted(string(b))
}

// smart runs smartctl. A drive that hangs can keep it from ever ending, even when it's
// killed, so that is left behind, and the drive isn't asked again before it has ended.
func (l *Linux) smart(ctx context.Context, d Drive, args ...string) ([]byte, error) {
	l.mu.Lock()
	if l.stuck[d.Name] {
		l.mu.Unlock()
		return nil, ErrStuck
	}
	if l.stuck == nil {
		l.stuck, l.how = map[string]bool{}, map[string]string{}
	}
	l.stuck[d.Name] = true
	how := l.how[d.ID]
	if a := l.asks[d.ID]; a != "" {
		how = a
	}
	l.mu.Unlock()
	if how != "" {
		args = append([]string{"-d", how}, args...)
	}
	return l.run(ctx, d.Name, "smartctl", append(args, "/dev/"+d.Name)...)
}

func (l *Linux) run(ctx context.Context, drive, name string, args ...string) ([]byte, error) {
	type answer struct {
		out []byte
		err error
	}
	c := make(chan answer, 1)
	go func() {
		out, err := exec.CommandContext(ctx, name, args...).Output()
		l.mu.Lock()
		delete(l.stuck, drive)
		l.mu.Unlock()
		c <- answer{out, err}
	}()
	select {
	case a := <-c:
		if ctx.Err() != nil {
			return nil, ErrStuck
		}
		return a.out, a.err
	case <-ctx.Done():
	}
	select { // usually it ends at once when it's killed
	case <-c:
	case <-time.After(2 * time.Second):
	}
	return nil, ErrStuck
}

// asleepCode is what smartctl ends with instead of waking a drive. It never uses this
// number for anything else.
const asleepCode = 3

func code(err error) int {
	var e *exec.ExitError
	if errors.As(err, &e) {
		return e.ExitCode()
	}
	if err != nil {
		return -1
	}
	return 0
}

// refused reports whether smartctl couldn't do what it was asked. Its other numbers are
// about the drive's health.
func refused(err error) bool { c := code(err); return c < 0 || c&7 != 0 }

// talk notes or forgets how smartctl has to talk to a drive.
// said reports whether a drive said that it doesn't spin.
func (l *Linux) said(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.solid[id]
}

// bridges are the ways of USB cases that smartctl doesn't know: SATA drives first, then
// the usual chips for NVMe drives.
var bridges = []string{"sat", "sntasmedia", "sntjmicron", "sntrealtek"}

func (l *Linux) talk(d Drive, how string) (changed bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	changed = l.how[d.ID] != how
	l.how[d.ID] = how
	return changed
}

// answers reports whether the drive told who it is.
func answers(b []byte) bool {
	var x struct {
		Model string `json:"model_name"`
	}
	return json.Unmarshal(b, &x) == nil && x.Model != ""
}

func (l *Linux) Read(ctx context.Context, d Drive) (*Reading, error) {
	if d.Keep {
		// USB sticks don't know how they are, and the boot stick shouldn't get unusual commands.
		return &Reading{Silent: true, Wear: -1}, nil
	}
	l.mu.Lock()
	none := l.how[d.ID] == "none"
	l.mu.Unlock()
	if none {
		return &Reading{Silent: true, Wear: -1}, nil
	}
	args := []string{"-n", "standby," + strconv.Itoa(asleepCode), "--json=c", "-i", "-H", "-A", "-c", "-l", "selftest"}
	out, err := l.smart(ctx, d, args...)
	switch code(err) {
	case asleepCode:
		return nil, ErrAsleep
	case -1:
		return nil, err
	}
	r, err := Parse(out)
	if err != nil && errors.Is(err, ErrNoReport) && strings.Contains(string(out), "USB bridge") && l.talk(d, bridges[0]) {
		// smartctl doesn't know this USB case. Most of them understand the first way, and
		// cases with an NVMe drive inside one of the others. For a case that passes nothing
		// on, smartctl says that the drive is asleep. So the drive has to tell its name
		// first, which doesn't wake it and changes nothing.
		found := false
		for i, how := range bridges {
			if i > 0 {
				l.talk(d, how)
			}
			if id, _ := l.smart(ctx, d, "--json=c", "-i"); answers(id) {
				found = true
				break
			}
		}
		if !found {
			l.talk(d, "none")
			return &Reading{Silent: true, Wear: -1}, nil
		}
		if r, err = l.Read(ctx, d); err != nil && !errors.Is(err, ErrAsleep) {
			l.talk(d, "")
		}
	}
	if err == nil && strings.HasPrefix(d.Name, "nvme") {
		if v, ok := power(d.Name); ok {
			r.Values = append(r.Values, v)
		}
	}
	if err == nil && r.Solid {
		l.mu.Lock()
		if l.solid == nil {
			l.solid = map[string]bool{}
		}
		l.solid[d.ID] = true
		l.mu.Unlock()
	}
	return r, err
}

func (l *Linux) Power(ctx context.Context, d Drive) (Power, error) {
	if d.Kind == NVMe {
		return Unclear, nil
	}
	_, err := l.smart(ctx, d, "-n", "standby,"+strconv.Itoa(asleepCode), "-i")
	switch c := code(err); {
	case c == asleepCode:
		return Asleep, nil
	case c < 0:
		return Unclear, err
	case c&3 != 0:
		return Unclear, nil
	}
	return Awake, nil
}

// Sleep stops the motor. The drive starts it again by itself when it's used.
func (l *Linux) Sleep(ctx context.Context, d Drive) error {
	if out, err := l.smart(ctx, d, "-s", "standby,now"); !refused(err) {
		return nil
	} else if code(err) < 0 {
		return err
	} else if !l.scsi(d) {
		return fmt.Errorf("smartctl: %w: %s", err, tail(out))
	}
	// SAS drives know another command. With a power condition instead of "stop", they
	// start again without being told to.
	l.mu.Lock()
	if l.stuck[d.Name] {
		l.mu.Unlock()
		return ErrStuck
	}
	l.stuck[d.Name] = true
	l.mu.Unlock()
	if _, err := l.run(ctx, d.Name, "sg_start", "--readonly", "--pc=3", "/dev/"+d.Name); err != nil {
		return fmt.Errorf("sg_start: %w", err)
	}
	return nil
}

// scsi reports whether a drive speaks SCSI itself, and isn't a SATA drive.
func (l *Linux) scsi(d Drive) bool {
	b, _ := os.ReadFile("/sys/block/" + d.Name + "/device/vendor")
	return len(b) > 0 && strings.TrimSpace(string(b)) != "ATA"
}

func tail(b []byte) string {
	s := strings.TrimSpace(string(b))
	return s[strings.LastIndexByte(s, '\n')+1:]
}

// Wake reads one block from the drive itself, past what the system remembers of it.
func (l *Linux) Wake(ctx context.Context, d Drive) error {
	c := make(chan error, 1)
	go func() {
		f, err := os.OpenFile("/dev/"+d.Name, os.O_RDONLY|syscall.O_DIRECT, 0)
		if err != nil {
			c <- err
			return
		}
		defer f.Close()
		size, err := f.Seek(0, 2)
		if err == nil && size > 1<<20 {
			// Another place every time, because the drive has a memory too.
			at := (time.Now().UnixNano() % (size >> 12)) << 12
			raw := make([]byte, 8192)
			_, err = f.ReadAt(raw[4096-int(uintptr(unsafe.Pointer(&raw[0]))&4095):][:4096], min(at, size-4096)&^4095)
		}
		c <- err
	}()
	select {
	case err := <-c:
		return err
	case <-ctx.Done():
		return ErrStuck
	}
}

func (l *Linux) Test(ctx context.Context, d Drive, k TestKind) error {
	how := map[TestKind]string{Short: "short", Extended: "long"}[k]
	if how == "" {
		return fmt.Errorf("there is no test called %q", k)
	}
	if err := guard.May(d.Name); err != nil {
		return err // it's noted in the drive, and Windows could show it
	}
	if out, err := l.smart(ctx, d, "-t", how); refused(err) {
		return fmt.Errorf("the drive didn't begin the test: %w: %s", err, tail(out))
	}
	return nil
}

func (l *Linux) StopTest(ctx context.Context, d Drive) error {
	if out, err := l.smart(ctx, d, "-X"); refused(err) {
		return fmt.Errorf("the drive didn't stop the test: %w: %s", err, tail(out))
	}
	return nil
}

// ---- who uses a drive

// tracing is our own record of requests. It's separate from what others may trace, and
// it costs nothing while no request matches.
const tracing = "/sys/kernel/tracing/instances/arknas"

// numbers returns the device numbers of a device and its partitions, as 8,16.
func numbers(names ...string) (out []string) {
	for _, n := range names {
		own, _ := filepath.Glob("/sys/class/block/" + n + "/dev")
		parts, _ := filepath.Glob("/sys/class/block/" + n + "/" + n + "*/dev")
		for _, f := range append(own, parts...) {
			if b, err := os.ReadFile(f); err == nil {
				out = append(out, strings.Replace(strings.TrimSpace(string(b)), ":", ",", 1))
			}
		}
	}
	return out
}

func (l *Linux) Watch(asleep []Drive) {
	event := tracing + "/events/block/block_bio_queue/"
	if len(asleep) == 0 {
		os.WriteFile(event+"enable", []byte("0"), 0)
		return
	}
	if err := os.Mkdir(tracing, 0o700); err != nil && !os.IsExist(err) {
		return // nice to have, but nothing depends on it
	}
	var is []string
	for _, d := range asleep {
		for _, n := range numbers(append(d.Above, d.Name)...) {
			a, b, _ := strings.Cut(n, ",")
			major, _ := strconv.Atoi(a)
			minor, _ := strconv.Atoi(b)
			is = append(is, fmt.Sprintf("dev == %d", major<<20|minor))
		}
	}
	os.WriteFile(tracing+"/buffer_size_kb", []byte("16"), 0)
	os.WriteFile(event+"enable", []byte("0"), 0)
	os.WriteFile(tracing+"/trace", nil, 0) // forget the old ones
	if os.WriteFile(event+"filter", []byte(strings.Join(is, " || ")), 0) == nil {
		os.WriteFile(event+"enable", []byte("1"), 0)
	}
}

func (l *Linux) Who(d Drive) string {
	b, err := os.ReadFile(tracing + "/trace")
	if err != nil {
		return ""
	}
	return culprit(requests(string(b)), numbers(d.Above...), numbers(d.Name), func(pid string) bool {
		b, err := os.ReadFile("/proc/" + pid + "/cmdline")
		return err == nil && len(b) == 0 // one that has ended was no part of the kernel
	})
}

// ---- notes

func (l *Linux) Load() ([]byte, error) {
	b, err := os.ReadFile(l.File)
	if os.IsNotExist(err) {
		return nil, nil
	}
	return b, err
}

func (l *Linux) Store(b []byte) error {
	if err := os.MkdirAll(filepath.Dir(l.File), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(l.File), ".tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), l.File); err != nil {
		return err
	}
	return l.Persist()
}
