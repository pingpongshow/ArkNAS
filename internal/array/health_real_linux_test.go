package array

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"arrayinspect/internal/health"
)

// motor is the real computer, except that its drives have a motor. Emulated drives
// accept the command to sleep, but then say that they're awake. Here one counts as
// asleep until the kernel's counters show a request.
type motor struct {
	*health.Linux
	mu    sync.Mutex
	slept map[string]uint64
	asked []string // questions that reached a sleeping drive
}

func (m *motor) off(d health.Drive) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	was, ok := m.slept[d.Name]
	n, _, _ := m.Count(d.Name)
	return ok && n == was
}

func (m *motor) Sleep(ctx context.Context, d health.Drive) error {
	if err := m.Linux.Sleep(ctx, d); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.slept[d.Name], _, _ = m.Count(d.Name)
	return nil
}

func (m *motor) Power(ctx context.Context, d health.Drive) (health.Power, error) {
	if m.off(d) {
		return health.Asleep, nil
	}
	return m.Linux.Power(ctx, d)
}

func (m *motor) Read(ctx context.Context, d health.Drive) (*health.Reading, error) {
	if m.off(d) {
		m.mu.Lock()
		m.asked = append(m.asked, d.Name)
		m.mu.Unlock()
		return nil, health.ErrAsleep
	}
	return m.Linux.Read(ctx, d)
}

// counters is everything the kernel counts about the array's drives. Any request at
// all changes it, also a flush.
func (l *lab) counters() map[string]string {
	out := map[string]string{}
	for i, d := range l.e.View().Status.Slot {
		if d.MemberKB == 0 {
			continue
		}
		n, err := drive(d.MemberName)
		must(l.T, err)
		b, err := os.ReadFile("/sys/block/" + n + "/stat")
		must(l.T, err)
		out[SlotName(i)] = strings.Join(strings.Fields(string(b)), " ")
	}
	return out
}

func (l *lab) changed(a, b map[string]string) (out []string) {
	for k := range a {
		if a[k] != b[k] {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// TestRealIdle shows that nothing wakes the disks of an array that nobody uses. It runs
// only in a test machine, which test/os/health.py sets up.
func TestRealIdle(t *testing.T) {
	from, what := os.Getenv("ARKNAS_REAL_ARRAY"), os.Getenv("ARKNAS_IDLE")
	if from == "" || what == "" {
		t.Skip("needs a test machine")
	}
	long, err := time.ParseDuration(what)
	must(t, err)
	l := &lab{T: t, dir: t.TempDir(), files: map[string][32]byte{}}
	l.y = &System{Config: l.dir + "/config", Run: l.dir + "/run", Mnt: "/mnt", Persist: func() error { return nil }}
	l.daemon()
	must(t, l.do(CmdImport, Args{From: from}))
	must(t, l.do(CmdStartMaintenance, Args{}))
	must(t, tool("mkfs.btrfs", "-q", "-f", device(3))) // so that both filesystems are there
	must(t, l.do(CmdStop, Args{}))
	must(t, l.do(CmdStart, Args{}))

	// The schedule makes up for a check that was missed, and a new array has had none.
	// So without this one, a check would rightly begin in the first night.
	l.parity()

	// ---- tests of a disk, with the drives as they are
	l.y.Drives = l.y.HealthOf(nil, health.Defaults())
	must(t, l.e.Watch())
	var x *health.Status
	status := func(slot string) *health.Status {
		for _, s := range l.y.Drives.List() {
			if s.Label == slot {
				return &s
			}
		}
		t.Fatal("nothing is known about ", slot)
		return nil
	}
	l.soon("a reading", func() bool { x = status("disk 1"); return x.Reading != nil })
	t.Logf("READING %s: %+v", x.Name, *x.Reading)
	for _, k := range []string{"short", "extended"} {
		must(t, l.do(CmdDiskTest, Args{Slot: "disk 1", Test: k}))
		l.y.Drives.Now = func() time.Time { return time.Now().Add(11 * time.Minute) } // when it looks again
		l.soon("the result", func() bool { x = status("disk 1"); return x.Test == nil })
		l.y.Drives.Now = time.Now
		r := x.Results[len(x.Results)-1]
		t.Logf("TESTED %s: %+v", k, r)
		if r.Outcome != health.Passed || string(r.Kind) != k {
			t.Error("the wrong result")
		}
	}

	read, bad, err := l.y.SampleFiles(1)
	t.Logf("SAMPLED %d files of disk 1, %d bad, %v", read, bad, err)
	if read == 0 || bad != 0 || err != nil {
		t.Error("the files should be fine")
	}

	// ---- falling asleep
	set := health.Defaults()
	set.Rest = 20 * time.Second
	m := &motor{Linux: &health.Linux{File: l.dir + "/health.json", Persist: l.y.Persist}, slept: map[string]uint64{}}
	l.y.Drives = health.New(m, nil, set)
	must(t, os.MkdirAll("/mnt/user", 0o755))
	must(t, tool("mergerfs", "-o", "cache.files=off,category.create=mfs", "/mnt/disk1:/mnt/disk2:/mnt/disk3", "/mnt/user"))
	os.WriteFile(l.dir+"/smb.conf", []byte("[global]\n disable netbios = yes\n smb ports = 4455\n private dir = "+l.dir+"\n lock directory = "+l.dir+"\n state directory = "+l.dir+"\n cache directory = "+l.dir+"\n pid directory = "+l.dir+"\n ncalrpc dir = "+l.dir+"/rpc\n[user]\n path = /mnt/user\n"), 0o600)
	smb := exec.Command("smbd", "-F", "--no-process-group", "-s", l.dir+"/smb.conf", "-l", l.dir)
	must(t, smb.Start())
	defer smb.Process.Kill()
	for i := 1; i <= 3; i++ {
		must(t, os.WriteFile(fmt.Sprintf("/mnt/disk%d/last", i), []byte(strings.Repeat("the last write ", 50_000)), 0o644))
	}
	began := time.Now()
	last, before := began, l.counters()
	all := func() bool {
		if now := l.counters(); len(l.changed(before, now)) > 0 {
			before, last = now, time.Now()
		}
		for _, s := range l.y.Drives.List() {
			if s.Label != "" && s.Power != health.Asleep {
				return false
			}
		}
		return true
	}
	// settle lets the filesystems tidy up after a change, while the clock ticks.
	settle := func() {
		t.Helper()
		for end := time.Now().Add(4 * time.Minute); time.Now().Before(end); time.Sleep(time.Second) {
			must(t, l.e.Watch())
			all()
		}
		l.soon("every disk sleeps", all)
	}
	settle()
	for _, s := range l.y.Drives.List() {
		for _, w := range s.Wakes {
			t.Logf("AFTER THE LAST WRITE %s was used again after %s of sleep by %s", s.Label, w.Slept.Round(time.Second), w.Who)
		}
	}
	t.Logf("TIDY the last request came %s after the last write", last.Sub(began).Round(time.Second))

	// ---- the real half hour
	quiet := func(what string, d time.Duration, tick func() time.Duration) {
		t.Helper()
		l.hostSays("mark")
		m.asked = nil
		before, start, ticks := l.counters(), time.Now(), 0
		passed := time.Duration(0)
		for passed < d {
			if _, err := l.e.Tick(Schedule{Every: "month", Day: 28, From: 60, To: 300}); err != nil {
				t.Error(err)
			}
			must(t, l.e.Watch())
			l.e.View()
			_, err := l.e.Disks()
			must(t, err)
			l.y.Drives.List()
			l.y.Drives.Alerts()
			l.e.Checks()
			l.y.DriveNamed("nothing")
			l.y.Connected()
			for at := range mounts() { // as a page that shows how full the disks are
				if strings.HasPrefix(at, "/mnt/") {
					var f syscall.Statfs_t
					syscall.Statfs(at, &f)
				}
			}
			if ticks++; ticks%60 == 0 {
				exitless("sync") // any program may ask for this at any time
			}
			passed += tick()
		}
		if c := l.changed(before, l.counters()); len(c) > 0 {
			t.Errorf("%s: requests reached %q. First: %s", what, c, l.traced())
		}
		if len(m.asked) > 0 {
			t.Errorf("%s: sleeping drives were asked about their health: %q", what, m.asked)
		}
		l.hostSays("same")
		t.Logf("QUIET %s: %s of the daemon's time in %s, %d ticks, no request to any disk", what, passed.Round(time.Second), time.Since(start).Round(time.Second), ticks)
	}
	real := func() time.Duration { time.Sleep(5 * time.Second); return 5 * time.Second }
	l.y.forget() // as after a restart of the daemon
	quiet("started", long, real)
	// It's only worth something if the share was really there.
	if c, err := net.Dial("tcp", "127.0.0.1:4455"); err != nil {
		t.Error("the file server isn't running: ", err)
	} else {
		c.Close()
	}

	// ---- 24 hours by the daemon's clock
	shift := time.Duration(0)
	clock := func() time.Time { return time.Now().Add(shift) }
	l.e.Now, l.y.Drives.Now = clock, clock
	set.Short, set.Extended = 0, 0 // those may wake a disk; that isn't what this shows
	l.y.Drives.Set(set)
	fast := func() time.Duration { shift += 5 * time.Second; return 5 * time.Second }
	quiet("a day", 24*time.Hour, fast)

	// ---- who wakes a disk
	must(t, os.WriteFile("/proc/sys/vm/drop_caches", []byte("3"), 0))
	before = l.counters()
	must(t, exec.Command("cat", "/mnt/disk1/data.bin").Run())
	must(t, l.e.Watch())
	if c := l.changed(before, l.counters()); !slices.Equal(c, []string{"disk 1"}) {
		t.Error("reading disk 1 used ", c)
	}
	s := status("disk 1")
	if len(s.Wakes) == 0 || !strings.HasPrefix(s.Wakes[len(s.Wakes)-1].Who, "cat (process") {
		t.Errorf("%+v", s.Wakes)
	} else {
		t.Logf("WOKEN disk 1 by %s", s.Wakes[len(s.Wakes)-1].Who)
	}
	l.soon("every disk sleeps after reading", all)
	must(t, exec.Command("sh", "-c", "echo new > /mnt/disk2/new; sync").Run())
	must(t, l.e.Watch())
	for _, s := range l.y.Drives.List() {
		if s.Label == "" {
			continue
		}
		if awake := s.Power == health.Awake; awake != slices.Contains([]string{"disk 2", "parity", "parity 2"}, s.Label) {
			t.Errorf("writing to disk 2: %s is %s", s.Label, s.Power)
		} else if awake {
			t.Logf("WOKEN %s by %s", s.Label, s.Wakes[len(s.Wakes)-1].Who)
		}
	}
	settle()

	// ---- other states of the array
	must(t, smb.Process.Kill())
	smb.Wait()
	must(t, tool("umount", "/mnt/user"))
	s0 := l.e.View().Status
	must(t, l.e.hold(s0, &Hold{Kind: BeyondParity, Why: "a test.", Since: time.Now()}))
	time.Sleep(10 * time.Second)
	quiet("nothing may be written", 3*time.Minute, real)
	must(t, l.do(CmdStop, Args{}))
	quiet("stopped", 3*time.Minute, real)
	must(t, l.do(CmdAllowWrites, Args{}))
	must(t, l.do(CmdStartMaintenance, Args{}))
	time.Sleep(10 * time.Second)
	quiet("maintenance", 3*time.Minute, real)
	must(t, l.do(CmdStop, Args{}))
}

// A drive that never answers is asked once, and not again while that still hangs.
func TestRealStuck(t *testing.T) {
	if os.Getenv("ARKNAS_REAL_ARRAY") == "" {
		t.Skip("needs a test machine")
	}
	dir := t.TempDir()
	bin := dir + "/bin"
	must(t, os.MkdirAll(bin, 0o755))
	must(t, os.WriteFile(bin+"/smartctl", []byte("#!/bin/sh\nsleep 30\n"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	h := &health.Linux{File: dir + "/h.json", Persist: func() error { return nil }}
	ds, err := h.Drives()
	must(t, err)
	i := slices.IndexFunc(ds, func(d health.Drive) bool { return !d.Keep }) // the stick is never asked
	ctx, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	at := time.Now()
	if _, err := h.Read(ctx, ds[i]); !errors.Is(err, health.ErrStuck) || time.Since(at) > 5*time.Second {
		t.Error(err, time.Since(at))
	}
	if _, err := h.Read(context.Background(), ds[i]); !errors.Is(err, health.ErrStuck) {
		t.Error("it was asked again: ", err)
	}
}

// soon lets the daemon's clock tick until something is so.
func (l *lab) soon(what string, f func() bool) {
	l.Helper()
	for end := time.Now().Add(10 * time.Minute); !f(); time.Sleep(time.Second) {
		must(l.T, l.e.Watch())
		if time.Now().After(end) {
			l.Fatalf("never happened: %s. %+v", what, l.y.Drives.List())
		}
	}
}

// hostSays has the script outside remember what the emulated drives counted ("mark"),
// or compare it with now ("same").
func (l *lab) hostSays(what string) {
	l.Helper()
	l.host("%s", what)
}

// traced is the first thing the kernel noted about the sleeping drives.
func (l *lab) traced() string {
	b, _ := os.ReadFile("/sys/kernel/tracing/instances/arknas/trace")
	for _, s := range strings.Split(string(b), "\n") {
		if s != "" && !strings.HasPrefix(s, "#") {
			return strings.TrimSpace(s)
		}
	}
	return "nothing was noted"
}
