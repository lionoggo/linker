package helper

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/compile"
)

// ownLookupsConfig is an enhanced-mode config with the built-in tailnet and
// a direct resolver, and no DNS listener (so a test never touches the host's
// DNS settings).
const ownLookupsConfig = `{"endpoints":[{"type":"tailscale","tag":"TAILNET"}],` +
	`"inbounds":[{"type":"tun","tag":"tun-in","address":["172.19.0.1/30","fdfe:dcba:9876::1/126"]}],` +
	`"dns":{"servers":[{"type":"dhcp","tag":"dns-direct"},{"type":"fakeip","tag":"dns-fake"}],` +
	`"rules":[{"query_type":["A","AAAA"],"server":"dns-fake"}]}}`

func ownRules(t *testing.T, cfg map[string]any) []any {
	t.Helper()
	dns, _ := cfg["dns"].(map[string]any)
	rules, _ := dns["rules"].([]any)
	return rules
}

func TestInjectOwnDNSRuleIsFirstAndDirect(t *testing.T) {
	var cfg map[string]any
	if err := json.Unmarshal([]byte(ownLookupsConfig), &cfg); err != nil {
		t.Fatal(err)
	}
	injectOwnDNSRule(cfg, []string{"/Library/PrivilegedHelperTools/dev.linker.helper"})
	rules := ownRules(t, cfg)
	if len(rules) != 2 {
		t.Fatalf("rules: %v", rules)
	}
	first, _ := rules[0].(map[string]any)
	if first["server"] != compile.TagDNSDirect {
		t.Fatalf("first rule: %v", first)
	}
	paths, _ := first["process_path"].([]any)
	if len(paths) != 1 || paths[0] != "/Library/PrivilegedHelperTools/dev.linker.helper" {
		t.Fatalf("process_path: %v", first)
	}
	if _, ok := first["query_type"]; ok {
		t.Fatalf("the rule limits query types: %v", first)
	}
	if second, _ := rules[1].(map[string]any); second["server"] != compile.TagDNSFake {
		t.Fatalf("the profile's rules moved: %v", rules)
	}
	if err := validateHelperConfig(cfg); err != nil {
		t.Fatalf("the injected rule is outside the policy: %v", err)
	}
	// Idempotent: a config that already has it is left alone.
	injectOwnDNSRule(cfg, []string{"/Library/PrivilegedHelperTools/dev.linker.helper"})
	if got := ownRules(t, cfg); len(got) != 2 {
		t.Fatalf("injected twice: %v", got)
	}
}

func TestInjectOwnDNSRuleNeedsTailnetTUNAndDirect(t *testing.T) {
	for name, config := range map[string]string{
		"no tailnet":    strings.Replace(ownLookupsConfig, `{"type":"tailscale","tag":"TAILNET"}`, "", 1),
		"no TUN":        strings.Replace(ownLookupsConfig, `{"type":"tun","tag":"tun-in","address":["172.19.0.1/30","fdfe:dcba:9876::1/126"]}`, `{"type":"mixed","tag":"mixed-in"}`, 1),
		"no dns-direct": strings.Replace(ownLookupsConfig, `{"type":"dhcp","tag":"dns-direct"},`, "", 1),
	} {
		t.Run(name, func(t *testing.T) {
			var cfg map[string]any
			if err := json.Unmarshal([]byte(config), &cfg); err != nil {
				t.Fatal(err)
			}
			before, _ := json.Marshal(cfg)
			injectOwnDNSRule(cfg, []string{"/linker"})
			after, _ := json.Marshal(cfg)
			if string(before) != string(after) {
				t.Fatalf("config changed:\n%s\n%s", before, after)
			}
		})
	}
	// No rules at all: the list is created.
	var cfg map[string]any
	if err := json.Unmarshal([]byte(`{"endpoints":[{"type":"tailscale","tag":"TAILNET"}],"inbounds":[{"type":"tun","tag":"tun-in","address":["172.19.0.1/30"]}],"dns":{"servers":[{"type":"dhcp","tag":"dns-direct"}]}}`), &cfg); err != nil {
		t.Fatal(err)
	}
	injectOwnDNSRule(cfg, []string{"/linker"})
	if got := ownRules(t, cfg); len(got) != 1 {
		t.Fatalf("rules: %v", got)
	}
	// No paths: nothing to match.
	var plain map[string]any
	if err := json.Unmarshal([]byte(ownLookupsConfig), &plain); err != nil {
		t.Fatal(err)
	}
	injectOwnDNSRule(plain, nil)
	if got := ownRules(t, plain); len(got) != 1 {
		t.Fatalf("rules without a path: %v", got)
	}
}

func TestOwnPaths(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	paths := ownPaths()
	if len(paths) == 0 || paths[0] != exe {
		t.Fatalf("paths: %v", paths)
	}
	seen := map[string]bool{}
	for _, p := range paths {
		if seen[p] {
			t.Fatalf("duplicate path %q in %v", p, paths)
		}
		seen[p] = true
	}
}

func TestOwnDNSTarget(t *testing.T) {
	for name, tc := range map[string]struct{ config, want string }{
		"no DNS listener": {ownLookupsConfig, "172.19.0.2:53"},
		"loopback listener": {strings.Replace(ownLookupsConfig,
			`"inbounds":[{"type":"tun","tag":"tun-in","address":["172.19.0.1/30","fdfe:dcba:9876::1/126"]}]`,
			`"inbounds":[{"type":"tun","tag":"tun-in","address":["172.19.0.1/30"]},{"type":"direct","tag":"dns-in","listen":"127.0.0.1","listen_port":53,"network":"udp"}]`, 1), "127.0.0.1:53"},
		"no tailnet":    {strings.Replace(ownLookupsConfig, `{"type":"tailscale","tag":"TAILNET"}`, "", 1), ""},
		"no TUN":        {strings.Replace(ownLookupsConfig, `{"type":"tun","tag":"tun-in","address":["172.19.0.1/30","fdfe:dcba:9876::1/126"]}`, `{"type":"mixed","tag":"mixed-in"}`, 1), ""},
		"no dns-direct": {strings.Replace(ownLookupsConfig, `{"type":"dhcp","tag":"dns-direct"},`, "", 1), ""},
		"not a config":  {`{`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := ownDNSTarget([]byte(tc.config)); got != tc.want {
				t.Fatalf("target %q, want %q", got, tc.want)
			}
		})
	}
}

func TestOwnDNSDialUsesThePinnedTarget(t *testing.T) {
	own := newOwnDNS()
	var got []string
	own.dial = func(_ context.Context, network, address string) (net.Conn, error) {
		got = append(got, network+" "+address)
		return nil, nil
	}
	if _, err := own.dialContext(context.Background(), "udp", "127.0.0.53:53"); err != nil {
		t.Fatal(err)
	}
	own.set("172.19.0.2:53")
	if _, err := own.dialContext(context.Background(), "udp", "127.0.0.53:53"); err != nil {
		t.Fatal(err)
	}
	own.restore("")
	if _, err := own.dialContext(context.Background(), "tcp", "127.0.0.53:53"); err != nil {
		t.Fatal(err)
	}
	want := []string{"udp 127.0.0.53:53", "udp 172.19.0.2:53", "tcp 127.0.0.53:53"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("dials %v, want %v", got, want)
	}
}

func TestPinResolverFollowsThePin(t *testing.T) {
	own := newOwnDNS()
	pinResolver(nil, own) // must not panic or change anything
	r := &net.Resolver{}
	pinResolver(r, own)
	// The system's resolver (split DNS on macOS) until a target is pinned.
	if r.PreferGo || r.Dial == nil {
		t.Fatalf("resolver before a pin: %+v", r)
	}
	own.set("172.19.0.2:53")
	if !r.PreferGo {
		t.Fatal("pinned, but not the Go resolver")
	}
	own.restore("")
	if r.PreferGo {
		t.Fatal("still the Go resolver after the pin ended")
	}
}

func TestOwnPinFollowsTheRunningCore(t *testing.T) {
	dir := t.TempDir()
	prepare := func(_ context.Context, b []byte) (preparedConfig, error) { return preparedConfig{data: b}, nil }
	own := newOwnDNS()
	f := &filtered{Core: &fakeCore{}, home: dir, dir: dir, flush: func() {}, prepare: prepare, own: own}
	if err := f.Start([]byte(ownLookupsConfig)); err != nil {
		t.Fatal(err)
	}
	if got := own.current(); got != "172.19.0.2:53" {
		t.Fatalf("pinned to %q", got)
	}
	if err := f.Stop(); err != nil {
		t.Fatal(err)
	}
	if got := own.current(); got != "" {
		t.Fatalf("still pinned to %q after Stop", got)
	}
	// A config without a tailnet never pins.
	if err := f.Start([]byte(`{"inbounds":[{"type":"mixed","tag":"m"}]}`)); err != nil {
		t.Fatal(err)
	}
	if got := own.current(); got != "" {
		t.Fatalf("pinned to %q for a config without a tailnet", got)
	}
	_ = f.Stop()

	// A failed start restores what the previous core had: its own target
	// while it keeps running, none when nothing runs.
	own.set("127.0.0.1:53")
	kept := &filtered{Core: &reloadFailCore{}, home: dir, dir: dir, flush: func() {}, prepare: prepare, own: own}
	if err := kept.Start([]byte(ownLookupsConfig)); err == nil {
		t.Fatal("the reload was accepted")
	}
	if got := own.current(); got != "127.0.0.1:53" {
		t.Fatalf("after a failed reload the pin is %q", got)
	}
	lost := &filtered{Core: &losingReloadCore{}, home: dir, dir: dir, flush: func() {}, prepare: prepare, own: own}
	if err := lost.Start([]byte(ownLookupsConfig)); err == nil {
		t.Fatal("the start was accepted")
	}
	if got := own.current(); got != "" {
		t.Fatalf("after a failed start the pin is %q", got)
	}
}

func TestSanitizeInjectsTheOwnLookupRule(t *testing.T) {
	dir := t.TempDir()
	b, err := sanitizeConfig([]byte(ownLookupsConfig), dir, -1, func(p string) (string, error) { return p, nil })
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	rules := ownRules(t, cfg)
	first, _ := rules[0].(map[string]any)
	if first["server"] != compile.TagDNSDirect {
		t.Fatalf("first rule: %v", rules)
	}
	paths, _ := first["process_path"].([]any)
	exe, _ := os.Executable()
	found := false
	for _, p := range paths {
		if p == exe {
			found = true
		}
	}
	if !found {
		t.Fatalf("process_path %v does not name this binary %q", paths, exe)
	}
}
