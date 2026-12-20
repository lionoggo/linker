package helper

import (
	"errors"
	"os"
	"runtime"
	"slices"
	"testing"
)

type testDNS struct {
	values                         map[string][]string
	readFail, writeFail, noPersist string
	writes                         []string
	independent                    bool
	providerErr                    error
}

func (f *testDNS) IndependentDNS(string) (bool, error) { return f.independent, f.providerErr }

func (f *testDNS) Services() ([]string, error) {
	keys := []string{}
	for k := range f.values {
		keys = append(keys, k)
	}
	return keys, nil
}
func (f *testDNS) Read(s string) ([]string, error) {
	if s == f.readFail {
		return nil, errors.New("read failed")
	}
	v, ok := f.values[s]
	if !ok {
		return nil, errors.New("service gone")
	}
	return slices.Clone(v), nil
}
func (f *testDNS) Write(s string, v []string) error {
	f.writes = append(f.writes, s)
	if s == f.writeFail {
		return errors.New("write failed")
	}
	if s != f.noPersist {
		f.values[s] = slices.Clone(v)
	}
	return nil
}
func fixtureDNS(t *testing.T) (dnsManager, *testDNS) {
	t.Helper()
	f := &testDNS{values: map[string][]string{"Wi-Fi": {"9.9.9.9"}, "Ethernet": nil}}
	return dnsManager{t.TempDir(), f}, f
}
func TestDNSRestoreVerified(t *testing.T) {
	d, f := fixtureDNS(t)
	if err := d.apply("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if err := d.apply("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	f.values["New service"] = []string{"8.8.8.8"}
	if err := d.restore(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.values["Wi-Fi"], []string{"9.9.9.9"}) || len(f.values["Ethernet"]) != 0 || f.values["New service"][0] != "8.8.8.8" {
		t.Fatal(f.values)
	}
	if _, err := os.Stat(dnsBackupPath(d.dir)); !os.IsNotExist(err) {
		t.Fatal("recovery record retained after success", err)
	}
	st, err := os.Stat(dnsReportPath(d.dir))
	if err != nil {
		t.Fatal(err)
	}
	// Windows does not expose Unix permission bits through FileMode.
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0600 {
		t.Fatal(st, err)
	}
}
func TestDNSPreservesExternalChange(t *testing.T) {
	d, f := fixtureDNS(t)
	if err := d.apply("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	f.values["Wi-Fi"] = []string{"1.1.1.1"}
	if err := d.restore(); err != nil {
		t.Fatal(err)
	}
	if f.values["Wi-Fi"][0] != "1.1.1.1" {
		t.Fatal("overwrote external DNS")
	}
}
func TestDNSFailuresRemainRetryable(t *testing.T) {
	for _, mode := range []string{"read", "write", "verify"} {
		t.Run(mode, func(t *testing.T) {
			d, f := fixtureDNS(t)
			if err := d.apply("127.0.0.1"); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "read":
				f.readFail = "Wi-Fi"
			case "write":
				f.writeFail = "Wi-Fi"
			case "verify":
				f.noPersist = "Wi-Fi"
			}
			if err := d.restore(); err == nil {
				t.Fatal("failure not reported")
			}
			if _, err := os.Stat(dnsBackupPath(d.dir)); err != nil {
				t.Fatal("lost pending recovery record", err)
			}
			f.readFail = ""
			f.writeFail = ""
			f.noPersist = ""
			if err := d.restore(); err != nil {
				t.Fatal(err)
			}
			if f.values["Wi-Fi"][0] != "9.9.9.9" {
				t.Fatal(f.values)
			}
		})
	}
}
func TestDNSReadFailureIsNotDHCP(t *testing.T) {
	d, f := fixtureDNS(t)
	f.readFail = "Wi-Fi"
	if err := d.apply("127.0.0.1"); err == nil {
		t.Fatal("read failure ignored")
	}
	if len(f.writes) != 0 {
		t.Fatal("changed DNS without a complete backup")
	}
}
func TestDNSApplyFailureCanRollback(t *testing.T) {
	d, f := fixtureDNS(t)
	f.writeFail = "Wi-Fi"
	if err := d.apply("127.0.0.1"); err == nil {
		t.Fatal("write failure ignored")
	}
	f.writeFail = ""
	if err := d.restore(); err != nil {
		t.Fatal(err)
	}
	if len(f.values["Ethernet"]) != 0 {
		t.Fatal("DHCP not restored")
	}
}
func TestDNSCorruptRecordNotDestroyed(t *testing.T) {
	d, f := fixtureDNS(t)
	p := dnsBackupPath(d.dir)
	if err := os.WriteFile(p, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := d.restore(); err == nil {
		t.Fatal("corrupt record ignored")
	}
	if err := d.apply("127.0.0.1"); err == nil {
		t.Fatal("corrupt record overwritten")
	}
	if len(f.writes) != 0 {
		t.Fatal("mutated DNS")
	}
	b, _ := os.ReadFile(p)
	if string(b) != "{broken" {
		t.Fatal("lost record")
	}
}
func TestDNSLegacyRecovery(t *testing.T) {
	d, f := fixtureDNS(t)
	f.values["Wi-Fi"] = []string{"127.0.0.1"}
	if err := os.WriteFile(dnsBackupPath(d.dir), []byte(`{"Wi-Fi":["9.9.9.9"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := d.restore(); err != nil {
		t.Fatal(err)
	}
	if f.values["Wi-Fi"][0] != "9.9.9.9" {
		t.Fatal(f.values)
	}
}
func TestDNSReloadDoesNotReclaimExternalSetting(t *testing.T) {
	d, f := fixtureDNS(t)
	if err := d.apply("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	f.values["Wi-Fi"] = []string{"1.1.1.1"}
	if err := d.apply("127.0.0.1"); err == nil {
		t.Fatal("external change not reported")
	}
	if f.values["Wi-Fi"][0] != "1.1.1.1" {
		t.Fatal("reclaimed external setting")
	}
	if err := d.restore(); err != nil {
		t.Fatal(err)
	}
}

func TestDNSPartialRecoveryDoesNotReclaimExternalOnRetry(t *testing.T) {
	d, f := fixtureDNS(t)
	if err := d.apply("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	f.values["Wi-Fi"] = []string{"1.1.1.1"}
	f.writeFail = "Ethernet"
	if err := d.restore(); err == nil {
		t.Fatal("restore failure ignored")
	}
	// A later coincidental value does not let a retry reclaim the service.
	f.values["Wi-Fi"] = []string{"127.0.0.1"}
	f.writeFail = ""
	before := len(f.writes)
	if err := d.restore(); err != nil {
		t.Fatal(err)
	}
	for _, svc := range f.writes[before:] {
		if svc == "Wi-Fi" {
			t.Fatal("reclaimed externally modified DNS on retry")
		}
	}
}

func TestDNSMalformedEntryPreserved(t *testing.T) {
	for _, record := range []string{`{"version":1,"services":{"Wi-Fi":null}}`, `{"version":1,"services":{"Wi-Fi":{"before":[],"installed":[],"status":"pending"}}}`} {
		d, f := fixtureDNS(t)
		if err := os.WriteFile(dnsBackupPath(d.dir), []byte(record), 0600); err != nil {
			t.Fatal(err)
		}
		if err := d.restore(); err == nil {
			t.Fatal("malformed entry accepted")
		}
		if len(f.writes) != 0 {
			t.Fatal("malformed record mutated DNS")
		}
	}
}

func TestDNSPrepareCapturesBeforeCoreStart(t *testing.T) {
	d, f := fixtureDNS(t)
	if err := d.prepare("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if len(f.writes) != 0 {
		t.Fatal("preparation changed DNS")
	}
	v, err := d.load()
	if err != nil || v.Services["Wi-Fi"].Before[0] != "9.9.9.9" {
		t.Fatal("no original snapshot", err)
	}
	if err := d.prepare("127.0.0.2"); err == nil {
		t.Fatal("changed listener without recovering")
	}
}

func TestDNSApplyAfterPartialRecoveryDoesNotReclaimExternal(t *testing.T) {
	d, f := fixtureDNS(t)
	if err := d.apply("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	f.values["Wi-Fi"] = []string{"1.1.1.1"}
	f.writeFail = "Ethernet"
	if err := d.restore(); err == nil {
		t.Fatal("expected partial recovery")
	}
	f.values["Wi-Fi"] = []string{"127.0.0.1"}
	f.writeFail = ""
	if err := d.apply("127.0.0.1"); err == nil {
		t.Fatal("coincidental installed value reclaimed")
	}
	if err := d.restore(); err != nil {
		t.Fatal(err)
	}
	if f.values["Wi-Fi"][0] != "127.0.0.1" {
		t.Fatal("external DNS overwritten")
	}
}

// A network service removed while Linker owned its DNS has nothing left
// to restore; it must not fail every later restore (and so every stop).
func TestDNSRestoreSkipsARemovedService(t *testing.T) {
	d, f := fixtureDNS(t)
	if err := d.apply("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	delete(f.values, "Ethernet")
	if err := d.restore(); err != nil {
		t.Fatalf("restore with a removed service: %v", err)
	}
	if !slices.Equal(f.values["Wi-Fi"], []string{"9.9.9.9"}) {
		t.Fatal(f.values)
	}
	// A read failure of a service that still exists is still a failure.
	d, f = fixtureDNS(t)
	if err := d.apply("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	f.readFail = "Ethernet"
	if err := d.restore(); err == nil {
		t.Fatal("a failing existing service was treated as removed")
	}
}

type allServicesDNS struct {
	*testDNS
	all []string
}

func (a allServicesDNS) AllServices() ([]string, error) { return a.all, nil }

// A disabled service is not listed by Services, but it exists: a read
// failure there is a failure, not a removed service.
func TestDNSRestoreKeepsADisabledService(t *testing.T) {
	d, f := fixtureDNS(t)
	if err := d.apply("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	delete(f.values, "Ethernet")                             // no longer listed as enabled...
	d.sys = allServicesDNS{f, []string{"Wi-Fi", "Ethernet"}} // ...but it exists
	if err := d.restore(); err == nil {
		t.Fatal("a disabled service's entry was dropped as removed")
	}
}
