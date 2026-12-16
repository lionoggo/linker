package core

import (
	"errors"
	"os"
	"testing"
)

func TestFindPeer(t *testing.T) {
	peers := []TailnetPeer{
		{ID: "nA", HostName: "Studio", DNSName: "studio.tn.test", IPs: []string{"100.64.0.2", "fd7a:115c:a1e0::2"}},
		{ID: "nB", HostName: "laptop", DNSName: "laptop.tn.test", IPs: []string{"100.64.0.3"}},
		{ID: "nC", HostName: "laptop", DNSName: "laptop-1.tn.test", IPs: []string{"100.64.0.4"}},
	}
	for name, want := range map[string]string{
		"nA": "nA", "studio": "nA", "STUDIO": "nA", "studio.tn.test.": "nA", "100.64.0.2": "nA",
		"fd7a:115c:a1e0::2": "nA", "laptop.tn.test": "nB", "laptop-1": "nC", " 100.64.0.4 ": "nC",
	} {
		p, err := FindPeer(peers, name)
		if err != nil || p.ID != want {
			t.Errorf("FindPeer(%q) = %s, %v; want %s", name, p.ID, err, want)
		}
	}
	for name, code := range map[string]string{"": "peer_unknown", "nowhere": "peer_unknown", "100.64.0.9": "peer_unknown", "laptop": "peer_ambiguous"} {
		_, err := FindPeer(peers, name)
		var pe *PeerError
		if !errors.As(err, &pe) || pe.Code != code {
			t.Errorf("FindPeer(%q) error %v; want %s", name, err, code)
		}
	}
}

func TestClearTailscaleEnv(t *testing.T) {
	for _, k := range TailscaleEnv {
		t.Setenv(k, "tskey-from-env")
	}
	ClearTailscaleEnv()
	for _, k := range TailscaleEnv {
		if v, ok := lookupEnv(k); ok {
			t.Errorf("%s still set: %q", k, v)
		}
	}
}

func lookupEnv(k string) (string, bool) { return os.LookupEnv(k) }
