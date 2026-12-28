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

// ParseURI parses one share link: ss://, vmess://, vless://, trojan://,
// hysteria2:// (hy2://), hysteria://, tuic://, anytls://, wireguard://
// (wg://), ssh://, socks5://, http(s)://.
//
// It is for links coming in: one that parses but can never connect is
// refused, with the reason. A profile's own links go through
// ParseSavedURI.
func ParseURI(raw string) (*Node, error) {
	n, err := ParseSavedURI(raw)
	if err != nil {
		return nil, err
	}
	if n.Type == TypeVLESS {
		if u, err := url.Parse(plainVLESS(strings.TrimSpace(raw))); err == nil {
			if enc := u.Query().Get("encryption"); enc != "" && enc != "none" {
				// Xray's VLESS encryption (mlkem768x25519plus...): without
				// it the server refuses every connection. Only the scheme
				// is named: the rest is a key.
				return nil, fmt.Errorf("vless link: VLESS encryption %q is not supported by the sing-box core", strings.SplitN(enc, ".", 2)[0])
			}
		}
	}
	return n, nil
}

// ParseSavedURI is ParseURI for a link already in the profile. It never
// refuses what an earlier Linker took: one line that cannot connect must
// not make the whole profile invalid.
func ParseSavedURI(raw string) (*Node, error) {
	raw = strings.TrimSpace(raw)
	scheme, _, ok := strings.Cut(raw, "://")
	if !ok {
		return nil, fmt.Errorf("not a share link (they start with vless://, ss://, trojan:// …)")
	}
	var (
		n   *Node
		err error
	)
	switch strings.ToLower(scheme) {
	case "ss":
		n, err = parseSS(raw)
	case "vmess":
		n, err = parseVMess(raw)
	case "vless":
		n, err = parseStdURI(raw, TypeVLESS)
	case "trojan":
		n, err = parseStdURI(raw, TypeTrojan)
	case "hysteria2", "hy2":
		n, err = parseStdURI(raw, TypeHysteria2)
	case "hysteria", "hy":
		n, err = parseStdURI(raw, TypeHysteria)
	case "anytls":
		n, err = parseStdURI(raw, TypeAnyTLS)
	case "wireguard", "wg":
		n, err = parseStdURI(raw, TypeWireGuard)
	case "ssh":
		n, err = parseStdURI(raw, TypeSSH)
	case "vpn":
		return nil, unsupported(SkipAmneziaKey, "this is an Amnezia app key (vpn://), which Linker can't read; in the Amnezia app, share the connection as an AmneziaWG configuration file (.conf) and import that")
	case "naive+https", "naive+quic", "naive":
		return nil, fmt.Errorf("naive links are not supported yet")
	case "tuic":
		n, err = parseStdURI(raw, TypeTUIC)
	case "socks", "socks5":
		n, err = parseStdURI(raw, TypeSOCKS)
	case "http", "https":
		n, err = parseStdURI(raw, TypeHTTP)
	default:
		if !schemeLike(scheme) {
			// Whatever stands before :// is not named: it may be a secret.
			return nil, fmt.Errorf("not a share link (they start with vless://, ss://, trojan:// …)")
		}
		return nil, fmt.Errorf("unsupported link scheme %q", scheme)
	}
	if err != nil {
		return nil, err
	}
	if n.Name == "" {
		n.Name = net.JoinHostPort(n.Server, strconv.Itoa(n.Port))
	}
	if err := n.Validate(); err != nil {
		return nil, err
	}
	return n, nil
}

func truncate(s string) string {
	if len(s) > 40 {
		return s[:40] + "..."
	}
	return s
}

// decodeB64 accepts standard and URL alphabets, padded or not.
func decodeB64(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimRight(s, "=")
	if b, err := base64.RawStdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawURLEncoding.DecodeString(s)
}

func splitHostPort(hostport string) (string, int, error) {
	host, portStr, err := net.SplitHostPort(hostport)
	if err != nil {
		return "", 0, fmt.Errorf("bad host:port %q: %w", hostport, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return "", 0, fmt.Errorf("bad port %q", portStr)
	}
	return host, port, nil
}

// parseSS handles SIP002 (ss://base64(method:pass)@host:port#name, or
// userinfo in plain method:pass) and the legacy fully-encoded form
// (ss://base64(method:pass@host:port)#name).
func parseSS(raw string) (*Node, error) {
	body := strings.TrimPrefix(raw[len("ss://"):], "//")
	name := ""
	if i := strings.IndexByte(body, '#'); i >= 0 {
		name, _ = url.PathUnescape(body[i+1:])
		body = body[:i]
	}
	query := ""
	if i := strings.IndexByte(body, '?'); i >= 0 {
		query = body[i+1:]
		body = body[:i]
	}
	body = strings.TrimSuffix(body, "/")
	n := &Node{Type: TypeShadowsocks, Name: name}
	var userinfo, hostport string
	if at := strings.LastIndexByte(body, '@'); at >= 0 {
		userinfo, hostport = body[:at], body[at+1:]
		if dec, err := decodeB64(userinfo); err == nil && strings.Contains(string(dec), ":") {
			userinfo = string(dec)
		} else if u, err := url.PathUnescape(userinfo); err == nil {
			userinfo = u
		}
	} else {
		dec, err := decodeB64(body)
		if err != nil {
			return nil, fmt.Errorf("ss link: cannot decode: %w", err)
		}
		at := strings.LastIndexByte(string(dec), '@')
		if at < 0 {
			return nil, fmt.Errorf("ss link: missing @")
		}
		userinfo, hostport = string(dec[:at]), string(dec[at+1:])
	}
	method, pass, ok := strings.Cut(userinfo, ":")
	if !ok {
		return nil, fmt.Errorf("ss link: userinfo must be method:password")
	}
	n.Method, n.Password = method, pass
	var err error
	if n.Server, n.Port, err = splitHostPort(hostport); err != nil {
		return nil, err
	}
	if query != "" {
		q, _ := url.ParseQuery(query)
		if p := q.Get("plugin"); p != "" {
			name, opts, _ := strings.Cut(p, ";")
			n.Plugin, n.PluginOp = name, opts
			if n.Plugin == "simple-obfs" {
				n.Plugin = "obfs-local"
			}
		}
		if q.Get("uot") == "1" || q.Get("udp-over-tcp") == "true" {
			n.UDPOverTCP = true
		}
		if st := q.Get("shadow-tls"); st != "" {
			// Shadowrocket: base64 JSON {"version": "3", "host": sni, "password": ...}.
			var v struct {
				Version  any    `json:"version"`
				Host     string `json:"host"`
				Password string `json:"password"`
			}
			dec, err := decodeB64(st)
			if err != nil || json.Unmarshal(dec, &v) != nil {
				return nil, fmt.Errorf("ss link: bad shadow-tls parameter")
			}
			n.ShadowTLS = &ShadowTLS{Version: anyInt(v.Version), Password: v.Password, SNI: v.Host}
			if n.ShadowTLS.Version == 0 {
				n.ShadowTLS.Version = 3
			}
		}
	}
	return n, nil
}

// vmessJSON is the v2rayN share format (all values may be strings or numbers).
type vmessJSON struct {
	V    any    `json:"v"`
	PS   string `json:"ps"`
	Add  string `json:"add"`
	Port any    `json:"port"`
	ID   string `json:"id"`
	Aid  any    `json:"aid"`
	Scy  string `json:"scy"`
	Net  string `json:"net"`
	Type string `json:"type"`
	Host string `json:"host"`
	Path string `json:"path"`
	TLS  string `json:"tls"`
	SNI  string `json:"sni"`
	ALPN string `json:"alpn"`
	FP   string `json:"fp"`
}

func anyInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case string:
		i, _ := strconv.Atoi(strings.TrimSpace(x))
		return i
	}
	return 0
}

func parseVMess(raw string) (*Node, error) {
	body := raw[len("vmess://"):]
	dec, err := decodeB64(body)
	if err != nil {
		// Some providers use the standard URI form for vmess too.
		return parseStdURI(raw, TypeVMess)
	}
	var v vmessJSON
	if err := json.Unmarshal(dec, &v); err != nil {
		return nil, fmt.Errorf("vmess link: bad JSON: %w", err)
	}
	n := &Node{
		Type: TypeVMess, Name: v.PS, Server: v.Add, Port: anyInt(v.Port),
		UUID: v.ID, AlterID: anyInt(v.Aid), Security: v.Scy,
	}
	if n.Security == "" {
		n.Security = "auto"
	}
	switch v.Net {
	case "", "tcp":
		if v.Type == "http" {
			n.Transport = &Transport{Type: "http", Host: v.Host, Path: v.Path}
		}
	case "ws", "httpupgrade":
		n.Transport = &Transport{Type: v.Net, Host: v.Host, Path: v.Path}
	case "grpc":
		n.Transport = &Transport{Type: "grpc", ServiceName: v.Path}
	case "h2", "http":
		n.Transport = &Transport{Type: "http", Host: v.Host, Path: v.Path}
	case "xhttp", "splithttp":
		return nil, unsupported(SkipXHTTP, "vmess link uses the XHTTP transport, which Linker can't connect with yet")
	default:
		return nil, fmt.Errorf("vmess link: unsupported network %q", v.Net)
	}
	if v.TLS == "tls" {
		n.TLS = &TLS{Enabled: true, SNI: firstNonEmpty(v.SNI, v.Host), Fingerprint: v.FP}
		if v.ALPN != "" {
			n.TLS.ALPN = strings.Split(v.ALPN, ",")
		}
	}
	return n, nil
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

func boolQ(q url.Values, keys ...string) bool {
	for _, k := range keys {
		switch strings.ToLower(q.Get(k)) {
		case "1", "true", "yes":
			return true
		}
	}
	return false
}

// parseStdURI handles scheme://user[:pass]@host:port?query#name links used by
// vless, trojan, hysteria2, tuic, socks and http.
func parseStdURI(raw, typ string) (*Node, error) {
	var hops []string
	switch typ {
	case TypeHysteria2, TypeHysteria:
		raw, hops = splitHopPorts(raw)
	case TypeVLESS:
		raw = plainVLESS(raw)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%s link: %w", typ, err)
	}
	n := &Node{Type: typ, Name: u.Fragment, Server: u.Hostname(), Ports: hops}
	if n.Port, err = strconv.Atoi(u.Port()); err != nil {
		switch {
		case u.Port() == "" && typ == TypeHTTP && u.Scheme == "https":
			n.Port = 443
		case u.Port() == "" && typ == TypeHTTP:
			n.Port = 80
		case u.Port() == "" && (typ == TypeTrojan || typ == TypeHysteria2 || typ == TypeAnyTLS):
			n.Port = 443
		case u.Port() == "" && typ == TypeSSH:
			n.Port = 22
		default:
			return nil, fmt.Errorf("%s link: bad port %q", typ, u.Port())
		}
	}
	q := u.Query()
	if typ == TypeVLESS {
		if err := vlessQuery(q); err != nil {
			return nil, err
		}
		n.Name = firstNonEmpty(n.Name, q.Get("remarks"))
	}
	user := ""
	pass, hasPass := "", false
	if u.User != nil {
		user = u.User.Username()
		pass, hasPass = u.User.Password()
	}
	switch typ {
	case TypeVLESS, TypeVMess:
		n.UUID = user
		n.Flow = q.Get("flow")
		if typ == TypeVMess {
			n.Security = firstNonEmpty(q.Get("encryption"), "auto")
		}
	case TypeTrojan, TypeHysteria2:
		n.Password = user
		if hasPass { // hy2 allows user:pass auth
			n.Password = user + ":" + pass
		}
		if typ == TypeHysteria2 {
			n.Obfs = q.Get("obfs")
			n.ObfsPassword = q.Get("obfs-password")
			n.UpMbps, _ = strconv.Atoi(q.Get("upmbps"))
			n.DownMbps, _ = strconv.Atoi(q.Get("downmbps"))
		}
	case TypeHysteria:
		if p := q.Get("protocol"); p != "" && p != "udp" {
			return nil, fmt.Errorf("hysteria link: protocol %q is not supported (only udp)", p)
		}
		n.Password = firstNonEmpty(q.Get("auth"), q.Get("auth_str"), user)
		n.UpMbps = mbps(firstNonEmpty(q.Get("upmbps"), q.Get("up")))
		n.DownMbps = mbps(firstNonEmpty(q.Get("downmbps"), q.Get("down")))
		if q.Get("obfs") != "" && q.Get("obfs") != "xplus" {
			return nil, fmt.Errorf("hysteria link: obfs %q is not supported (only xplus)", q.Get("obfs"))
		}
		n.ObfsPassword = q.Get("obfsParam")
	case TypeAnyTLS:
		n.Password = user
	case TypeTUIC:
		n.UUID, n.Password = user, pass
		n.Congestion = q.Get("congestion_control")
		n.UDPRelayMode = q.Get("udp_relay_mode")
		n.ZeroRTT = boolQ(q, "reduce_rtt", "zero_rtt_handshake", "zero_rtt")
	case TypeSOCKS, TypeHTTP, TypeSSH:
		n.Username, n.Password = user, pass
	case TypeWireGuard:
		// v2rayN: wireguard://<private key>@host:port?publickey=&address=&reserved=&mtu=&presharedkey=
		w := &WireGuard{PrivateKey: user, LocalAddress: splitList(firstNonEmpty(q.Get("address"), q.Get("ip")))}
		w.MTU, _ = strconv.Atoi(q.Get("mtu"))
		peer := WireGuardPeer{PublicKey: firstNonEmpty(q.Get("publickey"), q.Get("public-key"), q.Get("peer_public_key")), PreSharedKey: firstNonEmpty(q.Get("presharedkey"), q.Get("pre-shared-key"))}
		if r := q.Get("reserved"); r != "" {
			if peer.Reserved, err = parseReserved(r); err != nil {
				return nil, fmt.Errorf("wireguard link: %w", err)
			}
		}
		if a := q.Get("allowedips"); a != "" {
			peer.AllowedIPs = splitList(a)
		}
		w.Peers = []WireGuardPeer{peer}
		n.WireGuard = w
		return n, nil // no TLS or transport
	}
	if typ == TypeHysteria2 || typ == TypeHysteria {
		if m := q.Get("mport"); m != "" {
			n.Ports = append(n.Ports, splitList(m)...)
		}
	}
	if typ == TypeSSH {
		return n, nil
	}

	// Transport (vless/vmess/trojan).
	switch netType := q.Get("type"); netType {
	case "", "tcp", "raw": // raw: Xray's newer name for tcp
		if q.Get("headerType") == "http" {
			n.Transport = &Transport{Type: "http", Host: q.Get("host"), Path: q.Get("path")}
		}
	case "ws", "httpupgrade":
		n.Transport = &Transport{Type: netType, Host: q.Get("host"), Path: q.Get("path")}
	case "grpc":
		n.Transport = &Transport{Type: "grpc", ServiceName: q.Get("serviceName")}
	case "h2", "http":
		n.Transport = &Transport{Type: "http", Host: q.Get("host"), Path: q.Get("path")}
	case "xhttp", "splithttp": // splithttp: XHTTP's older name
		if typ != TypeVLESS {
			return nil, unsupported(SkipXHTTP, "%s link uses the XHTTP transport, which Linker supports for VLESS only", typ)
		}
		if !XHTTPBuilt {
			return nil, unsupported(SkipXHTTP, "%s link uses the XHTTP transport, which this build of Linker can't connect with", typ)
		}
		tr := &Transport{Type: "xhttp", Host: q.Get("host"), Path: q.Get("path"), Mode: q.Get("mode")}
		if e := q.Get("extra"); e != "" {
			if err := tr.setXHTTPExtra([]byte(e)); err != nil {
				return nil, fmt.Errorf("%s link: xhttp extra: %w", typ, err)
			}
		}
		n.Transport = tr
	default:
		return nil, fmt.Errorf("%s link: unsupported transport %q", typ, netType)
	}

	// TLS.
	security := q.Get("security")
	if (security == "tls" || security == "reality") && !TakesTLS(typ) {
		if typ == TypeSOCKS {
			return nil, unsupported(SkipTLS, "socks link is over TLS, which Linker can't connect with")
		}
		security = "" // ssh, wireguard: not over TLS
	}
	tlsOn := security == "tls" || security == "reality" ||
		typ == TypeHysteria2 || typ == TypeHysteria || typ == TypeTUIC || typ == TypeAnyTLS ||
		(typ == TypeTrojan && security != "none") ||
		(typ == TypeHTTP && u.Scheme == "https")
	if tlsOn {
		t := &TLS{
			Enabled:     true,
			SNI:         firstNonEmpty(q.Get("sni"), q.Get("peer"), q.Get("host")),
			Insecure:    boolQ(q, "allowInsecure", "insecure", "allow_insecure", "skip-cert-verify"),
			Fingerprint: q.Get("fp"),
		}
		if a := q.Get("alpn"); a != "" {
			t.ALPN = strings.Split(a, ",")
		}
		// A pinned certificate: Hysteria 2's pinSHA256, Xray's pcs (a
		// comma-separated list; the first SHA-256 is kept).
		for _, s := range strings.Split(firstNonEmpty(q.Get("pinSHA256"), q.Get("pcs")), ",") {
			if pin, ok := CertSHA256Of(s); ok {
				t.CertSHA256 = pin
				break
			}
		}
		if e := q.Get("ech"); e != "" {
			t.ECH = &ECH{Enabled: true}
			if !boolQ(q, "ech") {
				t.ECH.Config = e
			}
		}
		if security == "reality" {
			t.Reality = realityOf(q.Get("pbk"), q.Get("sid"))
			if t.Fingerprint == "" {
				t.Fingerprint = "chrome" // REALITY requires uTLS
			}
		}
		n.TLS = t
	}
	return n, nil
}

// plainVLESS turns Shadowrocket's vless://base64(auto:uuid@host:port)?...
// into the usual vless://uuid@host:port?...; any other link stays.
func plainVLESS(raw string) string {
	scheme, rest, _ := strings.Cut(raw, "://")
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	if strings.Contains(rest[:end], "@") {
		return raw
	}
	if end < len(rest) && rest[end] == '/' { // a "/" of the base64 itself
		if e := strings.IndexAny(rest, "?#"); e >= 0 {
			end = e
		} else {
			end = len(rest)
		}
	}
	b, err := decodeB64(strings.TrimSuffix(rest[:end], "/"))
	if err != nil {
		return raw
	}
	user, host, ok := strings.Cut(string(b), "@")
	if !ok {
		return raw
	}
	return scheme + "://" + user[strings.LastIndexByte(user, ':')+1:] + "@" + host + rest[end:]
}

// vlessQuery puts a vless link's parameters into their usual form:
// Shadowrocket writes tls=1, peer, xtls and obfs, and some panels leave
// security out of a REALITY link or say tls. Read as written, such a line
// was imported without REALITY and could never connect.
func vlessQuery(q url.Values) error {
	switch security := q.Get("security"); {
	case q.Get("pbk") != "" && (security == "" || security == "tls"):
		q.Set("security", "reality") // only REALITY has a public key
	case security == "" && boolQ(q, "tls"):
		q.Set("security", "tls")
	}
	if q.Get("flow") == "" && q.Get("xtls") == "2" {
		q.Set("flow", "xtls-rprx-vision")
	}
	// vision-udp443 differs only in letting UDP 443 through, as the core does.
	q.Set("flow", strings.TrimSuffix(q.Get("flow"), "-udp443"))
	if q.Get("type") != "" {
		return nil
	}
	host := q.Get("obfsParam")
	if strings.HasPrefix(host, "{") {
		var h map[string]string
		if json.Unmarshal([]byte(host), &h) == nil {
			host = firstNonEmpty(h["Host"], h["host"])
		}
	}
	switch obfs := q.Get("obfs"); obfs {
	case "", "none":
	case "websocket", "ws":
		q.Set("type", "ws")
	case "grpc":
		q.Set("type", "grpc")
		if q.Get("serviceName") == "" {
			q.Set("serviceName", q.Get("path"))
		}
	case "h2", "http":
		q.Set("type", "h2")
	default:
		return fmt.Errorf("vless link: unsupported transport %q", obfs)
	}
	if q.Get("host") == "" && host != "" {
		q.Set("host", host)
	}
	return nil
}

// realityOf is a REALITY key and short id as the core reads them: it
// refuses a whole config over a padded key or a list of ids.
func realityOf(key, sid string) *Reality {
	key = strings.TrimRight(strings.NewReplacer("+", "-", "/", "_", " ", "-").Replace(strings.TrimSpace(key)), "=")
	sid, _, _ = strings.Cut(sid, ",") // any one of the server's ids works
	return &Reality{PublicKey: key, ShortID: strings.TrimSpace(sid)}
}

// splitHopPorts takes the port list out of a hysteria link with port
// hopping (host:443,20000-30000 or host:20000-30000), which url.Parse
// rejects: the first port becomes the link's port, the list the hop ports.
func splitHopPorts(raw string) (string, []string) {
	scheme, rest, _ := strings.Cut(raw, "://")
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	authority := rest[:end]
	hostStart := strings.LastIndexByte(authority, '@') + 1
	colon := strings.LastIndexByte(authority, ':')
	if colon < hostStart || colon < strings.LastIndexByte(authority, ']') {
		return raw, nil
	}
	ports := authority[colon+1:]
	if !strings.ContainsAny(ports, ",-") {
		return raw, nil
	}
	list := splitList(ports)
	if len(list) == 0 {
		return raw, nil
	}
	first, _, err := PortRange(list[0])
	if err != nil {
		return raw, nil
	}
	authority = authority[:colon+1] + strconv.Itoa(first)
	return scheme + "://" + authority + rest[end:], list
}

func splitList(s string) []string {
	var out []string
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// mbps reads "100", "100 Mbps" or "1 Gbps" as megabits per second.
func mbps(s string) int {
	f := strings.Fields(strings.TrimSpace(s))
	if len(f) == 0 {
		return 0
	}
	num, unit := f[0], ""
	if len(f) > 1 {
		unit = strings.ToLower(f[1])
	} else if i := strings.IndexFunc(num, func(r rune) bool { return (r < '0' || r > '9') && r != '.' }); i > 0 {
		num, unit = num[:i], strings.ToLower(num[i:])
	}
	v, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return 0
	}
	switch {
	case strings.HasPrefix(unit, "g"):
		v *= 1000
	case strings.HasPrefix(unit, "k"):
		v /= 1000
	}
	return int(v)
}

// parseReserved reads WireGuard reserved bytes: "1,2,3" or base64 of three bytes.
func parseReserved(s string) ([]int, error) {
	if strings.Contains(s, ",") {
		var out []int
		for _, f := range splitList(s) {
			v, err := strconv.Atoi(f)
			if err != nil || v < 0 || v > 255 {
				return nil, fmt.Errorf("reserved %q: want three bytes such as 1,2,3", s)
			}
			out = append(out, v)
		}
		if len(out) != 3 {
			return nil, fmt.Errorf("reserved %q: want three bytes", s)
		}
		return out, nil
	}
	b, err := decodeB64(s)
	if err != nil || len(b) != 3 {
		return nil, fmt.Errorf("reserved %q: want three bytes such as 1,2,3", s)
	}
	return []int{int(b[0]), int(b[1]), int(b[2])}, nil
}
