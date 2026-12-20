package helper

import (
	"errors"
	"testing"
)

func TestHelperRestoresDNSBeforeClosingItsProvider(t *testing.T) {
	d, dns := fixtureDNS(t)
	dns.values["Wi-Fi"] = []string{"127.0.0.1"}
	if err := d.apply("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	c := &fakeCore{started: []byte(`{}`)}
	f := &filtered{Core: c, dir: t.TempDir(), flush: func() {}, dnsRestore: func() error {
		if !c.Running() {
			t.Fatal("DNS provider stopped before recovery")
		}
		return d.restore()
	}}
	if err := f.Stop(); err != nil {
		t.Fatal(err)
	}
	if c.Running() || len(dns.values["Wi-Fi"]) != 0 {
		t.Fatal("core or DNS did not finish recovery")
	}
}

func TestHelperKeepsProviderWhenDNSRecoveryFails(t *testing.T) {
	d, dns := fixtureDNS(t)
	dns.values["Wi-Fi"] = []string{"127.0.0.1"}
	if err := d.apply("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	dns.providerErr = errors.New("cannot inspect DNS provider")
	c := &fakeCore{started: []byte(`{}`)}
	f := &filtered{Core: c, dir: t.TempDir(), flush: func() {}, dnsRestore: d.restore}
	if err := f.Stop(); err == nil {
		t.Fatal("DNS recovery error lost")
	}
	if !c.Running() {
		t.Fatal("stopped provider while DNS still depended on it")
	}
	dns.providerErr = nil
	if err := f.Stop(); err != nil {
		t.Fatal(err)
	}
	if c.Running() || len(dns.values["Wi-Fi"]) != 0 {
		t.Fatal("retry did not recover")
	}
}
