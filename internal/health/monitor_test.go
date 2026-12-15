package health

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// bench is a computer whose drives do what the test says.
type bench struct {
	t        *testing.T
	now      time.Time
	drives   []Drive
	io       map[string]uint64
	says     map[string]*Reading
	power    map[string]Power
	err      map[string]error // what asking a drive gives
	asks     []string         // everything that reached a drive, by us
	notes    []byte
	writes   int
	fails    bool // the stick
	stubborn string
	raised   []string
	over     []string
	deaf     bool // nobody takes alerts
	use      Use
	later    []func()
	m        *Monitor
}

func (b *bench) Drives() ([]Drive, error) { return slices.Clone(b.drives), nil }
func (b *bench) Count(n string) (uint64, bool, error) {
	if _, ok := b.io[n]; !ok {
		return 0, false, errors.New("gone")
	}
	return b.io[n], false, nil
}

// ask checks the rule that matters most: a sleeping drive is left alone.
func (b *bench) ask(what string, d Drive, wakes bool) error {
	if b.power[d.Name] == Asleep && !wakes {
		b.t.Errorf("%s: %s reached the sleeping drive %s", b.now.Format(time.DateTime), what, d.Name)
	}
	b.asks = append(b.asks, what+" "+d.Name)
	if wakes {
		b.power[d.Name] = Awake
	}
	return b.err[d.Name]
}
func (b *bench) Read(_ context.Context, d Drive) (*Reading, error) {
	if b.power[d.Name] == Asleep {
		return nil, ErrAsleep // it looked at the power state first
	}
	if err := b.ask("read", d, false); err != nil {
		return nil, err
	}
	r := *b.says[d.Name]
	return &r, nil
}
func (b *bench) Power(_ context.Context, d Drive) (Power, error) { return b.power[d.Name], nil }
func (b *bench) Sleep(_ context.Context, d Drive) error {
	err := b.ask("sleep", d, false)
	if err == nil && b.stubborn != d.Name {
		b.power[d.Name] = Asleep
	}
	return err
}
func (b *bench) Wake(_ context.Context, d Drive) error { b.io[d.Name]++; return b.ask("wake", d, true) }
func (b *bench) Test(_ context.Context, d Drive, k TestKind) error {
	r := b.says[d.Name]
	r.Running = true
	return b.ask(string(k), d, true)
}
func (b *bench) StopTest(_ context.Context, d Drive) error {
	b.says[d.Name].Running = false
	return b.ask("stop", d, true)
}
func (b *bench) Watch([]Drive)         {}
func (b *bench) Who(Drive) string      { return "someone" }
func (b *bench) Load() ([]byte, error) { return b.notes, nil }
func (b *bench) Store(n []byte) error {
	if b.fails {
		return errors.New("no stick")
	}
	b.notes, b.writes = n, b.writes+1
	return nil
}
func (b *bench) Raised(a Alert) error {
	if b.deaf {
		return errors.New("no network")
	}
	b.raised = append(b.raised, a.What+" "+string(a.Level))
	return nil
}
func (b *bench) Over(a Alert) error { b.over = append(b.over, a.What); return nil }

func newBench(t *testing.T, n int) *bench {
	b := &bench{t: t, now: time.Unix(1_800_000_000, 0), io: map[string]uint64{}, says: map[string]*Reading{}, power: map[string]Power{}, err: map[string]error{}}
	for i := range n {
		d := Drive{Name: fmt.Sprintf("sd%c", 'a'+i), ID: fmt.Sprintf("Maker_S%d", i), Kind: HDD}
		b.drives = append(b.drives, d)
		b.io[d.Name], b.power[d.Name] = 100, Awake
		b.says[d.Name] = &Reading{Temp: 35, Hours: 1000, Judged: true, Wear: -1}
	}
	b.boot()
	return b
}

// boot is a restart of the daemon.
func (b *bench) boot() {
	b.m = New(b, b, Defaults())
	b.m.Now = func() time.Time { return b.now }
	// Background work runs between two ticks, one after the other.
	b.m.Go = func(f func()) { b.later = append(b.later, f) }
}

// run lets the daemon's clock tick for a while, every 5 seconds.
func (b *bench) run(d time.Duration) {
	b.t.Helper()
	for end := b.now.Add(d); b.now.Before(end); b.now = b.now.Add(5 * time.Second) {
		if err := b.m.Tick(b.use); err != nil && !strings.Contains(err.Error(), "no stick") {
			b.t.Fatal(err)
		}
		for len(b.later) > 0 {
			f := b.later[0]
			b.later = b.later[1:]
			f()
		}
	}
}

func (b *bench) count(what string) (n int) {
	for _, a := range b.asks {
		if strings.HasPrefix(a, what) {
			n++
		}
	}
	return n
}

// A day on which nobody uses the drives: they fall asleep once, and from then on
// nothing at all reaches them.
func TestIdleDay(t *testing.T) {
	b := newBench(t, 6)
	b.drives[5].Kind = SSD
	b.m.set.Short = 0 // their turn is tested in TestSchedule
	b.run(35 * time.Minute)
	if b.count("sleep") != 5 || b.power["sdf"] != Awake {
		t.Fatal(b.asks)
	}
	b.asks, b.writes = nil, 0
	b.run(24 * time.Hour)
	for _, a := range b.asks {
		if a != "read sdf" { // an SSD has no motor
			t.Error(a)
		}
	}
	if n := b.count("read sdf"); n != 48 {
		t.Error("readings of the SSD in a day: ", n)
	}
	if b.writes > 1 {
		t.Error("writes to the stick: ", b.writes)
	}
	for _, s := range b.m.List()[:5] {
		if s.Power != Asleep || len(s.Wakes) != 0 || s.Reading == nil {
			t.Errorf("%+v", s)
		}
	}
	// A restart of the daemon doesn't wake them either.
	b.asks = nil
	b.boot()
	b.m.set.Short = 0
	b.run(time.Hour)
	if n := len(b.asks) - b.count("read sdf"); n != 0 || b.m.List()[0].Power != Asleep {
		t.Error(b.asks)
	}
}

func TestWaking(t *testing.T) {
	b := newBench(t, 3)
	b.run(40 * time.Minute)
	b.asks = nil
	b.io["sdb"]++ // someone reads a file
	b.power["sdb"] = Awake
	b.run(time.Minute)
	s := b.m.List()
	if len(s[1].Wakes) != 1 || s[1].Wakes[0].Who != "someone" || s[1].Power != Awake || s[0].Power != Asleep {
		t.Errorf("%+v", s[1])
	}
	b.run(28 * time.Minute)
	if !slices.Equal(b.asks, []string{"read sdb"}) {
		t.Error(b.asks)
	}
	b.io["sdb"]++ // still in use
	b.run(29 * time.Minute)
	if b.power["sdb"] != Awake {
		t.Error("it was put to sleep too early")
	}
	b.run(2 * time.Minute)
	if b.power["sdb"] != Asleep {
		t.Error("it didn't go to sleep again")
	}
}

func TestRestSettings(t *testing.T) {
	b := newBench(t, 5)
	set := Defaults()
	set.RestOf = map[string]time.Duration{"Maker_S0": 0, "Maker_S1": 10 * time.Minute}
	set.Groups = [][]string{{"Maker_S2", "Maker_S3"}}
	b.drives[4].Keep = true
	b.m.Set(set)
	b.run(15 * time.Minute)
	if b.power["sdb"] != Asleep || b.count("sleep") != 1 {
		t.Error(b.asks)
	}
	b.io["sdd"]++ // keeps its whole group awake
	b.run(20 * time.Minute)
	if b.power["sdc"] != Awake {
		t.Error("a drive sleeps while its group is in use")
	}
	b.run(15 * time.Minute)
	if b.power["sdc"] != Asleep || b.power["sdd"] != Asleep || b.power["sda"] != Awake || b.power["sde"] != Awake {
		t.Error(b.power)
	}
	b.io["sdc"]++
	b.power["sdc"] = Awake
	b.run(time.Minute)
	if b.power["sdd"] != Awake || b.power["sdb"] != Asleep || b.count("wake") != 1 {
		t.Error("the group doesn't wake together: ", b.power, b.asks)
	}
	// A drive that won't sleep isn't told every few seconds.
	b.stubborn = "sdd"
	b.run(3 * time.Hour)
	if n := b.count("sleep sdd"); n != 2 || b.m.List()[3].Restless == "" {
		t.Error(n, b.asks)
	}
}

func TestNeverDuringWork(t *testing.T) {
	b := newBench(t, 2)
	b.use.Busy = map[string]Work{"sda": {What: "the rebuild", Alone: true}}
	b.run(120 * 24 * time.Hour)
	if b.count("sleep sda")+b.count("short")+b.count("extended") != 0 {
		t.Error("something began during a rebuild")
	}
	b.use.Busy = nil
	b.run(time.Hour)
	if b.count("sleep sda") != 1 && b.count("extended sda")+b.count("short sda") == 0 {
		t.Error(b.asks[len(b.asks)-5:])
	}
}

// half a year, in which every test takes a while and drives are used now and then.
func TestSchedule(t *testing.T) {
	b := newBench(t, 4)
	since := map[string]time.Time{}
	running, most := 0, 0
	done := map[string][]time.Time{}
	hours := 0
	for range 183 * 24 {
		b.run(time.Hour)
		hours++
		running = 0
		for i, d := range b.drives {
			r := b.says[d.Name]
			r.Hours++
			if hours%24 == 5 && i != 3 { // the last one is never used
				b.io[d.Name]++
				b.power[d.Name] = Awake
			}
			if !r.Running {
				continue
			}
			running++
			if since[d.Name].IsZero() {
				since[d.Name] = b.now
			}
			k, long := Short, time.Hour
			if s := b.m.List()[i]; s.Test != nil && s.Test.Kind == Extended {
				k, long = Extended, 20*time.Hour
			}
			if b.now.Sub(since[d.Name]) >= long {
				r.Running, since[d.Name] = false, time.Time{}
				r.Log = append([]Entry{{k, Passed, r.Hours, ""}}, r.Log...)
				done[string(k)+" "+d.Name] = append(done[string(k)+" "+d.Name], b.now)
			}
		}
		most = max(most, running)
	}
	if most != 1 {
		t.Error("tests at the same time: ", most)
	}
	for _, d := range b.drives {
		s, e := len(done["short "+d.Name]), len(done["extended "+d.Name])
		t.Logf("%s: %d short, %d extended", d.Name, s, e)
		if d.Name != "sdd" && (s < 20 || s > 27 || e < 1 || e > 3) {
			t.Errorf("%s was tested %d and %d times", d.Name, s, e)
		}
		if d.Name == "sdd" && (s < 10 || s > 14 || e > 1) { // woken only when the test is long overdue
			t.Errorf("the sleeping drive was tested %d and %d times", s, e)
		}
	}
	if b.writes > 400 {
		t.Error("writes to the stick in half a year: ", b.writes)
	}
	t.Log("writes to the stick: ", b.writes)
	if len(b.raised) != 0 {
		t.Error(b.raised)
	}
}

func TestWorkEndsTests(t *testing.T) {
	b := newBench(t, 2)
	b.run(time.Minute)
	if err := b.m.Start("sda", Extended); err != nil {
		t.Fatal(err)
	}
	b.boot() // the test goes on in the drive
	b.run(2 * time.Hour)
	if s := b.m.List(); s[0].Test == nil || s[0].Power != Awake || s[1].Power != Asleep {
		t.Fatalf("%+v", s[0])
	}
	b.use.Busy = map[string]Work{"sda": {What: "the parity check"}}
	b.run(time.Minute)
	if b.m.List()[0].Test == nil {
		t.Error("a parity check ended the test")
	}
	b.use.Busy = map[string]Work{"sda": {What: "the rebuild", Alone: true}}
	b.run(time.Minute)
	s := b.m.List()[0]
	if s.Test != nil || b.says["sda"].Running || len(s.Results) != 1 || s.Results[0].Outcome != Aborted || !strings.Contains(s.Results[0].Text, "rebuild") {
		t.Errorf("%+v", s)
	}
}

func TestAlerts(t *testing.T) {
	b := newBench(t, 1)
	x := b.says["sda"]
	x.Counts = Counts{Replaced: 8, Cable: 100} // from long ago
	b.m.set.Rest = 0
	expect := func(what string, raised, over []string) {
		t.Helper()
		b.run(31 * time.Minute)
		if !slices.Equal(b.raised, raised) || !slices.Equal(b.over, over) {
			t.Errorf("%s: raised %q, over %q", what, b.raised, b.over)
		}
		b.raised, b.over = nil, nil
	}
	expect("nothing new", nil, nil)
	x.Counts.Pending = 2
	expect("pending", []string{"sectors warning"}, nil)
	expect("still pending", nil, nil)
	b.boot()
	b.m.set.Rest = 0
	expect("after a restart", nil, nil)
	x.Counts.Pending = 60
	expect("many more", []string{"sectors urgent"}, nil)
	x.Counts.Pending, x.Counts.Replaced = 0, 10
	expect("replaced by the drive", nil, nil)
	x.Hours += 10
	x.Log = []Entry{{Extended, Passed, x.Hours, ""}}
	expect("a complete test found nothing", nil, []string{"sectors"})
	x.Counts.Replaced = 11
	expect("one more right after it", []string{"sectors warning"}, nil)
	expect("and it stays", nil, nil)
	if err := b.m.Accept("Maker_S0"); err != nil {
		t.Fatal(err)
	}
	b.run(31 * time.Minute)
	if len(b.m.Alerts()) != 0 {
		t.Error(b.m.Alerts())
	}
	b.over = nil

	x.Counts.Cable = 103
	expect("cable", []string{"cable warning"}, nil)
	b.run(6 * 24 * time.Hour)
	expect("cable, a few days later", nil, nil)
	b.run(24 * time.Hour)
	expect("a week without new ones", nil, []string{"cable"})

	x.Temp = 51
	expect("hot", []string{"hot warning"}, nil)
	x.Temp = 48
	expect("just below the limit", nil, nil)
	x.Temp = 61
	expect("far too hot", []string{"hot urgent"}, nil)
	x.Temp = 40
	expect("cool", nil, []string{"hot"})

	x.Log = append([]Entry{{Extended, Failed, x.Hours, "read failure"}}, x.Log...)
	expect("failed test", []string{"test urgent"}, nil)
	x.Log = append([]Entry{{Short, Passed, x.Hours, ""}}, x.Log...)
	expect("a short one can't make up for it", nil, nil)
	x.Log = append([]Entry{{Extended, Passed, x.Hours + 1, ""}}, x.Log...)
	expect("but an extended one can", nil, []string{"test"})

	x.Failing = true
	expect("failing", []string{"failing urgent"}, nil)
	b.err["sda"] = ErrStuck
	expect("silent", []string{"mute warning"}, nil)
	b.err["sda"] = nil
	expect("back again", nil, []string{"mute"})
	if a := b.m.Alerts(); len(a) != 1 || a[0].Drive != "Maker_S0" || a[0].Do == "" || a[0].Since.IsZero() {
		t.Errorf("%+v", a)
	}
}

// An alert reaches people even if that doesn't work at first, or if the notes can't be
// stored.
func TestAlertsArrive(t *testing.T) {
	b := newBench(t, 1)
	b.m.set.Rest = 0
	b.deaf, b.fails = true, true
	b.says["sda"].Failing = true
	b.use.Other = []Alert{{What: "disk 1", Level: Urgent, Text: "is missing", Do: "check the cable"}}
	b.run(10 * time.Minute)
	if len(b.raised) != 0 || b.m.Tick(b.use) == nil {
		t.Fatal("it should say that the notes can't be stored")
	}
	b.deaf, b.fails = false, false
	b.run(3 * time.Minute)
	if !slices.Equal(b.raised, []string{"disk 1 urgent", "failing urgent"}) || b.writes == 0 {
		t.Error(b.raised, b.writes)
	}
	b.boot()
	b.run(time.Hour)
	b.use.Other = nil
	b.run(2 * time.Minute)
	if len(b.raised) != 2 || !slices.Equal(b.over, []string{"disk 1"}) {
		t.Error(b.raised, b.over)
	}
}

// A drive that hangs holds up only itself.
func TestHangingDrive(t *testing.T) {
	b := newBench(t, 2)
	b.err["sda"] = context.DeadlineExceeded
	b.m.Go = func(f func()) {
		if b.m.drives["Maker_S0"].working && !b.m.drives["Maker_S1"].working {
			return // it never ends
		}
		b.later = append(b.later, f)
	}
	b.run(2 * time.Hour)
	if s := b.m.List(); s[1].Reading == nil || s[0].Reading != nil || s[1].Power != Asleep {
		t.Errorf("%+v", s)
	}
}

func TestAdvice(t *testing.T) {
	b := newBench(t, 1)
	x := b.says["sda"]
	advice := func() string {
		b.m.drives = map[string]*drive{} // ask again
		s, err := b.m.Fresh("sda")
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(s.Advice(), " / ")
	}
	if a := advice(); !strings.Contains(a, "No extended test") {
		t.Error(a)
	}
	x.Log = []Entry{{Extended, Passed, 900, ""}}
	if a := advice(); a != "" {
		t.Error(a)
	}
	x.Hours = 9000
	if a := advice(); !strings.Contains(a, "8100 hours of use ago") {
		t.Error(a)
	}
	x.Failing = true
	if a := advice(); !strings.Contains(a, "will fail soon") {
		t.Error(a)
	}
	x.Silent = true
	if a := advice(); !strings.Contains(a, "doesn't report") {
		t.Error(a)
	}
	b.power["sda"] = Asleep // it isn't woken for this
	if a := advice(); !strings.Contains(a, "is asleep") {
		t.Error(a)
	}
	if _, err := b.m.Fresh("sdz"); err == nil {
		t.Error("there is no such drive")
	}
}

func TestDamagedNotes(t *testing.T) {
	b := newBench(t, 1)
	for _, n := range []string{"", "{", "[]", "null", `{"drives":{"Maker_S0":null}}`} {
		b.notes = []byte(n)
		b.boot()
		b.run(time.Minute)
		if len(b.m.List()) != 1 {
			t.Errorf("%q", n)
		}
	}
}

// Two drives that come and go under the same kernel name aren't mixed up.
func TestSwappedDrives(t *testing.T) {
	b := newBench(t, 2)
	b.run(time.Minute)
	b.says["sda"].Counts.Replaced, b.says["sdb"].Counts.Replaced = 0, 500
	b.drives[0].Name, b.drives[1].Name = "sdb", "sda"
	b.says["sda"], b.says["sdb"] = b.says["sdb"], b.says["sda"]
	b.says["sda"].Counts.Replaced, b.says["sdb"].Counts.Replaced = 0, 0
	b.run(2 * time.Hour)
	if len(b.raised) != 0 || len(maps.Collect(maps.All(b.m.drives))) != 2 {
		t.Error(b.raised)
	}
}

// Someone wants the drives to be quiet now, or ready.
func TestSpin(t *testing.T) {
	b := newBench(t, 4)
	b.drives[3].Kind = SSD
	b.m.set.Short = 0
	b.run(time.Minute)
	b.use.Busy = map[string]Work{"sdb": {What: "a parity check"}}
	b.run(5 * time.Second)
	stay, err := b.m.Spin(nil, true)
	if err != nil || len(stay) != 1 || stay["Maker_S1"] == "" {
		t.Fatal(stay, err)
	}
	b.run(5 * time.Second)
	if b.power["sda"] != Asleep || b.power["sdb"] != Awake || b.power["sdc"] != Asleep || b.power["sdd"] != Awake {
		t.Fatal(b.power)
	}
	if stay, _ = b.m.Spin([]string{"Maker_S3"}, true); stay["Maker_S3"] == "" {
		t.Error("an SSD has no motor")
	}
	b.run(5 * time.Minute)
	if b.count("wake") != 0 || b.power["sda"] != Asleep {
		t.Error("it has to stay asleep", b.asks)
	}
	if _, err := b.m.Spin([]string{"Maker_S0"}, false); err != nil {
		t.Fatal(err)
	}
	b.run(5 * time.Second)
	if s := b.m.List()[0]; b.power["sda"] != Awake || b.power["sdc"] != Asleep || s.Power != Awake || len(s.Wakes) != 1 {
		t.Errorf("%v %+v", b.power, s)
	}
	b.run(20 * time.Minute)
	if b.power["sda"] != Awake {
		t.Error("it fell asleep too early")
	}
	if _, err := b.m.Spin([]string{"nobody"}, true); err == nil {
		t.Error("there is no such drive")
	}
}

// One drive may get hotter than the others.
func TestOwnLimits(t *testing.T) {
	b := newBench(t, 2)
	b.m.set.HotOf = map[string][2]int{"Maker_S0": {30, 60}}
	b.run(time.Minute)
	if !slices.Equal(b.raised, []string{"hot " + string(Warning)}) {
		t.Error(b.raised)
	}
}
