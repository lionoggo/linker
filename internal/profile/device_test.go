package profile

import "testing"

func TestMACRuleValidationAndDevicePriority(t *testing.T) {
	r, err := ParseRule("SRC-MAC,02-00-00-00-00-01,DIRECT")
	if err != nil || r.Value != "02:00:00:00:00:01" || !IsDeviceRule(r) {
		t.Fatal(r, err)
	}
	for _, value := range []string{"bad", "00:00:00:00:00:00", "ff:ff:ff:ff:ff:ff", "01:00:5e:00:00:01", "02:00:00:00:00:01:02:03"} {
		if _, err := ParseRule("SRC-MAC," + value + ",DIRECT"); err == nil {
			t.Fatal("accepted invalid MAC rule", value)
		}
	}
}

func TestImportKeepsDeviceNames(t *testing.T) {
	current := Default()
	current.DeviceNames = map[string]string{"mac:02:00:00:00:00:01": "TV"}
	p, _ := ImportLocal(current, Default(), nil)
	if p.DeviceNames["mac:02:00:00:00:00:01"] != "TV" {
		t.Fatal("import lost device name")
	}
	p.DeviceNames["mac:02:00:00:00:00:01"] = "changed"
	if current.DeviceNames["mac:02:00:00:00:00:01"] != "TV" {
		t.Fatal("import aliases current names")
	}
}
