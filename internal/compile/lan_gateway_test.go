package compile

import (
	"encoding/json"
	"net/netip"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/profile"
)

func TestLANGateway(t *testing.T) {
	p, err := profile.Parse([]byte(base + "tun: true\nrules:\n  - MATCH,Proxy\n"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	gw := &LANGateway{DNS: []netip.Addr{netip.MustParseAddr("192.168.1.20")}, TUNName: "Linker"}
	res, err := SingBox(r, Options{LANGateway: gw})
	if err != nil {
		t.Fatal(err)
	}
	cfg := res.JSON()
	if !HasLANGateway(cfg) {
		t.Fatal("no LAN DNS")
	}
	ins := compact(res.Config["inbounds"])
	for _, want := range []string{`{"listen":"192.168.1.20","listen_port":53,"tag":"lan-dns-0","type":"direct"}`, `"interface_name":"Linker"`} {
		if !strings.Contains(ins, want) {
			t.Errorf("inbounds lack %s: %s", want, ins)
		}
	}
	rs := rules(res.Config)
	// Right after sniffing and the computer's own DNS: the private-source
	// gate, then the devices' DNS. The gate is a logical rule: in a plain
	// rule invert negates every condition together, and refused all
	// connections on the other inbounds, the proxy port included (#367).
	nets := `["10.0.0.0/8","172.16.0.0/12","192.168.0.0/16","100.64.0.0/10","169.254.0.0/16","127.0.0.0/8","fc00::/7","fe80::/10","::1/128"]`
	gate := `{"action":"reject","mode":"and","rules":[{"inbound":["tun-in","lan-dns-0"]},{"invert":true,"source_ip_cidr":` + nets + `}],"type":"logical"}`
	at := -1
	for i, rule := range rs {
		if rule["action"] == "reject" {
			if rule["invert"] != nil {
				t.Fatalf("a reject rule inverts all its conditions: %v", rule)
			}
			if compact(rule) == gate {
				at = i
			}
		}
	}
	if at < 0 || at+1 >= len(rs) {
		t.Fatalf("private-source rule, want %s: %v", gate, rs)
	}
	if compact(rs[at+1]) != `{"action":"hijack-dns","inbound":["lan-dns-0"]}` {
		t.Fatalf("LAN DNS rule: %v", rs[at+1])
	}

	// Port 53 taken: the listeners go, the gateway stays, on the TUN.
	stripped, err := WithoutLANDNS(cfg)
	if err != nil || HasLANGateway(stripped) {
		t.Fatalf("strip: %v", err)
	}
	var back map[string]any
	json.Unmarshal(stripped, &back)
	s := compact(back["route"])
	if strings.Contains(s, "lan-dns") || !strings.Contains(s, `{"action":"reject","mode":"and","rules":[{"inbound":["tun-in"]},{"invert":true,"source_ip_cidr":`+nets+`}],"type":"logical"}`) {
		t.Fatalf("stripped route: %s", s)
	}

	// No gateway without enhanced mode, or on a phone.
	p.TUN = false
	r, _ = p.Resolve(nil)
	res, _ = SingBox(r, Options{LANGateway: gw})
	if HasLANGateway(res.JSON()) || strings.Contains(compact(res.Config["route"]), "source_ip_cidr") {
		t.Fatal("gateway without TUN")
	}
	p.TUN = true
	r, _ = p.Resolve(nil)
	res, _ = SingBox(r, Options{LANGateway: gw, Platform: PlatformIOS})
	if HasLANGateway(res.JSON()) {
		t.Fatal("gateway on a phone")
	}
}

// withoutInbounds drops a rule that matched only the inbounds taken out,
// also inside a logical rule: an and with nothing left of one part can no
// longer match, an or keeps its other parts.
func TestWithoutInbounds(t *testing.T) {
	drop := func(v any) bool { return v == "lan-dns-0" }
	for _, c := range []struct{ in, want string }{
		{`{"inbound":["lan-dns-0"],"action":"hijack-dns"}`, ``},
		{`{"inbound":["tun-in","lan-dns-0"],"action":"reject"}`, `{"action":"reject","inbound":["tun-in"]}`},
		{`{"type":"logical","mode":"and","rules":[{"inbound":["lan-dns-0"]},{"port":53}],"action":"reject"}`, ``},
		{`{"type":"logical","mode":"or","rules":[{"inbound":["lan-dns-0"]},{"port":53}],"action":"reject"}`, `{"action":"reject","mode":"or","rules":[{"port":53}],"type":"logical"}`},
		{`{"action":"sniff"}`, `{"action":"sniff"}`},
	} {
		var m map[string]any
		if err := json.Unmarshal([]byte(c.in), &m); err != nil {
			t.Fatal(err)
		}
		got := ""
		if withoutInbounds(m, drop) {
			got = compact(m)
		}
		if got != c.want {
			t.Errorf("%s: got %s, want %s", c.in, got, c.want)
		}
	}
}
