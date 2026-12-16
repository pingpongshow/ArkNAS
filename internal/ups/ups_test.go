package ups

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type talk struct {
	io.Reader
	said strings.Builder
}

func (t *talk) Write(p []byte) (int, error) { return t.said.Write(p) }

func TestAsk(t *testing.T) {
	c := &talk{Reader: strings.NewReader("BEGIN LIST VAR ups\nVAR ups battery.charge \"100\"\nVAR ups ups.model \"Back \\\"UPS\\\" 5\"\nVAR ups ups.status \"OL CHRG\"\nVAR ups ups.load \"20\"\nVAR ups ups.realpower.nominal \"500\"\nVAR ups battery.runtime \"1234.5\"\nVAR ups input.voltage \"229.8\"\nVAR ups output.voltage \"230.1\"\nEND LIST VAR ups\n")}
	v, err := ask(c, "ups")
	if err != nil || c.said.String() != "LIST VAR ups\n" {
		t.Fatal(err, c.said.String())
	}
	s, err := read(v, 0)
	if err != nil || s.Battery || *s.Charge != 100 || s.Model != `Back "UPS" 5` || *s.Left != 1234 || *s.Watts != 100 || *s.Volts != 229.8 || *s.Out != 230.1 || *s.Most != 500 || s.MostVA != nil {
		t.Errorf("%+v %v", s, err)
	}
	for in, want := range map[string]string{"ERR UNKNOWN-UPS\n": "no UPS named", "ERR DATA-STALE\n": "doesn't answer", "ERR ODD\n": "ODD", "BEGIN LIST VAR ups\nVAR ups a \"1\"\n": "ended"} {
		if _, err := ask(&talk{Reader: strings.NewReader(in)}, "ups"); err == nil || !strings.Contains(err.Error(), want) {
			t.Error(in, err)
		}
	}
	if _, err := read(map[string]string{"ups.status": "WAIT"}, 0); err == nil {
		t.Error("nothing was taken for power")
	}
}

type toy struct {
	v      map[string]string
	fail   error
	stuck  bool
	off    string
	served []Settings
	tests  bool
	test   int
}

func (h *toy) Serve(s Settings) error { h.served = append(h.served, s); return nil }
func (h *toy) Off(cut bool, _ string) error {
	if h.stuck {
		return errors.New("no")
	}
	h.off = map[bool]string{true: "cut", false: "off"}[cut]
	return nil
}
func (h *toy) Ask(string, int, string) (map[string]string, error) { return h.v, h.fail }
func (h *toy) Find() []Found                                      { return []Found{{"x", "y"}} }
func (h *toy) Drivers() []string                                  { return []string{"usbhid-ups"} }
func (h *toy) AskAPC(string, int) (map[string]string, error)      { return h.v, h.fail }
func (h *toy) CanTest() bool                                      { return h.tests }
func (h *toy) Test() error                                        { h.test++; return nil }

func TestWatch(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, c := range []struct {
		name, off string
		set       Settings
		say       []map[string]string // one each 5 seconds; nil is silence
		after     int                 // when it's switched off
	}{
		{"nothing happens", "", Settings{Mode: "usb", Charge: 30}, []map[string]string{{"ups.status": "OL", "battery.charge": "10"}, {"ups.status": "OL LB"}, nil, nil, nil, nil, nil, nil}, 0},
		{"charge", "off", Settings{Mode: "usb", Charge: 30}, []map[string]string{{"ups.status": "OB", "battery.charge": "31"}, {"ups.status": "OB", "battery.charge": "30"}}, 2},
		{"time left", "cut", Settings{Mode: "usb", Minutes: 5, Cut: true}, []map[string]string{{"ups.status": "OB", "battery.runtime": "301"}, {"ups.status": "OB", "battery.runtime": "299"}}, 2},
		{"its own warning", "off", Settings{Mode: "usb", After: 100}, []map[string]string{{"ups.status": "OB"}, {"ups.status": "OB LB"}}, 2},
		{"time without power", "off", Settings{Mode: "usb", After: 1}, []map[string]string{{"ups.status": "OB"}, {"ups.status": "OL"}, {"ups.status": "OB"}, {}, {}, {}, {}, {}, {}, {}, {}, {}, {}, {}, {}, {}}, 15},
		{"silence on battery", "off", Settings{Mode: "network", Host: "192.0.2.1", Charge: 30}, []map[string]string{{"ups.status": "OB"}, nil, nil, nil, nil, nil, nil}, 6},
		{"a short silence", "", Settings{Mode: "usb", Charge: 30}, []map[string]string{{"ups.status": "OB"}, nil, nil, {"ups.status": "OB"}, nil, nil, {"ups.status": "OL"}, nil, nil, nil, nil, nil, nil}, 0},
		{"the other computer", "off", Settings{Mode: "network", Host: "nas", Charge: 30}, []map[string]string{{"ups.status": "OL"}, {"ups.status": "FSD OL"}}, 2},
		{"off", "", Settings{Mode: "off"}, []map[string]string{{"ups.status": "OB LB"}}, 0},
	} {
		h := &toy{}
		m := &Manager{File: filepath.Join(t.TempDir(), "ups.toml"), Host: h, Persist: func() error { return nil }, Log: func(string) {}, Now: func() time.Time { return now }}
		if err := m.Load(); err != nil {
			t.Fatal(err)
		}
		if err := m.Set(c.set); err != nil {
			t.Fatal(c.name, err)
		}
		at := 0
		for i, v := range c.say {
			switch {
			case v == nil:
				h.fail = errors.New("silent")
			case len(v) > 0:
				h.v, h.fail = v, nil
			}
			m.Tick()
			if h.off != "" && at == 0 {
				at = i + 1
			}
			now = now.Add(5 * time.Second)
		}
		if h.off != c.off || at != c.after {
			t.Errorf("%s: %q after %d, not %q after %d (%+v)", c.name, h.off, at, c.off, c.after, m.View())
		}
		if v := m.View(); (v.Ending != "") != (c.off != "") {
			t.Errorf("%s: %+v", c.name, v)
		}
		// The settings are there after a restart.
		n := &Manager{File: m.File, Host: h}
		if err := n.Load(); err != nil || n.View().Settings != m.View().Settings {
			t.Error(c.name, err, n.View().Settings, m.View().Settings)
		}
	}
	// If switching off fails, it's tried again.
	h := &toy{v: map[string]string{"ups.status": "OB LB"}, stuck: true}
	m := &Manager{File: filepath.Join(t.TempDir(), "ups.toml"), Host: h, Persist: func() error { return nil }, Log: func(string) {}}
	m.Load()
	m.Set(Settings{Mode: "usb", Charge: 5})
	m.Tick()
	h.stuck = false
	if m.Tick(); h.off == "" {
		t.Error("it isn't tried again")
	}
}

func TestFind(t *testing.T) {
	d := t.TempDir()
	put := func(f, s string) {
		f = filepath.Join(d, f)
		os.MkdirAll(filepath.Dir(f), 0o755)
		os.WriteFile(f, []byte(s+"\n"), 0o644)
	}
	put("rules", "LABEL=\"x\"\n# Example\n#  various models  - usbhid-ups\nATTR{idVendor}==\"1111\", ATTR{idProduct}==\"0002\", MODE=\"664\"\n#  T5  - bcmxcp_usb\nATTR{idVendor}==\"1111\", ATTR{idProduct}==\"0003\", MODE=\"664\"")
	for n, x := range map[string][4]string{"1-1": {"1111", "0002", "Example", "Example  900"}, "1-2": {"2222", "0002", "Other", "Keyboard"}, "2-1": {"1111", "0003", "Example", "T5"}} {
		for i, f := range []string{"idVendor", "idProduct", "manufacturer", "product"} {
			put("sys/bus/usb/devices/"+n+"/"+f, x[i])
		}
	}
	if l := find(d+"/rules", d+"/sys"); len(l) != 2 || l[0] != (Found{"Example 900", "usbhid-ups"}) || l[1] != (Found{"Example T5", "bcmxcp_usb"}) {
		t.Errorf("%+v", l)
	}
	if l := find(d+"/none", d+"/sys"); l == nil || len(l) != 0 {
		t.Error(l)
	}
	m := &Manager{Host: &toy{}, set: Settings{Mode: "off"}}
	if len(m.View().Found) != 1 {
		t.Error("it isn't offered")
	}
	if m.set.Mode = "usb"; len(m.View().Found) != 0 {
		t.Error("it's offered, although there is one")
	}
}

func TestValid(t *testing.T) {
	for _, s := range []Settings{{Mode: "usb"}, {Mode: "x", Charge: 1}, {Mode: "usb", Charge: 1, Driver: "../x"}, {Mode: "network", Charge: 1}, {Mode: "network", Charge: 1, Host: "a b"}, {Mode: "network", Charge: 1, Host: "a", Name: "x\ny"}, {Mode: "usb", Charge: 99}, {Mode: "network", Host: "a", Charge: 1, Port: 70000}, {Mode: "serial", Charge: 1, Driver: "apcsmart"}, {Mode: "apcupsd", Charge: 1}} {
		if s.Valid() == nil {
			t.Errorf("%+v was taken", s)
		}
	}
}

func TestAPC(t *testing.T) {
	say := func(l ...string) string {
		var b strings.Builder
		for _, x := range append(l, "") {
			b.WriteString(string([]byte{byte(len(x) >> 8), byte(len(x))}) + x)
		}
		return b.String()
	}
	c := &talk{Reader: strings.NewReader(say("STATUS   : ONLINE \n", "MODEL    : Back-UPS XS 900\n", "BCHARGE  : 100.0 Percent\n", "TIMELEFT :  45.5 Minutes\n", "LOADPCT  : 20.0 Percent\n", "LINEV    : 230.0 Volts\n", "NOMPOWER : 500 Watts\n", "SERIALNO : X1\n"))}
	all, err := askAPC(c)
	if err != nil || c.said.String() != "\x00\x06status" || all["SERIALNO"] != "X1" {
		t.Fatal(err, all)
	}
	v, err := fromAPC(all)
	if err != nil {
		t.Fatal(err)
	}
	s, err := read(v, 0)
	if err != nil || s.Battery || *s.Charge != 100 || *s.Left != 2730 || *s.Watts != 100 || s.Model != "Back-UPS XS 900" {
		t.Errorf("%+v %v", s, err)
	}
	for in, want := range map[string]string{"ONBATT LOWBATT": "OB LB", "SHUTTING DOWN": "FSD", "TRIM ONLINE REPLACEBATT": "OL RB"} {
		if v, _ := fromAPC(map[string]string{"STATUS": in}); v["ups.status"] != want {
			t.Error(in, v)
		}
	}
	if _, err := fromAPC(map[string]string{"STATUS": "COMMLOST"}); err == nil {
		t.Error("nothing was taken for an answer")
	}
	if _, err := askAPC(&talk{Reader: strings.NewReader("HTTP/1.1 400")}); err == nil {
		t.Error("another program was taken for it")
	}
}

func TestWould(t *testing.T) {
	n := func(i int) *int { return &i }
	for _, c := range []struct {
		s     Settings
		x     State
		after int
		why   string
	}{
		{Settings{Charge: 30, Minutes: 5}, State{Charge: n(100), Left: n(1000)}, 700, "30%"},
		{Settings{Charge: 10, Minutes: 5}, State{Charge: n(100), Left: n(1000)}, 700, "5 more minutes"},
		{Settings{Charge: 10, After: 2}, State{Charge: n(100), Left: n(1000)}, 120, "2 minutes"},
		{Settings{Charge: 30}, State{Charge: n(20), Left: n(1000)}, 0, "30%"},
		{Settings{Charge: 30}, State{}, -1, "almost empty"},
	} {
		w := c.s.would(c.x)
		if !w.Known {
			w.After = -1
		}
		if w.After != c.after || !strings.Contains(w.Because, c.why) {
			t.Errorf("%+v: %+v", c, w)
		}
	}
}

func TestTestAndOutages(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	h := &toy{tests: true, v: map[string]string{"ups.status": "OL", "battery.charge": "100", "ups.load": "50", "ups.serial": "X1"}}
	d := t.TempDir()
	m := &Manager{File: filepath.Join(d, "ups.toml"), History: filepath.Join(d, "h.json"), Host: h, Persist: func() error { return nil }, Log: func(s string) { t.Log(s) }, Now: func() time.Time { return now }}
	m.Load()
	if m.Test() == nil {
		t.Error("there is none to test")
	}
	if err := m.Set(Settings{Mode: "usb", Charge: 30, Most: 400}); err != nil {
		t.Fatal(err)
	}
	m.Tick()
	if v := m.View(); !v.Test.Can || *v.State.Watts != 200 || v.Would == nil {
		t.Errorf("%+v", v)
	}
	if len(m.Values(true)) != 4 || len(m.Values(false)) != 3 {
		t.Error(m.Values(false))
	}
	if err := m.Test(); err != nil || h.test != 1 || m.Test() == nil {
		t.Error(err, h.test)
	}
	// A weak battery makes the UPS cry for help during the test. The server stays on.
	step := func(status, charge string, s int) {
		h.v = map[string]string{"ups.status": status, "battery.charge": charge}
		m.Tick()
		now = now.Add(time.Duration(s) * time.Second)
	}
	step("OB LB DISCHRG", "20", 10)
	if v := m.View(); h.off != "" || v.State.Battery || !v.Test.Running {
		t.Errorf("%q %+v", h.off, v)
	}
	step("OL", "95", 60)
	step("OB", "90", 60)
	step("OB", "70", 60)
	step("OL", "71", 5)
	if o := m.View().Outages; len(o) != 1 || o[0].Seconds != 120 || *o[0].Charge != 70 || o[0].Off {
		t.Errorf("%+v", o)
	}
	step("OB", "29", 5)
	n := &Manager{File: m.File, History: m.History, Host: h}
	n.Load()
	if o := n.View().Outages; h.off != "off" || len(o) != 2 || !o[0].Off {
		t.Errorf("%q %+v", h.off, o)
	}
}

func TestCommand(t *testing.T) {
	c := &talk{Reader: strings.NewReader("OK\nOK\nOK\n")}
	if err := command(c, "ups", "arknas", "P", tryout); err != nil || c.said.String() != "USERNAME arknas\nPASSWORD P\nINSTCMD ups test.battery.start.quick\n" {
		t.Error(err, c.said.String())
	}
	if err := command(&talk{Reader: strings.NewReader("OK\nOK\nERR CMD-NOT-SUPPORTED\n")}, "ups", "a", "P", tryout); err == nil || !strings.Contains(err.Error(), "can't do that") {
		t.Error(err)
	}
}

// An earlier version could watch a UPS at a serial port. That starts as none.
func TestOldSerial(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "ups.toml"), []byte("mode = \"serial\"\nline = \"ttyS0\"\ndriver = \"apcsmart\"\ncharge = 30\nminutes = 5\n"), 0o644)
	var said []string
	m := &Manager{File: filepath.Join(d, "ups.toml"), Host: &toy{}, Persist: func() error { return nil }, Log: func(s string) { said = append(said, s) }}
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	if v := m.View(); v.Settings.Mode != "off" || len(said) != 1 || !strings.Contains(said[0], "serial") {
		t.Errorf("%+v %q", v.Settings, said)
	}
	if err := m.Set(Settings{Mode: "serial", Charge: 30, Driver: "apcsmart"}); err == nil || !strings.Contains(err.Error(), "serial") {
		t.Error(err)
	}
}
