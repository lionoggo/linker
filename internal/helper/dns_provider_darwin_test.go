package helper

import "testing"

func TestDNSListenerOwnership(t *testing.T) {
	for _, tc := range []struct {
		name, fields  string
		want, wantErr bool
	}{
		{"own", "p7\nf3\ntIPv4\nn127.0.0.1:53\n", false, false},
		{"other", "p8\nf3\ntIPv4\nn127.0.0.1:53\n", true, false},
		{"wildcard", "p8\nf3\ntIPv4\nn*:53\n", true, false},
		{"another address", "p8\nf3\ntIPv4\nn127.0.0.2:53\n", false, false},
		{"DNS client", "p8\nf3\ntIPv4\nn127.0.0.1:63421->9.9.9.9:53\n", false, false},
		{"unknown owner", "tIPv4\nn127.0.0.1:53\n", false, true},
		{"unknown wildcard", "p8\nf3\nn*:53\n", false, true},
		{"dual-stack wildcard", "p8\nf3\ntIPv6\nn*:53\n", true, false},
		{"empty output", "", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := independentDNSListener(tc.fields, "127.0.0.1", 7)
			if got != tc.want || (err != nil) != tc.wantErr {
				t.Fatalf("provider=%t err=%v", got, err)
			}
		})
	}
}

func TestBenignLsofStderr(t *testing.T) {
	for in, want := range map[string]bool{
		"": true,
		"lsof: WARNING: can't stat() smbfs file system /Volumes/share\n      Output information may be incomplete.\n": true,
		"lsof: unsupported option\n": false,
	} {
		if got := benignLsofStderr(in); got != want {
			t.Errorf("%q: %t", in, got)
		}
	}
}
