// Package health watches the server's drives: temperature, signs of wear, tests,
// and whether they may sleep. It knows nothing about the array, and it never reads
// or writes what is stored on a drive, except to wake one on purpose.
package health

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Kind is what a drive is made of. Limits and sleeping depend on it.
type Kind string

const (
	HDD  Kind = "hdd"
	SSD  Kind = "ssd"
	NVMe Kind = "nvme"
)

// TestKind is one of the two tests that every drive can do by itself.
type TestKind string

const (
	Short    TestKind = "short"
	Extended TestKind = "extended"
)

// Outcome is how a test ended.
type Outcome string

const (
	Passed  Outcome = "passed"
	Failed  Outcome = "failed"
	Aborted Outcome = "aborted" // it says nothing about the drive
)

// Entry is one line of the drive's own list of tests.
type Entry struct {
	Kind    TestKind `json:"kind"`
	Outcome Outcome  `json:"outcome"`
	Hours   int      `json:"hours"` // how long the drive had been running then; SATA starts again after 65,535
	Text    string   `json:"text,omitempty"`
}

// Counts are the numbers that should stay where they are.
type Counts struct {
	Replaced uint64 `json:"replaced"`       // sectors that were bad and have been replaced by spare ones
	Pending  uint64 `json:"pending"`        // sectors that can't be read now
	Lost     uint64 `json:"lost"`           // errors the drive couldn't correct
	Cable    uint64 `json:"cable"`          // damaged transfers between drive and computer
	Slow     uint64 `json:"slow,omitempty"` // commands that took too long
}

// Reading is what a drive said about itself at one moment.
type Reading struct {
	At     time.Time
	Temp   int // in degrees Celsius; 0 if unknown
	Hours  int // how long it has been running in its life
	Counts Counts
	Wear   int // percent of the writes an SSD is made for; -1 if unknown
	// Failing is the drive's own judgement that it will fail soon. Judged is false
	// if it doesn't give one.
	Failing, Judged bool
	// Silent drives don't report their health at all, as with some USB cases.
	Silent bool
	// Solid is true if the drive says that it doesn't spin. USB cases often tell the
	// system otherwise.
	Solid   bool
	Running bool // a test is running in the drive
	Left    int  // percent of it that is left
	Log     []Entry
	Minutes map[TestKind]int // how long the drive expects a test to take
	Values  []Value          // everything the drive tells, as it tells it
	Marks   map[int]uint64   // the numbers of SATA drives, by their number
}

// Value is one of a drive's own readings.
type Value struct {
	ID    int    `json:"id,omitempty"` // only SATA drives number them
	Name  string `json:"name"`
	Raw   string `json:"raw"`
	Now   int    `json:"value,omitempty"` // the drive's mark: the lower, the worse
	Worst int    `json:"worst,omitempty"`
	Least int    `json:"threshold,omitempty"` // below this it counts as failed
	Bad   string `json:"failed,omitempty"`    // "now" or "past"
	Says  string `json:"says,omitempty"`      // what it means, if it matters
}

// meaning explains the readings that tell something about a drive's condition. The others
// mean different things for every maker.
var meaning = map[int]string{
	1: "Errors while reading. Some makers count every correction, so a high number is normal there", 3: "How long the motor needs to start", 4: "How often the motor was started",
	5: "Bad sectors that were replaced. A growing number means that the drive is wearing out", 9: "Hours it was switched on", 10: "The motor needed several tries to start. It should be 0",
	12: "How often it was switched on", 177: "How evenly and how much an SSD has been written", 184: "Errors on the way through the drive itself. It should be 0", 187: "Errors that couldn't be corrected. It should be 0",
	188: "Commands that took too long, often because of a cable or the power", 190: "Temperature", 192: "Sudden losses of power", 193: "How often the heads were parked", 194: "Temperature",
	196: "Attempts to replace bad sectors", 197: "Sectors that can't be read now. It should be 0", 198: "Sectors that couldn't be read in a test. It should be 0", 199: "Errors between the drive and the computer, nearly always the cable",
	231: "Life that an SSD has left", 233: "Life that an SSD has left, or what was written", 241: "How much was written", 242: "How much was read",
}

// values keeps what a drive tells in its own words.
func (x *report) values(raw map[string]json.RawMessage) (out []Value) {
	for _, a := range x.Attributes.Table {
		v := Value{ID: a.ID, Name: strings.ReplaceAll(a.Name, "_", " "), Raw: a.Raw.String, Now: a.Value, Worst: a.Worst, Least: a.Thresh, Bad: a.Failed, Says: meaning[a.ID]}
		if v.Raw == "" {
			v.Raw = strconv.FormatUint(a.Raw.Value, 10)
		}
		out = append(out, v)
	}
	if b := raw["nvme_smart_health_information_log"]; b != nil {
		var m map[string]any
		d := json.NewDecoder(bytes.NewReader(b))
		d.UseNumber()
		if d.Decode(&m) == nil {
			for _, k := range slices.Sorted(maps.Keys(m)) {
				if _, list := m[k].([]any); list || k == "nsid" {
					continue
				}
				out = append(out, Value{Name: strings.ReplaceAll(k, "_", " "), Raw: fmt.Sprint(m[k]), Says: ofNVMe[k]})
			}
		}
	}
	if x.Device.Protocol == "SCSI" {
		if x.Grown != nil {
			out = append(out, Value{Name: "grown defect list", Raw: strconv.FormatUint(*x.Grown, 10), Says: meaning[5]})
		}
		for _, k := range slices.Sorted(maps.Keys(x.Errors)) {
			out = append(out, Value{Name: "uncorrected errors, " + k, Raw: strconv.FormatUint(x.Errors[k].Lost, 10), Says: meaning[187]})
		}
	}
	return out
}

var ofNVMe = map[string]string{
	"available_spare": "Spare blocks that are left, in percent", "available_spare_threshold": "With fewer spare blocks than this, the drive should be replaced", "percentage_used": "How much of its planned life is used up. It may go over 100",
	"media_errors": "Errors that couldn't be corrected. It should be 0", "critical_warning": "It should be 0", "unsafe_shutdowns": "Sudden losses of power", "power_on_hours": "Hours it was switched on", "power_cycles": "How often it was switched on",
	"temperature": "Temperature in °C", "data_units_written": "How much was written, in units of 512 KB", "data_units_read": "How much was read, in units of 512 KB", "warning_temp_time": "Minutes in which it was too hot", "critical_comp_time": "Minutes in which it was far too hot",
}

type text struct {
	Value  int    `json:"value"`
	String string `json:"string"`
}

type verdict struct {
	text
	Passed    *bool `json:"passed"`
	Remaining *int  `json:"remaining_percent"`
}

// report is the part of smartctl's JSON that we use.
type report struct {
	Smartctl struct {
		Messages []struct {
			String string `json:"string"`
		} `json:"messages"`
		Exit int `json:"exit_status"`
	} `json:"smartctl"`
	Device struct {
		Protocol string `json:"protocol"`
	} `json:"device"`
	Rotation *int `json:"rotation_rate"` // 0 for a drive that doesn't spin
	Support  *struct {
		Available bool `json:"available"`
		Enabled   bool `json:"enabled"`
	} `json:"smart_support"`
	Status *struct {
		Passed *bool `json:"passed"`
	} `json:"smart_status"`
	Temperature struct {
		Current int `json:"current"`
	} `json:"temperature"`
	PowerOn struct {
		Hours int `json:"hours"`
	} `json:"power_on_time"`
	Endurance *struct {
		Used int `json:"current_percent"`
	} `json:"endurance_used"`

	ATA struct {
		SelfTest struct {
			Status  verdict `json:"status"`
			Minutes struct {
				Short    int `json:"short"`
				Extended int `json:"extended"`
			} `json:"polling_minutes"`
		} `json:"self_test"`
	} `json:"ata_smart_data"`
	Attributes struct {
		Table []struct {
			ID     int    `json:"id"`
			Name   string `json:"name"`
			Value  int    `json:"value"`
			Worst  int    `json:"worst"`
			Thresh int    `json:"thresh"`
			Failed string `json:"when_failed"`
			Raw    struct {
				Value  uint64 `json:"value"`
				String string `json:"string"`
			} `json:"raw"`
		} `json:"table"`
	} `json:"ata_smart_attributes"`
	ATALog map[string]struct {
		Table []struct {
			Type   text    `json:"type"`
			Status verdict `json:"status"`
			Hours  int     `json:"lifetime_hours"`
		} `json:"table"`
	} `json:"ata_smart_self_test_log"`

	NVMe *struct {
		Temperature int    `json:"temperature"`
		Used        int    `json:"percentage_used"`
		Media       uint64 `json:"media_errors"`
		Hours       int    `json:"power_on_hours"`
	} `json:"nvme_smart_health_information_log"`
	NVMeLog struct {
		Now  text `json:"current_self_test_operation"`
		Done int  `json:"current_self_test_completion_percent"`
		Log  []struct {
			Code   text `json:"self_test_code"`
			Result text `json:"self_test_result"`
			Hours  int  `json:"power_on_hours"`
		} `json:"table"`
	} `json:"nvme_self_test_log"`

	Grown  *uint64 `json:"scsi_grown_defect_list"`
	Errors map[string]struct {
		Lost uint64 `json:"total_uncorrected_errors"`
	} `json:"scsi_error_counter_log"`
}

type scsiTest struct {
	Code    text `json:"code"`
	Result  text `json:"result"`
	PowerOn struct {
		Hours int `json:"hours"`
	} `json:"power_on_time"`
}

// ErrNoReport means that smartctl couldn't talk to the drive.
var ErrNoReport = errors.New("the drive doesn't answer questions about its health")

// Parse understands what "smartctl --json" says about a drive of any kind.
func Parse(b []byte) (*Reading, error) {
	var x report
	if err := json.Unmarshal(b, &x); err != nil {
		return nil, fmt.Errorf("smartctl's answer can't be understood: %w", err)
	}
	if x.Smartctl.Exit&3 != 0 || x.Device.Protocol == "" {
		var why []string
		for _, m := range x.Smartctl.Messages {
			why = append(why, m.String)
		}
		return nil, fmt.Errorf("%w: %s", ErrNoReport, strings.Join(why, "; "))
	}
	r := &Reading{Temp: x.Temperature.Current, Hours: x.PowerOn.Hours, Wear: -1, Minutes: map[TestKind]int{}}
	if x.Status != nil && x.Status.Passed != nil {
		r.Judged, r.Failing = true, !*x.Status.Passed
	}
	if x.Endurance != nil {
		r.Wear = x.Endurance.Used
	}
	r.Solid = x.Device.Protocol == "NVMe" || x.Rotation != nil && *x.Rotation == 0
	switch x.Device.Protocol {
	case "NVMe":
		if x.NVMe == nil {
			r.Silent = true
			break
		}
		nvme(&x, r)
	case "SCSI":
		if err := scsi(b, &x, r); err != nil {
			return nil, err
		}
	default:
		ata(&x, r)
	}
	var raw map[string]json.RawMessage
	json.Unmarshal(b, &raw)
	r.Values = x.values(raw)
	if x.Support != nil && (!x.Support.Available || !x.Support.Enabled) {
		r.Silent = true
	}
	return r, nil
}

func ata(x *report, r *Reading) {
	for _, a := range x.Attributes.Table {
		// Some makers pack several numbers into one. smartctl knows how to take them
		// apart, and shows the one that counts first.
		n := a.Raw.Value
		if f := strings.Fields(a.Raw.String); len(f) > 0 {
			if v, err := strconv.ParseUint(f[0], 10, 64); err == nil {
				n = v
			}
		}
		switch a.ID {
		case 5:
			r.Counts.Replaced = n
		case 197:
			r.Counts.Pending = n
		case 187, 198:
			r.Counts.Lost = max(r.Counts.Lost, n)
		case 188:
			r.Counts.Slow = n & 0xffff // some makers put two more numbers above it
		case 199:
			r.Counts.Cable = n
		}
		if r.Marks == nil {
			r.Marks = map[int]uint64{}
		}
		r.Marks[a.ID] = n
	}
	st := x.ATA.SelfTest
	r.Minutes[Short], r.Minutes[Extended] = st.Minutes.Short, st.Minutes.Extended
	if st.Status.Value>>4 == 15 {
		r.Running, r.Left = true, (st.Status.Value&15)*10
	}
	list := x.ATALog["extended"]
	if len(list.Table) == 0 {
		list = x.ATALog["standard"]
	}
	for _, e := range list.Table {
		o := ataOutcome(e.Status.Value >> 4)
		if k := kindOf(e.Type.String); k != "" && o != "" {
			r.Log = append(r.Log, Entry{k, o, e.Hours, e.Status.String})
		}
	}
}

func ataOutcome(n int) Outcome {
	switch {
	case n == 0:
		return Passed
	case n <= 2: // stopped by the computer, or by a reset
		return Aborted
	case n == 15:
		return ""
	}
	return Failed
}

func kindOf(s string) TestKind {
	s = strings.ToLower(s)
	switch {
	case strings.Contains(s, "short"):
		return Short
	case strings.Contains(s, "extended"), strings.Contains(s, "long"):
		return Extended
	}
	return ""
}

func nvme(x *report, r *Reading) {
	n := x.NVMe
	if r.Temp == 0 {
		r.Temp = n.Temperature
	}
	if r.Hours == 0 {
		r.Hours = n.Hours
	}
	r.Wear, r.Counts.Lost = n.Used, n.Media
	r.Minutes[Short] = 2 // the standard says so
	if x.NVMeLog.Now.Value != 0 {
		r.Running, r.Left = true, 100-x.NVMeLog.Done
	}
	for _, e := range x.NVMeLog.Log {
		k := map[int]TestKind{1: Short, 2: Extended}[e.Code.Value]
		o := Failed
		switch e.Result.Value {
		case 0:
			o = Passed
		case 1, 2, 3, 4, 8, 9: // stopped for a reason outside the drive
			o = Aborted
		case 15:
			continue
		}
		if k != "" {
			r.Log = append(r.Log, Entry{k, o, e.Hours, e.Result.String})
		}
	}
}

func scsi(b []byte, x *report, r *Reading) error {
	if x.Grown != nil {
		r.Counts.Replaced = *x.Grown
	}
	for _, e := range x.Errors {
		r.Counts.Lost += e.Lost
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(b, &all); err != nil {
		return err
	}
	for i := range 20 {
		raw, ok := all["scsi_self_test_"+strconv.Itoa(i)]
		if !ok {
			break
		}
		var e scsiTest
		if err := json.Unmarshal(raw, &e); err != nil {
			return err
		}
		k := kindOf(e.Code.String)
		o := ataOutcome(e.Result.Value) // the same numbers, as far as we need them
		if o == "" {
			r.Running, r.Left = true, 100
			continue
		}
		if k != "" {
			r.Log = append(r.Log, Entry{k, o, e.PowerOn.Hours, e.Result.String})
		}
	}
	return nil
}

// last returns the newest finished test of one of these kinds.
func (r *Reading) last(kinds ...TestKind) *Entry {
	for i, e := range r.Log {
		if e.Outcome != Aborted && slices.Contains(kinds, e.Kind) {
			return &r.Log[i]
		}
	}
	return nil
}

// ago is how many hours of use have gone by since an entry was made.
func (r *Reading) ago(e *Entry) int {
	if e.Hours <= r.Hours && r.Hours < 1<<16 {
		return r.Hours - e.Hours
	}
	return int(uint16(r.Hours - e.Hours))
}
