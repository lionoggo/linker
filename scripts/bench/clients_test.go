//go:build linux

package main

import "testing"

// The sing-box variants take exactly one thing out of Linker's config.
func TestSingboxVariants(t *testing.T) {
	compiled := []byte(`{"route":{"find_process":true,"final":"Proxy","rules":[{"action":"sniff"},{"action":"hijack-dns","protocol":"dns"},{"action":"route","ip_cidr":"192.168.0.0/16","outbound":"DIRECT"}]},"outbounds":[{"type":"direct","tag":"DIRECT"}]}`)
	for _, tc := range []struct {
		variant    string
		fp, sniff  bool
		otherRules int
	}{
		{"sing-box", true, true, 2},
		{"sing-box-nofp", false, true, 2},
		{"sing-box-nosniff", true, false, 2},
		{"sing-box-bare", false, false, 2},
	} {
		e := &env{singbox: map[string][]byte{"small-ss": compiled}}
		c := newCore(e, tc.variant).(*singboxCore)
		c.dir = t.TempDir()
		if err := c.prepare(profileSpec{proto: "ss"}); err != nil {
			t.Fatal(err)
		}
		route := c.cfg["route"].(map[string]any)
		_, fp := route["find_process"]
		sniff, other := false, 0
		for _, r := range route["rules"].([]any) {
			if r.(map[string]any)["action"] == "sniff" {
				sniff = true
			} else {
				other++
			}
		}
		if fp != tc.fp || sniff != tc.sniff || other != tc.otherRules || c.name() != tc.variant {
			t.Fatalf("%s: find_process %v, sniff %v, other rules %d", tc.variant, fp, sniff, other)
		}
	}
}

func TestMachineKind(t *testing.T) {
	got := machineKind("AMD EPYC 7763 64-Core Processor, 4 CPUs, 16 GiB, Linux 7.0.0-1024-azure")
	if got != "AMD EPYC 7763 64-Core Processor, 4 CPUs" {
		t.Fatal(got)
	}
}

// The variants download nothing of their own: they run the official sing-box.
func TestVariantsFetchTheOfficialSingBox(t *testing.T) {
	for _, c := range []string{"sing-box", "sing-box-nofp", "sing-box-nosniff", "sing-box-bare"} {
		if got := pinName(c); got != "sing-box" {
			t.Fatalf("%s fetches %s", c, got)
		}
	}
	if got := pinName("mihomo"); got != "mihomo" {
		t.Fatalf("mihomo fetches %s", got)
	}
}
