package helper

import (
	"reflect"
	"testing"
)

func TestParseNetworkServicesKeepsTrailingSpace(t *testing.T) {
	out := "An asterisk (*) denotes that a network service is disabled.\n" +
		"USB ACM\n" +
		"USB 10/100/1000 LAN \n" +
		"USB 10/100/1000 LAN\n" +
		"*Disabled\n" +
		"Wi-Fi\r\n"
	want := []string{"USB ACM", "USB 10/100/1000 LAN ", "USB 10/100/1000 LAN", "Wi-Fi"}
	if got := parseNetworkServices(out); !reflect.DeepEqual(got, want) {
		t.Fatalf("services=%q want=%q", got, want)
	}
}
