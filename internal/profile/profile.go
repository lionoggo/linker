// Package profile is Linker's user-facing configuration: proxies,
// subscriptions, policy groups and rules, in a readable YAML file. It is
// independent of any proxy core; the compile package turns it into core
// configuration.
package profile

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/node"
	"github.com/chenhg5/linker/internal/region"
	"gopkg.in/yaml.v3"
)

// Outbound modes.
const (
	ModeRule   = "rule"
	ModeGlobal = "global"
	ModeDirect = "direct"
)

// Built-in policies.
const (
	PolicyDirect = "DIRECT"
	PolicyReject = "REJECT"
)

// Group types.
const (
	GroupSelect  = "select"
	GroupURLTest = "url-test"
	// PickSpeed is Group.Pick for "keep the fastest download".
	PickSpeed     = "speed"
	GroupFallback = "fallback"
	// GroupLoadBalance spreads connections over its live members.
	GroupLoadBalance = "load-balance"
	// GroupSmart uses the member that scores best on recent real
	// connections and health checks.
	GroupSmart = "smart"
)

// Load-balance strategies.
const (
	// StrategyRoundRobin sends each connection to the next live member.
	StrategyRoundRobin = "round-robin"
	// StrategyConsistentHashing keeps each site (registrable domain, or
	// IP) on one member, moving it only when that member goes down.
	StrategyConsistentHashing = "consistent-hashing"
)

// DefaultBrowserListen is browser_listen when a profile sets none.
const DefaultBrowserListen = "127.0.0.1:7891"

// DefaultTestURL is used for latency tests when a group sets none.
const DefaultTestURL = "https://www.gstatic.com/generate_204"

// Profile is the whole user configuration.
type Profile struct {
	// DeviceNames stores labels by mac:<canonical MAC>, or ip:<address> when unknown.
	DeviceNames map[string]string `yaml:"device_names,omitempty" json:"device_names,omitempty"`
	// Mode is rule, global or direct.
	Mode string `yaml:"mode" json:"mode"`
	// Global is the policy used in global mode (default: first group, else first proxy).
	Global string `yaml:"global,omitempty" json:"global,omitempty"`
	// LinesFrom limits the main group and its automatic group to the lines
	// of one source: LinesFromProfile (the lines added by hand) or
	// "subscription:<name>". Empty: every source not in LinesOff. Other
	// groups, rules and modules are not affected.
	LinesFrom string `yaml:"lines_from,omitempty" json:"lines_from,omitempty"`
	// LinesOff lists sources (same values as LinesFrom) whose lines are
	// left out of the main group and its automatic group. It applies only
	// when LinesFrom is empty; a source added later is in by default.
	LinesOff []string `yaml:"lines_off,omitempty" json:"lines_off,omitempty"`
	// Listen is the local HTTP+SOCKS5 (mixed) proxy address.
	Listen string `yaml:"listen" json:"listen"`
	// SOCKSListen and HTTPListen are extra local proxy ports that speak
	// only SOCKS5 or only HTTP, for programs that want one kind (empty:
	// none). Listen stays the main port and the system proxy's.
	SOCKSListen string `yaml:"socks_listen,omitempty" json:"socks_listen,omitempty"`
	HTTPListen  string `yaml:"http_listen,omitempty" json:"http_listen,omitempty"`
	// AllowLAN lets other devices use the local proxy ports (Listen,
	// SOCKSListen and HTTPListen; not the browser port).
	AllowLAN bool `yaml:"allow_lan,omitempty" json:"allow_lan,omitempty"`
	// LANAuth, with AllowLAN, is the username and password other devices
	// give on those ports; this computer (loopback) needs none. A secret
	// like a node's password. Nil: no password asked.
	LANAuth *ListenerUser `yaml:"lan_auth,omitempty" json:"lan_auth,omitempty"`
	// TUN turns on enhanced mode: a virtual network interface takes every
	// app's traffic, including apps that ignore the system proxy. It needs
	// the Linker Helper, which runs the core with administrator rights.
	TUN bool `yaml:"tun,omitempty" json:"tun,omitempty"`
	// TUNStack, TUNMTU and TUNStrictRoute tune enhanced mode's interface
	// (desktop only; CheckNetwork says what is allowed). Absent: the
	// mixed stack, sing-box's MTU and strict routing on, as before.
	TUNStack       string `yaml:"tun_stack,omitempty" json:"tun_stack,omitempty"`
	TUNMTU         int    `yaml:"tun_mtu,omitempty" json:"tun_mtu,omitempty"`
	TUNStrictRoute *bool  `yaml:"tun_strict_route,omitempty" json:"tun_strict_route,omitempty"`
	// IPv6 false turns IPv6 off: names resolve to IPv4 only and IPv6
	// connections are refused (in enhanced mode too: they never go around
	// the proxy). Absent or true: as before.
	IPv6 *bool `yaml:"ipv6,omitempty" json:"ipv6,omitempty"`
	// IPv6AllowULA, with IPv6 off, still lets non-public IPv6 (ULA fc00::/7,
	// link-local, loopback) resolve and follow the rules; public IPv6 stays
	// filtered in DNS and refused by routing rules. No effect while IPv6 is on.
	IPv6AllowULA bool `yaml:"ipv6_allow_ula,omitempty" json:"ipv6_allow_ula,omitempty"`
	// TUNPreserveTailscale explicitly bypasses tailnet address ranges and known
	// Tailscale process names. It is opt-in, including in global mode.
	TUNPreserveTailscale bool `yaml:"tun_preserve_tailscale,omitempty" json:"tun_preserve_tailscale,omitempty"`
	// Tailscale makes Linker a node of a tailnet (see Tailscale). It cannot
	// be combined with TUNPreserveTailscale.
	Tailscale *Tailscale `yaml:"tailscale,omitempty" json:"tailscale,omitempty"`

	// FakeIP (enhanced mode only; on unless set to false) answers apps'
	// DNS queries with addresses from a reserved range and maps them back
	// to the names, so lines get the name and resolve it at their end: no
	// poisoned answers, no wait for a real lookup. Names that rules send
	// direct, and local names, still get real addresses.
	FakeIP *bool `yaml:"fake_ip,omitempty" json:"fake_ip,omitempty"`
	// FakeIPFilter lists names that get real answers while Fake IP is on,
	// in Clash's syntax: "+.example.com" or ".example.com" (the name and
	// its subdomains), "*.example.com" (one label below), "example.com"
	// (the name only), "geosite:<category>", "rule-set:<name>" (one of
	// RuleSets). At most MaxFakeIPFilter; CheckNetwork checks them.
	FakeIPFilter []string `yaml:"fake_ip_filter,omitempty" json:"fake_ip_filter,omitempty"`
	// TestURL is the default latency test URL.
	TestURL string `yaml:"test_url,omitempty" json:"test_url,omitempty"`

	DNS           DNS            `yaml:"dns" json:"dns"`
	Proxies       []ProxyEntry   `yaml:"proxies" json:"proxies"`
	Subscriptions []Subscription `yaml:"subscriptions,omitempty" json:"subscriptions,omitempty"`
	Groups        []Group        `yaml:"groups" json:"groups"`
	// RuleSets are named remote rule lists referenced by RULE-SET rules.
	RuleSets []RuleSet `yaml:"rule_sets,omitempty" json:"rule_sets,omitempty"`
	// BrowserListen is the authenticated local proxy that browser profiles
	// use; IN-USER rules route by its username. Default 127.0.0.1:7891.
	BrowserListen string `yaml:"browser_listen,omitempty" json:"browser_listen,omitempty"`
	// Rules are Surge/Clash-style lines: TYPE,VALUE,POLICY[,OPTION].
	Rules []string `yaml:"rules" json:"rules"`
	// Listeners are extra local proxy ports, each with its own routing
	// (Listener).
	Listeners []Listener `yaml:"listeners,omitempty" json:"listeners,omitempty"`
	// SubRules are named rule tables, in the syntax of Rules, that
	// listeners and SUB-RULE rules use. A table without MATCH falls back
	// to the main rules.
	SubRules map[string][]string `yaml:"sub_rules,omitempty" json:"sub_rules,omitempty"`
	// Nicknames are display names for nodes, by node name. They change
	// only what people see; rules and groups keep using node names.
	Nicknames map[string]string `yaml:"nicknames,omitempty" json:"nicknames,omitempty"`
	// Via chains proxies: by node name, the node or group a node connects
	// through (Surge underlying-proxy, Clash dialer-proxy). It applies to
	// subscription nodes too and survives subscription updates.
	Via map[string]string `yaml:"via,omitempty" json:"via,omitempty"`
	// NetworkPolicies switch mode or lines by network (see NetworkPolicy).
	NetworkPolicies []NetworkPolicy `yaml:"network_policies,omitempty" json:"network_policies,omitempty"`
	// Android holds Linker for Android's own settings (per-app VPN).
	Android *Android `yaml:"android,omitempty" json:"android,omitempty"`
	// AppBlock lists apps that get no network unless Linker carries their
	// traffic, also when Linker is not running (appblock.go; Windows).
	AppBlock []AppBlock `yaml:"app_block,omitempty" json:"app_block,omitempty"`
	// Gateway turns a Linux router into a transparent proxy for its LAN.
	Gateway *Gateway `yaml:"gateway,omitempty" json:"gateway,omitempty"`
	// Overrides are the person's own changes to nodes, groups and rules,
	// kept apart so they survive subscription updates and imports
	// (overrides.go).
	Overrides []Override `yaml:"overrides,omitempty" json:"overrides,omitempty"`
	// Extra keeps top-level keys this version does not know, so saving a
	// profile written by a newer Linker does not drop them.
	Extra map[string]any `yaml:",inline" json:"-"`
}

// DNS settings.
type DNS struct {
	// Remote resolvers used for proxied traffic, e.g. https://1.1.1.1/dns-query, tls://8.8.8.8.
	Remote []string `yaml:"remote,omitempty" json:"remote,omitempty"`
	// RemoteDetour is how Remote is reached: DNSRemoteProxy (empty, the
	// default) through the policy unmatched traffic takes, or
	// DNSRemoteDirect, from this computer, for a resolver it reaches
	// itself (mosdns on 127.0.0.1:5335, a DoH server on the LAN). A
	// resolver on this computer (127.0.0.0/8, ::1, localhost) is always
	// asked directly: through a proxy it cannot answer.
	RemoteDetour string `yaml:"remote_detour,omitempty" json:"remote_detour,omitempty"`
	// Direct resolvers used for direct traffic and resolving proxy servers.
	// "system" means the operating system resolver.
	Direct []string `yaml:"direct,omitempty" json:"direct,omitempty"`
	// ProxyServer resolves the server names of lines (and only those),
	// like mihomo's dns.proxy-server-nameserver: for when the direct
	// resolver answers them wrongly. Empty: Direct does.
	ProxyServer []string `yaml:"proxy_server,omitempty" json:"proxy_server,omitempty"`
	// Hosts maps names to IP addresses or to another domain, like Surge's
	// [Host] section. A key may be "*.example.com" (subdomains) or
	// "+.example.com" (the domain and its subdomains).
	Hosts map[string]HostValue `yaml:"hosts,omitempty" json:"hosts,omitempty"`
	// Servers are named resolvers with their own outbound policy.
	Servers []DNSServer `yaml:"servers,omitempty" json:"servers,omitempty"`
	// Policy sends some names to their own DNS server, in order.
	Policy []DNSPolicy `yaml:"policy,omitempty" json:"policy,omitempty"`
	// Extra keeps dns keys this version does not know (a newer Linker's,
	// or Clash's), like Profile.Extra, so loading never fails on them.
	// Policy and resolver entries stay strict: an unknown key there could
	// change where a name's DNS goes.
	Extra map[string]any `yaml:",inline" json:"-"`
}

// ProxyEntry is either a share link (uri) or explicit node fields.
type ProxyEntry struct {
	URI       string `yaml:"uri,omitempty" json:"uri,omitempty"`
	node.Node `yaml:",inline"`
}

// uriEntry is how a share-link entry is written: the link, and the name
// when it overrides the link's own. The node fields are not used for such
// an entry (Resolve reads the link), so they are not written either.
type uriEntry struct {
	URI  string `yaml:"uri" json:"uri"`
	Name string `yaml:"name,omitempty" json:"name,omitempty"`
}

// MarshalYAML writes a share-link entry as its link (and name) only.
func (e ProxyEntry) MarshalYAML() (any, error) {
	if e.URI != "" {
		return uriEntry{URI: e.URI, Name: e.Name}, nil
	}
	return struct {
		node.Node `yaml:",inline"`
	}{e.Node}, nil
}

// MarshalJSON likewise.
func (e ProxyEntry) MarshalJSON() ([]byte, error) {
	if e.URI != "" {
		return json.Marshal(uriEntry{URI: e.URI, Name: e.Name})
	}
	return json.Marshal(e.Node)
}

// Resolve returns the node the entry describes.
func (e ProxyEntry) Resolve() (node.Node, error) {
	if e.URI == "" {
		return e.Node, e.Node.Validate()
	}
	n, err := node.ParseSavedURI(e.URI)
	if err != nil {
		return node.Node{}, err
	}
	if e.Name != "" {
		n.Name = e.Name
	}
	return *n, nil
}

// Subscription is a remote list of nodes.
type Subscription struct {
	Name string `yaml:"name" json:"name"`
	URL  string `yaml:"url" json:"url"`
	// Interval between automatic updates, e.g. 12h. Empty means manual.
	Interval string `yaml:"interval,omitempty" json:"interval,omitempty"`
	// Filter keeps only nodes whose name matches this regular expression.
	Filter string `yaml:"filter,omitempty" json:"filter,omitempty"`
	// Exclude drops nodes whose name matches this regular expression.
	Exclude string `yaml:"exclude,omitempty" json:"exclude,omitempty"`
	// Rename rewrites node names, in order (see RenameRule). The new names
	// are the real ones: rules and groups use them.
	Rename []RenameRule `yaml:"rename,omitempty" json:"rename,omitempty"`
	// Flag puts the country's flag emoji before names that have none: the
	// country the node was measured to exit in, else guessed from its name.
	Flag bool `yaml:"flag,omitempty" json:"flag,omitempty"`
	// UserAgent is sent when downloading the subscription, for providers
	// that answer only some clients. Empty: Linker's own, which asks for
	// Clash YAML (DefaultUserAgent in the daemon).
	UserAgent string `yaml:"user_agent,omitempty" json:"user_agent,omitempty"`
	// UpdateVia is how the subscription is downloaded: UpdateViaAuto
	// (directly, then through Linker while it runs) or
	// UpdateViaSystemProxy (through the operating system's proxy setting
	// when it is not Linker itself; otherwise as UpdateViaAuto).
	UpdateVia string `yaml:"update_via,omitempty" json:"update_via,omitempty"`
}

// A subscription's UpdateVia.
const (
	UpdateViaAuto        = ""
	UpdateViaSystemProxy = "system_proxy"
)

// CheckUpdateVia is nil for the values of Subscription.UpdateVia.
func CheckUpdateVia(v string) error {
	if v != UpdateViaAuto && v != UpdateViaSystemProxy {
		return fmt.Errorf("update_via %q: use system_proxy, or leave it out for automatic", v)
	}
	return nil
}

// MaxUserAgent bounds a subscription's User-Agent.
const MaxUserAgent = 256

// CheckUserAgent is nil when ua can be sent as a User-Agent: one line of
// printable characters, at most MaxUserAgent bytes. Empty is fine (the
// default).
func CheckUserAgent(ua string) error {
	if len(ua) > MaxUserAgent {
		return fmt.Errorf("user agent is longer than %d bytes", MaxUserAgent)
	}
	for _, r := range ua {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("user agent has a control character (one line of text)")
		}
	}
	if ua != strings.TrimSpace(ua) {
		return fmt.Errorf("user agent starts or ends with a space")
	}
	return nil
}

// RuleSet is a remote rule list, referenced by RULE-SET rules.
type RuleSet struct {
	Name string `yaml:"name" json:"name"`
	URL  string `yaml:"url" json:"url"`
	// Format "list" (what Linker adds): any list Linker understands, a Surge
	// RULE-SET or DOMAIN-SET list, a Clash rule-provider, or a sing-box rule
	// set; Linker downloads and converts it. "binary" (.srs, the default
	// when empty) or "source" (.json): a sing-box rule set the core may
	// download itself until Linker has a copy.
	Format string `yaml:"format,omitempty" json:"format,omitempty"`
	// Interval between updates, e.g. 24h (the default).
	Interval string `yaml:"interval,omitempty" json:"interval,omitempty"`
}

// RuleSetList is the RuleSet format Linker downloads and converts.
const RuleSetList = "list"

// Group is a policy group.
type Group struct {
	Name string `yaml:"name" json:"name"`
	Type string `yaml:"type" json:"type"`
	// Proxies lists member nodes, groups, DIRECT or REJECT by name.
	Proxies []string `yaml:"proxies,omitempty" json:"proxies,omitempty"`
	// Use adds every node of these subscriptions.
	Use []string `yaml:"use,omitempty" json:"use,omitempty"`
	// Filter keeps only nodes from Use whose name matches this regular expression.
	Filter string `yaml:"filter,omitempty" json:"filter,omitempty"`
	// IncludeAll adds every node (profile and subscriptions), so the group
	// follows subscription updates.
	IncludeAll bool `yaml:"include_all,omitempty" json:"include_all,omitempty"`
	// Country adds every node whose traffic exits in this country (ISO code,
	// as measured by Linker), e.g. "US". A country with no nodes rejects
	// traffic rather than sending it out directly.
	Country string `yaml:"country,omitempty" json:"country,omitempty"`
	// Pick "speed" has Linker keep the group on the member with the best
	// measured download speed (among the quickest to answer); the core
	// sees it as a select group. Empty: the type decides (url-test picks
	// by latency alone).
	Pick string `yaml:"pick,omitempty" json:"pick,omitempty"`
	// Strategy picks how a load-balance group spreads connections:
	// round-robin (the default) or consistent-hashing.
	Strategy string `yaml:"strategy,omitempty" json:"strategy,omitempty"`
	// URL, Interval and Tolerance (ms) tune url-test and fallback groups;
	// URL and Interval also tune load-balance health checks.
	URL       string `yaml:"url,omitempty" json:"url,omitempty"`
	Interval  string `yaml:"interval,omitempty" json:"interval,omitempty"`
	Tolerance int    `yaml:"tolerance,omitempty" json:"tolerance,omitempty"`
	// Timeout (ms) bounds one health check of a fallback or smart group
	// (default 5000).
	Timeout int `yaml:"timeout,omitempty" json:"timeout,omitempty"`
}

// UsesFakeIP reports whether enhanced mode answers DNS with fake IPs.
func (p *Profile) UsesFakeIP() bool {
	return (p.TUN || p.GatewayOn()) && p.Mode != ModeDirect && (p.FakeIP == nil || *p.FakeIP)
}

// Default returns a minimal working profile with no proxies: DefaultFor
// China.
func Default() *Profile { return DefaultFor(region.China) }

// DefaultFor is Default for a region (see package region): that country's
// sites and addresses go directly, the rest through Proxy.
func DefaultFor(id string) *Profile {
	p := &Profile{
		Mode:    ModeRule,
		Listen:  "127.0.0.1:7890",
		TestURL: DefaultTestURL,
		DNS: DNS{
			Remote: []string{"https://1.1.1.1/dns-query"},
			Direct: []string{"system"},
		},
		Groups: []Group{{Name: "Proxy", Type: GroupSelect, Proxies: []string{PolicyDirect}}},
		Rules: []string{
			"IP-CIDR,192.168.0.0/16,DIRECT",
			"IP-CIDR,10.0.0.0/8,DIRECT",
			"IP-CIDR,172.16.0.0/12,DIRECT",
			"IP-CIDR,127.0.0.0/8,DIRECT",
		},
	}
	for _, r := range region.Get(id).Rules {
		p.Rules = append(p.Rules, r+","+PolicyDirect)
	}
	p.Rules = append(p.Rules, "MATCH,Proxy")
	return p
}

// Load reads a profile from path.
func Load(path string) (*Profile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(b)
}

// Parse decodes and normalizes a profile.
func Parse(b []byte) (*Profile, error) {
	p := &Profile{}
	if err := yaml.Unmarshal(b, p); err != nil {
		return nil, fmt.Errorf("profile yaml: %w", err)
	}
	p.applyDefaults()
	return p, nil
}

func (p *Profile) applyDefaults() {
	if p.Mode == "" {
		p.Mode = ModeRule
	}
	if p.Listen == "" {
		p.Listen = "127.0.0.1:7890"
	}
	if p.TestURL == "" {
		p.TestURL = DefaultTestURL
	}
	if p.BrowserListen == "" {
		p.BrowserListen = DefaultBrowserListen
	}
	if len(p.DNS.Direct) == 0 {
		p.DNS.Direct = []string{"system"}
	}
	p.DNS.Normalize()
}

// Marshal encodes the profile as YAML.
func (p *Profile) Marshal() ([]byte, error) {
	return yaml.Marshal(p)
}

// Save writes the profile atomically with mode 0600 (it holds credentials).
func (p *Profile) Save(path string) error {
	b, err := p.Marshal()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Clone returns a deep copy via YAML round trip.
func (p *Profile) Clone() *Profile {
	b, _ := p.Marshal()
	c, _ := Parse(b)
	return c
}

// Resolved is a profile with every node materialized: inline proxies plus
// subscription nodes, and groups expanded to concrete member lists.
type Resolved struct {
	*Profile
	Nodes  []node.Node
	Groups []ResolvedGroup
	Rules  []Rule
	// SubRules are the sub_rules tables, parsed and checked.
	SubRules map[string][]Rule
	// Sources is where each node comes from: LinesFromProfile or
	// "subscription:<name>".
	Sources map[string]string
	// Chains is Profile.Via for the nodes that exist now, checked. A node
	// whose hop is gone goes via REJECT (see Gone): it does not connect.
	Chains map[string]string
	// Hosts are the dns.hosts entries in precedence order.
	Hosts []HostEntry
	// OverrideWarnings are override operations that match nothing now,
	// scopes without their subscription, fields a node does not use and
	// security changes (tls.insecure).
	OverrideWarnings []OverrideWarning
	// OverrideOwner says which rules and groups overrides added.
	OverrideOwner OverrideOwner
	// HeaderReach is, by HeaderKey, the servers (ServerKey) of the nodes
	// each patch with transport.headers matches, whether or not they got
	// the headers.
	HeaderReach map[string][]string
	// NodeMarks are, by final node name, the overrides that added or
	// changed each node; nodes no override touched are not in it.
	NodeMarks map[string]NodeMark
	// Gone are the places that name a line (or group) that does not
	// exist now: a subscription dropped or renamed it. They stay in the
	// profile as written and work again once it is back; meanwhile each
	// uses GoneRef.Using (Rules, SubRules, GlobalPolicy and ListenerPolicy
	// already have it in place).
	Gone []GoneRef
	// ListenerPolicy is, by listener name, the policy used in place of a
	// listener's policy that does not exist now (see Gone).
	ListenerPolicy map[string]string
	globalUse      string
	// dnsVia is, by resolver name, what a dns.servers via that does not
	// exist now is replaced with (DNSServerVia).
	dnsVia map[string]string
}

// GoneDNSServer is GoneRef.Where of a dns.servers entry whose via is gone.
const GoneDNSServer = "dns_server"

// GoneRef is a place in the profile that names a line or group that does
// not exist now (a subscription dropped or renamed it). Loading, refreshing
// and starting do not fail on it: the place uses Using meanwhile, the main
// group, or REJECT when the main group has no line (never DIRECT), and
// uses the line again when it is back. A new rule or profile written with
// an unknown policy is still refused (a typo).
type GoneRef struct {
	// Where is "rules", "sub_rules.<table>", "global", "listener",
	// "group", "via", "network_policy" or "dns_server" (GoneDNSServer).
	Where string `json:"where"`
	// Index is the rule's index in Where, for rules and sub_rules.
	Index int `json:"index"`
	// Name is the listener, group, node (via), network policy or named
	// DNS resolver.
	Name string `json:"name,omitempty"`
	// Line is the rule as written, for rules and sub_rules.
	Line string `json:"line,omitempty"`
	// Policy is the line or group that is gone.
	Policy string `json:"policy"`
	// Using is what is used meanwhile: the main group or REJECT; empty
	// when the place just goes without it (a group member). REJECT for a
	// via: the node does not connect, rather than connect without its hop.
	// REJECT for a dns_server too: its queries fail, rather than leave
	// through a line the person did not choose for them.
	Using string `json:"using,omitempty"`
}

// Text says what is gone and what is used meanwhile, for warnings.
func (g GoneRef) Text() string {
	var at string
	switch g.Where {
	case "rules":
		at = fmt.Sprintf("rule %q", g.Line)
	default:
		if strings.HasPrefix(g.Where, "sub_rules.") {
			at = fmt.Sprintf("%s rule %q", g.Where, g.Line)
		} else if g.Name != "" {
			at = fmt.Sprintf("%s %q", strings.ReplaceAll(g.Where, "_", " "), g.Name)
		} else {
			at = strings.ReplaceAll(g.Where, "_", " ")
		}
	}
	switch {
	case g.Where == "via":
		return fmt.Sprintf("%s: %q to connect through is gone (not in any subscription now); the node does not connect until it is back", at, g.Policy)
	case g.Where == GoneDNSServer:
		return fmt.Sprintf("DNS resolver %q: line %q it asks through is gone (not in any subscription now); names that use it do not resolve until it is back", g.Name, g.Policy)
	case g.Using != "":
		return fmt.Sprintf("%s: line %q is gone (not in any subscription now); using %s until it is back", at, g.Policy, g.Using)
	case g.Where == "group":
		return fmt.Sprintf("%s: member %q is gone (not in any subscription now); left out until it is back", at, g.Policy)
	default:
		return fmt.Sprintf("%s: %q is gone (not in any subscription now); ignored until it is back", at, g.Policy)
	}
}

// Unknown says that the place names something that does not exist, the
// way a write that brings it in is refused (a typo, not a dropped line).
func (g GoneRef) Unknown() string {
	switch {
	case g.Where == "rules" || strings.HasPrefix(g.Where, "sub_rules."):
		return fmt.Sprintf("%s[%d] %q: unknown policy %q", g.Where, g.Index, g.Line, g.Policy)
	case g.Where == "global":
		return fmt.Sprintf("global policy %q is not a proxy or group", g.Policy)
	case g.Where == "listener":
		return fmt.Sprintf("listener %q: unknown policy %q", g.Name, g.Policy)
	case g.Where == "group":
		return fmt.Sprintf("group %q: unknown member %q", g.Name, g.Policy)
	case g.Where == "via":
		return fmt.Sprintf("via %q: unknown node or group %q", g.Name, g.Policy)
	case g.Where == GoneDNSServer:
		return fmt.Sprintf("dns.servers[%d]: via does not name a known node or group (%q)", g.Index, g.Policy)
	default:
		return fmt.Sprintf("network policy %q: no member %q", g.Name, g.Policy)
	}
}

// GoneKey identifies a GoneRef by what the person wrote (not by what it
// falls back to), to tell references that were already gone from new ones.
func (g GoneRef) GoneKey() string {
	return g.Where + "\x00" + g.Name + "\x00" + g.Line + "\x00" + g.Policy
}

// GoneAt is the gone reference of rule index in where ("rules" or
// "sub_rules.<table>"), if its line is gone.
func (r *Resolved) GoneAt(where string, index int) (GoneRef, bool) {
	for _, g := range r.Gone {
		if g.Where == where && g.Index == index && g.Line != "" {
			return g, true
		}
	}
	return GoneRef{}, false
}

// goneFallback is what a place naming a gone line uses meanwhile: the main
// group when it can reach a line, else REJECT. Never DIRECT: a person who
// chose a line must not go out directly unnoticed.
func (r *Resolved) goneFallback() string {
	main := r.MainGroup()
	if main == "" || !r.reachesLine(main, map[string]bool{}) {
		return PolicyReject
	}
	return main
}

// reachesLine: name is a node, or a group with a node somewhere among its
// members (not only DIRECT or REJECT).
func (r *Resolved) reachesLine(name string, seen map[string]bool) bool {
	if g, ok := r.Group(name); ok {
		if seen[name] {
			return false
		}
		seen[name] = true
		for _, m := range g.Members {
			if r.reachesLine(m, seen) {
				return true
			}
		}
		return false
	}
	_, ok := r.Node(name)
	return ok
}

// markChanged records the overrides that changed node name.
func (r *Resolved) markChanged(name string, changed []NodeChange) {
	if len(changed) == 0 {
		return
	}
	if r.NodeMarks == nil {
		r.NodeMarks = map[string]NodeMark{}
	}
	m := r.NodeMarks[name]
	m.Changed = append(m.Changed, changed...)
	r.NodeMarks[name] = m
}

// markAdded records that override added node name.
func (r *Resolved) markAdded(name, override string) {
	if r.NodeMarks == nil {
		r.NodeMarks = map[string]NodeMark{}
	}
	m := r.NodeMarks[name]
	m.Added = override
	r.NodeMarks[name] = m
}

// limitLines keeps, in the main group and the automatic (url-test and
// smart) groups
// in it, only the lines of the sources in use (Profile.LinesOn): nested
// groups, DIRECT and REJECT stay. A source that does not exist (a
// subscription removed by hand in the YAML) limits nothing. An automatic
// group left without lines rejects rather than sends traffic out directly.
func (r *Resolved) limitLines(subNames map[string]bool) {
	on, limited := r.LinesOn(subNames)
	if !limited {
		return
	}
	main := r.MainGroup()
	limit := map[string]bool{main: true}
	isGroup := map[string]string{}
	for _, g := range r.Groups {
		isGroup[g.Name] = g.Type
	}
	for _, g := range r.Groups {
		if g.Name == main {
			for _, m := range g.Members {
				if t := isGroup[m]; t == GroupURLTest || t == GroupSmart {
					limit[m] = true
				}
			}
		}
	}
	for i := range r.Groups {
		g := &r.Groups[i]
		if !limit[g.Name] {
			continue
		}
		var kept []string
		for _, m := range g.Members {
			if src, node := r.Sources[m]; !node || on(src) {
				kept = append(kept, m)
			}
		}
		if len(kept) == 0 {
			kept = []string{PolicyReject}
			g.Type = GroupSelect
		}
		g.Members = kept
	}
}

// LinesOn says which sources' lines the main group and its automatic group
// use, given the names of the subscriptions there are. limited is false
// when every source is in. LinesFrom, when it names a source that exists,
// wins: only that one. Otherwise every source but those in LinesOff.
func (p *Profile) LinesOn(subNames map[string]bool) (on func(source string) bool, limited bool) {
	exists := func(src string) bool {
		return src == LinesFromProfile || (strings.HasPrefix(src, LinesFromSubscription) && subNames[strings.TrimPrefix(src, LinesFromSubscription)])
	}
	if from := p.LinesFrom; from != "" && exists(from) {
		return func(src string) bool { return src == from }, true
	}
	off := map[string]bool{}
	for _, src := range p.LinesOff {
		off[src] = true
	}
	if len(off) == 0 {
		return func(string) bool { return true }, false
	}
	return func(src string) bool { return !off[src] }, true
}

// Values of Profile.LinesFrom (and of a line's source).
const (
	LinesFromProfile      = "profile"
	LinesFromSubscription = "subscription:" // + the subscription's name
)

// AppGroupPrefix starts the names of Linker's per-app groups.
const AppGroupPrefix = "App: "

// MainGroup is the main group: the first select group that is not an
// app's own (what the home page, the Lines page and the tray pick from).
func (p *Profile) MainGroup() string {
	for _, g := range p.Groups {
		if g.Type == GroupSelect && !strings.HasPrefix(g.Name, AppGroupPrefix) {
			return g.Name
		}
	}
	return ""
}

// ResolvedGroup is a group whose members are concrete names.
type ResolvedGroup struct {
	Group
	Members []string
}

// SubscriptionNodes supplies the cached nodes of each subscription.
type SubscriptionNodes func(name string) []node.Node

// CountryOf tells where a node's traffic exits (ISO code, "" if unknown).
type CountryOf func(node string) string

// Resolve validates the profile and expands proxies, subscriptions and groups.
func (p *Profile) Resolve(subs SubscriptionNodes) (*Resolved, error) {
	return p.ResolveWith(subs, nil)
}

// ResolveWith is Resolve with node locations, for groups with a Country.
func (p *Profile) ResolveWith(subs SubscriptionNodes, countryOf CountryOf) (*Resolved, error) {
	var errs []error
	switch p.Mode {
	case ModeRule, ModeGlobal, ModeDirect:
	default:
		errs = append(errs, fmt.Errorf("mode %q: want rule, global or direct", p.Mode))
	}
	errs = append(errs, p.checkGateway()...)
	errs = append(errs, p.checkAppBlock()...)
	overrideErrs := p.checkOverrides()
	errs = append(errs, overrideErrs...)
	var warns []OverrideWarning
	seenWarn := map[OverrideWarning]bool{}
	warn := func(w OverrideWarning) {
		if !seenWarn[w] {
			seenWarn[w] = true
			warns = append(warns, w)
		}
	}
	// Groups the profile has before overrides: one an override deletes
	// while something still names it is the override's mistake, refused,
	// not a line that is gone for now (Resolved.Gone).
	ownGroups := map[string]bool{}
	for _, g := range p.Groups {
		ownGroups[g.Name] = true
	}
	var owner OverrideOwner
	if len(overrideErrs) == 0 {
		var ws []OverrideWarning
		p, owner, ws = p.WithOverrideRoutes()
		for _, w := range ws {
			warn(w)
		}
	}
	for _, c := range owner.Clashes {
		errs = append(errs, &OverrideError{Override: c.Override, Code: c.Code, Msg: c.Text})
	}
	var nodeOps *nodeOverrides
	patchVia := map[string]string{} // final node name -> via from an override patch
	if len(overrideErrs) == 0 {
		nodeOps = newNodeOverrides(p.activeOverrides(warn), warn)
	} else {
		nodeOps = newNodeOverrides(nil, warn)
	}
	r := &Resolved{Profile: p, Sources: map[string]string{}, OverrideOwner: owner,
		Nodes: make([]node.Node, 0, len(p.Proxies)), Rules: make([]Rule, 0, len(p.Rules))}
	names := map[string]string{PolicyDirect: "built-in", PolicyReject: "built-in"}
	claim := func(name, what string) {
		if prev, ok := names[name]; ok {
			errs = append(errs, fmt.Errorf("%s %q: name already used by %s", what, name, prev))
			return
		}
		names[name] = what
	}
	// The tailnet claims its name first: a node or group by that name is an
	// error, and a subscription node by that name is namespaced.
	tailnet := p.TailnetPolicy()
	if tailnet != "" {
		for _, e := range p.CheckTailscale() {
			errs = append(errs, e)
		}
		claim(tailnet, "tailscale")
	}
	for i, e := range p.Proxies {
		n, err := e.Resolve()
		if err != nil {
			errs = append(errs, fmt.Errorf("proxies[%d]: %w", i, err))
			continue
		}
		keep, v, changed := nodeOps.apply(&n, "")
		if !keep {
			continue
		}
		if v != "" {
			patchVia[n.Name] = v
		}
		r.markChanged(n.Name, changed)
		claim(n.Name, "proxy")
		r.Nodes = append(r.Nodes, n)
		r.Sources[n.Name] = LinesFromProfile
	}
	// Nodes overrides add (for a subscription, or for all of them).
	addNodes := func(source string) []string {
		var added []string
		for _, a := range nodeOps.adds(source) {
			n, err := a.entry.Resolve()
			if err != nil {
				errs = append(errs, &OverrideError{Override: a.override, Code: OverrideInvalid, Msg: fmt.Sprintf("nodes.add: %v", err)})
				continue
			}
			if prev, taken := names[n.Name]; taken {
				// A subscription may start shipping a node by this name
				// after the override was written: not the person's
				// mistake, so the profile keeps working without it.
				warn(OverrideWarning{Override: a.override, Code: OverrideNameTaken, Node: n.Name,
					Text: fmt.Sprintf("nodes.add %q: left out, the name is used by %s", n.Name, prev)})
				continue
			}
			what, src := "proxy", LinesFromProfile
			if source != "" {
				what, src = "subscription "+source, LinesFromSubscription+source
			}
			claim(n.Name, what+" (override "+a.override+")")
			if v := a.via[n.Name]; v != "" {
				patchVia[n.Name] = v
			}
			r.Nodes = append(r.Nodes, n)
			r.Sources[n.Name] = src
			r.markAdded(n.Name, a.override)
			added = append(added, n.Name)
		}
		return added
	}
	subNodes := map[string][]string{}
	subNames := map[string]bool{}
	for _, s := range p.Subscriptions {
		if s.Name == "" || s.URL == "" {
			errs = append(errs, fmt.Errorf("subscription needs name and url"))
			continue
		}
		subNames[s.Name] = true
		if err := CheckUserAgent(s.UserAgent); err != nil {
			errs = append(errs, fmt.Errorf("subscription %q: %w", s.Name, err))
		}
		if err := CheckUpdateVia(s.UpdateVia); err != nil {
			errs = append(errs, fmt.Errorf("subscription %q: %w", s.Name, err))
		}
		view, err := compileView(s)
		if err != nil {
			errs = append(errs, fmt.Errorf("subscription %q %w", s.Name, err))
			continue
		}
		if subs == nil {
			continue
		}
		for _, n := range subs(s.Name) {
			v := view.apply(n.Name, countryOf)
			if !v.Kept {
				continue
			}
			n.Name = v.Name
			keep, via, changed := nodeOps.apply(&n, s.Name)
			if !keep {
				continue
			}
			// Subscription nodes are namespaced only when they collide.
			if _, taken := names[n.Name]; taken {
				n.Name = s.Name + "/" + n.Name
			}
			if _, taken := names[n.Name]; taken {
				continue
			}
			claim(n.Name, "subscription "+s.Name)
			if via != "" {
				patchVia[n.Name] = via // under the final, possibly namespaced, name
			}
			r.markChanged(n.Name, changed)
			r.Nodes = append(r.Nodes, n)
			r.Sources[n.Name] = LinesFromSubscription + s.Name
			subNodes[s.Name] = append(subNodes[s.Name], n.Name)
		}
	}
	// Nodes overrides add come after every subscription's, so they never
	// take a subscription node's name. Those added for one subscription
	// count as its lines.
	for _, sub := range p.Subscriptions {
		if subNames[sub.Name] {
			subNodes[sub.Name] = append(subNodes[sub.Name], addNodes(sub.Name)...)
		}
	}
	addNodes("")
	if subs != nil {
		nodeOps.unmatched()
	}
	for _, g := range p.Groups {
		if g.Name == "" {
			errs = append(errs, errors.New("group without a name"))
			continue
		}
		switch g.Type {
		case GroupSelect, GroupURLTest, GroupFallback, GroupLoadBalance, GroupSmart:
		default:
			errs = append(errs, fmt.Errorf("group %q: type %q, want select, url-test, fallback, load-balance or smart", g.Name, g.Type))
		}
		switch {
		case g.Strategy == "":
		case g.Type != GroupLoadBalance:
			errs = append(errs, fmt.Errorf("group %q: strategy is for load-balance groups", g.Name))
		case g.Strategy != StrategyRoundRobin && g.Strategy != StrategyConsistentHashing:
			errs = append(errs, fmt.Errorf("group %q: strategy %q, want round-robin or consistent-hashing", g.Name, g.Strategy))
		}
		if g.Timeout < 0 {
			errs = append(errs, fmt.Errorf("group %q: timeout %d, want milliseconds (0 for the default)", g.Name, g.Timeout))
		}
		if g.Pick != "" && g.Pick != PickSpeed {
			errs = append(errs, fmt.Errorf("group %q: pick %q, want speed or nothing", g.Name, g.Pick))
		}
		if tailnet != "" && slices.Contains(g.Proxies, tailnet) {
			if err := tailnetInGroupError(g, tailnet); err != nil {
				errs = append(errs, err)
			}
		}
		if o := owner.Groups[g.Name]; o != "" {
			if prev, taken := names[g.Name]; taken {
				errs = append(errs, &OverrideError{Override: o, Code: OverrideGroupExists,
					Msg: fmt.Sprintf("group %q: name already used by %s; delete it in the same override first", g.Name, prev)})
				continue
			}
		}
		claim(g.Name, "group")
	}
	implicitDirect := map[string]bool{}
	// deleted: name is a group of the profile that an override deletes.
	deleted := func(name string) bool {
		_, still := names[name]
		return ownGroups[name] && !still
	}
	// refused says why name, which does not exist, is a mistake rather
	// than a line that is gone for now; "" when it may be such a line. The
	// tailnet's policy is never one: traffic meant for the tailnet must
	// not leave through another line.
	refused := func(name string) string {
		switch {
		case deleted(name):
			return " (an override deletes that group)"
		case name == DefaultTailnetName:
			return " (the built-in Tailscale is off, or has another name)"
		}
		return ""
	}
	isRefused := func(name string) bool { return refused(name) != "" }
	for _, g := range p.Groups {
		rg := ResolvedGroup{Group: g}
		rg.Members = append(rg.Members, g.Proxies...)
		var re *regexp.Regexp
		if g.Filter != "" {
			var err error
			if re, err = regexp.Compile(g.Filter); err != nil {
				errs = append(errs, fmt.Errorf("group %q filter: %w", g.Name, err))
			}
		}
		for _, u := range g.Use {
			if !subNames[u] {
				errs = append(errs, fmt.Errorf("group %q uses unknown subscription %q", g.Name, u))
				continue
			}
			for _, n := range subNodes[u] {
				if re == nil || re.MatchString(n) {
					rg.Members = append(rg.Members, n)
				}
			}
		}
		if g.IncludeAll || g.Country != "" {
			for _, n := range r.Nodes {
				if g.Country == "" || (countryOf != nil && strings.EqualFold(countryOf(n.Name), g.Country)) {
					if !slices.Contains(rg.Members, n.Name) {
						rg.Members = append(rg.Members, n.Name)
					}
				}
			}
			if g.Country != "" && len(rg.Members) == 0 {
				rg.Members = []string{PolicyReject}
				rg.Type = GroupSelect // nothing to test
			}
		}
		if len(rg.Members) == 0 && len(g.Use) > 0 {
			rg.Members = []string{PolicyReject}
			rg.Type = GroupSelect
		}
		if g.Pick == PickSpeed {
			rg.Type = GroupSelect // Linker selects; the core just follows
		}
		hadMembers := len(rg.Members) > 0
		var kept []string
		listed := map[string]bool{}
		for _, m := range rg.Members {
			// Listed twice (in its own list and through a subscription it
			// uses, say): once is enough, and the core refuses a group
			// that names a member twice ("duplicate tag").
			if listed[m] {
				continue
			}
			listed[m] = true
			if _, ok := names[m]; !ok {
				if why := refused(m); why != "" {
					errs = append(errs, fmt.Errorf("group %q: unknown member %q%s", g.Name, m, why))
					continue
				}
				// A line a subscription dropped: left out until it is back.
				r.Gone = append(r.Gone, GoneRef{Where: "group", Name: g.Name, Policy: m})
				continue
			}
			if m == g.Name {
				errs = append(errs, fmt.Errorf("group %q contains itself", g.Name))
			}
			kept = append(kept, m)
		}
		rg.Members = kept
		switch {
		case len(rg.Members) == 0 && hadMembers:
			// Every member is gone: reject rather than go out directly.
			rg.Members = []string{PolicyReject}
			rg.Type = GroupSelect
		case len(rg.Members) == 0:
			// Legacy empty groups fall back to DIRECT. DNS detours
			// replace this implicit member with REJECT below.
			rg.Members = []string{PolicyDirect}
			implicitDirect[g.Name] = true
		}
		r.Groups = append(r.Groups, rg)
	}
	r.limitLines(subNames)
	nodeNames := map[string]bool{}
	for _, n := range r.Nodes {
		nodeNames[n.Name] = true
	}
	r.Chains = map[string]string{}
	via := maps.Clone(p.Via)
	if len(patchVia) > 0 && via == nil {
		via = map[string]string{}
	}
	maps.Copy(via, patchVia) // a patch's via wins over the profile's
	for _, n := range slices.Sorted(maps.Keys(via)) {
		v := via[n]
		switch {
		case v == "":
		case !nodeNames[n]:
			if _, ok := names[n]; ok {
				errs = append(errs, fmt.Errorf("via %q: only nodes can go via another policy", n))
			}
			// Otherwise a subscription node that is gone for now: keep
			// the setting for when it comes back.
		case v == PolicyDirect || v == PolicyReject:
			errs = append(errs, fmt.Errorf("via %q: %s is not a proxy; remove the entry to connect directly", n, v))
		case v == n:
			errs = append(errs, fmt.Errorf("via %q: a node cannot go via itself", n))
		default:
			if _, ok := names[v]; !ok {
				if why := refused(v); why != "" {
					errs = append(errs, fmt.Errorf("via %q: unknown node or group %q%s", n, v, why))
				} else {
					// The node does not connect without its hop: that would
					// show this computer's address to the node, which the
					// hop may be there to hide. It fails until v is back.
					r.Gone = append(r.Gone, GoneRef{Where: "via", Name: n, Policy: v, Using: PolicyReject})
					r.Chains[n] = PolicyReject
				}
				continue
			}
			r.Chains[n] = v
		}
	}
	if err := checkCycles(r.Groups, r.Chains); err != nil {
		errs = append(errs, err)
	}
	if len(implicitDirect) > 0 && len(p.DNS.Servers) > 0 {
		protected := r.DNSDetourPolicies()
		for i := range r.Groups {
			g := &r.Groups[i]
			if protected[g.Name] && implicitDirect[g.Name] {
				g.Type, g.Members = GroupSelect, []string{PolicyReject}
			}
		}
	}
	fallback := r.goneFallback()
	if p.Global != "" {
		if _, ok := names[p.Global]; ok {
		} else if why := refused(p.Global); why != "" {
			errs = append(errs, fmt.Errorf("global policy %q is not a proxy or group%s", p.Global, why))
		} else {
			r.globalUse = fallback
			r.Gone = append(r.Gone, GoneRef{Where: "global", Policy: p.Global, Using: fallback})
		}
	}
	ruleSets := map[string]bool{}
	for _, rs := range p.RuleSets {
		if IsASNRuleSet(rs.Name) {
			errs = append(errs, fmt.Errorf("rule set %q: name prefix %s is reserved for IP-ASN", rs.Name, ASNRuleSetPrefix))
		}
		if rs.Name == "" || rs.URL == "" {
			errs = append(errs, errors.New("rule set needs name and url"))
		}
		if rs.Format != "" && rs.Format != "binary" && rs.Format != "source" && rs.Format != RuleSetList {
			errs = append(errs, fmt.Errorf("rule set %q: format %q, want list, binary or source", rs.Name, rs.Format))
		}
		if strings.ContainsAny(rs.Name, ",/\\") {
			errs = append(errs, fmt.Errorf("rule set %q: a name cannot hold a comma or slash", rs.Name))
		}
		if rs.Interval != "" {
			if d, err := time.ParseDuration(rs.Interval); err != nil || d <= 0 {
				errs = append(errs, fmt.Errorf("rule set %q: interval %q, want a duration such as 24h", rs.Name, rs.Interval))
			}
		}
		ruleSets[rs.Name] = true
	}
	hosts, dnsErrs := p.checkDNS(ruleSets)
	r.Hosts = hosts
	errs = append(errs, dnsErrs...)
	errs = append(errs, r.checkDNSDetours(names, isRefused)...)
	listeners := map[string]bool{}
	for _, l := range p.Listeners {
		listeners[l.Name] = true
	}
	// checkRule parses and checks one line of the rules (where "rules")
	// or of a sub-rule table ("sub_rules.NAME").
	checkRule := func(where string, i int, line string, last bool) (Rule, bool) {
		rule, err := ParseRule(line)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s[%d] %q: %w", where, i, line, err))
			return rule, false
		}
		var bad error
		rule.Walk(func(c Rule) {
			if bad != nil {
				return
			}
			switch {
			case c.Type == RuleRuleSet && !ruleSets[c.Value]:
				bad = fmt.Errorf("unknown rule set %q", c.Value)
			case c.Type == RuleInboundName && !listeners[c.Value]:
				bad = fmt.Errorf("unknown listener %q", c.Value)
			}
		})
		switch {
		case bad != nil:
		case rule.Type == RuleMatch && !last:
			bad = errors.New("MATCH must be the last rule")
		case rule.Type == RuleSubRule:
			if _, ok := p.SubRules[rule.Sub]; !ok {
				bad = fmt.Errorf("unknown sub-rule table %q", rule.Sub)
			}
		default:
			if _, ok := names[rule.Policy]; ok {
			} else if why := refused(rule.Policy); why != "" {
				bad = fmt.Errorf("unknown policy %q%s", rule.Policy, why)
			} else {
				// The line is gone for now: the rule stays as written
				// and its traffic uses the fallback meanwhile.
				r.Gone = append(r.Gone, GoneRef{Where: where, Index: i, Line: line, Policy: rule.Policy, Using: fallback})
				rule.Policy = fallback
			}
		}
		if bad != nil {
			errs = append(errs, fmt.Errorf("%s[%d] %q: %w", where, i, line, bad))
			return rule, false
		}
		return rule, true
	}
	var mainSubs []string
	for i, line := range p.Rules {
		if rule, ok := checkRule("rules", i, line, i == len(p.Rules)-1); ok {
			r.Rules = append(r.Rules, rule)
			if rule.Type == RuleSubRule {
				mainSubs = append(mainSubs, rule.Sub)
			}
		}
	}
	if len(p.SubRules) > 0 {
		r.SubRules = map[string][]Rule{}
		edges := map[string][]string{}
		for _, name := range slices.Sorted(maps.Keys(p.SubRules)) {
			lines := p.SubRules[name]
			if !listenerName.MatchString(name) {
				errs = append(errs, fmt.Errorf("sub_rules %q: name must be 1-64 letters, digits, - or _, starting with a letter or digit", name))
				continue
			}
			if names[name] != "" {
				// A table and a policy with one name would make a listener's
				// rules or policy ambiguous to people reading the profile.
				errs = append(errs, fmt.Errorf("sub_rules %q: name already used by %s", name, names[name]))
				continue
			}
			rules := make([]Rule, 0, len(lines))
			for i, line := range lines {
				if rule, ok := checkRule("sub_rules."+name, i, line, i == len(lines)-1); ok {
					rules = append(rules, rule)
					if rule.Type == RuleSubRule {
						edges[name] = append(edges[name], rule.Sub)
					}
				}
			}
			r.SubRules[name] = rules
		}
		if err := subRuleCycle(mainSubs, edges); err != nil {
			errs = append(errs, err)
		}
	}
	errs = append(errs, p.checkListeners(names)...)
	if a := p.LANAuth; a != nil {
		// An empty password is a restored public backup's: devices on the
		// network are refused until it is set again (compile.lanInbounds).
		if err := CheckLANAuth(a.Username, a.Password, true); err != nil {
			errs = append(errs, fmt.Errorf("lan_auth: %w", err))
		}
	}
	for _, l := range p.Listeners {
		if l.Rules == "" && l.Policy != "" {
			if _, ok := names[l.Policy]; ok {
			} else if why := refused(l.Policy); why != "" {
				errs = append(errs, fmt.Errorf("listener %q: unknown policy %q%s", l.Name, l.Policy, why))
			} else {
				if r.ListenerPolicy == nil {
					r.ListenerPolicy = map[string]string{}
				}
				r.ListenerPolicy[l.Name] = fallback
				r.Gone = append(r.Gone, GoneRef{Where: "listener", Name: l.Name, Policy: l.Policy, Using: fallback})
			}
		}
	}
	policyErrs, policyGone := validatePolicies(p.NetworkPolicies, r.Groups, names, p.TailnetPolicy(), isRefused)
	errs = append(errs, policyErrs...)
	r.Gone = append(r.Gone, policyGone...)
	errs = append(errs, validateAndroid(p.Android)...)
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	r.OverrideWarnings = warns
	r.HeaderReach = nodeOps.headerReach()
	return r, nil
}

// checkCycles finds loops through group members and proxy chains (a node
// connecting via a group that, somewhere down, holds the node itself).
func checkCycles(groups []ResolvedGroup, via map[string]string) error {
	next := map[string][]string{}
	for _, g := range groups {
		next[g.Name] = g.Members
	}
	for n, v := range via {
		next[n] = []string{v}
	}
	var order []string
	for _, g := range groups {
		order = append(order, g.Name)
	}
	order = append(order, slices.Sorted(maps.Keys(via))...)
	return findCycle(order, next)
}

// ErrCycle: groups or proxy chains (via) refer to each other in a loop.
var ErrCycle = errors.New("cycle")

func findCycle(order []string, next map[string][]string) error {
	state := map[string]int{} // 0 new, 1 visiting, 2 done
	var visit func(string, []string) error
	visit = func(name string, path []string) error {
		switch state[name] {
		case 1:
			loop := append(path[slices.Index(path, name):], name)
			return fmt.Errorf("%w: %s", ErrCycle, strings.Join(loop, " -> "))
		case 2:
			return nil
		}
		state[name] = 1
		for _, m := range next[name] {
			if _, ok := next[m]; ok {
				if err := visit(m, append(slices.Clone(path), name)); err != nil {
					return err
				}
			}
		}
		state[name] = 2
		return nil
	}
	for _, n := range order {
		if err := visit(n, nil); err != nil {
			return err
		}
	}
	return nil
}

// GlobalPolicy is the policy that global mode sends everything to.
func (r *Resolved) GlobalPolicy() string {
	if r.globalUse != "" {
		return r.globalUse
	}
	if r.Global != "" {
		return r.Global
	}
	// The line chosen on Home, which the app says global mode uses (#415):
	// the first select group that is not an app's own, as Home finds it
	// among the resolved groups.
	for _, g := range r.Groups {
		if g.Type == GroupSelect && !strings.HasPrefix(g.Name, AppGroupPrefix) {
			return g.Name
		}
	}
	if len(r.Groups) > 0 {
		return r.Groups[0].Name
	}
	if len(r.Nodes) > 0 {
		return r.Nodes[0].Name
	}
	return PolicyDirect
}

// Node returns the resolved node with the given name.
func (r *Resolved) Node(name string) (node.Node, bool) {
	for _, n := range r.Nodes {
		if n.Name == name {
			return n, true
		}
	}
	return node.Node{}, false
}

// Group returns the resolved group with the given name.
func (r *Resolved) Group(name string) (ResolvedGroup, bool) {
	for _, g := range r.Groups {
		if g.Name == name {
			return g, true
		}
	}
	return ResolvedGroup{}, false
}
