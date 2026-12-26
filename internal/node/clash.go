package node

import (
	"fmt"
	"strconv"
	"strings"
)

// ClashProxy is one entry of a Clash / mihomo `proxies:` list. Fields are
// kept as a generic map because Clash proxy schemas vary per type.
type ClashProxy map[string]any

func (p ClashProxy) str(key string) string {
	switch v := p[key].(type) {
	case string:
		return v
	case int:
		return strconv.Itoa(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

func (p ClashProxy) int(key string) int {
	switch v := p[key].(type) {
	case int:
		return v
	case float64:
		return int(v)
	case string:
		// Clash allows "100 Mbps" style bandwidth strings.
		f := strings.Fields(v)
		if len(f) > 0 {
			i, _ := strconv.Atoi(f[0])
			return i
		}
	}
	return 0
}

func (p ClashProxy) bool(key string) bool {
	switch v := p[key].(type) {
	case bool:
		return v
	case string:
		return v == "true"
	}
	return false
}

func (p ClashProxy) sub(key string) ClashProxy {
	switch m := p[key].(type) {
	case ClashProxy: // yaml.v3 decodes nested maps with the parent's map type
		return m
	case map[string]any:
		return ClashProxy(m)
	}
	return ClashProxy{}
}

func (p ClashProxy) strs(key string) []string {
	switch v := p[key].(type) {
	case []any:
		out := make([]string, 0, len(v))
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case string:
		if v == "" {
			return nil
		}
		return strings.Split(v, ",")
	}
	return nil
}

// FromClash converts a Clash proxy entry into a Node.
func FromClash(p ClashProxy) (*Node, error) {
	n := &Node{Name: p.str("name"), Server: p.str("server"), Port: p.int("port")}
	typ := p.str("type")
	switch typ {
	case "ss":
		n.Type = TypeShadowsocks
		n.Method = p.str("cipher")
		n.Password = p.str("password")
		n.UDPOverTCP = p.bool("udp-over-tcp")
		if plugin := p.str("plugin"); plugin != "" {
			opts := p.sub("plugin-opts")
			switch plugin {
			case "obfs":
				n.Plugin = "obfs-local"
				n.PluginOp = "obfs=" + firstNonEmpty(opts.str("mode"), "http")
				if h := opts.str("host"); h != "" {
					n.PluginOp += ";obfs-host=" + h
				}
			case "v2ray-plugin":
				n.Plugin = "v2ray-plugin"
				parts := []string{"mode=" + firstNonEmpty(opts.str("mode"), "websocket")}
				if opts.bool("tls") {
					parts = append(parts, "tls")
				}
				if h := opts.str("host"); h != "" {
					parts = append(parts, "host="+h)
				}
				if path := opts.str("path"); path != "" {
					parts = append(parts, "path="+path)
				}
				n.PluginOp = strings.Join(parts, ";")
			case "shadow-tls":
				n.ShadowTLS = &ShadowTLS{
					Version: opts.int("version"), Password: opts.str("password"), SNI: opts.str("host"),
					Fingerprint: p.str("client-fingerprint"),
				}
				if n.ShadowTLS.Version == 0 {
					n.ShadowTLS.Version = 2 // mihomo's default
				}
			default:
				return nil, fmt.Errorf("clash proxy %q: unsupported ss plugin %q", n.Name, plugin)
			}
		}
	case "vmess":
		n.Type = TypeVMess
		n.UUID = p.str("uuid")
		n.AlterID = p.int("alterId")
		n.Security = firstNonEmpty(p.str("cipher"), "auto")
		n.GlobalPadding = p.bool("global-padding")
		n.AuthenticatedLength = p.bool("authenticated-length")
	case "vless":
		n.Type = TypeVLESS
		n.UUID = p.str("uuid")
		n.Flow = strings.TrimSuffix(p.str("flow"), "-udp443")
		if enc := p.str("encryption"); enc != "" && enc != "none" {
			// Xray's VLESS encryption (mlkem768x25519plus...): without it
			// the server refuses every connection.
			return nil, fmt.Errorf("clash proxy %q: VLESS encryption %q is not supported by the sing-box core", n.Name, strings.SplitN(enc, ".", 2)[0])
		}
	case "trojan":
		n.Type = TypeTrojan
		n.Password = p.str("password")
	case "hysteria2", "hy2":
		n.Type = TypeHysteria2
		n.Password = p.str("password")
		n.Obfs = p.str("obfs")
		n.ObfsPassword = p.str("obfs-password")
		n.UpMbps = mbps(p.str("up"))
		n.DownMbps = mbps(p.str("down"))
		n.Ports = splitList(p.str("ports"))
		n.HopInterval = seconds(p.str("hop-interval"))
	case "hysteria":
		n.Type = TypeHysteria
		if proto := p.str("protocol"); proto != "" && proto != "udp" {
			return nil, fmt.Errorf("clash proxy %q: hysteria protocol %q is not supported (only udp)", n.Name, proto)
		}
		n.Password = p.str("auth-str")
		if n.Password == "" && p.str("auth") != "" {
			dec, err := decodeB64(p.str("auth"))
			if err != nil {
				return nil, fmt.Errorf("clash proxy %q: hysteria auth is not base64", n.Name)
			}
			n.Password = string(dec)
		}
		n.ObfsPassword = p.str("obfs")
		n.UpMbps = mbps(p.str("up"))
		n.DownMbps = mbps(p.str("down"))
		n.Ports = splitList(p.str("ports"))
		n.HopInterval = seconds(p.str("hop-interval"))
	case "tuic":
		n.Type = TypeTUIC
		n.UUID = p.str("uuid")
		n.Password = p.str("password")
		if n.UUID == "" && p.str("token") != "" {
			return nil, fmt.Errorf("clash proxy %q: TUIC v4 (token) is not supported; use TUIC v5", n.Name)
		}
		n.Congestion = p.str("congestion-controller")
		n.UDPRelayMode = p.str("udp-relay-mode")
		n.ZeroRTT = p.bool("reduce-rtt")
		if hb := p.str("heartbeat-interval"); hb != "" {
			n.Heartbeat = millis(hb)
		}
	case "anytls":
		n.Type = TypeAnyTLS
		n.Password = p.str("password")
		n.IdleSessionCheckInterval = seconds(p.str("idle-session-check-interval"))
		n.IdleSessionTimeout = seconds(p.str("idle-session-timeout"))
		n.MinIdleSession = p.int("min-idle-session")
	case "snell":
		n.Type = TypeSnell
		n.Password = p.str("psk")
		n.Version = p.int("version")
		if n.Version == 0 {
			n.Version = 1 // mihomo's default; reported as unsupported below
		}
		if o := p.sub("obfs-opts"); len(o) > 0 {
			n.Obfs, n.ObfsHost = o.str("mode"), o.str("host")
		}
	case "ssh":
		n.Type = TypeSSH
		n.Username = p.str("username")
		n.Password = p.str("password")
		n.PrivateKey = p.str("private-key")
		n.PrivateKeyPassphrase = p.str("private-key-passphrase")
		n.HostKey = p.strs("host-key")
		n.HostKeyAlgorithms = p.strs("host-key-algorithms")
	case "wireguard":
		n.Type = TypeWireGuard
		w, err := clashWireGuard(p)
		if err != nil {
			return nil, fmt.Errorf("clash proxy %q: %w", n.Name, err)
		}
		n.WireGuard = w
		if n.Server == "" && len(w.Peers) > 0 {
			n.Server, n.Port = w.Peers[0].Server, w.Peers[0].Port
		}
		if err := n.Validate(); err != nil {
			return nil, err
		}
		return n, nil
	case "socks5":
		n.Type = TypeSOCKS
		n.Username, n.Password = p.str("username"), p.str("password")
	case "http":
		n.Type = TypeHTTP
		n.Username, n.Password = p.str("username"), p.str("password")
	case "naive":
		return nil, fmt.Errorf("clash proxy %q: naive is not supported yet", n.Name)
	default:
		return nil, fmt.Errorf("clash proxy %q: unsupported type %q", n.Name, typ)
	}

	switch network := p.str("network"); network {
	case "", "tcp":
	case "ws":
		ws := p.sub("ws-opts")
		n.Transport = &Transport{Type: "ws", Path: ws.str("path"), MaxEarlyData: ws.int("max-early-data"), EarlyDataHeader: ws.str("early-data-header-name")}
		for k := range ws.sub("headers") {
			if strings.EqualFold(k, "host") {
				n.Transport.Host = ws.sub("headers").str(k)
				continue
			}
			if n.Transport.Headers == nil {
				n.Transport.Headers = map[string]string{}
			}
			n.Transport.Headers[k] = ws.sub("headers").str(k)
		}
		if ws.bool("v2ray-http-upgrade") {
			n.Transport.Type = "httpupgrade"
			n.Transport.MaxEarlyData, n.Transport.EarlyDataHeader = 0, ""
		}
	case "grpc":
		n.Transport = &Transport{Type: "grpc", ServiceName: p.sub("grpc-opts").str("grpc-service-name")}
	case "h2":
		h2 := p.sub("h2-opts")
		hosts := h2.strs("host")
		n.Transport = &Transport{Type: "http", Path: h2.str("path")}
		if len(hosts) > 0 {
			n.Transport.Host = hosts[0]
		}
	case "http":
		h := p.sub("http-opts")
		paths := h.strs("path")
		n.Transport = &Transport{Type: "http"}
		if len(paths) > 0 {
			n.Transport.Path = paths[0]
		}
	case "xhttp", "splithttp":
		if n.Type != TypeVLESS {
			return nil, unsupported(SkipXHTTP, "clash proxy %q: uses the XHTTP transport, which Linker supports for VLESS only", n.Name)
		}
		if !XHTTPBuilt {
			return nil, unsupported(SkipXHTTP, "clash proxy %q: uses the XHTTP transport, which this build of Linker can't connect with", n.Name)
		}
		tr, err := clashXHTTP(p.sub("xhttp-opts"))
		if err != nil {
			return nil, fmt.Errorf("clash proxy %q: %w", n.Name, err)
		}
		n.Transport = tr
	default:
		return nil, fmt.Errorf("clash proxy %q: unsupported network %q", n.Name, network)
	}

	if p.bool("tls") && !TakesTLS(n.Type) {
		if n.Type == TypeSOCKS {
			return nil, unsupported(SkipTLS, "clash proxy %q: is a SOCKS5 line over TLS, which Linker can't connect with", n.Name)
		}
		// mihomo ignores tls on shadowsocks, snell and ssh lines (their
		// own encryption); so does Linker. Shadowsocks' plugins keep theirs.
	}
	tlsOn := p.bool("tls") && TakesTLS(n.Type) || n.Type == TypeTrojan || n.Type == TypeHysteria2 || n.Type == TypeHysteria || n.Type == TypeTUIC || n.Type == TypeAnyTLS
	if tlsOn {
		n.TLS = &TLS{
			Enabled:     true,
			SNI:         firstNonEmpty(p.str("servername"), p.str("sni")),
			Insecure:    p.bool("skip-cert-verify"),
			ALPN:        p.strs("alpn"),
			Fingerprint: p.str("client-fingerprint"),
		}
		// mihomo's fingerprint pins the server's certificate. A value that
		// is not a SHA-256 is left out (mihomo refuses such a line).
		if fp, ok := CertSHA256Of(p.str("fingerprint")); ok {
			n.TLS.CertSHA256 = fp
		}
		if r := p.sub("reality-opts"); len(r) > 0 {
			n.TLS.Reality = realityOf(r.str("public-key"), r.str("short-id"))
			if n.TLS.Fingerprint == "" {
				n.TLS.Fingerprint = "chrome"
			}
		}
		if e := p.sub("ech-opts"); e.bool("enable") {
			n.TLS.ECH = &ECH{Enabled: true, Config: e.str("config"), QueryServerName: e.str("query-server-name")}
		}
		// mihomo's vmess and vless send the ws Host header as the TLS
		// server name when servername is not set: lines behind a CDN
		// (server an IP or another name) depend on it.
		if n.TLS.SNI == "" && n.TLS.Reality == nil && (n.Type == TypeVMess || n.Type == TypeVLESS) &&
			n.Transport != nil && (n.Transport.Type == "ws" || n.Transport.Type == "httpupgrade") {
			n.TLS.SNI = n.Transport.Host
		}
	}
	if err := n.Validate(); err != nil {
		return nil, err
	}
	return n, nil
}

// seconds turns Clash's plain-number durations (seconds) into Go
// durations; values with a unit are kept.
func seconds(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if _, err := strconv.Atoi(s); err == nil {
		return s + "s"
	}
	return s
}

// millis is seconds for values in milliseconds.
func millis(s string) string {
	s = strings.TrimSpace(s)
	if _, err := strconv.Atoi(s); err == nil {
		return s + "ms"
	}
	return s
}

// clashReserved reads reserved as a list of numbers or a base64 string.
func clashReserved(p ClashProxy, key string) ([]int, error) {
	switch v := p[key].(type) {
	case nil:
		return nil, nil
	case string:
		return parseReserved(v)
	case []any:
		var out []int
		for _, x := range v {
			out = append(out, ClashProxy{"v": x}.int("v"))
		}
		if len(out) != 3 {
			return nil, fmt.Errorf("reserved: want three bytes")
		}
		return out, nil
	}
	return nil, fmt.Errorf("reserved: want three bytes")
}

func clashPeer(p ClashProxy) (WireGuardPeer, error) {
	peer := WireGuardPeer{
		Server: p.str("server"), Port: p.int("port"),
		PublicKey: p.str("public-key"), PreSharedKey: p.str("pre-shared-key"),
		AllowedIPs: p.strs("allowed-ips"),
	}
	var err error
	peer.Reserved, err = clashReserved(p, "reserved")
	return peer, err
}

// clashWireGuard reads a mihomo wireguard proxy: one peer in the proxy
// itself, or several under peers.
func clashWireGuard(p ClashProxy) (*WireGuard, error) {
	w := &WireGuard{PrivateKey: p.str("private-key"), MTU: p.int("mtu")}
	if opt := p.sub("amnezia-wg-option"); len(opt) > 0 {
		a := &Amnezia{}
		for k, v := range opt {
			if !isAmneziaKey(k) {
				return nil, fmt.Errorf("amnezia-wg-option: unknown setting %q", k)
			}
			if err := a.set(k, fmt.Sprint(v)); err != nil {
				return nil, err
			}
		}
		if !a.Plain() {
			w.Amnezia = a
		}
	}
	for _, ip := range []string{p.str("ip"), p.str("ipv6")} {
		if ip == "" {
			continue
		}
		if !strings.Contains(ip, "/") {
			if strings.Contains(ip, ":") {
				ip += "/128"
			} else {
				ip += "/32"
			}
		}
		w.LocalAddress = append(w.LocalAddress, ip)
	}
	if peers, ok := p["peers"].([]any); ok && len(peers) > 0 {
		for _, raw := range peers {
			var pp ClashProxy
			switch m := raw.(type) {
			case ClashProxy:
				pp = m
			case map[string]any:
				pp = ClashProxy(m)
			default:
				return nil, fmt.Errorf("peers: want a list of maps")
			}
			peer, err := clashPeer(pp)
			if err != nil {
				return nil, err
			}
			w.Peers = append(w.Peers, peer)
		}
		return w, nil
	}
	peer, err := clashPeer(p)
	if err != nil {
		return nil, err
	}
	peer.Server, peer.Port = "", 0 // the node's own server and port
	w.Peers = []WireGuardPeer{peer}
	return w, nil
}
