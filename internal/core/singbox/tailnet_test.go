package singbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/compile"
)

// richTailnet uses every tailscale field and every place the tailnet name
// can go: rules, a select group, via for a node and for a named resolver.
const richTailnet = `
mode: rule
listen: 127.0.0.1:17890
browser_listen: 127.0.0.1:17891
dns:
  remote: ["https://dns.google/dns-query"]
  servers:
    - {name: corp, url: "https://100.100.1.1/dns-query", via: TAILNET}
  policy:
    - {match: corp.example, resolver: corp}
proxies:
  - uri: "trojan://pw@a.example.com:443#A"
groups:
  - {name: Proxy, type: select, proxies: [A, TAILNET]}
via:
  A: TAILNET
tailscale:
  control_url: https://hs.example.com
  hostname: linker-test
  ephemeral: true
  accept_routes: true
  accept_search_domain: true
  exit_node: nas
  exit_node_allow_lan_access: true
  advertise_routes: [192.168.77.0/24]
  advertise_tags: ["tag:linker"]
  allow_local_ports: [8080]
rules:
  - IP-CIDR,10.0.0.0/8,TAILNET
  - DOMAIN-SUFFIX,corp.example,TAILNET
  - MATCH,Proxy
`

func tailnetOpts(t *testing.T) compile.Options {
	return compile.Options{
		Controller: "127.0.0.1:19190", Secret: "s",
		Tailnet: compile.TailnetOptions{StateDir: t.TempDir(), TaildropDir: t.TempDir(), AuthKey: "tskey-test", ReservedPorts: []int{19090}},
	}
}

// TestCheckTailnetProfiles runs the compiler's tailscale output through the
// embedded sing-box: normal, enhanced, global and direct mode, and an exit
// node profile. Checking builds the endpoint without starting it: no
// network, nothing written outside the temp folders.
func TestCheckTailnetProfiles(t *testing.T) {
	c := New()
	cases := map[string]string{
		"rich":      richTailnet,
		"enhanced":  strings.Replace(richTailnet, "mode: rule", "mode: rule\ntun: true", 1),
		"global":    "mode: global\nglobal: TAILNET\ntailscale: {exit_node: nas}\n",
		"direct":    "mode: direct\ntailscale: {}\n",
		"exit node": "mode: rule\ntailscale: {advertise_exit_node: true}\nrules: [\"MATCH,DIRECT\"]\n",
	}
	for name, y := range cases {
		t.Run(name, func(t *testing.T) {
			opt := tailnetOpts(t)
			if name == "enhanced" {
				opt.Platform = runtime.GOOS
				opt.TUNDNS = "127.0.0.1:53"
			}
			cfg := compileProfile(t, y, opt)
			if err := c.Check(cfg); err != nil {
				t.Fatalf("core refused the tailnet config: %v\n%s", err, cfg)
			}
		})
	}
}

// TestTailnetConfigRunsOnOfficialSingBox: the tailscale objects use only
// official sing-box options, no Linker type, so the same JSON works on an
// official sing-box 1.14.6 build.
func TestTailnetConfigOfficialOnly(t *testing.T) {
	cfg := compileProfile(t, richTailnet, tailnetOpts(t))
	var m struct {
		Endpoints []map[string]any `json:"endpoints"`
		DNS       struct {
			Servers []map[string]any `json:"servers"`
		} `json:"dns"`
	}
	if err := json.Unmarshal(cfg, &m); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, e := range m.Endpoints {
		if e["type"] == "tailscale" {
			found = true
			for k := range e {
				if strings.HasPrefix(k, "linker") {
					t.Fatalf("Linker field %q in the endpoint", k)
				}
			}
		}
	}
	if !found {
		t.Fatal("no tailscale endpoint")
	}
	for _, s := range m.DNS.Servers {
		if s["tag"] == compile.TagDNSTailnet && s["type"] != "tailscale" {
			t.Fatalf("tailnet DNS server %v", s)
		}
	}
	// Checking must not have created anything in the working directory
	// (upstream's default Taildrop folder is relative).
	if _, err := os.Stat(filepath.Join(".", "Taildrop")); err == nil {
		t.Fatal("a Taildrop folder appeared in the working directory")
	}
}
