// Package node defines Linker's protocol-neutral proxy node model and the
// codecs that import nodes from share links and subscriptions.
//
// A Node is what users and agents see. The compile package turns it into
// configuration for a specific core (sing-box today).
package node

import (
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Protocol types Linker understands.
const (
	TypeShadowsocks = "shadowsocks"
	TypeVMess       = "vmess"
	TypeVLESS       = "vless"
	TypeTrojan      = "trojan"
	TypeHysteria2   = "hysteria2"
	TypeTUIC        = "tuic"
	TypeSOCKS       = "socks"
	TypeHTTP        = "http"
	TypeHysteria    = "hysteria" // Hysteria v1
	TypeAnyTLS      = "anytls"
	TypeWireGuard   = "wireguard"
	TypeSSH         = "ssh"
	TypeSnell       = "snell"
)

// Types lists every supported protocol type.
var Types = []string{TypeShadowsocks, TypeVMess, TypeVLESS, TypeTrojan, TypeHysteria2, TypeHysteria, TypeTUIC,
	TypeAnyTLS, TypeWireGuard, TypeSSH, TypeSnell, TypeSOCKS, TypeHTTP}

// Fingerprints are the uTLS client fingerprints the core knows.
var Fingerprints = []string{"chrome", "firefox", "edge", "safari", "360", "qq", "ios", "android", "random", "randomized"}

// Node is one proxy server.
type Node struct {
	Name   string `yaml:"name" json:"name"`
	Type   string `yaml:"type" json:"type"`
	Server string `yaml:"server" json:"server"`
	Port   int    `yaml:"port" json:"port"`

	// Credentials. Which fields apply depends on Type.
	UUID     string `yaml:"uuid,omitempty" json:"uuid,omitempty"`         // vmess, vless, tuic
	Password string `yaml:"password,omitempty" json:"password,omitempty"` // ss, trojan, hy2, hysteria (auth), tuic, anytls, snell (psk), ssh, socks, http
	Username string `yaml:"username,omitempty" json:"username,omitempty"` // socks, http, ssh
	Method   string `yaml:"method,omitempty" json:"method,omitempty"`     // ss cipher
	Plugin   string `yaml:"plugin,omitempty" json:"plugin,omitempty"`     // ss plugin (obfs-local, v2ray-plugin)
	PluginOp string `yaml:"plugin_opts,omitempty" json:"plugin_opts,omitempty"`

	Security string `yaml:"security,omitempty" json:"security,omitempty"` // vmess cipher (auto, aes-128-gcm, ...)
	AlterID  int    `yaml:"alter_id,omitempty" json:"alter_id,omitempty"` // vmess legacy
	Flow     string `yaml:"flow,omitempty" json:"flow,omitempty"`         // vless (xtls-rprx-vision)
	// VMess options.
	GlobalPadding       bool `yaml:"global_padding,omitempty" json:"global_padding,omitempty"`
	AuthenticatedLength bool `yaml:"authenticated_length,omitempty" json:"authenticated_length,omitempty"`

	// Hysteria2 / Hysteria / TUIC / Snell.
	Obfs         string `yaml:"obfs,omitempty" json:"obfs,omitempty"`                   // hy2: salamander; snell: http, tls
	ObfsPassword string `yaml:"obfs_password,omitempty" json:"obfs_password,omitempty"` // hy2 salamander password; hysteria obfs
	ObfsHost     string `yaml:"obfs_host,omitempty" json:"obfs_host,omitempty"`         // snell
	UpMbps       int    `yaml:"up_mbps,omitempty" json:"up_mbps,omitempty"`
	DownMbps     int    `yaml:"down_mbps,omitempty" json:"down_mbps,omitempty"`
	// Ports are extra server ports for port hopping (hy2, hysteria), each
	// a port or a range such as "20000-30000"; HopInterval is how often to
	// switch (e.g. 30s).
	Ports        []string `yaml:"ports,omitempty" json:"ports,omitempty"`
	HopInterval  string   `yaml:"hop_interval,omitempty" json:"hop_interval,omitempty"`
	Congestion   string   `yaml:"congestion,omitempty" json:"congestion,omitempty"` // tuic: bbr, cubic, new_reno
	UDPRelayMode string   `yaml:"udp_relay_mode,omitempty" json:"udp_relay_mode,omitempty"`
	ZeroRTT      bool     `yaml:"zero_rtt,omitempty" json:"zero_rtt,omitempty"`   // tuic
	Heartbeat    string   `yaml:"heartbeat,omitempty" json:"heartbeat,omitempty"` // tuic, e.g. 10s
	Version      int      `yaml:"version,omitempty" json:"version,omitempty"`     // snell: 4, 5 or 6

	// AnyTLS session reuse.
	IdleSessionCheckInterval string `yaml:"idle_session_check_interval,omitempty" json:"idle_session_check_interval,omitempty"`
	IdleSessionTimeout       string `yaml:"idle_session_timeout,omitempty" json:"idle_session_timeout,omitempty"`
	MinIdleSession           int    `yaml:"min_idle_session,omitempty" json:"min_idle_session,omitempty"`

	// SSH keys; the username and password fields above apply too.
	PrivateKey           string   `yaml:"private_key,omitempty" json:"private_key,omitempty"`
	PrivateKeyPassphrase string   `yaml:"private_key_passphrase,omitempty" json:"private_key_passphrase,omitempty"`
	HostKey              []string `yaml:"host_key,omitempty" json:"host_key,omitempty"`
	HostKeyAlgorithms    []string `yaml:"host_key_algorithms,omitempty" json:"host_key_algorithms,omitempty"`

	// WireGuard settings (Type wireguard).
	WireGuard *WireGuard `yaml:"wireguard,omitempty" json:"wireguard,omitempty"`
	// ShadowTLS wraps a shadowsocks node in a ShadowTLS v2/v3 handshake.
	ShadowTLS *ShadowTLS `yaml:"shadow_tls,omitempty" json:"shadow_tls,omitempty"`

	Transport *Transport `yaml:"transport,omitempty" json:"transport,omitempty"`
	TLS       *TLS       `yaml:"tls,omitempty" json:"tls,omitempty"`

	// UDPOverTCP enables UoT for shadowsocks.
	UDPOverTCP bool `yaml:"udp_over_tcp,omitempty" json:"udp_over_tcp,omitempty"`

	// MissingCredentials marks a node restored from a backup without its
	// password, UUID or key, with none on this computer to put back. It
	// is kept (groups and rules stay as they were) but connects nowhere:
	// it compiles to an outbound that refuses every connection, and no
	// placeholder is ever sent to its server. MissingFields names what
	// was left out (CredentialFields names); the mark is cleared once
	// every one of them is given again (Supplies), never merely because
	// the node would validate: socks, http and hysteria log in without
	// credentials too.
	MissingCredentials bool     `yaml:"missing_credentials,omitempty" json:"missing_credentials,omitempty"`
	MissingFields      []string `yaml:"missing_fields,omitempty" json:"missing_fields,omitempty"`
}

// CredentialFields names the credential fields n has set: the fields a
// backup without credentials leaves out.
func (n Node) CredentialFields() []string {
	out := []string{}
	for k, v := range map[string]string{"password": n.Password, "uuid": n.UUID, "username": n.Username, "obfs_password": n.ObfsPassword, "plugin_opts": n.PluginOp,
		"private_key": n.PrivateKey, "private_key_passphrase": n.PrivateKeyPassphrase} {
		if v != "" {
			out = append(out, k)
		}
	}
	if t := n.Transport; t != nil {
		if len(t.Headers) > 0 {
			out = append(out, "transport.headers")
		}
		if t.Path != "" {
			out = append(out, "transport.path")
		}
		if t.ServiceName != "" {
			out = append(out, "transport.service_name")
		}
	}
	if n.TLS != nil && n.TLS.Reality != nil {
		if n.TLS.Reality.PublicKey != "" {
			out = append(out, "tls.reality.public_key")
		}
		if n.TLS.Reality.ShortID != "" {
			out = append(out, "tls.reality.short_id")
		}
	}
	if w := n.WireGuard; w != nil {
		if w.PrivateKey != "" {
			out = append(out, "wireguard.private_key")
		}
		for i, p := range w.Peers {
			if p.PreSharedKey != "" {
				out = append(out, fmt.Sprintf("wireguard.peers.%d.pre_shared_key", i))
			}
		}
		if w.Amnezia != nil && w.Amnezia.HeaderProtectionKey != "" {
			out = append(out, "wireguard.amnezia.header_protection_key")
		}
	}
	if n.ShadowTLS != nil && n.ShadowTLS.Password != "" {
		out = append(out, "shadow_tls.password")
	}
	sort.Strings(out)
	return out
}

// Supplies reports whether n has every one of the credential fields
// missing (a marked node's MissingFields). Nothing named: false, so a
// mark without a list is cleared only by giving the node again.
func (n Node) Supplies(missing []string) bool {
	if len(missing) == 0 {
		return false
	}
	have := n.CredentialFields()
	for _, f := range missing {
		if !slices.Contains(have, f) {
			return false
		}
	}
	return true
}

// Transport is the V2Ray-style transport carried under the protocol.
type Transport struct {
	Type        string            `yaml:"type" json:"type"` // ws, grpc, http (h2), httpupgrade, xhttp
	Path        string            `yaml:"path,omitempty" json:"path,omitempty"`
	Host        string            `yaml:"host,omitempty" json:"host,omitempty"`
	ServiceName string            `yaml:"service_name,omitempty" json:"service_name,omitempty"`
	Headers     map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`
	// WebSocket early data: bytes sent with the handshake, and the header
	// that carries them (default: in the path).
	MaxEarlyData    int    `yaml:"max_early_data,omitempty" json:"max_early_data,omitempty"`
	EarlyDataHeader string `yaml:"early_data_header,omitempty" json:"early_data_header,omitempty"`
	// Mode is XHTTP's upload mode: auto (default), packet-up, stream-up
	// or stream-one.
	Mode string `yaml:"mode,omitempty" json:"mode,omitempty"`
	// Extra are XHTTP's further settings, with Xray's names and values
	// (xPaddingBytes, noGRPCHeader, scMaxEachPostBytes, xmux, ...): the
	// "extra" object of a share link.
	Extra map[string]any `yaml:"extra,omitempty" json:"extra,omitempty"`
}

// XHTTPModes are the upload modes of the xhttp transport.
var XHTTPModes = []string{"auto", "packet-up", "stream-up", "stream-one"}

// WireGuard holds a WireGuard interface and its peers.
type WireGuard struct {
	PrivateKey string `yaml:"private_key" json:"private_key"`
	// LocalAddress are this side's tunnel addresses, e.g. 10.0.0.2/32.
	LocalAddress []string `yaml:"local_address" json:"local_address"`
	MTU          int      `yaml:"mtu,omitempty" json:"mtu,omitempty"`
	// Peers; a peer without a server uses the node's server and port.
	Peers []WireGuardPeer `yaml:"peers" json:"peers"`
	// Amnezia makes the line AmneziaWG; without it, it is plain WireGuard.
	Amnezia *Amnezia `yaml:"amnezia,omitempty" json:"amnezia,omitempty"`
}

// WireGuardPeer is one WireGuard peer.
type WireGuardPeer struct {
	Server       string   `yaml:"server,omitempty" json:"server,omitempty"`
	Port         int      `yaml:"port,omitempty" json:"port,omitempty"`
	PublicKey    string   `yaml:"public_key" json:"public_key"`
	PreSharedKey string   `yaml:"pre_shared_key,omitempty" json:"pre_shared_key,omitempty"`
	AllowedIPs   []string `yaml:"allowed_ips,omitempty" json:"allowed_ips,omitempty"` // default: everything
	// Reserved are the three reserved header bytes some services (Cloudflare WARP) need.
	Reserved []int `yaml:"reserved,omitempty" json:"reserved,omitempty"`
}

// ShadowTLS is the ShadowTLS layer of a shadowsocks node.
type ShadowTLS struct {
	Version     int    `yaml:"version" json:"version"` // 2 or 3
	Password    string `yaml:"password" json:"password"`
	SNI         string `yaml:"sni" json:"sni"` // the real site the handshake borrows
	Fingerprint string `yaml:"fingerprint,omitempty" json:"fingerprint,omitempty"`
}

// ECH is TLS Encrypted Client Hello.
type ECH struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
	// Config is the ECHConfigList, base64 or PEM; empty means look it up
	// in DNS (the HTTPS record of QueryServerName, default the SNI).
	Config          string `yaml:"config,omitempty" json:"config,omitempty"`
	QueryServerName string `yaml:"query_server_name,omitempty" json:"query_server_name,omitempty"`
}

// TLS settings, including REALITY.
type TLS struct {
	Enabled     bool     `yaml:"enabled" json:"enabled"`
	SNI         string   `yaml:"sni,omitempty" json:"sni,omitempty"`
	Insecure    bool     `yaml:"insecure,omitempty" json:"insecure,omitempty"`
	ALPN        []string `yaml:"alpn,omitempty" json:"alpn,omitempty"`
	Fingerprint string   `yaml:"fingerprint,omitempty" json:"fingerprint,omitempty"` // uTLS: chrome, firefox, safari, ...
	// CertSHA256 pins the server's certificate: the SHA-256 of the
	// certificate the server sends, in lowercase hex (Clash's
	// "fingerprint"). A pinned line accepts that certificate whatever its
	// issuer and names, and no other.
	CertSHA256 string   `yaml:"certificate_sha256,omitempty" json:"certificate_sha256,omitempty"`
	Reality    *Reality `yaml:"reality,omitempty" json:"reality,omitempty"`
	ECH        *ECH     `yaml:"ech,omitempty" json:"ech,omitempty"`
}

// CertSHA256Of returns a certificate's SHA-256 as Linker keeps it
// (lowercase hex, no colons) from the forms tools print it in (openssl's
// AB:CD:..., or plain hex in either case), and false when s is not one.
func CertSHA256Of(s string) (string, bool) {
	h := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), ":", ""))
	if len(h) != 64 {
		return "", false
	}
	if _, err := hex.DecodeString(h); err != nil {
		return "", false
	}
	return h, true
}

// Reality holds VLESS REALITY parameters.
type Reality struct {
	PublicKey string `yaml:"public_key" json:"public_key"`
	ShortID   string `yaml:"short_id,omitempty" json:"short_id,omitempty"`
}

// Validate reports the first problem that would stop the node from working.
// TakesTLS says whether lines of type typ can run over TLS in the core.
// Shadowsocks, Snell and SSH have their own encryption (mihomo ignores
// tls: true on them); WireGuard is not TCP; the core's SOCKS client has
// no TLS.
func TakesTLS(typ string) bool {
	switch typ {
	case TypeVMess, TypeVLESS, TypeTrojan, TypeHysteria2, TypeHysteria, TypeTUIC, TypeAnyTLS, TypeHTTP:
		return true
	}
	return false
}

func (n *Node) Validate() error {
	if strings.TrimSpace(n.Name) == "" {
		return errors.New("node has no name")
	}
	if n.Server == "" {
		return fmt.Errorf("node %q: server is empty", n.Name)
	}
	if n.Port <= 0 || n.Port > 65535 {
		return fmt.Errorf("node %q: port %d out of range", n.Name, n.Port)
	}
	// need: the credential checks apply. A node restored without its
	// credentials skips only those (it connects nowhere until they are
	// given); everything else is checked as usual.
	need := !n.MissingCredentials
	if t := n.TLS; t != nil && t.CertSHA256 != "" {
		if _, ok := CertSHA256Of(t.CertSHA256); !ok {
			return fmt.Errorf("node %q: certificate_sha256 %q is not a SHA-256 in hex", n.Name, t.CertSHA256)
		}
	}
	switch n.Type {
	case TypeShadowsocks:
		if n.Method == "" || (need && n.Password == "") {
			return fmt.Errorf("node %q: shadowsocks needs method and password", n.Name)
		}
	case TypeVMess, TypeVLESS:
		if need && n.UUID == "" {
			return fmt.Errorf("node %q: %s needs a uuid", n.Name, n.Type)
		}
	case TypeTrojan, TypeHysteria2, TypeAnyTLS:
		if need && n.Password == "" {
			return fmt.Errorf("node %q: %s needs a password", n.Name, n.Type)
		}
	case TypeHysteria:
		if n.UpMbps <= 0 || n.DownMbps <= 0 {
			return fmt.Errorf("node %q: hysteria needs up and down bandwidth (Mbps)", n.Name)
		}
	case TypeTUIC:
		if need && n.UUID == "" {
			return fmt.Errorf("node %q: tuic needs a uuid", n.Name)
		}
	case TypeSnell:
		if need && n.Password == "" {
			return fmt.Errorf("node %q: snell needs a psk", n.Name)
		}
		switch n.Version {
		case 0, 4, 5, 6:
		default:
			return fmt.Errorf("node %q: snell version %d is not supported (4, 5 and 6 are)", n.Name, n.Version)
		}
		switch n.Obfs {
		case "", "none", "http", "tls":
		default:
			return fmt.Errorf("node %q: snell obfs %q, want http or tls", n.Name, n.Obfs)
		}
		if n.Version == 6 && n.Obfs != "" && n.Obfs != "none" {
			return fmt.Errorf("node %q: snell v6 has no obfs", n.Name)
		}
	case TypeSSH:
		if need && n.Username == "" {
			return fmt.Errorf("node %q: ssh needs a username", n.Name)
		}
	case TypeWireGuard:
		if err := n.WireGuard.validate(need); err != nil {
			return fmt.Errorf("node %q: %w", n.Name, err)
		}
	case TypeSOCKS, TypeHTTP:
	default:
		return fmt.Errorf("node %q: unsupported type %q", n.Name, n.Type)
	}
	if t := n.Transport; t != nil && t.Type == "xhttp" {
		if n.Type != TypeVLESS {
			return fmt.Errorf("node %q: the xhttp transport is supported for vless only", n.Name)
		}
		if t.Mode != "" && !slices.Contains(XHTTPModes, t.Mode) {
			return fmt.Errorf("node %q: xhttp mode %q, want one of %s", n.Name, t.Mode, strings.Join(XHTTPModes, ", "))
		}
	}
	if need && n.TLS != nil && n.TLS.Reality != nil && n.TLS.Reality.PublicKey == "" {
		return fmt.Errorf("node %q: reality needs a public key", n.Name)
	}
	for _, p := range n.Ports {
		if _, _, err := PortRange(p); err != nil {
			return fmt.Errorf("node %q: ports: %w", n.Name, err)
		}
	}
	if st := n.ShadowTLS; st != nil {
		if n.Type != TypeShadowsocks {
			return fmt.Errorf("node %q: shadow_tls only wraps shadowsocks", n.Name)
		}
		if st.Version != 2 && st.Version != 3 {
			return fmt.Errorf("node %q: shadow_tls version %d, want 2 or 3", n.Name, st.Version)
		}
		if (need && st.Password == "") || st.SNI == "" {
			return fmt.Errorf("node %q: shadow_tls needs a password and an sni", n.Name)
		}
	}
	return nil
}

// validate checks the WireGuard settings; the private key only with
// needKey.
func (w *WireGuard) validate(needKey bool) error {
	if w == nil || (needKey && w.PrivateKey == "") {
		return errors.New("wireguard needs a private key")
	}
	if len(w.LocalAddress) == 0 {
		return errors.New("wireguard needs a local address")
	}
	if len(w.Peers) == 0 {
		return errors.New("wireguard needs a peer")
	}
	for i, p := range w.Peers {
		if p.PublicKey == "" {
			return fmt.Errorf("wireguard peer %d needs a public key", i+1)
		}
		if len(p.Reserved) != 0 && len(p.Reserved) != 3 {
			return fmt.Errorf("wireguard peer %d: reserved needs 3 bytes", i+1)
		}
		for _, b := range p.Reserved {
			if b < 0 || b > 255 {
				return fmt.Errorf("wireguard peer %d: reserved byte %d out of range", i+1, b)
			}
		}
		if len(p.Reserved) != 0 && !w.Amnezia.Plain() {
			// AmneziaWG's message types take those bytes.
			return fmt.Errorf("wireguard peer %d: reserved bytes and AmneziaWG settings can't be used together", i+1)
		}
	}
	return w.Amnezia.validate()
}

// PortRange parses "443" or "20000-30000" (also "20000:30000").
func PortRange(s string) (int, int, error) {
	s = strings.TrimSpace(s)
	lo, hi, isRange := strings.Cut(s, "-")
	if !isRange {
		lo, hi, isRange = strings.Cut(s, ":")
	}
	a, err := strconv.Atoi(strings.TrimSpace(lo))
	b := a
	if err == nil && isRange {
		b, err = strconv.Atoi(strings.TrimSpace(hi))
	}
	if err != nil || a < 1 || b > 65535 || a > b {
		return 0, 0, fmt.Errorf("bad port or range %q", s)
	}
	return a, b, nil
}

// Secrets lists the node's secret values, the ones Redacted masks, so a
// log line that happens to contain one can have it masked too.
func (n Node) Secrets() []string {
	out := []string{n.UUID, n.Password, n.ObfsPassword, n.PrivateKey, n.PrivateKeyPassphrase}
	if w := n.WireGuard; w != nil {
		out = append(out, w.PrivateKey)
		for _, p := range w.Peers {
			out = append(out, p.PreSharedKey)
		}
		if w.Amnezia != nil {
			out = append(out, w.Amnezia.HeaderProtectionKey)
		}
	}
	if n.ShadowTLS != nil {
		out = append(out, n.ShadowTLS.Password)
	}
	if n.Transport != nil {
		for k, v := range n.Transport.Headers {
			if !strings.EqualFold(k, "Host") {
				out = append(out, v)
			}
		}
	}
	kept := out[:0]
	for _, v := range out {
		if v != "" {
			kept = append(kept, v)
		}
	}
	return kept
}

// Redacted returns a copy with secrets masked, for logs and API output
// where the caller did not ask for secrets.
func (n Node) Redacted() Node {
	mask := func(s string) string {
		if s == "" {
			return ""
		}
		return "***"
	}
	n.UUID = mask(n.UUID)
	n.Password = mask(n.Password)
	n.ObfsPassword = mask(n.ObfsPassword)
	n.PrivateKey = mask(n.PrivateKey)
	n.PrivateKeyPassphrase = mask(n.PrivateKeyPassphrase)
	if n.WireGuard != nil {
		w := *n.WireGuard
		w.PrivateKey = mask(w.PrivateKey)
		w.Peers = append([]WireGuardPeer(nil), w.Peers...)
		for i := range w.Peers {
			w.Peers[i].PreSharedKey = mask(w.Peers[i].PreSharedKey)
		}
		if w.Amnezia != nil {
			a := *w.Amnezia
			a.HeaderProtectionKey = mask(a.HeaderProtectionKey)
			w.Amnezia = &a
		}
		n.WireGuard = &w
	}
	if n.ShadowTLS != nil {
		st := *n.ShadowTLS
		st.Password = mask(st.Password)
		n.ShadowTLS = &st
	}
	n.Transport = n.Transport.maskHeaders("***")
	return n
}

// SameDestination says whether a and b connect to the same place: the
// same protocol, server, port, TLS server name and transport host. A
// saved secret goes only to the same destination (a changed one needs
// the secret given again).
func SameDestination(a, b Node) bool {
	sni := func(n Node) string {
		if n.TLS == nil {
			return ""
		}
		return n.TLS.SNI
	}
	host := func(n Node) string {
		if n.Transport == nil {
			return ""
		}
		return n.Transport.Host
	}
	return a.Type == b.Type && strings.EqualFold(a.Server, b.Server) && a.Port == b.Port && sni(a) == sni(b) && host(a) == host(b)
}

// maskHeaders is a copy of t with every header value but Host replaced
// by placeholder: a header can carry a token (Authorization, a key).
func (t *Transport) maskHeaders(placeholder string) *Transport {
	if t == nil || len(t.Headers) == 0 {
		return t
	}
	c := *t
	c.Headers = make(map[string]string, len(t.Headers))
	for k, v := range t.Headers {
		if !strings.EqualFold(k, "Host") && v != "" {
			v = placeholder
		}
		c.Headers[k] = v
	}
	return &c
}
