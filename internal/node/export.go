package node

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// Placeholders stand in for secrets in exports made without them, so the
// result keeps its shape (and still parses) and the reader sees what to
// fill in.
const (
	PlaceholderPassword     = "YOUR_PASSWORD"
	PlaceholderUUID         = "YOUR_UUID"
	PlaceholderPrivateKey   = "YOUR_PRIVATE_KEY"
	PlaceholderPassphrase   = "YOUR_PASSPHRASE"
	PlaceholderPreSharedKey = "YOUR_PRE_SHARED_KEY"
	PlaceholderHeaderKey    = "YOUR_HEADER_PROTECTION_KEY"
	PlaceholderObfsPassword = "YOUR_OBFS_PASSWORD"
	PlaceholderHeader       = "YOUR_HEADER_VALUE"
)

// WithPlaceholders returns a copy with every secret replaced by a
// placeholder. Public material (REALITY and WireGuard public keys, short
// IDs) and usernames stay.
func (n Node) WithPlaceholders() Node {
	ph := func(s, p string) string {
		if s == "" {
			return ""
		}
		return p
	}
	n.UUID = ph(n.UUID, PlaceholderUUID)
	n.Password = ph(n.Password, PlaceholderPassword)
	n.ObfsPassword = ph(n.ObfsPassword, PlaceholderObfsPassword)
	n.PrivateKey = ph(n.PrivateKey, PlaceholderPrivateKey)
	n.PrivateKeyPassphrase = ph(n.PrivateKeyPassphrase, PlaceholderPassphrase)
	if n.WireGuard != nil {
		w := *n.WireGuard
		w.PrivateKey = ph(w.PrivateKey, PlaceholderPrivateKey)
		w.Peers = append([]WireGuardPeer(nil), w.Peers...)
		for i := range w.Peers {
			w.Peers[i].PreSharedKey = ph(w.Peers[i].PreSharedKey, PlaceholderPreSharedKey)
		}
		if w.Amnezia != nil {
			a := *w.Amnezia
			a.HeaderProtectionKey = ph(a.HeaderProtectionKey, PlaceholderHeaderKey)
			w.Amnezia = &a
		}
		n.WireGuard = &w
	}
	if n.ShadowTLS != nil {
		st := *n.ShadowTLS
		st.Password = ph(st.Password, PlaceholderPassword)
		n.ShadowTLS = &st
	}
	n.Transport = n.Transport.maskHeaders(PlaceholderHeader)
	return n
}

// ErrNoShareLink is returned for node types without a common share-link
// format.
type ErrNoShareLink struct{ Type string }

func (e ErrNoShareLink) Error() string {
	return fmt.Sprintf("%s nodes have no common share-link format; export them as Clash YAML instead", e.Type)
}

// ShareURI returns the node's share link, the inverse of ParseURI: parsing
// the link gives the node back. Settings the link format cannot carry are
// left out and listed in the warnings.
func ShareURI(n Node) (string, []string, error) {
	var warns []string
	lost := func(what string) { warns = append(warns, what+" cannot be written in a share link and is left out") }
	hostPort := net.JoinHostPort(n.Server, strconv.Itoa(n.Port))
	q := url.Values{}
	frag := ""
	if n.Name != "" {
		frag = "#" + url.PathEscape(n.Name)
	}
	userinfo := func(user string, pass ...string) string {
		if len(pass) > 0 && pass[0] != "" {
			return url.UserPassword(user, pass[0]).String() + "@"
		}
		return url.User(user).String() + "@"
	}
	link := func(scheme, user, host string) string {
		s := scheme + "://" + user + host
		if len(q) > 0 {
			if scheme == "hysteria2" || scheme == "hysteria" || scheme == "tuic" || scheme == "anytls" {
				s += "/"
			}
			s += "?" + q.Encode()
		}
		return s + frag
	}
	tlsParams := func(securityParam bool) {
		t := n.TLS
		if t == nil || !t.Enabled {
			if securityParam && n.Type == TypeTrojan {
				q.Set("security", "none")
			}
			return
		}
		if securityParam {
			q.Set("security", "tls")
			if t.Reality != nil {
				q.Set("security", "reality")
				q.Set("pbk", t.Reality.PublicKey)
				if t.Reality.ShortID != "" {
					q.Set("sid", t.Reality.ShortID)
				}
			}
		}
		if t.SNI != "" {
			q.Set("sni", t.SNI)
		}
		if t.Insecure {
			q.Set("insecure", "1")
		}
		if t.Fingerprint != "" {
			q.Set("fp", t.Fingerprint)
		}
		if t.CertSHA256 != "" {
			if n.Type == TypeHysteria2 {
				q.Set("pinSHA256", t.CertSHA256)
			} else {
				q.Set("pcs", t.CertSHA256)
			}
		}
		if len(t.ALPN) > 0 {
			q.Set("alpn", strings.Join(t.ALPN, ","))
		}
		if e := t.ECH; e != nil && e.Enabled {
			if e.Config != "" {
				q.Set("ech", e.Config)
			} else {
				q.Set("ech", "1")
			}
			if e.QueryServerName != "" {
				lost("ECH query_server_name")
			}
		}
	}
	transportParams := func() error {
		tr := n.Transport
		if tr == nil {
			return nil
		}
		switch tr.Type {
		case "ws", "httpupgrade", "http":
			q.Set("type", tr.Type)
			if tr.Host != "" {
				q.Set("host", tr.Host)
			}
			if tr.Path != "" {
				q.Set("path", tr.Path)
			}
		case "grpc":
			q.Set("type", "grpc")
			if tr.ServiceName != "" {
				q.Set("serviceName", tr.ServiceName)
			}
		case "xhttp":
			q.Set("type", "xhttp")
			if tr.Host != "" {
				q.Set("host", tr.Host)
			}
			if tr.Path != "" {
				q.Set("path", tr.Path)
			}
			if tr.Mode != "" {
				q.Set("mode", tr.Mode)
			}
			extra, err := xhttpExtraJSON(tr)
			if err != nil {
				return err
			}
			if extra != "" {
				q.Set("extra", extra)
			}
			return nil // the headers are in extra
		default:
			return fmt.Errorf("transport %q has no share-link form", tr.Type)
		}
		if len(tr.Headers) > 0 {
			lost("custom transport headers")
		}
		if tr.MaxEarlyData > 0 {
			lost("WebSocket early data")
		}
		return nil
	}
	hopPorts := func() string {
		if len(n.Ports) == 0 {
			return hostPort
		}
		if n.HopInterval != "" {
			lost("hop_interval")
		}
		// The host form (host:443,20000-30000) carries the node's port as
		// the first entry; other lists go in mport.
		if lo, _, err := PortRange(n.Ports[0]); err == nil && lo == n.Port && (len(n.Ports) > 1 || strings.ContainsAny(n.Ports[0], "-:")) {
			host := n.Server
			if strings.Contains(host, ":") {
				host = "[" + host + "]"
			}
			return host + ":" + strings.Join(n.Ports, ",")
		}
		q.Set("mport", strings.Join(n.Ports, ","))
		return hostPort
	}

	switch n.Type {
	case TypeShadowsocks:
		var user string
		if strings.HasPrefix(n.Method, "2022-") {
			// SIP002: AEAD-2022 keys go as percent-encoded plain text.
			user = url.UserPassword(n.Method, n.Password).String()
		} else {
			user = base64.RawURLEncoding.EncodeToString([]byte(n.Method + ":" + n.Password))
		}
		if n.Plugin != "" {
			q.Set("plugin", strings.TrimSuffix(n.Plugin+";"+n.PluginOp, ";"))
		}
		if n.UDPOverTCP {
			q.Set("uot", "1")
		}
		if st := n.ShadowTLS; st != nil {
			b, _ := json.Marshal(map[string]string{"version": strconv.Itoa(st.Version), "host": st.SNI, "password": st.Password})
			q.Set("shadow-tls", base64.StdEncoding.EncodeToString(b))
			if st.Fingerprint != "" {
				lost("ShadowTLS fingerprint")
			}
		}
		return link("ss", user+"@", hostPort), warns, nil
	case TypeVMess:
		v := map[string]any{"v": "2", "ps": n.Name, "add": n.Server, "port": strconv.Itoa(n.Port), "id": n.UUID,
			"aid": strconv.Itoa(n.AlterID), "scy": firstNonEmpty(n.Security, "auto"), "net": "tcp", "type": "none"}
		if tr := n.Transport; tr != nil {
			switch tr.Type {
			case "ws", "httpupgrade":
				v["net"], v["host"], v["path"] = tr.Type, tr.Host, tr.Path
			case "grpc":
				v["net"], v["path"] = "grpc", tr.ServiceName
			case "http":
				v["net"], v["host"], v["path"] = "h2", tr.Host, tr.Path
			}
			if len(tr.Headers) > 0 {
				lost("custom transport headers")
			}
			if tr.MaxEarlyData > 0 {
				lost("WebSocket early data")
			}
		}
		if t := n.TLS; t != nil && t.Enabled {
			v["tls"], v["sni"], v["fp"] = "tls", t.SNI, t.Fingerprint
			if len(t.ALPN) > 0 {
				v["alpn"] = strings.Join(t.ALPN, ",")
			}
			if t.Insecure {
				lost("insecure (skip certificate verification)")
			}
			if t.ECH != nil {
				lost("ECH")
			}
		}
		if n.GlobalPadding || n.AuthenticatedLength {
			lost("global_padding and authenticated_length")
		}
		b, _ := json.Marshal(v)
		return "vmess://" + base64.StdEncoding.EncodeToString(b), warns, nil
	case TypeVLESS:
		if n.Flow != "" {
			q.Set("flow", n.Flow)
		}
		q.Set("encryption", "none")
		if err := transportParams(); err != nil {
			return "", nil, err
		}
		tlsParams(true)
		return link("vless", userinfo(n.UUID), hostPort), warns, nil
	case TypeTrojan:
		if err := transportParams(); err != nil {
			return "", nil, err
		}
		tlsParams(true)
		return link("trojan", userinfo(n.Password), hostPort), warns, nil
	case TypeHysteria2:
		if n.Obfs != "" {
			q.Set("obfs", n.Obfs)
			q.Set("obfs-password", n.ObfsPassword)
		}
		if n.UpMbps > 0 {
			q.Set("upmbps", strconv.Itoa(n.UpMbps))
		}
		if n.DownMbps > 0 {
			q.Set("downmbps", strconv.Itoa(n.DownMbps))
		}
		host := hopPorts()
		tlsParams(false)
		user := userinfo(n.Password)
		if u, p, ok := strings.Cut(n.Password, ":"); ok { // user:pass auth
			user = userinfo(u, p)
		}
		return link("hysteria2", user, host), warns, nil
	case TypeHysteria:
		q.Set("protocol", "udp")
		q.Set("auth", n.Password)
		q.Set("upmbps", strconv.Itoa(n.UpMbps))
		q.Set("downmbps", strconv.Itoa(n.DownMbps))
		if n.ObfsPassword != "" {
			q.Set("obfs", "xplus")
			q.Set("obfsParam", n.ObfsPassword)
		}
		host := hopPorts()
		tlsParams(false)
		return link("hysteria", "", host), warns, nil
	case TypeTUIC:
		if n.Congestion != "" {
			q.Set("congestion_control", n.Congestion)
		}
		if n.UDPRelayMode != "" {
			q.Set("udp_relay_mode", n.UDPRelayMode)
		}
		if n.ZeroRTT {
			q.Set("reduce_rtt", "1")
		}
		if n.Heartbeat != "" {
			lost("heartbeat")
		}
		tlsParams(false)
		return link("tuic", userinfo(n.UUID, n.Password), hostPort), warns, nil
	case TypeAnyTLS:
		if n.IdleSessionCheckInterval != "" || n.IdleSessionTimeout != "" || n.MinIdleSession > 0 {
			lost("idle-session settings")
		}
		tlsParams(false)
		return link("anytls", userinfo(n.Password), hostPort), warns, nil
	case TypeWireGuard:
		w := n.WireGuard
		if w == nil || len(w.Peers) == 0 {
			return "", nil, fmt.Errorf("wireguard node has no peer")
		}
		if !w.Amnezia.Plain() {
			return "", nil, ErrNoShareLink{Type: "AmneziaWG"}
		}
		p := w.Peers[0]
		if len(w.Peers) > 1 {
			warns = append(warns, fmt.Sprintf("a share link holds one peer; %d more are left out", len(w.Peers)-1))
		}
		if p.Server != "" {
			hostPort = net.JoinHostPort(p.Server, strconv.Itoa(p.Port))
		}
		q.Set("publickey", p.PublicKey)
		q.Set("address", strings.Join(w.LocalAddress, ","))
		if p.PreSharedKey != "" {
			q.Set("presharedkey", p.PreSharedKey)
		}
		if len(p.Reserved) == 3 {
			q.Set("reserved", fmt.Sprintf("%d,%d,%d", p.Reserved[0], p.Reserved[1], p.Reserved[2]))
		}
		if len(p.AllowedIPs) > 0 {
			q.Set("allowedips", strings.Join(p.AllowedIPs, ","))
		}
		if w.MTU > 0 {
			q.Set("mtu", strconv.Itoa(w.MTU))
		}
		return link("wireguard", userinfo(w.PrivateKey), hostPort), warns, nil
	case TypeSSH:
		if n.PrivateKey != "" || len(n.HostKey) > 0 || len(n.HostKeyAlgorithms) > 0 {
			lost("private keys and host keys")
		}
		return link("ssh", userinfo(n.Username, n.Password), hostPort), warns, nil
	case TypeSOCKS:
		user := ""
		if n.Username != "" {
			user = userinfo(n.Username, n.Password)
		}
		tlsParams(false)
		return link("socks5", user, hostPort), warns, nil
	case TypeHTTP:
		user := ""
		if n.Username != "" {
			user = userinfo(n.Username, n.Password)
		}
		scheme := "http"
		if n.TLS != nil && n.TLS.Enabled {
			scheme = "https"
		}
		tlsParams(false)
		return link(scheme, user, hostPort), warns, nil
	}
	return "", nil, ErrNoShareLink{Type: n.Type}
}

// ToClash returns the node as a Clash / mihomo proxy entry, the inverse of
// FromClash.
func ToClash(n Node) (map[string]any, error) {
	p := map[string]any{"name": n.Name, "server": n.Server, "port": n.Port}
	set := func(k string, v any) {
		switch x := v.(type) {
		case string:
			if x == "" {
				return
			}
		case int:
			if x == 0 {
				return
			}
		case bool:
			if !x {
				return
			}
		case []string:
			if len(x) == 0 {
				return
			}
		}
		p[k] = v
	}
	tlsImplied := false
	switch n.Type {
	case TypeShadowsocks:
		p["type"] = "ss"
		set("cipher", n.Method)
		set("password", n.Password)
		set("udp-over-tcp", n.UDPOverTCP)
		switch {
		case n.ShadowTLS != nil:
			st := n.ShadowTLS
			p["plugin"] = "shadow-tls"
			p["plugin-opts"] = map[string]any{"host": st.SNI, "password": st.Password, "version": st.Version}
			set("client-fingerprint", st.Fingerprint)
		case n.Plugin == "obfs-local":
			opts := map[string]any{}
			for _, kv := range strings.Split(n.PluginOp, ";") {
				k, v, _ := strings.Cut(kv, "=")
				switch k {
				case "obfs":
					opts["mode"] = v
				case "obfs-host":
					opts["host"] = v
				}
			}
			p["plugin"], p["plugin-opts"] = "obfs", opts
		case n.Plugin == "v2ray-plugin":
			opts := map[string]any{}
			for _, kv := range strings.Split(n.PluginOp, ";") {
				k, v, hasV := strings.Cut(kv, "=")
				switch {
				case k == "tls" && !hasV:
					opts["tls"] = true
				case k == "mode" || k == "host" || k == "path":
					opts[k] = v
				}
			}
			p["plugin"], p["plugin-opts"] = "v2ray-plugin", opts
		case n.Plugin != "":
			return nil, fmt.Errorf("shadowsocks plugin %q has no Clash form", n.Plugin)
		}
	case TypeVMess:
		p["type"] = "vmess"
		p["uuid"] = n.UUID
		p["alterId"] = n.AlterID
		p["cipher"] = firstNonEmpty(n.Security, "auto")
		set("global-padding", n.GlobalPadding)
		set("authenticated-length", n.AuthenticatedLength)
	case TypeVLESS:
		p["type"] = "vless"
		p["uuid"] = n.UUID
		set("flow", n.Flow)
	case TypeTrojan:
		if n.TLS == nil || !n.TLS.Enabled {
			return nil, fmt.Errorf("trojan without TLS has no Clash form (Clash always uses TLS for trojan)")
		}
		p["type"] = "trojan"
		p["password"] = n.Password
		tlsImplied = true
	case TypeHysteria2:
		p["type"] = "hysteria2"
		p["password"] = n.Password
		set("obfs", n.Obfs)
		set("obfs-password", n.ObfsPassword)
		set("up", mbpsString(n.UpMbps))
		set("down", mbpsString(n.DownMbps))
		set("ports", strings.Join(n.Ports, ","))
		set("hop-interval", clashSeconds(n.HopInterval))
		tlsImplied = true
	case TypeHysteria:
		p["type"] = "hysteria"
		p["protocol"] = "udp"
		p["auth-str"] = n.Password
		set("obfs", n.ObfsPassword)
		set("up", mbpsString(n.UpMbps))
		set("down", mbpsString(n.DownMbps))
		set("ports", strings.Join(n.Ports, ","))
		set("hop-interval", clashSeconds(n.HopInterval))
		tlsImplied = true
	case TypeTUIC:
		p["type"] = "tuic"
		p["uuid"] = n.UUID
		set("password", n.Password)
		set("congestion-controller", n.Congestion)
		set("udp-relay-mode", n.UDPRelayMode)
		set("reduce-rtt", n.ZeroRTT)
		if n.Heartbeat != "" {
			p["heartbeat-interval"] = clashMillis(n.Heartbeat)
		}
		tlsImplied = true
	case TypeAnyTLS:
		p["type"] = "anytls"
		p["password"] = n.Password
		set("idle-session-check-interval", clashSeconds(n.IdleSessionCheckInterval))
		set("idle-session-timeout", clashSeconds(n.IdleSessionTimeout))
		set("min-idle-session", n.MinIdleSession)
		tlsImplied = true
	case TypeSnell:
		p["type"] = "snell"
		p["psk"] = n.Password
		v := n.Version
		if v == 0 {
			v = 4
		}
		p["version"] = v
		if n.Obfs != "" {
			o := map[string]any{"mode": n.Obfs}
			if n.ObfsHost != "" {
				o["host"] = n.ObfsHost
			}
			p["obfs-opts"] = o
		}
	case TypeSSH:
		p["type"] = "ssh"
		set("username", n.Username)
		set("password", n.Password)
		set("private-key", n.PrivateKey)
		set("private-key-passphrase", n.PrivateKeyPassphrase)
		set("host-key", n.HostKey)
		set("host-key-algorithms", n.HostKeyAlgorithms)
	case TypeWireGuard:
		p["type"] = "wireguard"
		w := n.WireGuard
		if w == nil {
			return nil, fmt.Errorf("wireguard node has no settings")
		}
		p["private-key"] = w.PrivateKey
		for _, a := range w.LocalAddress {
			if strings.Contains(a, ":") {
				p["ipv6"] = a
			} else {
				p["ip"] = a
			}
		}
		set("mtu", w.MTU)
		if !w.Amnezia.Plain() {
			opt, err := clashAmnezia(w.Amnezia)
			if err != nil {
				return nil, err
			}
			p["amnezia-wg-option"] = opt
		}
		peer := func(pp WireGuardPeer, withServer bool) map[string]any {
			m := map[string]any{"public-key": pp.PublicKey}
			if withServer {
				m["server"], m["port"] = pp.Server, pp.Port
			}
			if pp.PreSharedKey != "" {
				m["pre-shared-key"] = pp.PreSharedKey
			}
			if len(pp.AllowedIPs) > 0 {
				m["allowed-ips"] = pp.AllowedIPs
			}
			if len(pp.Reserved) == 3 {
				m["reserved"] = pp.Reserved
			}
			return m
		}
		if len(w.Peers) == 1 && w.Peers[0].Server == "" {
			for k, v := range peer(w.Peers[0], false) {
				p[k] = v
			}
		} else {
			var peers []any
			for _, pp := range w.Peers {
				if pp.Server == "" {
					pp.Server, pp.Port = n.Server, n.Port
				}
				peers = append(peers, peer(pp, true))
			}
			p["peers"] = peers
		}
		return p, nil
	case TypeSOCKS:
		p["type"] = "socks5"
		set("username", n.Username)
		set("password", n.Password)
	case TypeHTTP:
		p["type"] = "http"
		set("username", n.Username)
		set("password", n.Password)
	default:
		return nil, fmt.Errorf("%s nodes have no Clash form", n.Type)
	}

	if tr := n.Transport; tr != nil {
		switch tr.Type {
		case "ws", "httpupgrade":
			p["network"] = "ws"
			ws := map[string]any{}
			if tr.Path != "" {
				ws["path"] = tr.Path
			}
			headers := map[string]any{}
			for k, v := range tr.Headers {
				headers[k] = v
			}
			if tr.Host != "" {
				headers["Host"] = tr.Host
			}
			if len(headers) > 0 {
				ws["headers"] = headers
			}
			if tr.Type == "httpupgrade" {
				ws["v2ray-http-upgrade"] = true
			} else if tr.MaxEarlyData > 0 {
				ws["max-early-data"] = tr.MaxEarlyData
				if tr.EarlyDataHeader != "" {
					ws["early-data-header-name"] = tr.EarlyDataHeader
				}
			}
			p["ws-opts"] = ws
		case "grpc":
			p["network"] = "grpc"
			p["grpc-opts"] = map[string]any{"grpc-service-name": tr.ServiceName}
		case "xhttp":
			// Settings mihomo has no name for are left out.
			p["network"] = "xhttp"
			p["xhttp-opts"], _ = clashXHTTPOpts(tr)
		case "http":
			p["network"] = "h2"
			h2 := map[string]any{}
			if tr.Host != "" {
				h2["host"] = []string{tr.Host}
			}
			if tr.Path != "" {
				h2["path"] = tr.Path
			}
			p["h2-opts"] = h2
		}
	}
	if t := n.TLS; t != nil && t.Enabled {
		if !tlsImplied {
			p["tls"] = true
		}
		if t.SNI != "" {
			if n.Type == TypeVMess || n.Type == TypeVLESS {
				p["servername"] = t.SNI
			} else {
				p["sni"] = t.SNI
			}
		}
		set("skip-cert-verify", t.Insecure)
		set("alpn", t.ALPN)
		set("client-fingerprint", t.Fingerprint)
		set("fingerprint", t.CertSHA256)
		if t.Reality != nil {
			r := map[string]any{"public-key": t.Reality.PublicKey}
			if t.Reality.ShortID != "" {
				r["short-id"] = t.Reality.ShortID
			}
			p["reality-opts"] = r
		}
		if e := t.ECH; e != nil && e.Enabled {
			o := map[string]any{"enable": true}
			if e.Config != "" {
				o["config"] = e.Config
			}
			if e.QueryServerName != "" {
				o["query-server-name"] = e.QueryServerName
			}
			p["ech-opts"] = o
		}
	}
	return p, nil
}

func mbpsString(v int) string {
	if v <= 0 {
		return ""
	}
	return strconv.Itoa(v) + " Mbps"
}

// clashSeconds writes a Go duration as Clash's plain seconds when whole.
func clashSeconds(d string) string {
	if strings.HasSuffix(d, "s") && !strings.HasSuffix(d, "ms") {
		if _, err := strconv.Atoi(strings.TrimSuffix(d, "s")); err == nil {
			return strings.TrimSuffix(d, "s")
		}
	}
	return d
}

func clashMillis(d string) string {
	if strings.HasSuffix(d, "ms") {
		if _, err := strconv.Atoi(strings.TrimSuffix(d, "ms")); err == nil {
			return strings.TrimSuffix(d, "ms")
		}
	}
	return d
}

// clashAmnezia is mihomo's amnezia-wg-option: versions 1.0 to 2.0. Its
// 3.x settings have no Clash form, and the line would not connect
// without them.
func clashAmnezia(a *Amnezia) (map[string]any, error) {
	if a.HeaderProtectionKey != "" || a.ContentPaddingAddition != "" || a.RekeyAfterTime != "" || a.RekeyTimeout != "" ||
		a.RejectAfterTime != "" || a.KeepaliveTimeout != "" || a.MaxHandshakeAttempts != "" || a.RandomTrailers || a.DisableCookies {
		return nil, fmt.Errorf("AmneziaWG 3 settings have no Clash form; export it as sing-box")
	}
	m := map[string]any{}
	for k, v := range map[string]int{"jc": a.Jc, "jmin": a.Jmin, "jmax": a.Jmax, "s1": a.S1, "s2": a.S2, "s3": a.S3, "s4": a.S4} {
		if v != 0 {
			m[k] = v
		}
	}
	for k, v := range map[string]string{"h1": a.H1, "h2": a.H2, "h3": a.H3, "h4": a.H4, "i1": a.I1, "i2": a.I2, "i3": a.I3, "i4": a.I4, "i5": a.I5} {
		if v == "" {
			continue
		}
		if n, err := strconv.ParseUint(v, 10, 32); err == nil {
			m[k] = n // a plain number, as older mihomo reads it
		} else {
			m[k] = v
		}
	}
	return m, nil
}
