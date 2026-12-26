package sysproxy

import (
	"net"
	"strconv"
	"strings"
)

// Proxies is the proxy the system gives apps, as they read it (macOS: the
// SystemConfiguration proxies, `scutil --proxy`; Windows: the WinINet
// settings; Linux: the desktop's): host:port for each kind, "" when that
// kind is off. PAC is true when an automatic configuration (a PAC file,
// or discovery) is on, which Linker does not evaluate.
type Proxies struct {
	HTTP  string `json:"http,omitempty"`
	HTTPS string `json:"https,omitempty"`
	SOCKS string `json:"socks,omitempty"`
	PAC   bool   `json:"pac,omitempty"`
}

// Effective reads the proxy the system gives apps.
func Effective() (Proxies, error) { return effective() }

// For is the proxy an app uses for a URL of this scheme, and its kind
// ("http" for an HTTP proxy, also for https URLs; "socks5"); "" for none.
func (p Proxies) For(scheme string) (kind, addr string) {
	if scheme == "https" && p.HTTPS != "" {
		return "http", p.HTTPS
	}
	if scheme == "http" && p.HTTP != "" {
		return "http", p.HTTP
	}
	if p.SOCKS != "" {
		return "socks5", p.SOCKS
	}
	return "", ""
}

// parseScutil reads `scutil --proxy`: a dictionary of "Key : value" lines
// (the exceptions list is an indented array, skipped).
func parseScutil(out string) Proxies {
	kv := map[string]string{}
	depth := 0
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasSuffix(line, "{") {
			depth++
			if depth > 1 {
				continue
			}
		}
		if line == "}" {
			depth--
			continue
		}
		if depth != 1 {
			continue
		}
		if k, v, ok := strings.Cut(line, " : "); ok {
			kv[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	addr := func(kind string) string {
		if kv[kind+"Enable"] != "1" || kv[kind+"Proxy"] == "" {
			return ""
		}
		port := kv[kind+"Port"]
		if _, err := strconv.Atoi(port); err != nil {
			return ""
		}
		return net.JoinHostPort(kv[kind+"Proxy"], port)
	}
	return Proxies{HTTP: addr("HTTP"), HTTPS: addr("HTTPS"), SOCKS: addr("SOCKS"),
		PAC: kv["ProxyAutoConfigEnable"] == "1" || kv["ProxyAutoDiscoveryEnable"] == "1"}
}

// parseWinINet reads the WinINet settings: ProxyEnable, ProxyServer
// ("host:port" for every kind, or "http=host:port;https=…;socks=…") and
// AutoConfigURL.
func parseWinINet(enabled bool, server, autoConfig string) Proxies {
	p := Proxies{PAC: strings.TrimSpace(autoConfig) != ""}
	if !enabled {
		return p
	}
	server = strings.TrimSpace(server)
	if server == "" {
		return p
	}
	if !strings.Contains(server, "=") {
		a := strings.TrimPrefix(strings.TrimPrefix(server, "http://"), "https://")
		p.HTTP, p.HTTPS = a, a
		return p
	}
	for _, part := range strings.Split(server, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok || v == "" {
			continue
		}
		v = strings.TrimPrefix(strings.TrimPrefix(v, "http://"), "https://")
		switch strings.ToLower(k) {
		case "http":
			p.HTTP = v
		case "https":
			p.HTTPS = v
		case "socks":
			p.SOCKS = v
		}
	}
	return p
}

// fromStatus is Proxies for a system that reports one server for every
// kind (Linux desktops, as Get reads them).
func fromStatus(st Status) Proxies {
	if !st.Enabled || st.Server == "" {
		return Proxies{}
	}
	return Proxies{HTTP: st.Server, HTTPS: st.Server}
}
