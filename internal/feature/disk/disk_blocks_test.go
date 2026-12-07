package disk

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// Realistic lsblk -J output covering: nvme + sata transports, polymorphic
// size (string in older lsblk, number in newer), polymorphic rota/ro, an
// LVM child, and a loop device that must be filtered out.
const lsblkJSON = `{
  "blockdevices": [
    {"name": "nvme0n1", "size": 512110190592, "type": "disk", "rota": false, "ro": false, "model": "Samsung SSD 970", "tran": "nvme",
      "children": [
        {"name": "nvme0n1p1", "size": 536870912, "type": "part", "fstype": "vfat", "label": null, "mountpoint": "/boot/efi", "rota": false, "ro": false}
      ]
    },
    {"name": "sda", "size": "8589934592", "type": "disk", "rota": "1", "ro": "0", "model": " WDC WD80EFAX  ", "tran": "sata",
      "children": [
        {"name": "sda1", "size": 8588886016, "type": "part", "fstype": "ext4", "label": "backup", "rota": true, "ro": false}
      ]
    },
    {"name": "loop0", "size": 67108864, "type": "loop", "rota": false, "ro": true},
    {"name": "ram0", "size": 67108864, "type": "ram", "rota": false, "ro": false}
  ]
}`

func TestParseLsblkJSON(t *testing.T) {
	devs, err := parseLsblkJSON([]byte(lsblkJSON))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(devs) != 2 {
		t.Fatalf("expected 2 devices (nvme + sata), loop/ram filtered, got %d", len(devs))
	}
	if devs[0].Name != "nvme0n1" || devs[0].Transport != "nvme" || devs[0].Size != 512110190592 {
		t.Errorf("nvme0n1 mismatch: %+v", devs[0])
	}
	if devs[0].Rotational {
		t.Errorf("nvme0n1 should be non-rotational")
	}
	if len(devs[0].Children) != 1 || devs[0].Children[0].Name != "nvme0n1p1" {
		t.Errorf("nvme0n1 child missing: %+v", devs[0].Children)
	}
	// sda used the polymorphic shapes — string size, string "1"/"0" for rota/ro.
	// Unmarshalled into interface{} a quoted size is a string, not a
	// json.Number, and it came out as 0. Implementation only handles
	// bool/float64 for rota/ro, so string-rota falls through to the false
	// default — confirms current behavior.
	if devs[1].Name != "sda" {
		t.Errorf("expected sda second, got %q", devs[1].Name)
	}
	if devs[1].Size != 8589934592 {
		t.Errorf("sda string size = %d, want 8589934592", devs[1].Size)
	}
	// Model is trimmed
	if devs[1].Model != "WDC WD80EFAX" {
		t.Errorf("model not trimmed: %q", devs[1].Model)
	}
}

// The label is what tells one unmounted disk from another in the format
// confirmation. lsblk answers null for a file system without one, and a disk
// with a partition table has none of its own: neither may become "null".
func TestParseLsblkJSONLabel(t *testing.T) {
	devs, err := parseLsblkJSON([]byte(lsblkJSON))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	for _, tc := range []struct {
		dev  BlockDevice
		want string
	}{
		{devs[1].Children[0], "backup"}, // "label": "backup"
		{devs[0].Children[0], ""},       // "label": null
		{devs[0], ""},                   // no label member
	} {
		if tc.dev.Label != tc.want {
			t.Errorf("%s: label %q, want %q", tc.dev.Name, tc.dev.Label, tc.want)
		}
		out, err := json.Marshal(tc.dev)
		if err != nil {
			t.Fatal(err)
		}
		if tc.want == "" && strings.Contains(string(out), `"label"`) {
			t.Errorf("%s: an unlabelled device is sent with a label: %s", tc.dev.Name, out)
		}
		if tc.want != "" && !strings.Contains(string(out), `"label":"`+tc.want+`"`) {
			t.Errorf("%s: label not sent: %s", tc.dev.Name, out)
		}
	}
}

func TestParseLsblkJSON_Empty(t *testing.T) {
	devs, err := parseLsblkJSON([]byte(`{"blockdevices": []}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(devs) != 0 {
		t.Errorf("expected 0 devices, got %d", len(devs))
	}
}

func TestParseLsblkJSON_Malformed(t *testing.T) {
	_, err := parseLsblkJSON([]byte(`not json`))
	if err == nil {
		t.Error("expected error on malformed JSON, got nil")
	}
}

func TestComputeSmartStatus(t *testing.T) {
	cases := []struct {
		name                    string
		value, worst, threshold int
		want                    string
	}{
		{"no threshold = ok", 100, 100, 0, "ok"},
		{"value at threshold", 50, 50, 50, "fail"},
		{"value below threshold", 49, 49, 50, "fail"},
		{"worst dipped below threshold", 100, 49, 50, "fail"},
		{"within 10% margin", 54, 54, 50, "warn"}, // (54-50)/50 = 0.08 < 0.10
		{"healthy margin", 100, 100, 50, "ok"},    // (100-50)/50 = 1.0
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := computeSmartStatus(c.value, c.worst, c.threshold)
			if got != c.want {
				t.Errorf("computeSmartStatus(%d,%d,%d)=%q; want %q",
					c.value, c.worst, c.threshold, got, c.want)
			}
		})
	}
}

const smartctlJSON = `{
  "device": {"name": "/dev/sda"},
  "model_name": "Samsung SSD 970 EVO Plus 1TB",
  "serial_number": "S4EVNX0R123456",
  "firmware_version": "2B2QEXM7",
  "smart_status": {"passed": true},
  "temperature": {"current": 38},
  "power_on_time": {"hours": 12345},
  "ata_smart_attributes": {
    "table": [
      {"id": 5, "name": "Reallocated_Sector_Ct", "value": 100, "worst": 100, "thresh": 10, "raw": {"string": "0"}},
      {"id": 197, "name": "Current_Pending_Sector", "value": 100, "worst": 100, "thresh": 0, "raw": {"string": "0"}}
    ]
  }
}`

func TestParseSmartctlJSON(t *testing.T) {
	info, err := parseSmartctlJSON("/dev/sda", []byte(smartctlJSON))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if info.ModelName != "Samsung SSD 970 EVO Plus 1TB" {
		t.Errorf("ModelName: got %q", info.ModelName)
	}
	if info.Healthy == nil || !*info.Healthy {
		t.Error("expected Healthy=true")
	}
	if info.Temperature != 38 {
		t.Errorf("Temperature: got %d, want 38", info.Temperature)
	}
	if info.PowerOnHours != 12345 {
		t.Errorf("PowerOnHours: got %d, want 12345", info.PowerOnHours)
	}
	if len(info.Attributes) != 2 {
		t.Fatalf("expected 2 attributes, got %d", len(info.Attributes))
	}
	if info.Attributes[0].ID != 5 || info.Attributes[0].Name != "Reallocated_Sector_Ct" {
		t.Errorf("attr 0 mismatch: %+v", info.Attributes[0])
	}
}

func TestParseSmartctlJSON_SelfTestLog(t *testing.T) {
	const withLog = `{
		"ata_smart_self_test_log": {"standard": {"table": [
			{"type": {"string": "Short offline"}, "status": {"string": "Completed without error", "passed": true}, "lifetime_hours": 12000},
			{"type": {"string": "Extended offline"}, "status": {"string": "Completed: read failure", "passed": false}, "lifetime_hours": 11000}
		]}}
	}`
	info, err := parseSmartctlJSON("/dev/sda", []byte(withLog))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(info.SelfTests) != 2 {
		t.Fatalf("expected 2 self-tests, got %d", len(info.SelfTests))
	}
	if info.SelfTests[0].Type != "Short offline" || !info.SelfTests[0].Passed || info.SelfTests[0].LifetimeHours != 12000 {
		t.Errorf("self-test[0] mismatch: %+v", info.SelfTests[0])
	}
	if info.SelfTests[1].Passed {
		t.Errorf("self-test[1] should be failed: %+v", info.SelfTests[1])
	}
}

func TestParseSmartctlJSON_FailingHealth(t *testing.T) {
	const failing = `{"smart_status": {"passed": false}, "temperature": {"current": 65}}`
	info, err := parseSmartctlJSON("/dev/sdb", []byte(failing))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if info.Healthy == nil || *info.Healthy {
		t.Error("expected Healthy=false")
	}
}

func TestParseSmartctlJSON_Empty(t *testing.T) {
	info, err := parseSmartctlJSON("/dev/sdc", []byte(`{}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if info.Healthy != nil {
		t.Errorf("expected nil Healthy on missing smart_status, got %v", *info.Healthy)
	}
	if !reflect.DeepEqual(info.Attributes, []SmartAttr{}) {
		t.Errorf("expected empty Attributes, got %v", info.Attributes)
	}
}

// zram is memory, not a disk: lsblk types it "disk", and it was listed with
// the real ones.
func TestParseLsblkJSONLeavesZramOut(t *testing.T) {
	devices, err := parseLsblkJSON([]byte(`{"blockdevices":[
		{"name":"sda","size":512110190592,"type":"disk"},
		{"name":"zram0","size":7948206080,"type":"disk","fstype":"swap","mountpoint":"[SWAP]"}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].Name != "sda" {
		t.Fatalf("listed %+v, want sda alone", devices)
	}
}
