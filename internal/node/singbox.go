package node

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// FormatSingBox is a sing-box JSON config (or just its outbounds), as the
// official sing-box apps take as a subscription.
const FormatSingBox = "singbox"

// errChain is why an outbound that dials through another proxy is left
// out, as for Surge subscriptions.
var errChain = errors.New("subscription proxy chains require a profile-level via mapping")

// looksLikeSingBox reports whether body is JSON: a sing-box config or a
// bare list of its outbounds. Share links, base64, Clash and Surge never
// start with a brace or a bracket and parse as JSON.
func looksLikeSingBox(body []byte) bool {
	if len(body) == 0 || (body[0] != '{' && body[0] != '[') {
		return false
	}
	return json.Valid(body)
}

// sbObj is one JSON object of a sing-box config.
type sbObj map[string]any

func (o sbObj) str(key string) string {
	switch v := o[key].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

func (o sbObj) int(key string) int {
	switch v := o[key].(type) {
	case float64:
		return int(v)
	case string:
		i, _ := strconv.Atoi(strings.TrimSpace(v))
		return i
	}
	return 0
}

func (o sbObj) bool(key string) bool {
	b, _ := o[key].(bool)
	return b
}

func (o sbObj) obj(key string) sbObj {
	m, _ := o[key].(map[string]any)
	return sbObj(m)
}

// strs reads a sing-box "listable": one string or a list of them.
func (o sbObj) strs(key string) []string {
	switch v := o[key].(type) {
	case string:
		if v != "" {
			return []string{v}
		}
	case []any:
		var out []string
		for _, x := range v {
			if s, ok := x.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func (o sbObj) list(key string) []sbObj {
	raw, _ := o[key].([]any)
	var out []sbObj
	for _, x := range raw {
		if m, ok := x.(map[string]any); ok {
			out = append(out, sbObj(m))
		}
	}
	return out
}

// parseSingBox reads the proxy outbounds and endpoints of a sing-box
// config, the inverse of the singbox export. Outbounds that are not
// proxies (direct, block, dns, selector, urltest) are left out quietly;
// proxies Linker cannot hold are listed in Skipped.
func parseSingBox(body []byte) (*ImportResult, error) {
	var raw any
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("sing-box JSON: %v", err)
	}
	var outbounds, endpoints []sbObj
	switch v := raw.(type) {
	case []any:
		outbounds = sbObj{"o": v}.list("o")
	case map[string]any:
		c := sbObj(v)
		if _, ok := c["outbounds"]; !ok {
			if _, ok := c["endpoints"]; !ok {
				return nil, fmt.Errorf("JSON is not a sing-box config: it has no outbounds or endpoints")
			}
		}
		outbounds, endpoints = c.list("outbounds"), c.list("endpoints")
	}
	byTag := map[string]sbObj{}
	for _, o := range outbounds {
		if t := o.str("tag"); t != "" {
			byTag[t] = o
		}
	}
	res := &ImportResult{Format: FormatSingBox}
	carried := map[string]bool{} // shadowtls outbounds a shadowsocks one dials through
	var tls []sbObj
	for _, o := range outbounds {
		switch o.str("type") {
		case "direct", "block", "dns", "selector", "urltest":
			continue
		case "shadowtls":
			tls = append(tls, o)
			continue
		}
		n, err := fromSingBox(o, byTag, carried)
		if err != nil {
			res.Skipped = append(res.Skipped, SkippedItem{Item: sbItem(o), Reason: err.Error()})
			continue
		}
		res.Nodes = append(res.Nodes, *n)
	}
	for _, o := range tls {
		if !carried[o.str("tag")] {
			res.Skipped = append(res.Skipped, SkippedItem{Item: sbItem(o), Reason: "a shadowtls outbound only carries a shadowsocks one (detour), and none dials through it"})
		}
	}
	for _, e := range endpoints {
		if typ := e.str("type"); typ != "wireguard" && typ != "linker-amneziawg" {
			res.Skipped = append(res.Skipped, SkippedItem{Item: sbItem(e), Reason: fmt.Sprintf("endpoint type %q is not supported", typ)})
			continue
		}
		n, err := singBoxWireGuardEndpoint(e)
		if err != nil {
			res.Skipped = append(res.Skipped, SkippedItem{Item: sbItem(e), Reason: err.Error()})
			continue
		}
		res.Nodes = append(res.Nodes, *n)
	}
	if len(res.Nodes) == 0 && len(res.Skipped) == 0 {
		return nil, fmt.Errorf("sing-box config has no proxy outbounds")
	}
	return res, nil
}

func sbItem(o sbObj) string {
	if t := o.str("tag"); t != "" {
		return o.str("type") + " " + t
	}
	return o.str("type")
}

func sbName(o sbObj) string {
	if t := strings.TrimSpace(o.str("tag")); t != "" {
		return t
	}
	return fmt.Sprintf("%s %s:%d", o.str("type"), o.str("server"), o.int("server_port"))
}

// fromSingBox turns one proxy outbound into a node.
func fromSingBox(o sbObj, byTag map[string]sbObj, carried map[string]bool) (*Node, error) {
	typ := o.str("type")
	if typ == "linker-anytls" { // Linker's AnyTLS with a pinned certificate, as it exports it
		typ = TypeAnyTLS
	}
	n := &Node{Name: sbName(o), Type: typ, Server: o.str("server"), Port: o.int("server_port")}
	switch typ {
	case TypeShadowsocks:
		n.Method, n.Password = o.str("method"), o.str("password")
		n.Plugin, n.PluginOp = o.str("plugin"), o.str("plugin_opts")
		n.UDPOverTCP = o.bool("udp_over_tcp") || o.obj("udp_over_tcp").bool("enabled")
	case TypeVMess:
		n.UUID, n.Security, n.AlterID = o.str("uuid"), o.str("security"), o.int("alter_id")
		n.GlobalPadding, n.AuthenticatedLength = o.bool("global_padding"), o.bool("authenticated_length")
	case TypeVLESS:
		n.UUID, n.Flow = o.str("uuid"), o.str("flow")
	case TypeTrojan:
		n.Password = o.str("password")
	case TypeHysteria2:
		n.Password = o.str("password")
		n.UpMbps, n.DownMbps = o.int("up_mbps"), o.int("down_mbps")
		if ob := o.obj("obfs"); len(ob) > 0 {
			n.Obfs, n.ObfsPassword = ob.str("type"), ob.str("password")
		}
		n.Ports, n.HopInterval = sbPorts(o.strs("server_ports")), o.str("hop_interval")
	case TypeHysteria:
		n.Password = o.str("auth_str")
		if a := o.str("auth"); n.Password == "" && a != "" {
			b, err := base64.StdEncoding.DecodeString(a)
			if err != nil {
				return nil, fmt.Errorf("auth is not base64")
			}
			n.Password = string(b)
		}
		n.UpMbps, n.DownMbps = o.int("up_mbps"), o.int("down_mbps")
		if n.UpMbps == 0 {
			n.UpMbps = sbMbps(o.str("up"))
		}
		if n.DownMbps == 0 {
			n.DownMbps = sbMbps(o.str("down"))
		}
		n.ObfsPassword = o.str("obfs")
		n.Ports, n.HopInterval = sbPorts(o.strs("server_ports")), o.str("hop_interval")
	case TypeAnyTLS:
		n.Password = o.str("password")
		n.IdleSessionCheckInterval, n.IdleSessionTimeout = o.str("idle_session_check_interval"), o.str("idle_session_timeout")
		n.MinIdleSession = o.int("min_idle_session")
	case TypeSnell:
		n.Password, n.Version = o.str("psk"), o.int("version")
		n.Obfs, n.ObfsHost = o.str("obfs_mode"), o.str("obfs_host")
	case TypeSSH:
		n.Username, n.Password = o.str("user"), o.str("password")
		if o.str("private_key_path") != "" {
			return nil, fmt.Errorf("private_key_path names a file on another computer; put the key itself in private_key")
		}
		n.PrivateKey = strings.Join(o.strs("private_key"), "\n")
		n.PrivateKeyPassphrase = o.str("private_key_passphrase")
		n.HostKey, n.HostKeyAlgorithms = o.strs("host_key"), o.strs("host_key_algorithms")
		if n.Port == 0 {
			n.Port = 22
		}
	case TypeTUIC:
		n.UUID, n.Password = o.str("uuid"), o.str("password")
		n.Congestion, n.UDPRelayMode = o.str("congestion_control"), o.str("udp_relay_mode")
		n.ZeroRTT, n.Heartbeat = o.bool("zero_rtt_handshake"), o.str("heartbeat")
	case TypeSOCKS:
		if v := o.str("version"); v != "" && v != "5" {
			return nil, fmt.Errorf("SOCKS%s is not supported (SOCKS5 is)", v)
		}
		n.Username, n.Password = o.str("username"), o.str("password")
	case TypeHTTP:
		n.Username, n.Password = o.str("username"), o.str("password")
	case TypeWireGuard:
		return singBoxWireGuardOutbound(o)
	case "":
		return nil, fmt.Errorf("outbound has no type")
	default:
		return nil, fmt.Errorf("type %q is not supported", typ)
	}
	if d := o.str("detour"); d != "" {
		via, ok := byTag[d]
		switch {
		case !ok:
			return nil, fmt.Errorf("detour %q is not in this config", d)
		case via.str("type") == "direct":
		case via.str("type") == "shadowtls" && typ == TypeShadowsocks:
			// ShadowTLS carries the shadowsocks stream and connects to the
			// server itself.
			t := via.obj("tls")
			n.ShadowTLS = &ShadowTLS{Version: via.int("version"), Password: via.str("password"), SNI: t.str("server_name")}
			if u := t.obj("utls"); u.bool("enabled") {
				n.ShadowTLS.Fingerprint = u.str("fingerprint")
			}
			n.Server, n.Port = via.str("server"), via.int("server_port")
			carried[d] = true
		case via.str("type") == "shadowtls":
			return nil, fmt.Errorf("only shadowsocks can dial through shadowtls")
		default:
			return nil, errChain
		}
	}
	tls, err := singBoxTLS(o, n)
	if err != nil {
		return nil, err
	}
	n.TLS = tls
	if t := o.obj("transport"); len(t) > 0 {
		tr, err := singBoxTransport(t)
		if err != nil {
			return nil, err
		}
		n.Transport = tr
	}
	if err := n.Validate(); err != nil {
		return nil, err
	}
	return n, nil
}

func singBoxTLS(o sbObj, n *Node) (*TLS, error) {
	t := o.obj("tls")
	if !t.bool("enabled") {
		return nil, nil
	}
	if t.str("certificate_path") != "" || t.str("client_certificate_path") != "" {
		return nil, fmt.Errorf("tls names certificate files on another computer")
	}
	tls := &TLS{Enabled: true, SNI: t.str("server_name"), Insecure: t.bool("insecure"), ALPN: t.strs("alpn")}
	// The export writes the server as the name when none is set; the core
	// does the same, so a name equal to it is left unset.
	if _, err := netip.ParseAddr(n.Server); err != nil && strings.EqualFold(tls.SNI, n.Server) {
		tls.SNI = ""
	}
	if u := t.obj("utls"); u.bool("enabled") {
		tls.Fingerprint = u.str("fingerprint")
	}
	if r := t.obj("reality"); r.bool("enabled") {
		tls.Reality = &Reality{PublicKey: r.str("public_key"), ShortID: r.str("short_id")}
	}
	// A pinned certificate: Linker's AnyTLS writes it in hex next to tls;
	// sing-box 1.15 has tls.certificate_sha256, in base64.
	pins := o.strs("certificate_sha256")
	for _, s := range t.strs("certificate_sha256") {
		if b, err := base64.StdEncoding.DecodeString(s); err == nil {
			pins = append(pins, hex.EncodeToString(b))
		}
	}
	if len(pins) > 0 {
		pin, ok := CertSHA256Of(pins[0])
		if !ok {
			return nil, fmt.Errorf("certificate_sha256 %q is not a SHA-256", pins[0])
		}
		tls.CertSHA256 = pin
	}
	if e := t.obj("ech"); e.bool("enabled") {
		if e.str("config_path") != "" {
			return nil, fmt.Errorf("tls ech names a config file on another computer")
		}
		tls.ECH = &ECH{Enabled: true, Config: echBase64(e.strs("config")), QueryServerName: e.str("query_server_name")}
	}
	// What the export adds for Hysteria when the node has no ALPN.
	if n.Type == TypeHysteria && len(tls.ALPN) == 1 && tls.ALPN[0] == "hysteria" {
		tls.ALPN = nil
	}
	return tls, nil
}

// echBase64 turns sing-box's PEM lines back into the bare base64 Clash
// and share links carry.
func echBase64(lines []string) string {
	var body []string
	for _, l := range lines {
		for _, s := range strings.Split(l, "\n") {
			if s = strings.TrimSpace(s); s != "" && !strings.HasPrefix(s, "-----") {
				body = append(body, s)
			}
		}
	}
	return strings.Join(body, "")
}

func singBoxTransport(t sbObj) (*Transport, error) {
	tr := &Transport{Type: t.str("type")}
	switch tr.Type {
	case "ws":
		tr.Path = t.str("path")
		for k, v := range sbHeaders(t.obj("headers")) {
			if strings.EqualFold(k, "Host") {
				tr.Host = v
				continue
			}
			if tr.Headers == nil {
				tr.Headers = map[string]string{}
			}
			tr.Headers[k] = v
		}
		tr.MaxEarlyData, tr.EarlyDataHeader = t.int("max_early_data"), t.str("early_data_header_name")
	case "grpc":
		tr.ServiceName = t.str("service_name")
	case "http":
		if h := t.strs("host"); len(h) > 0 {
			tr.Host = h[0]
		}
		tr.Path = t.str("path")
	case "httpupgrade":
		tr.Host, tr.Path = t.str("host"), t.str("path")
	default:
		return nil, fmt.Errorf("transport %q is not supported", tr.Type)
	}
	return tr, nil
}

// sbHeaders reads HTTP headers, each one value or a list (the first kept).
func sbHeaders(h sbObj) map[string]string {
	out := map[string]string{}
	for k := range h {
		if v := h.strs(k); len(v) > 0 {
			out[k] = v[0]
		}
	}
	return out
}

// sbPorts turns sing-box's "20000:30000" into Linker's "20000-30000".
func sbPorts(ports []string) []string {
	var out []string
	for _, p := range ports {
		lo, hi, err := PortRange(p)
		switch {
		case err != nil:
			out = append(out, p) // Validate says what is wrong with it
		case lo == hi:
			out = append(out, strconv.Itoa(lo))
		default:
			out = append(out, fmt.Sprintf("%d-%d", lo, hi))
		}
	}
	return out
}

// sbMbps reads Hysteria's "100 Mbps" bandwidth (Mbps, Gbps, Kbps, or
// bytes per second spelled MBps and so on) as whole Mbps.
func sbMbps(s string) int {
	s = strings.TrimSpace(s)
	i := strings.IndexFunc(s, func(r rune) bool { return (r < '0' || r > '9') && r != '.' })
	if i <= 0 {
		v, _ := strconv.Atoi(s)
		return v
	}
	v, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return 0
	}
	switch strings.TrimSpace(s[i:]) {
	case "Kbps", "kbps":
		v /= 1000
	case "Gbps", "gbps":
		v *= 1000
	case "Tbps", "tbps":
		v *= 1000000
	case "KBps", "kBps":
		v = v * 8 / 1000
	case "MBps":
		v *= 8
	case "GBps":
		v *= 8000
	case "Bps":
		v = v * 8 / 1000000
	}
	return int(v)
}

func sbReserved(o sbObj, key string) []int {
	raw, _ := o[key].([]any)
	var out []int
	for _, x := range raw {
		if f, ok := x.(float64); ok {
			out = append(out, int(f))
		}
	}
	return out
}

// wireGuardNode finishes a WireGuard node: its server and port are its
// first peer's.
func wireGuardNode(name string, w *WireGuard) (*Node, error) {
	if len(w.Peers) == 0 {
		return nil, fmt.Errorf("wireguard has no peers")
	}
	n := &Node{Name: name, Type: TypeWireGuard, Server: w.Peers[0].Server, Port: w.Peers[0].Port, WireGuard: w}
	if err := n.Validate(); err != nil {
		return nil, err
	}
	return n, nil
}

// singBoxWireGuardEndpoint reads a wireguard endpoint (sing-box 1.11+).
func singBoxWireGuardEndpoint(e sbObj) (*Node, error) {
	w := &WireGuard{PrivateKey: e.str("private_key"), LocalAddress: e.strs("address"), MTU: e.int("mtu")}
	for _, p := range e.list("peers") {
		w.Peers = append(w.Peers, WireGuardPeer{Server: p.str("address"), Port: p.int("port"), PublicKey: p.str("public_key"),
			PreSharedKey: p.str("pre_shared_key"), AllowedIPs: p.strs("allowed_ips"), Reserved: sbReserved(p, "reserved")})
	}
	// Linker's own AmneziaWG endpoint ("linker-amneziawg"), as it exports it.
	if opt := e.obj("amnezia"); len(opt) > 0 {
		a := &Amnezia{}
		for k, v := range opt {
			if !isAmneziaKey(k) {
				return nil, fmt.Errorf("amnezia: unknown setting %q", k)
			}
			if err := a.set(k, fmt.Sprint(v)); err != nil {
				return nil, err
			}
		}
		if !a.Plain() {
			w.Amnezia = a
		}
	}
	return wireGuardNode(sbName(e), w)
}

// singBoxWireGuardOutbound reads the wireguard outbound of sing-box
// before 1.11, which providers still serve: one peer inline, or a list.
func singBoxWireGuardOutbound(o sbObj) (*Node, error) {
	w := &WireGuard{PrivateKey: o.str("private_key"), LocalAddress: o.strs("local_address"), MTU: o.int("mtu")}
	if peers := o.list("peers"); len(peers) > 0 {
		for _, p := range peers {
			w.Peers = append(w.Peers, WireGuardPeer{Server: p.str("server"), Port: p.int("server_port"), PublicKey: p.str("public_key"),
				PreSharedKey: p.str("pre_shared_key"), AllowedIPs: p.strs("allowed_ips"), Reserved: sbReserved(p, "reserved")})
		}
	} else {
		w.Peers = []WireGuardPeer{{Server: o.str("server"), Port: o.int("server_port"), PublicKey: o.str("peer_public_key"),
			PreSharedKey: o.str("pre_shared_key"), Reserved: sbReserved(o, "reserved")}}
	}
	if o.str("detour") != "" {
		return nil, errChain
	}
	return wireGuardNode(sbName(o), w)
}
