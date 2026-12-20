package helper

import (
	"errors"
	"os"
	"slices"
	"testing"
)

func TestDNSExitRemovesOnlyOrphanedOwnResolver(t *testing.T) {
	for _, tc := range []struct {
		name        string
		before      []string
		independent bool
		want        []string
	}{
		{"orphaned original", []string{"127.0.0.1"}, false, nil},
		{"mixed original", []string{"127.0.0.1", "9.9.9.9"}, false, []string{"9.9.9.9"}},
		{"independent original", []string{"127.0.0.1"}, true, []string{"127.0.0.1"}},
		{"other loopback untouched", []string{"127.0.0.2"}, false, []string{"127.0.0.2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, f := fixtureDNS(t)
			f.values["Wi-Fi"], f.independent = tc.before, tc.independent
			if err := d.apply("127.0.0.1"); err != nil {
				t.Fatal(err)
			}
			if err := d.restore(); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(f.values["Wi-Fi"], tc.want) {
				t.Fatalf("DNS=%v, want %v", f.values["Wi-Fi"], tc.want)
			}
			if _, err := os.Stat(dnsBackupPath(d.dir)); !os.IsNotExist(err) {
				t.Fatal("finished recovery kept its pending record")
			}
		})
	}
}

func TestDNSExitUnknownProviderKeepsRecordAndSetting(t *testing.T) {
	d, f := fixtureDNS(t)
	f.values["Wi-Fi"] = []string{"127.0.0.1"}
	f.providerErr = errors.New("listener metadata unavailable")
	if err := d.apply("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if err := d.restore(); err == nil {
		t.Fatal("unknown provider treated as an orphan")
	}
	if f.values["Wi-Fi"][0] != "127.0.0.1" {
		t.Fatal("overwrote unknown provider")
	}
	if _, err := os.Stat(dnsBackupPath(d.dir)); err != nil {
		t.Fatal("lost retry record", err)
	}
	f.providerErr = nil
	if err := d.restore(); err != nil {
		t.Fatal(err)
	}
	if len(f.values["Wi-Fi"]) != 0 {
		t.Fatal("retry did not restore automatic DNS")
	}
}

func TestDNSExitRepeatedCyclesKeepAutomaticBaseline(t *testing.T) {
	d, f := fixtureDNS(t)
	f.values["Wi-Fi"] = []string{"127.0.0.1"}
	for range 3 {
		if err := d.apply("127.0.0.1"); err != nil {
			t.Fatal(err)
		}
		if err := d.restore(); err != nil {
			t.Fatal(err)
		}
		if len(f.values["Wi-Fi"]) != 0 {
			t.Fatal("loopback became the next original DNS")
		}
	}
}

func TestDNSPartialRecoveryRetainsVerifiedAutomaticTarget(t *testing.T) {
	d, f := fixtureDNS(t)
	f.values["Wi-Fi"] = []string{"127.0.0.1"}
	if err := d.apply("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	f.writeFail = "Ethernet"
	if err := d.restore(); err == nil {
		t.Fatal("expected partial recovery")
	}
	f.writeFail = ""
	if err := d.apply("127.0.0.1"); err != nil {
		t.Fatal("own verified automatic target was treated as external", err)
	}
	if err := d.restore(); err != nil {
		t.Fatal(err)
	}
	if len(f.values["Wi-Fi"]) != 0 {
		t.Fatal("automatic target lost on retry")
	}
}
