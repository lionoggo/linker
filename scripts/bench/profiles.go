package main

import (
	"fmt"
	"math/rand"
	"strings"
)

// secrets of the run's proxy server: made afresh each run, kept only in the
// run's temporary folder (mode 0600 files) and never printed.
type secrets struct {
	SSKey      string // 2022-blake3-aes-128-gcm
	UUID       string
	RealityPri string
	RealityPub string
	ShortID    string
}

// nodes says where the profile's nodes connect, and with what.
type nodes struct {
	secrets
	SSHost    string
	SSPort    int
	VLESSHost string // "": no VLESS + REALITY server; the large profile is all Shadowsocks
	VLESSPort int
	SNI       string // REALITY server name
}

// benchNodes are the nodes of `bench run`: the upstream namespace's server.
func benchNodes(s secrets) nodes {
	return nodes{secrets: s, SSHost: serverIP, SSPort: ssPort, VLESSHost: serverIP, VLESSPort: vlessPort, SNI: originHost}
}

// profileSpec names one of the Clash profiles every core is given.
type profileSpec struct {
	large bool
	proto string // "ss" or "vless": the protocol of the node in use
	tun   bool
}

func (p profileSpec) String() string {
	s := "small"
	if p.large {
		s = "large"
	}
	s += "-" + p.proto
	if p.tun {
		s += "-tun"
	}
	return s
}

const largeNodes, largeRuleCount, regionGroups = 200, 30000, 8

// smallRules: ten rules, the last one MATCH. None matches the benchmark's
// traffic before MATCH.
var smallRules = []string{
	"DOMAIN-SUFFIX,example.invalid,DIRECT",
	"DOMAIN,ads.example.invalid,REJECT",
	"DOMAIN-KEYWORD,trackerzz,REJECT",
	"IP-CIDR,192.168.0.0/16,DIRECT,no-resolve",
	"IP-CIDR,198.51.100.0/24,Proxy,no-resolve",
	"DOMAIN-SUFFIX,lan,DIRECT",
	"DOMAIN-SUFFIX,local,DIRECT",
	"DOMAIN-SUFFIX,corp.invalid,DIRECT",
	"IP-CIDR,100.64.0.0/10,DIRECT,no-resolve",
	"MATCH,Proxy",
}

// largeRules is the large profile's rule list: the same 30,000 lines every
// run (a fixed seed), then MATCH. A mix of what real lists hold: domain
// suffixes, full domains, keywords and IPv4 ranges, aimed at DIRECT, REJECT
// and the proxy groups. Generated rather than stored, to keep a megabyte of
// text out of the repository; `bench rules` prints it.
func largeRules() []string {
	r := rand.New(rand.NewSource(20261223))
	tlds := []string{"com", "net", "org", "io", "cn", "jp", "de", "co", "app", "dev", "xyz", "info"}
	policies := []string{"Proxy", "DIRECT", "REJECT"}
	for i := 1; i <= regionGroups; i++ {
		policies = append(policies, fmt.Sprintf("Region%d", i))
	}
	word := func() string {
		n := 5 + r.Intn(8)
		b := make([]byte, n)
		for i := range b {
			b[i] = byte('a' + r.Intn(26))
		}
		return string(b)
	}
	seen := map[string]bool{}
	out := make([]string, 0, largeRuleCount+1)
	for len(out) < largeRuleCount {
		pol := policies[r.Intn(len(policies))]
		var line string
		switch k := r.Intn(100); {
		case k < 45:
			line = "DOMAIN-SUFFIX," + word() + "." + tlds[r.Intn(len(tlds))] + "," + pol
		case k < 65:
			line = "DOMAIN," + word() + "." + word() + "." + tlds[r.Intn(len(tlds))] + "," + pol
		case k < 70:
			w := word() + word()[:2]
			if strings.Contains(originHost, w) || strings.Contains("reload.bench.test", w) {
				continue
			}
			line = "DOMAIN-KEYWORD," + w + "," + pol
		default:
			a := 1 + r.Intn(222)
			if a == 10 || a == 100 || a == 127 || a == 169 || a == 172 || a == 192 || a == 198 || a == 203 { // private, test and benchmark ranges
				continue
			}
			line = fmt.Sprintf("IP-CIDR,%d.%d.%d.0/24,%s,no-resolve", a, r.Intn(256), r.Intn(256), pol)
		}
		if seen[line] {
			continue
		}
		seen[line] = true
		out = append(out, line)
	}
	return append(out, "MATCH,Proxy")
}

func ssNode(name string, n nodes) string {
	return fmt.Sprintf("  - {name: %q, type: ss, server: %s, port: %d, cipher: 2022-blake3-aes-128-gcm, password: %q, udp: true}\n",
		name, n.SSHost, n.SSPort, n.SSKey)
}

func vlessNode(name string, n nodes) string {
	return fmt.Sprintf("  - {name: %q, type: vless, server: %s, port: %d, uuid: %s, network: tcp, udp: true, tls: true, flow: xtls-rprx-vision, servername: %s, client-fingerprint: chrome, reality-opts: {public-key: %s, short-id: %s}}\n",
		name, n.VLESSHost, n.VLESSPort, n.UUID, n.SNI, n.RealityPub, n.ShortID)
}

// clashYAML is the profile in Clash form: mihomo and Concord read it,
// Linker imports it (profile import-clash), and the official sing-box runs
// what Linker compiles it to. controller adds mihomo's external controller
// (used only to reload it); extraRule goes before the others.
func clashYAML(p profileSpec, s nodes, controller bool, extraRule string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "mixed-port: %d\nallow-lan: false\nbind-address: 127.0.0.1\nmode: rule\nlog-level: warning\nipv6: false\n", mixedPort)
	if controller {
		fmt.Fprintf(&b, "external-controller: 127.0.0.1:%d\n", ctlPort)
	}
	if p.tun {
		b.WriteString("tun: {enable: true, stack: mixed, auto-route: true, auto-detect-interface: true}\n")
	}
	node := func(name, proto string) string {
		if proto == "vless" {
			return vlessNode(name, s)
		}
		return ssNode(name, s)
	}
	b.WriteString("proxies:\n")
	var rules []string
	var names []string
	if !p.large {
		names = []string{"node-" + p.proto}
		b.WriteString(node(names[0], p.proto))
		b.WriteString("proxy-groups:\n")
		fmt.Fprintf(&b, "  - {name: Proxy, type: select, proxies: [%q, DIRECT]}\n", names[0])
		rules = smallRules
	} else {
		// 200 nodes, all on the one server; the first is the one in use.
		other := map[string]string{"ss": "vless", "vless": "ss"}[p.proto]
		if s.VLESSHost == "" {
			other = "ss"
		}
		for i := 0; i < largeNodes; i++ {
			proto := p.proto
			if i%2 == 1 {
				proto = other
			}
			name := fmt.Sprintf("node-%03d-%s", i, proto)
			names = append(names, name)
			b.WriteString(node(name, proto))
		}
		b.WriteString("proxy-groups:\n")
		fmt.Fprintf(&b, "  - {name: Proxy, type: select, proxies: [%s, DIRECT]}\n", quoteList(names))
		per := largeNodes / regionGroups
		for g := 0; g < regionGroups; g++ {
			fmt.Fprintf(&b, "  - {name: Region%d, type: select, proxies: [%s]}\n", g+1, quoteList(names[g*per:(g+1)*per]))
		}
		rules = largeRules()
	}
	b.WriteString("rules:\n")
	if extraRule != "" {
		fmt.Fprintf(&b, "  - %s\n", extraRule)
	}
	for _, r := range rules {
		fmt.Fprintf(&b, "  - %s\n", r)
	}
	return b.String()
}

func quoteList(xs []string) string {
	q := make([]string, len(xs))
	for i, x := range xs {
		q[i] = fmt.Sprintf("%q", x)
	}
	return strings.Join(q, ", ")
}

// reloadRule is the change the reload test makes: the origin, reached
// through the proxy until then, goes DIRECT, which its /ip page shows.
const reloadRule = "IP-CIDR," + originIP + "/32,DIRECT,no-resolve"
