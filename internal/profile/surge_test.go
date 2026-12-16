package profile

import (
	"os"
	"strings"
	"testing"
)

func TestSurgeFixtures(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		nodes, groups, rules int
	}{{"complete", 14, 4, 6}, {"unsupported", 1, 0, 1}, {"external", 0, 1, 2}} {
		t.Run(tc.name, func(t *testing.T) {
			b, err := os.ReadFile("testdata/surge/" + tc.name + ".conf")
			if err != nil {
				t.Fatal(err)
			}
			p, w, err := FromSurge(b)
			if err != nil {
				t.Fatal(err)
			}
			if len(p.Proxies) != tc.nodes || len(p.Groups) != tc.groups || len(p.Rules) != tc.rules {
				t.Fatalf("counts %d/%d/%d", len(p.Proxies), len(p.Groups), len(p.Rules))
			}
			if _, err := p.Resolve(nil); err != nil {
				t.Fatal(err)
			}
			if tc.name == "complete" {
				if p.Via["CHAIN"] != "SO" || len(p.DNS.Hosts) != 1 || len(p.DNS.Policy) != 1 || p.Groups[3].Type != GroupLoadBalance || len(p.RuleSets) != 2 {
					t.Fatal("lost supported settings")
				}
			}
			if tc.name == "unsupported" {
				if len(w) != 9 {
					t.Fatalf("warnings count %d", len(w))
				}
				for _, v := range w {
					if strings.Contains(v.Item+v.Reason, "fixture-") || strings.Contains(v.Item+v.Reason, "https://") {
						t.Fatal("sensitive value in diagnostic")
					}
				}
			}
			if tc.name == "external" {
				if len(p.Subscriptions) != 1 || p.Groups[0].Use[0] != p.Subscriptions[0].Name || p.Subscriptions[0].Interval != "1h0m0s" {
					t.Fatal("lost external subscription")
				}
			}
		})
	}
}
func TestSurgeBadInput(t *testing.T) {
	for _, s := range []string{"not a config", "[Proxy\nA=x", "[Proxy]\nA=ss,host,invalid", "[Proxy]\nA=http,host,1, password=\"oops"} {
		if _, _, err := FromSurge([]byte(s)); err == nil {
			t.Fatal("accepted invalid input")
		}
	}
}

func TestSurgeSubscriptionIntervalBeforePath(t *testing.T) {
	p, _, err := FromSurge([]byte("[Proxy Group]\nRemote = select, update-interval=3600, policy-path=https://example.invalid/list\n[Rule]\nFINAL,Remote\n"))
	if err != nil || len(p.Subscriptions) != 1 || p.Subscriptions[0].Interval != "1h0m0s" {
		t.Fatal("subscription interval depends on parameter order")
	}
}

func TestSurgeIncludeAllProxies(t *testing.T) {
	for _, tc := range []struct {
		value      string
		includeAll bool
	}{{"0", false}, {"1", true}, {"false", false}, {"true", true}} {
		t.Run(tc.value, func(t *testing.T) {
			p, warnings, err := FromSurge([]byte("[Proxy]\nExample = http, example.invalid, 8080\n" +
				"[Proxy Group]\nRoute = select, DIRECT, include-all-proxies=" + tc.value + "\n[Rule]\nFINAL,Route\n"))
			if err != nil {
				t.Fatal(err)
			}
			if len(warnings) != 0 || len(p.Groups) != 1 || p.Groups[0].IncludeAll != tc.includeAll {
				t.Fatalf("wanted include-all-proxies=%t, got groups %+v, warnings %+v", tc.includeAll, p.Groups, warnings)
			}
		})
	}
}
