package node

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/chenhg5/linker/internal/surgeconf"
)

// FromSurge converts one policy declaration. Errors never include its values.
func FromSurge(name, value string) (*Node, string, []string, error) {
	f, err := surgeconf.Fields(value)
	if err != nil {
		return nil, "", nil, err
	}
	if len(f) < 3 {
		return nil, "", nil, fmt.Errorf("proxy needs protocol, server and port")
	}
	port, err := strconv.Atoi(f[2])
	if err != nil {
		return nil, "", nil, fmt.Errorf("invalid port")
	}
	n := &Node{Name: name, Server: surgeconf.Value(f[1]), Port: port}
	p := map[string]string{}
	for _, field := range f[3:] {
		k, v, ok := strings.Cut(field, "=")
		if !ok {
			return nil, "", nil, fmt.Errorf("expected proxy parameter name=value")
		}
		k = strings.ToLower(strings.TrimSpace(k))
		if _, exists := p[k]; exists {
			return nil, "", nil, fmt.Errorf("duplicate proxy parameter %s", k)
		}
		p[k] = surgeconf.Value(v)
	}
	var warns []string
	take := func(k string) string { v := p[k]; delete(p, k); return v }
	via := take("underlying-proxy")
	typ := strings.ToLower(f[0])
	var realityKey string
	switch typ {
	case "ss":
		n.Type = TypeShadowsocks
		n.Method = take("encrypt-method")
		n.Password = take("password")
	case "vmess":
		n.Type = TypeVMess
		n.UUID = take("username")
		n.Security = take("encrypt-method")
		if n.Security == "" {
			n.Security = "aes-128-gcm"
		}
		if v := take("vmess-aead"); v != "true" {
			return nil, "", nil, fmt.Errorf("legacy VMess is unsupported; set vmess-aead=true")
		}
	case "vless":
		n.Type = TypeVLESS
		n.UUID = take("username")
		n.Flow = take("flow")
		if key, present := p["reality-public-key"]; present && key == "" {
			return nil, "", nil, fmt.Errorf("invalid reality-public-key")
		}
		realityKey = take("reality-public-key")
	case "trojan":
		n.Type = TypeTrojan
		n.Password = take("password")
	case "hysteria2":
		n.Type = TypeHysteria2
		n.Password = take("password")
		for k, dst := range map[string]*int{"download-bandwidth": &n.DownMbps, "upload-bandwidth": &n.UpMbps} {
			if v := take(k); v != "" {
				i, e := strconv.Atoi(v)
				if e != nil || i <= 0 {
					return nil, "", nil, fmt.Errorf("invalid %s", k)
				}
				*dst = i
			}
		}
		if v := take("salamander-password"); v != "" {
			n.Obfs = "salamander"
			n.ObfsPassword = v
		}
	case "tuic", "tuic-v5":
		n.Type = TypeTUIC
		n.UUID = take("uuid")
		n.Password = take("password")
		if _, ok := p["token"]; ok {
			return nil, "", nil, fmt.Errorf("TUIC v4 is unsupported; use TUIC v5 with uuid")
		}
		n.Congestion = take("congestion-controller")
		n.UDPRelayMode = take("udp-relay-mode")
	case "socks5", "socks5-tls":
		n.Type = TypeSOCKS
		n.Username = take("username")
		n.Password = take("password")
	case "http", "https":
		n.Type = TypeHTTP
		n.Username = take("username")
		n.Password = take("password")
	case "snell":
		n.Type = TypeSnell
		n.Password = take("psk")
		n.Obfs, n.ObfsHost = take("obfs"), take("obfs-host")
		n.Version = 4
		if v := take("version"); v != "" {
			n.Version, err = strconv.Atoi(v)
			if err != nil || n.Version < 4 || n.Version > 6 {
				return nil, "", nil, fmt.Errorf("unsupported Snell version; use version 4, 5 or 6")
			}
		}
	default:
		return nil, "", nil, fmt.Errorf("unsupported proxy protocol")
	}
	boolval := func(k string) (bool, error) {
		v := take(k)
		if v == "" {
			return false, nil
		}
		b, e := strconv.ParseBool(v)
		if e != nil {
			return false, fmt.Errorf("invalid %s boolean", k)
		}
		return b, nil
	}
	tls, err := boolval("tls")
	if err != nil {
		return nil, "", nil, err
	}
	if n.Type == TypeSOCKS && (tls || typ == "socks5-tls") {
		return nil, "", nil, fmt.Errorf("TLS over SOCKS5 is unsupported by the current core mapping")
	}
	if (n.Type == TypeShadowsocks || n.Type == TypeSnell) && tls {
		return nil, "", nil, fmt.Errorf("TLS wrapping is unsupported for this proxy protocol")
	}
	insecure, err := boolval("skip-cert-verify")
	if err != nil {
		return nil, "", nil, err
	}
	sni, alpn := take("sni"), take("alpn")
	if tls || realityKey != "" || typ == "https" || typ == "socks5-tls" || n.Type == TypeTrojan || n.Type == TypeHysteria2 || n.Type == TypeTUIC {
		n.TLS = &TLS{Enabled: true, SNI: sni, Insecure: insecure}
		if alpn != "" {
			n.TLS.ALPN = strings.FieldsFunc(alpn, func(r rune) bool { return r == ',' || r == ';' })
		}
	} else if insecure || sni != "" || alpn != "" {
		return nil, "", nil, fmt.Errorf("TLS parameters require TLS")
	}
	if n.Type == TypeVLESS {
		notes, err := applySurgeVLESS(n, realityKey, take)
		if err != nil {
			return nil, "", nil, err
		}
		warns = append(warns, notes...)
	}
	ws, err := boolval("ws")
	if err != nil {
		return nil, "", nil, err
	}
	if ws {
		if n.Type != TypeVMess && n.Type != TypeTrojan {
			return nil, "", nil, fmt.Errorf("WebSocket transport is only supported for VMess and Trojan")
		}
		n.Transport = &Transport{Type: "ws", Path: take("ws-path")}
		if n.Transport.Path == "" {
			n.Transport.Path = "/"
		}
		if headers := take("ws-headers"); headers != "" {
			n.Transport.Headers = map[string]string{}
			for _, h := range strings.Split(headers, "|") {
				k, v, ok := strings.Cut(h, ":")
				if !ok {
					return nil, "", nil, fmt.Errorf("invalid ws-headers")
				}
				n.Transport.Headers[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		}
		upgrade, e := boolval("ws-http-upgrade")
		if e != nil {
			return nil, "", nil, e
		}
		if upgrade {
			n.Transport.Type = "httpupgrade"
		}
	}
	keys := make([]string, 0, len(p))
	for k := range p {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		switch k {
		case "tfo", "udp-relay", "test-url", "test-timeout", "test-udp", "ecn", "reuse":
			warns = append(warns, k+" is not imported")
		default:
			return nil, "", nil, fmt.Errorf("unsupported proxy parameter %s", k)
		}
	}
	if err := n.Validate(); err != nil {
		return nil, "", nil, fmt.Errorf("proxy has invalid or missing required fields")
	}
	return n, via, warns, nil
}

func applySurgeVLESS(n *Node, realityKey string, take func(string) string) ([]string, error) {
	var notes []string
	if encryption := take("encryption"); encryption != "" && encryption != "none" {
		return nil, fmt.Errorf("VLESS encryption is unsupported")
	}
	if n.Flow == "xtls-rprx-vision-udp443" {
		n.Flow = "xtls-rprx-vision"
	}
	if n.Flow != "" && n.Flow != "xtls-rprx-vision" {
		return nil, fmt.Errorf("unsupported VLESS flow")
	}
	if n.Flow != "" && n.TLS == nil {
		return nil, fmt.Errorf("VLESS Vision requires TLS or REALITY")
	}
	shortID := take("reality-short-id")
	if realityKey != "" {
		// Surge accepts both alphabets and optional padding. The core needs raw base64url.
		realityKey = strings.NewReplacer("+", "-", "/", "_").Replace(strings.TrimSuffix(realityKey, "="))
		key, err := base64.RawURLEncoding.DecodeString(realityKey)
		if err != nil || len(key) != 32 {
			return nil, fmt.Errorf("invalid reality-public-key")
		}
		if _, err := hex.DecodeString(shortID); err != nil || len(shortID) > 16 {
			return nil, fmt.Errorf("invalid reality-short-id")
		}
		n.TLS.Reality = &Reality{PublicKey: base64.RawURLEncoding.EncodeToString(key), ShortID: shortID}
		if n.TLS.Insecure {
			n.TLS.Insecure = false
			notes = append(notes, "skip-cert-verify is not applied to REALITY")
		}
	} else if shortID != "" {
		return nil, fmt.Errorf("reality-short-id requires reality-public-key")
	}

	fp := take("client-fingerprint")
	if fp == "" || fp == "none" {
		if realityKey != "" {
			n.TLS.Fingerprint = "chrome" // REALITY requires uTLS.
		}
		return notes, nil
	}
	if n.TLS == nil {
		return nil, fmt.Errorf("client-fingerprint requires TLS or REALITY")
	}
	if slices.Contains(Fingerprints, fp) {
		n.TLS.Fingerprint = fp
		return notes, nil
	}
	if fp == "auto" {
		n.TLS.Fingerprint = "safari"
		return append(notes, "automatic client-fingerprint imported as safari"), nil
	}
	family, version, versioned := strings.Cut(fp, "-")
	if number, err := strconv.Atoi(version); versioned && err == nil && number > 0 {
		switch family {
		case "chromium":
			n.TLS.Fingerprint = "chrome"
			return append(notes, "versioned Chromium fingerprint imported as chrome"), nil
		case "apple":
			n.TLS.Fingerprint = "safari"
			return append(notes, "versioned Apple fingerprint imported as safari"), nil
		}
	}
	return nil, fmt.Errorf("unsupported VLESS client-fingerprint")
}

func parseSurgeProxies(body []byte) (*ImportResult, error) {
	entries, err := surgeconf.Parse(string(body))
	if err != nil {
		return nil, err
	}
	res := &ImportResult{Format: "surge"}
	for _, e := range entries {
		if e.Section != "proxy" {
			continue
		}
		n, via, warns, err := FromSurge(e.Key, e.Value)
		if err != nil {
			res.Skipped = append(res.Skipped, SkippedItem{Item: fmt.Sprintf("proxy at line %d", e.Line), Reason: err.Error()})
			continue
		}
		if via != "" {
			res.Skipped = append(res.Skipped, SkippedItem{Item: fmt.Sprintf("proxy at line %d", e.Line), Reason: "subscription proxy chains require a profile-level via mapping"})
			continue
		}
		for _, w := range warns {
			res.Skipped = append(res.Skipped, SkippedItem{Item: e.Key, Reason: w})
		}
		res.Nodes = append(res.Nodes, *n)
	}
	if len(res.Nodes) == 0 {
		return nil, fmt.Errorf("Surge subscription has no supported proxies")
	}
	return res, nil
}
