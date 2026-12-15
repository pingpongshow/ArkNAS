package health

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// Answers of smartctl 7.4, shortened. The drives and their numbers are invented.
const (
	sata = `{"smartctl":{"version":[7,4],"exit_status":%d},"device":{"name":"/dev/sdb","type":"sat","protocol":"ATA"},
"model_name":"Maker Model","serial_number":"S1","rotation_rate":7200,"smart_support":{"available":true,"enabled":true},"smart_status":{"passed":%v},
"ata_smart_data":{"self_test":{"status":{"value":%d,"string":"x"},"polling_minutes":{"short":2,"extended":1100}}},
"ata_smart_attributes":{"table":[
{"id":5,"name":"Reallocated_Sector_Ct","raw":{"value":8,"string":"8"}},
{"id":9,"name":"Power_On_Hours","raw":{"value":123456789000,"string":"20000h+01m"}},
{"id":187,"name":"Reported_Uncorrect","raw":{"value":0,"string":"0"}},
{"id":194,"name":"Temperature_Celsius","raw":{"value":150325100581,"string":"37 (0 18 0 0 0)"}},
{"id":197,"name":"Current_Pending_Sector","raw":{"value":4295032835,"string":"3 (1 1)"}},
{"id":198,"name":"Offline_Uncorrectable","raw":{"value":2,"string":"2"}},
{"id":199,"name":"UDMA_CRC_Error_Count","raw":{"value":41,"string":"41"}}]},
"power_on_time":{"hours":20000,"minutes":1},"temperature":{"current":37},
"ata_smart_self_test_log":{"standard":{"revision":1,"table":[
{"type":{"value":2,"string":"Extended offline"},"status":{"value":121,"string":"Completed: read failure","remaining_percent":90,"passed":false},"lifetime_hours":19990,"lba":12345},
{"type":{"value":1,"string":"Short offline"},"status":{"value":25,"string":"Aborted by host","remaining_percent":90},"lifetime_hours":19980},
{"type":{"value":3,"string":"Conveyance offline"},"status":{"value":0,"string":"Completed without error","passed":true},"lifetime_hours":19970},
{"type":{"value":1,"string":"Short offline"},"status":{"value":0,"string":"Completed without error","passed":true},"lifetime_hours":19960}],"count":4}}}`
	sas = `{"smartctl":{"exit_status":0},"device":{"name":"/dev/sdc","type":"scsi","protocol":"SCSI"},"smart_support":{"available":true,"enabled":true},
"smart_status":{"passed":true},"temperature":{"current":41,"drive_trip":60},"power_on_time":{"hours":30000,"minutes":5},"scsi_grown_defect_list":4,
"scsi_error_counter_log":{"read":{"errors_corrected_by_eccfast":9,"total_uncorrected_errors":1},"write":{"total_uncorrected_errors":2},"verify":{"total_uncorrected_errors":0}},
"scsi_self_test_0":{"code":{"value":2,"string":"Background long"},"result":{"value":15,"string":"Self test in progress ..."},"power_on_time":{"hours":30000}},
"scsi_self_test_1":{"code":{"value":1,"string":"Background short"},"result":{"value":0,"string":"Completed"},"power_on_time":{"hours":29000}},
"scsi_self_test_2":{"code":{"value":2,"string":"Background long"},"result":{"value":6,"string":"Failed in segment -->"},"power_on_time":{"hours":28000}}}`
	nvmeText = `{"smartctl":{"exit_status":0},"device":{"name":"/dev/nvme0","type":"nvme","protocol":"NVMe"},"smart_support":{"available":true,"enabled":true},"smart_status":{"passed":false,"nvme":{"value":4}},
"nvme_smart_health_information_log":{"critical_warning":4,"temperature":66,"available_spare":3,"available_spare_threshold":10,"percentage_used":97,"power_on_hours":5000,"media_errors":7,"num_err_log_entries":300},
"temperature":{"current":66},"power_on_time":{"hours":5000},
"nvme_self_test_log":{"current_self_test_operation":{"value":0,"string":"No self-test in progress"},"table":[
{"self_test_code":{"value":2,"string":"Extended"},"self_test_result":{"value":0,"string":"Completed without error"},"power_on_hours":4900},
{"self_test_code":{"value":1,"string":"Short"},"self_test_result":{"value":7,"string":"Completed: failed segments"},"power_on_hours":4800}]}}`
	usb = `{"smartctl":{"messages":[{"string":"/dev/sdd: Unknown USB bridge [0x1111:0x2222 (0x100)]","severity":"error"}],"exit_status":1}}`
)

func TestParse(t *testing.T) {
	minutes := map[TestKind]int{Short: 2, Extended: 1100}
	log := []Entry{{Extended, Failed, 19990, "Completed: read failure"}, {Short, Aborted, 19980, "Aborted by host"}, {Short, Passed, 19960, "Completed without error"}}
	for name, c := range map[string]struct {
		in   string
		want Reading
	}{
		"sata": {fmt.Sprintf(sata, 0, true, 0), Reading{Temp: 37, Hours: 20000, Counts: Counts{8, 3, 2, 41, 0}, Wear: -1, Judged: true, Log: log, Minutes: minutes}},
		// The other bits of the exit status are about the drive and not about smartctl.
		"sata failing, testing": {fmt.Sprintf(sata, 8|128, false, 0xf4), Reading{Temp: 37, Hours: 20000, Counts: Counts{8, 3, 2, 41, 0}, Wear: -1, Judged: true, Failing: true, Running: true, Left: 40, Log: log, Minutes: minutes}},
		"sas": {sas, Reading{Temp: 41, Hours: 30000, Counts: Counts{Replaced: 4, Lost: 3}, Wear: -1, Judged: true, Running: true, Left: 100,
			Log: []Entry{{Short, Passed, 29000, "Completed"}, {Extended, Failed, 28000, "Failed in segment -->"}}, Minutes: map[TestKind]int{}}},
		"nvme": {nvmeText, Reading{Temp: 66, Hours: 5000, Counts: Counts{Lost: 7}, Wear: 97, Judged: true, Failing: true, Solid: true,
			Log: []Entry{{Extended, Passed, 4900, "Completed without error"}, {Short, Failed, 4800, "Completed: failed segments"}}, Minutes: map[TestKind]int{Short: 2}}},
		"switched off": {`{"smartctl":{"exit_status":4},"device":{"protocol":"ATA"},"smart_support":{"available":true,"enabled":false}}`,
			Reading{Wear: -1, Silent: true, Minutes: map[TestKind]int{Short: 0, Extended: 0}}},
		"an SSD that doesn't spin": {`{"smartctl":{"exit_status":4},"device":{"protocol":"ATA"},"rotation_rate":0,"smart_support":{"available":true,"enabled":false}}`,
			Reading{Wear: -1, Silent: true, Solid: true, Minutes: map[TestKind]int{Short: 0, Extended: 0}}},
	} {
		got, err := Parse([]byte(c.in))
		if got != nil {
			got.Values, got.Marks = nil, nil // they have a test of their own
		}
		if err != nil || !reflect.DeepEqual(*got, c.want) {
			t.Errorf("%s: %v\n got %+v\nwant %+v", name, err, got, c.want)
		}
	}
	if _, err := Parse([]byte(usb)); !errors.Is(err, ErrNoReport) || !strings.Contains(err.Error(), "USB bridge") {
		t.Error(err)
	}
	for _, bad := range []string{"", "{", "[]", `{"device":5}`, "{}"} {
		if r, err := Parse([]byte(bad)); err == nil {
			t.Errorf("%q gave %+v", bad, r)
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{fmt.Sprintf(sata, 0, true, 0), sas, nvmeText, usb} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) { Parse(b) })
}

func TestAge(t *testing.T) {
	for _, c := range [][3]int{{100, 90, 10}, {100, 100, 0}, {65536 + 50, 65500, 86}, {70000, 4400, 64}} {
		r := &Reading{Hours: c[0]}
		if got := r.ago(&Entry{Hours: c[1]}); got != c[2] {
			t.Errorf("%v: %d", c, got)
		}
	}
}

func TestRequests(t *testing.T) {
	rs := requests(`# tracer: nop
#           TASK-PID     CPU#  |||||  TIMESTAMP  FUNCTION
     xfsaild/sdb-839     [001] .....    60.428280: block_bio_queue: 8,16 WM 0 + 1 [xfsaild/sdb]
   some prog-12-1234    [002] .....    60.431316: block_bio_queue: 9,1 R 76160 + 32 [some prog-12]
 broken line
`)
	want := []request{{"8,16", "xfsaild/sdb", "839", false}, {"9,1", "some prog-12", "1234", true}}
	if !reflect.DeepEqual(rs, want) {
		t.Fatalf("%+v", rs)
	}
	kernel := func(pid string) bool { return pid == "839" }
	for _, c := range []struct {
		above, own []string
		want       string
	}{
		{[]string{"9,1"}, []string{"8,16"}, "some prog-12 (process 1234), reading"},
		{nil, []string{"8,16", "8,17"}, "the system, storing what a program wrote a moment before"},
		{nil, []string{"8,32"}, ""},
	} {
		if got := culprit(rs, c.above, c.own, kernel); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
	if got := culprit([]request{{"8,16", "nmdthread", "839", false}}, nil, []string{"8,16"}, kernel); !strings.HasPrefix(got, "the array") {
		t.Error(got)
	}
}

func TestCounted(t *testing.T) {
	a, busy, err := counted("  41  7  6832  5  10  3  500  0  2  4  5  6  0  0  0  8  9\n")
	if err != nil || !busy || a != 41+10+6+8 {
		t.Error(a, busy, err)
	}
	if _, _, err := counted("1 2 3"); err == nil {
		t.Error("too short")
	}
}

func TestValues(t *testing.T) {
	find := func(in, name string) (v Value) {
		r, err := Parse([]byte(in))
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range r.Values {
			if x.Name == name {
				v = x
			}
		}
		return v
	}
	disk := strings.Replace(fmt.Sprintf(sata, 0, true, 0), `{"id":5,"name":"Reallocated_Sector_Ct",`, `{"id":5,"name":"Reallocated_Sector_Ct","value":98,"worst":97,"thresh":10,"when_failed":"past",`, 1)
	if v := find(disk, "Reallocated Sector Ct"); v.ID != 5 || v.Raw != "8" || v.Now != 98 || v.Worst != 97 || v.Least != 10 || v.Bad != "past" || v.Says == "" {
		t.Errorf("%+v", v)
	}
	if v := find(nvmeText, "media errors"); v.Raw != "7" || v.Says == "" {
		t.Errorf("%+v", v)
	}
	if v := find(sas, "uncorrected errors, write"); v.Raw != "2" {
		t.Errorf("%+v", v)
	}
}
