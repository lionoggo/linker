package daemon

import (
	"errors"
	"net"
	"net/url"

	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/sysproxy"
)

// Why a subscription set to update through the system proxy did not
// (api.SubscriptionInfo.UpdateViaNote): it updated automatically instead.
const (
	viaNoteLinker     = "linker"     // the system proxy is Linker itself
	viaNoteNone       = "none"       // no system proxy is set
	viaNotePAC        = "pac"        // only an automatic configuration (PAC), which Linker does not read
	viaNoteUnreadable = "unreadable" // the setting could not be read
)

// viaNoteText says a viaNote in English, for the event log.
var viaNoteText = map[string]string{
	viaNoteLinker:     "the system proxy is Linker itself",
	viaNoteNone:       "no system proxy is set",
	viaNotePAC:        "the system proxy is an automatic configuration (PAC), which Linker does not read",
	viaNoteUnreadable: "the system proxy setting could not be read",
}

// systemProxies is the proxy the system gives apps: Config.SystemProxies,
// else the real one with the real OS settings, else (a stand-in
// SystemProxy, a phone) what that SystemProxy reports.
func (s *Service) systemProxies() (sysproxy.Proxies, error) {
	if s.sysProxies != nil {
		return s.sysProxies()
	}
	st, err := s.sys.Get()
	if err != nil {
		return sysproxy.Proxies{}, err
	}
	if !st.Enabled || st.Server == "" {
		return sysproxy.Proxies{}, nil
	}
	return sysproxy.Proxies{HTTP: st.Server, HTTPS: st.Server}, nil
}

// systemProxyFor is the system proxy a download of rawURL goes through
// for a subscription set to update through it, or, when there is none to
// use, nil and why (a viaNote).
func (s *Service) systemProxyFor(rawURL string) (*url.URL, string) {
	p, err := s.systemProxies()
	if errors.Is(err, sysproxy.ErrUnsupported) {
		return nil, viaNoteNone // a system without one (a Linux desktop Linker does not know)
	}
	if err != nil {
		return nil, viaNoteUnreadable
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, viaNoteNone
	}
	kind, addr := p.For(u.Scheme)
	if addr == "" {
		if p.PAC {
			return nil, viaNotePAC
		}
		return nil, viaNoteNone
	}
	if s.isLinkerPort(addr) {
		return nil, viaNoteLinker
	}
	return &url.URL{Scheme: kind, Host: addr}, ""
}

// isLinkerPort: addr is one of Linker's own ports on this computer (the
// proxy port, the extra ones, listeners, the fetch ports), as the system
// proxy names it: by a loopback, unspecified or local address.
func (s *Service) isLinkerPort(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ports := map[string]bool{}
	add := func(listen string) {
		if _, p, err := net.SplitHostPort(listen); err == nil && p != "" {
			ports[p] = true
		}
	}
	s.mu.Lock()
	for _, l := range listenSettings(s.prof) {
		add(l[1])
	}
	for _, l := range s.prof.Listeners {
		add(l.Listen)
	}
	add(s.fetchPort)
	add(s.fetchPortTUN)
	s.mu.Unlock()
	if !ports[port] {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false // a name other than localhost: another computer's proxy
	}
	if ip.IsLoopback() || ip.IsUnspecified() {
		return true
	}
	ifAddrs, _ := net.InterfaceAddrs()
	for _, a := range ifAddrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			return true
		}
	}
	return false
}

// viaSystemProxy: sub is set to update through the system proxy.
func viaSystemProxy(sub profile.Subscription) bool {
	return sub.UpdateVia == profile.UpdateViaSystemProxy
}
