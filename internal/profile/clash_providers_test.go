package profile

import (
	"slices"
	"strings"
	"testing"
)

func TestClashProviders(t *testing.T) {
	body := []byte(`
proxy-providers:
  a:
    type: http
    url: https://sub.example.com/a?token=t
    interval: 86400
    filter: "HK` + "`" + `JP"
    exclude-filter: "(?!x)y"
    exclude-type: "ss"
    header: {User-Agent: [clash.meta]}
    override:
      skip-cert-verify: true
      proxy-name: [{pattern: "^\\[(.+)\\]", target: "$1 "}]
      additional-suffix: " (A)"
  b: {url: "https://sub.example.com/b", interval: "90"}
  c: {type: inline, payload: []}
  d: {type: http, url: "ftp://sub.example.com/d"}
proxy-groups:
  - {name: Proxy, type: url-test, use: [a, b, c]}
`)
	p, warns, err := ClashForImport(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Subscriptions) != 2 {
		t.Fatalf("subscriptions: %+v", p.Subscriptions)
	}
	a, b := p.Subscriptions[0], p.Subscriptions[1]
	if a.Name != "a" || a.Interval != "24h" || a.Filter != "(?:HK)|(?:JP)" || a.Exclude != "" ||
		!slices.Equal(a.Rename, []RenameRule{{Pattern: `^\[(.+)\]`, Replace: "$1 "}, {Pattern: "$", Replace: " (A)"}}) {
		t.Fatalf("a: %+v", a)
	}
	if a.UserAgent != "clash.meta" {
		t.Fatalf("a's User-Agent: %q", a.UserAgent)
	}
	if b.Name != "b" || b.Interval != "90s" || b.UserAgent != "" {
		t.Fatalf("b: %+v", b)
	}
	if g := p.Groups[0]; !slices.Equal(g.Use, []string{"a", "b"}) {
		t.Fatalf("group: %+v", g)
	}
	var got []string
	for _, w := range warns {
		got = append(got, w.Item+": "+w.Reason)
	}
	for _, want := range []string{
		"proxy-provider a: exclude-filter not imported",
		"proxy-provider a: exclude-type is not imported",
		"proxy-provider a: override skip-cert-verify is not imported",
		"proxy-provider c: inline providers",
		"proxy-provider d: no http or https url",
		`group Proxy: proxy-provider "c" dropped`,
	} {
		if !slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, want) }) {
			t.Errorf("no warning %q in %q", want, got)
		}
	}
	for _, w := range got {
		if strings.Contains(w, "token=") {
			t.Errorf("a warning shows the URL: %s", w)
		}
	}
	// A suffix with a $ stays literal.
	if r, _ := clashOverride(map[string]any{"additional-prefix": "$1 "}); r[0].Replace != "$$1 " {
		t.Errorf("prefix: %+v", r)
	}
}

func TestClashProxyServerNameserver(t *testing.T) {
	body := []byte(`
proxies:
  - {name: HK, type: ss, server: hk.example.com, port: 8388, cipher: aes-128-gcm, password: x}
dns:
  proxy-server-nameserver: ["https://doh.pub/dns-query#h3=true", "dhcp://en0", "223.5.5.5"]
`)
	imported, warns, err := ClashForImport(body)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(imported.DNS.ProxyServer, []string{"https://doh.pub/dns-query", "223.5.5.5"}) {
		t.Fatalf("proxy_server: %v", imported.DNS.ProxyServer)
	}
	var got []string
	for _, w := range warns {
		got = append(got, w.Item+": "+w.Reason)
	}
	if !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "dhcp://en0") }) ||
		!slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "options after #") }) {
		t.Fatalf("warnings: %q", got)
	}
	// A setting of this computer: kept unless taken, listed either way.
	current := Default()
	p, settings := ImportLocal(current, imported, nil)
	if len(p.DNS.ProxyServer) != 0 || !slices.ContainsFunc(settings, func(s LocalSetting) bool {
		return s.Key == LocalDNSProxyServer && !s.Overridden && s.Current == "" && s.Imported != ""
	}) {
		t.Fatalf("kept: %v %+v", p.DNS.ProxyServer, settings)
	}
	p, _ = ImportLocal(current, imported, []string{LocalDNSProxyServer})
	if !slices.Equal(p.DNS.ProxyServer, imported.DNS.ProxyServer) {
		t.Fatalf("taken: %v", p.DNS.ProxyServer)
	}
	if _, err := p.Resolve(nil); err != nil {
		t.Fatal(err)
	}
}

// A provider's header User-Agent, else the config's global-ua, becomes the
// subscription's; other headers and a User-Agent that cannot be sent are
// reported.
func TestClashProvidersUserAgent(t *testing.T) {
	body := []byte(`
global-ua: clash-verge/v2.6.0
proxy-providers:
  own:
    url: https://sub.example.com/own
    header: {user-agent: [mihomo/1.19, other], Authorization: [Bearer x], Accept: [text/yaml]}
  plain: {url: "https://sub.example.com/plain"}
  broken:
    url: https://sub.example.com/broken
    header: {User-Agent: ["a\nb"]}
proxy-groups:
  - {name: Proxy, type: select, use: [own, plain, broken]}
`)
	p, warns, err := ClashForImport(body)
	if err != nil {
		t.Fatal(err)
	}
	ua := map[string]string{}
	for _, s := range p.Subscriptions {
		ua[s.Name] = s.UserAgent
	}
	if ua["own"] != "mihomo/1.19" || ua["plain"] != "clash-verge/v2.6.0" || ua["broken"] != "" {
		t.Fatalf("user agents: %v", ua)
	}
	var got []string
	for _, w := range warns {
		got = append(got, w.Item+": "+w.Reason)
	}
	all := strings.Join(got, "\n")
	for _, want := range []string{
		"proxy-provider own: request headers other than User-Agent are not imported: Accept, Authorization",
		"proxy-provider broken: user agent has a control character",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in:\n%s", want, all)
		}
	}
	if strings.Contains(all, "global-ua") {
		t.Errorf("global-ua reported as not imported:\n%s", all)
	}
	// The profile it makes resolves: the User-Agents can be sent.
	p.Mode = ModeRule
	if _, err := p.Resolve(nil); err != nil {
		t.Fatal(err)
	}
	p.Subscriptions[0].UserAgent = "x\ry"
	if _, err := p.Resolve(nil); err == nil || !strings.Contains(err.Error(), "control character") {
		t.Fatalf("a User-Agent with a line break resolved: %v", err)
	}
}
