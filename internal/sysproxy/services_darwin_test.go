package sysproxy

import (
	"errors"
	"reflect"
	"testing"
)

func TestParseServicesKeepsTrailingSpace(t *testing.T) {
	out := "An asterisk (*) denotes that a network service is disabled.\n" +
		"USB ACM\n" +
		"USB 10/100/1000 LAN \n" +
		"USB 10/100/1000 LAN\n" +
		"*Disabled\n" +
		"Wi-Fi\r\n"
	want := []string{"USB ACM", "USB 10/100/1000 LAN ", "USB 10/100/1000 LAN", "Wi-Fi"}
	if got := parseServices(out); !reflect.DeepEqual(got, want) {
		t.Fatalf("services=%q want=%q", got, want)
	}
}

func TestEnableServicesSkipsARefusingService(t *testing.T) {
	var set []string
	run := func(args ...string) (string, error) {
		if args[1] == "VPN" {
			return "", errors.New("networksetup -setwebproxy reported an error")
		}
		set = append(set, args[0]+" "+args[1])
		return "", nil
	}
	if err := enableServices([]string{"VPN", "Wi-Fi"}, run, "127.0.0.1", 6152); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if len(set) != 4 || set[0] != "-setwebproxy Wi-Fi" {
		t.Fatalf("Wi-Fi not set after a refusing service: %v", set)
	}
	if err := enableServices([]string{"VPN"}, run, "127.0.0.1", 6152); err == nil {
		t.Fatal("no service took the proxy, but enable succeeded")
	}
	var off []string
	err := disableServices([]string{"VPN", "Wi-Fi"}, func(args ...string) (string, error) {
		if args[1] == "VPN" {
			return "", errors.New("refused")
		}
		off = append(off, args[1])
		return "", nil
	})
	if err == nil || len(off) != 3 {
		t.Fatalf("disable: err %v, Wi-Fi calls %d", err, len(off))
	}
}
