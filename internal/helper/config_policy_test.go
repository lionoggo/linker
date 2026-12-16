package helper

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/profile"
)

func TestHelperRejectsUnclassifiedCapabilitiesBeforeFileReads(t *testing.T) {
	for name, config := range map[string]string{
		"tor":                   `{"outbounds":[{"type":"tor","data_directory":"/outside"}]}`,
		"tailscale SSH":         `{"endpoints":[{"type":"tailscale","ssh":{"enabled":true}}]}`,
		"openconnect":           `{"outbounds":[{"type":"openconnect"}]}`,
		"service":               `{"services":[{"type":"ssmapi","cache_path":"/outside"}]}`,
		"ACME":                  `{"inbounds":[{"type":"http","tls":{"acme":{}}}]}`,
		"provider":              `{"certificate_providers":[{"type":"acme"}]}`,
		"certificate directory": `{"certificate":{"certificate_directory_path":["/outside"]}}`,
		"hosts DNS":             `{"dns":{"servers":[{"type":"hosts","path":["/outside"]}]}}`,
		"namespace":             `{"network_namespaces":[{"type":"default","path":"/outside"}]}`,
		"namespace reference":   `{"outbounds":[{"type":"direct","netns":"other"}]}`,
		"DHCP lease":            `{"route":{"dhcp_lease_files":["/outside"]}}`,
		"legacy database":       `{"route":{"geoip":{"path":"/outside"}}}`,
		"socket protect":        `{"outbounds":[{"type":"direct","protect_path":"/outside"}]}`,
		"system clock":          `{"ntp":{"enabled":true,"write_to_system":true}}`,
		"system proxy":          `{"inbounds":[{"type":"mixed","set_system_proxy":true}]}`,
		"unclassified type":     `{"outbounds":[{"type":"a-future-core-extension"}]}`,
		"multiple words":        `{"outbounds":[{"type":"direct block"}]}`,
		"unknown root":          `{"new_filesystem_feature":{"path":"/outside"}}`,
		"folded plugin key":     `{"outbounds":[{"type":"shadowsocks","plugin":"v2ray-plugin","plugin_optſ":"tls;cert=/outside"}]}`,
		"folded path key":       `{"outbounds":[{"type":"http","tls":{"CERTIFICATE_PATH":"/outside"}}]}`,
		"folded TLS key":        `{"outbounds":[{"type":"http","TLS":{"certificate_path":"/outside"}}]}`,
		"null object":           `null`,
		"indirect plugin file":  `{"outbounds":[{"type":"shadowsocks","plugin":"v2ray-plugin","plugin_opts":"tls;cert=/outside"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			reads := 0
			_, err := sanitizeConfig([]byte(config), t.TempDir(), -1, func(path string) (string, error) { reads++; return path, nil })
			if err == nil || reads != 0 {
				t.Fatalf("unsafe capability reached a file reader: err=%v reads=%d", err, reads)
			}
		})
	}
}

func TestHelperPluginOptionPolicyMatchesEscapedKeys(t *testing.T) {
	for _, text := range []string{`cert=/outside`, `ce\rt=/outside`, `tls;c\e\r\t=/outside`, `host=example;cert=x;cert=y`, `tls;cert`, `cert=`, `path=/;unknown=value`, `path=x\`, `=value`, `;tls`, `mode host=x`} {
		if err := validatePluginOptions("v2ray-plugin", text); err == nil {
			t.Fatal("accepted unsafe or malformed plugin options")
		}
	}
	for _, text := range []string{`tls;mode=websocket;host=example.test;path=/ws;mux=1`, `path=/ws\;cert=literal-data`, `host=a\=b;tls`, `certRaw=inline-public-certificate;tls`, `tls;host=example.test;`} {
		if err := validatePluginOptions("v2ray-plugin", text); err != nil {
			t.Fatal("rejected safe plugin options", err)
		}
	}
	if err := validatePluginOptions("v2ray-plugin", strings.Repeat("x", (64<<10)+1)); err == nil {
		t.Fatal("accepted unbounded options")
	}
	if err := validatePluginOptions("obfs-local", `obfs=tls;obfs-host=example.test`); err != nil {
		t.Fatal(err)
	}
	if err := validatePluginOptions("/outside/executable", ""); err == nil {
		t.Fatal("accepted executable plugin")
	}
}

func TestHelperDataMapsAreNotFileOptions(t *testing.T) {
	config := []byte(`{"outbounds":[{"type":"http","transport":{"type":"ws","headers":{"certificate_path":"/literal/header","plugin_opts":"cert=/literal","netns":"literal"}}}]}`)
	reads := 0
	out, err := sanitizeConfig(config, t.TempDir(), -1, func(path string) (string, error) { reads++; return path, nil })
	if err != nil || reads != 0 {
		t.Fatalf("HTTP header data treated as files: %v reads=%d", err, reads)
	}
	var cfg map[string]any
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatal(err)
	}
	headers := cfg["outbounds"].([]any)[0].(map[string]any)["transport"].(map[string]any)["headers"].(map[string]any)
	if headers["certificate_path"] != "/literal/header" {
		t.Fatal("changed HTTP data")
	}
}

func TestHelperConfigUnknownFieldsRejectedAtEveryObject(t *testing.T) {
	// Include nested array objects, recursive rules, and data objects in one
	// valid fixture. Mutate each options object in isolation, so a shallow
	// allow-list cannot pass this test by rejecting a different component.
	base := `{"certificate":{"certificate_path":["/not-opened"]},"inbounds":[{"type":"mixed","users":[{"username":"u","password":"p"}]}],"outbounds":[{"type":"vless","tls":{"ech":{"enabled":true},"utls":{"enabled":true},"reality":{"enabled":true}},"transport":{"type":"ws","headers":{"Host":"example.test"}}}],"route":{"rules":[{"type":"logical","rules":[{"domain":"example.test"}]}],"rule_set":[{"type":"inline","tag":"x","rules":[{"domain":"example.test"}]}]},"dns":{"servers":[{"type":"https","tls":{"enabled":true}}]},"endpoints":[{"type":"wireguard","peers":[{"address":"example.test"}]}],"experimental":{"cache_file":{"enabled":true},"clash_api":{"secret":"test"}}}`
	var original map[string]any
	if err := json.Unmarshal([]byte(base), &original); err != nil {
		t.Fatal(err)
	}
	var objects []map[string]any
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			objects = append(objects, v)
			for key, x := range v {
				if key != "headers" {
					walk(x)
				}
			}
		case []any:
			for _, x := range v {
				walk(x)
			}
		}
	}
	walk(original)
	if err := validateHelperConfig(original); err != nil {
		t.Fatal("invalid baseline", err)
	}
	for i, obj := range objects {
		obj["unreviewed_writer"] = "secret-value-must-not-be-logged"
		b, _ := json.Marshal(original)
		reads := 0
		_, err := sanitizeConfig(b, t.TempDir(), -1, func(p string) (string, error) { reads++; return p, nil })
		if err == nil || reads != 0 {
			t.Fatalf("object %d: unknown field reached file I/O: %v reads=%d", i, err, reads)
		}
		if strings.Contains(err.Error(), "secret-value") {
			t.Fatal("policy error leaked a value")
		}
		delete(obj, "unreviewed_writer")
	}
}

func TestHelperConfigDependencyPin(t *testing.T) {
	b, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "github.com/sagernet/sing-box" {
			found = true
			if fields[1] != helperConfigVersion {
				t.Fatal("sing-box changed: review Helper config capabilities before updating the policy pin")
			}
		}
	}
	if !found {
		t.Fatal("pinned dependency missing")
	}

}

func TestHelperConfigCompilerGoldens(t *testing.T) {
	for _, name := range []string{"desktop", "desktop-lan", "tun", "tun-ipv4", "gateway"} {
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile("../compile/testdata/golden/" + name + ".json")
			if err != nil {
				t.Fatal(err)
			}
			var cfg map[string]any
			if err = json.Unmarshal(b, &cfg); err != nil {
				t.Fatal(err)
			}
			if err = validateHelperConfig(cfg); err != nil {
				t.Fatal("compiler config rejected", err)
			}
		})
	}
}

func TestHelperConfigExternalTailscale(t *testing.T) {
	for _, tc := range []struct {
		name string
		dns  string
	}{
		{"policy", `
  direct: [9.9.9.9]
  policy: [{match: tail.example, server: 'udp://100.100.100.100'}]`},
		{"primary", `
  direct: ['tcp://100.100.100.100:5353']
  remote: ['https://dns.example/dns-query']
  policy: [{match: tail.example, server: remote}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := profile.Parse([]byte("mode: rule\ntun: true\ntun_preserve_tailscale: true\ndns:" + tc.dns + `
rules:
  - NOT,((IP-CIDR,10.0.0.0/8,no-resolve)),DIRECT
  - MATCH,DIRECT
`))
			if err != nil {
				t.Fatal(err)
			}
			resolved, err := p.Resolve(nil)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := compile.SingBox(resolved, compile.Options{Platform: compile.PlatformDarwin})
			if err != nil {
				t.Fatal(err)
			}
			b, err := sanitizeConfig(cfg.JSON(), t.TempDir(), -1, func(p string) (string, error) {
				t.Fatal("external Tailscale configuration should not request a file input")
				return p, nil
			})
			if err != nil {
				t.Fatal("compiled external Tailscale configuration rejected:", err)
			}
			var cleaned map[string]any
			if err := json.Unmarshal(b, &cleaned); err != nil {
				t.Fatal(err)
			}
			seenDNS, seenPolicy := false, false
			for _, raw := range cleaned["dns"].(map[string]any)["servers"].([]any) {
				server := raw.(map[string]any)
				seenDNS = seenDNS || server["type"] == compile.TypeTailscaleDNS
			}
			for _, raw := range cleaned["outbounds"].([]any) {
				outbound := raw.(map[string]any)
				seenPolicy = seenPolicy || (outbound["type"] == compile.TypeTailscaleDirect && outbound["resolve"] == compile.TailscaleResolvePolicy)
			}
			if !seenDNS || !seenPolicy {
				t.Fatalf("protected DNS and deferred DIRECT policy must survive sanitization: %v / %v", seenDNS, seenPolicy)
			}
			if tc.name == "primary" {
				route := cleaned["route"].(map[string]any)
				assertCacheBypass := func(raw any) {
					t.Helper()
					d, ok := raw.(map[string]any)
					if !ok || d["disable_cache"] != true || d["disable_optimistic_cache"] != true {
						t.Fatal("protected primary resolver lost its cache-bypass options")
					}
				}
				assertCacheBypass(route["default_domain_resolver"])
				for _, raw := range cleaned["dns"].(map[string]any)["servers"].([]any) {
					if server := raw.(map[string]any); server["tag"] == compile.TagDNSRemote {
						assertCacheBypass(server["domain_resolver"])
					}
				}
			}
		})
	}
}

func TestHelperConfigExternalTailscaleRejectsUnreviewedFields(t *testing.T) {
	for name, config := range map[string]string{
		"outbound dialer":    `{"outbounds":[{"type":"linker-tailscale-direct","detour":"unreviewed"}]}`,
		"outbound input":     `{"outbounds":[{"type":"linker-tailscale-direct","certificate_path":"/not-opened"}]}`,
		"DNS dialer":         `{"dns":{"servers":[{"type":"linker-tailscale-dns","detour":"unreviewed"}]}}`,
		"DNS input":          `{"dns":{"servers":[{"type":"linker-tailscale-dns","path":"/not-opened"}]}}`,
		"resolver object":    `{"dns":{"servers":[{"type":"https","domain_resolver":{"server":"dns","path":"/not-opened"}}]}}`,
		"resolver array":     `{"dns":{"servers":[{"type":"https","domain_resolver":["dns"]}]}}`,
		"cache option shape": `{"route":{"default_domain_resolver":{"server":"dns","disable_cache":{"path":"/not-opened"}}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := sanitizeConfig([]byte(config), t.TempDir(), -1, func(p string) (string, error) {
				t.Fatal("unreviewed config reached the input reader")
				return p, nil
			})
			if err == nil {
				t.Fatal("accepted an unreviewed config field or shape")
			}
		})
	}
}

func TestHelperConfigMalformedShapes(t *testing.T) {
	for _, cfg := range []string{
		`{"inbounds":{}}`, `{"outbounds":[null]}`, `{"route":{"rules":[{"domain":{"acme":{}}}]}}`,
		`{"outbounds":[{"type":"http","tls":null}]}`, `{"dns":{"servers":[{"type":"https","tls":{"acme":{}}}]}}`,
		`{"log":{"LEVEL":"info"}}`, `{"experimental":{"v2ray_api":{"listen":"127.0.0.1:1"}}}`,
		`{"outbounds":[{"type":"shadowsocks","plugin":true}]}`, `{"route":{"rules":[{"domain":[{"acme":{}}]}]}}`,
	} {
		reads := 0
		if _, err := sanitizeConfig([]byte(cfg), t.TempDir(), -1, func(p string) (string, error) { reads++; return p, nil }); err == nil || reads != 0 {
			t.Fatalf("malformed config allowed or opened input: %v reads=%d", err, reads)
		}
	}
}

func TestHelperRemoteRuleSetInputIsAuthorized(t *testing.T) {
	reads := 0
	b, err := sanitizeConfig([]byte(`{"route":{"rule_set":[{"type":"remote","tag":"x","url":"https://example.test/rules.srs","initial_path":"/input/rules.srs"}]}}`), t.TempDir(), -1, func(p string) (string, error) { reads++; return "/private/copy.srs", nil })
	if err != nil || reads != 1 || !strings.Contains(string(b), "/private/copy.srs") {
		t.Fatalf("remote initial input bypassed authorization: %v reads=%d", err, reads)
	}
}

func TestHelperConfigNestingBound(t *testing.T) {
	var rule any = map[string]any{"domain": "example.test"}
	for i := 0; i < 100; i++ {
		rule = map[string]any{"type": "logical", "rules": []any{rule}}
	}
	b, _ := json.Marshal(map[string]any{"route": map[string]any{"rules": []any{rule}}})
	if _, err := sanitizeConfig(b, t.TempDir(), -1, func(p string) (string, error) { t.Fatal("input reader called"); return p, nil }); err == nil {
		t.Fatal("unbounded recursive config accepted")
	}
}

type policyCore struct {
	fakeCore
	calls int
}

func (f *policyCore) Check([]byte) error { f.calls++; return nil }
func (f *policyCore) Start([]byte) error { f.calls++; return nil }
func TestHelperConfigCheckAndStartBothEnforcePolicy(t *testing.T) {
	c := &policyCore{}
	f := &filtered{Core: c, home: t.TempDir(), dir: t.TempDir(), flush: func() {}}
	unsafe := []byte(`{"outbounds":[{"type":"http","tls":{"acme":{"data_directory":"/outside"}}}]}`)
	if err := f.Check(unsafe); err == nil {
		t.Fatal("Check bypassed policy")
	}
	if err := f.Start(unsafe); err == nil {
		t.Fatal("Start bypassed policy")
	}
	if c.calls != 0 {
		t.Fatal("unsafe config reached core")
	}
}

// Keep the isolated end-to-end server within the same reviewed subset; a
// rejected test server would turn TUN capture failures into misleading noise.
func TestHelperConfigTUNAcceptanceServer(t *testing.T) {
	b, err := os.ReadFile("../../scripts/tun-e2e/ss-server.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sanitizeConfig(b, t.TempDir(), -1, func(p string) (string, error) { t.Fatal("acceptance server requested a file"); return p, nil }); err != nil {
		t.Fatal(err)
	}
}
