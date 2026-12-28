package core

// Names the compiler (internal/compile) writes into sing-box configs and
// the embedded core and the Linker Helper read back. They live here, not
// in internal/compile, so the Helper does not depend on the compiler: the
// Helper's revision (internal/helperrev) covers only code that runs in it.
// internal/compile defines its names as these (TestSharedNames).
const (
	TagDNSIn     = "dns-in"
	TagDNSDirect = "dns-direct"
	// TagDNSResolver starts the tags of the profile's named DNS servers:
	// the core gives those their own failure and routing rules, and the
	// Helper keeps its DNS takeover when a config with one fails.
	TagDNSResolver = "dns-resolver-"

	// OwnerOutsideUser is the user_id of the Android rule that marks
	// connections of an unknown app or another user (core/singbox
	// android_owner.go).
	OwnerOutsideUser = -1

	// KeyLimits is the config's top-level key for listeners' speed limits
	// (Limits): Linker's own, so the embedded core takes it out before
	// sing-box reads the rest.
	KeyLimits = "linker_limits"
	// ListenerTagPrefix starts the inbound tag of a listener (the
	// profile's extra proxy ports).
	ListenerTagPrefix = "listener:"

	// TUNIPv4Address and TUNIPv6Address identify Linker's own tunnel.
	TUNIPv4Address = "172.19.0.1"
	TUNIPv6Address = "fdfe:dcba:9876::1"

	// DNS servers a DHCP server falls back to in enhanced mode (#290):
	// AliDNS answers fast in mainland China, Cloudflare elsewhere; both
	// are asked at once, so the nearer one wins.
	FallbackDNS1 = "223.5.5.5"
	FallbackDNS2 = "1.1.1.1"

	// Linker's own sing-box outbound types, which only the embedded core
	// registers.
	TypeLoadBalance = "linker-load-balance"
	TypeFallback    = "linker-fallback"
	TypeSmart       = "linker-smart"
	// TypeAmneziaWG is Linker's AmneziaWG endpoint (core/singbox/amneziawg.go).
	TypeAmneziaWG = "linker-amneziawg"
	// TypeAnyTLS is Linker's AnyTLS outbound for lines that pin the
	// server's certificate (core/singbox/anytls.go).
	TypeAnyTLS       = "linker-anytls"
	TypeTailscaleDNS = "linker-tailscale-dns"
	// TypeDNSFallback asks its first server, and its other servers when the
	// first does not answer in time (core/singbox dnsfallback.go).
	TypeDNSFallback = "linker-dns-fallback"
	// TypeDNSSystem answers from the hosts file, then from the per-domain
	// resolvers the system has (on macOS, a VPN's), then asks its upstream
	// server (core/singbox dnssystem.go). Enhanced mode's direct resolver.
	TypeDNSSystem       = "linker-dns-system"
	TypeTailscaleDirect = "linker-tailscale-direct"
	// TypeXHTTP is a VLESS line over Xray's XHTTP transport, which
	// sing-box lacks: the embedded core runs it through Xray in the same
	// process (core/singbox xhttp.go), in builds with the with_xhttp tag.
	TypeXHTTP = "linker-xhttp"

	// Deferred DIRECT resolves only after the route matcher has chosen
	// DIRECT.
	TailscaleResolveDirect = "direct"
	TailscaleResolvePolicy = "policy"

	// Load-balance strategies, as the outbound takes them.
	StrategyRoundRobin        = "round-robin"
	StrategyConsistentHashing = "consistent-hashing"

	// PolicyDirect is the DIRECT policy's name.
	PolicyDirect = "DIRECT"
	// PolicyReject is the REJECT policy's name.
	PolicyReject = "REJECT"
)

// FeatureLimits: the core reads KeyLimits. A Linker Helper lists what it
// can do (HelperFeatures) in its info, so this Linker tests for the
// feature, not for its own revision: an unrelated Helper change does not
// switch a feature off.
const FeatureLimits = "limits"

// FeatureDeviceMAC captures passive neighbor identity before routing and tracking.
const FeatureDeviceMAC = "device_mac"

// MaxLimit is the highest Limit rate taken, in bytes per second: 100
// Gbit/s, far above any real listener.
const MaxLimit = 100_000_000_000 / 8

// FeatureUnboundDial: the Helper takes a line that binds the unspecified
// address (inet4_bind_address 0.0.0.0, inet6_bind_address ::), which turns
// the default interface binding off for lines on the tailnet.
const FeatureUnboundDial = "unbound_dial"

// FeatureSystemDNS: the Helper takes TypeDNSSystem DNS servers.
const FeatureSystemDNS = "system_dns"

// FeatureXHTTP: the Helper runs TypeXHTTP lines (built with with_xhttp).
const FeatureXHTTP = "xhttp"

// FeatureCertificatePin: the Helper runs TypeAnyTLS lines, which pin the
// server's certificate.
const FeatureCertificatePin = "certificate_sha256"

// FeatureRuleSetUpdate: the Helper takes new contents for a rule set while
// its core runs (RuleSetUpdater).
const FeatureRuleSetUpdate = "ruleset_update"

// HelperFeatures are the features of this build's Helper.
var HelperFeatures = append([]string{FeatureLimits, FeatureDeviceMAC, FeatureUnboundDial, FeatureSystemDNS, FeatureCertificatePin, FeatureRuleSetUpdate}, xhttpFeature...)

// Limit is a listener's speed limit in bytes per second, each direction
// shared by all its connections (TCP and UDP); 0 is none. Down is toward
// the client, Up from it. Under KeyLimits, by inbound tag; a listener
// without a limit is listed with zeros, so a limit set later reaches its
// open connections.
type Limit struct {
	Down int64 `json:"down,omitempty"`
	Up   int64 `json:"up,omitempty"`
}
