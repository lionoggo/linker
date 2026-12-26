package daemon

import (
	"cmp"
	"fmt"
	"net"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/autostart"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/quickaction"
	"gopkg.in/yaml.v3"
)

// Settings returns the everyday options.
func (s *Service) Settings() api.Settings {
	s.mu.Lock()
	p := s.prof
	out := api.Settings{
		ProfileRevision:      s.rev,
		TUNPreserveTailscale: &p.TUNPreserveTailscale,
		Listen:               p.Listen, AllowLAN: p.AllowLAN, BrowserListen: p.BrowserListen, TestURL: p.TestURL,
		SOCKSListen: ptrTo(p.SOCKSListen), HTTPListen: ptrTo(p.HTTPListen),
		IPv6: ptrTo(!p.IPv6Off()), IPv6AllowULA: ptrTo(p.IPv6AllowULA), TUNStack: ptrTo(cmp.Or(p.TUNStack, profile.TUNStackMixed)), TUNMTU: ptrTo(p.TUNMTU),
		TUNStrictRoute: ptrTo(p.TUNStrictRoute == nil || *p.TUNStrictRoute), FakeIPFilter: ptrTo(append([]string{}, p.FakeIPFilter...)),
		DNSRemote: append([]string{}, p.DNS.Remote...), DNSRemoteDetour: cmp.Or(p.DNS.RemoteDetour, profile.DNSRemoteProxy), DNSDirect: append([]string{}, p.DNS.Direct...),
		DNSHosts: map[string]profile.HostValue{}, DNSPolicy: append([]profile.DNSPolicy{}, p.DNS.Policy...),
		DNSServers: slices.Clone(p.DNS.Servers),
		LogLevel:   s.logLevel(),
	}
	out.LANUser = ptrTo("")
	if a := p.LANAuth; a != nil {
		out.LANUser, out.LANPasswordSet = ptrTo(a.Username), a.Password != ""
	}
	out.Accent, out.AccentChosen = s.accentLocked()
	out.HomeLayout = cloneHomeLayout(s.st.HomeLayout)
	for k, v := range p.DNS.Hosts {
		out.DNSHosts[k] = append(profile.HostValue{}, v...)
	}
	maskDNSResolverURLs(out.DNSServers)
	if p.Android != nil {
		a := *p.Android
		a.Apps = append([]string{}, a.Apps...)
		out.Android = &a
	}
	speed := !s.st.HideMenuBarSpeed
	trusted := append([]string{}, s.st.QuickLinksTrusted...)
	silent, light, dock := !s.st.ShowAtLogin, s.st.LightweightWindow, s.st.HideDockIcon
	out.UpdateReminders = ptrTo(!s.st.NoUpdateReminders)
	s.mu.Unlock()
	if s.appExe != "" {
		out.MenuBarSpeed = &speed
		out.QuickLinksTrusted = &trusted
		out.LaunchSilently, out.LightweightWindow = &silent, &light
		if dockOS {
			out.HideDockIcon = &dock
		}
		if on, err := autostart.Enabled(); err == nil {
			out.LaunchAtLogin = &on
			out.LaunchAtLoginSupported = true
		}
	}
	return out
}

func ptrTo[T any](v T) *T { return &v }

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// listenSettings are Linker's local ports, by setting name.
func listenSettings(p *profile.Profile) [][2]string {
	return [][2]string{{"listen", p.Listen}, {"browser_listen", p.BrowserListen}, {"socks_listen", p.SOCKSListen}, {"http_listen", p.HTTPListen}}
}

// checkPortsApart refuses two of Linker's ports on one port number
// (whatever the hosts: 0.0.0.0 and 127.0.0.1 would still collide).
func checkPortsApart(p *profile.Profile) error {
	seen := map[string]string{}
	for _, l := range listenSettings(p) {
		if l[1] == "" {
			continue
		}
		_, port, err := net.SplitHostPort(l[1])
		if err != nil {
			continue
		}
		if other, ok := seen[port]; ok && !(other == "listen" && l[0] == "browser_listen") {
			// (listen and browser_listen may differ by host only, as
			// before: the core refuses that pair itself when it clashes.)
			return reason(errorf(api.CodeBadRequest, "choose another port for "+l[0], "%s %s uses the same port as %s", l[0], l[1], other),
				api.ReasonListenConflict, "setting", l[0], "other", other, "port", port)
		}
		seen[port] = l[0]
	}
	return nil
}

// loopbackDefault trims an extra port's address and gives an empty host
// (":7892") the loopback address.
func loopbackDefault(addr string) string {
	addr = strings.TrimSpace(addr)
	if strings.HasPrefix(addr, ":") {
		return "127.0.0.1" + addr
	}
	return addr
}

// checkExtraPortsLocal: with LAN access off, the extra ports listen on
// loopback only. Another address (0.0.0.0, a LAN address) would open a
// proxy to the network without a password while the switch says it is
// closed.
func checkExtraPortsLocal(p *profile.Profile) error {
	if p.AllowLAN {
		return nil
	}
	for _, l := range [][2]string{{"socks_listen", p.SOCKSListen}, {"http_listen", p.HTTPListen}} {
		if l[1] == "" {
			continue
		}
		h, _, err := net.SplitHostPort(l[1])
		if err != nil {
			continue
		}
		if ip := net.ParseIP(h); ip == nil || !ip.IsLoopback() {
			return reason(errorf(api.CodeBadRequest, "use 127.0.0.1, or turn on access for devices on your network", "%s %s is not on this computer only while access for devices on your network is off", l[0], l[1]),
				api.ReasonListenNotLocal, "setting", l[0], "addr", l[1])
		}
	}
	return nil
}

func checkListen(field, addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("%s %q: want host:port, e.g. 127.0.0.1:7890", field, addr)
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("%s %q: port must be 1-65535", field, addr)
	}
	if host != "" && net.ParseIP(host) == nil && host != "localhost" {
		return fmt.Errorf("%s %q: host must be an IP address", field, addr)
	}
	return nil
}

// SetSettings applies settings: profile fields are validated, saved and
// reloaded like any profile change; launch at login is set directly.
// SetSettings replaces the settings (PUT /v1/settings).
func (s *Service) SetSettings(req api.Settings) (api.Change, error) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	// A client that sends back what GET gave it does not choose the
	// accent: only a different one is a choice (PATCH can choose any).
	s.mu.Lock()
	if cur, _ := s.accentLocked(); req.Accent == cur {
		req.Accent = ""
	}
	s.mu.Unlock()
	return s.setSettings(req)
}

// accentLocked returns the accent colour in force and whether one was
// chosen. s.mu is held.
func (s *Service) accentLocked() (string, bool) {
	if s.st.Accent == "" {
		return api.DefaultAccent, false
	}
	return s.st.Accent, true
}

func checkAccent(v string) error {
	if !slices.Contains(api.Accents, v) {
		return errorf(api.CodeBadRequest, "accent is one of "+strings.Join(api.Accents, ", "), "unknown accent colour %q", v)
	}
	return nil
}

// PatchSettings changes only the settings given (PATCH /v1/settings).
// Reading the current ones and writing the result happen under one lock,
// so concurrent patches of different settings both stick.
func (s *Service) PatchSettings(p api.SettingsPatch) (api.Change, error) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	if p.ProfileRevision != "" {
		return s.patchDNSAtRevision(p)
	}
	req := s.Settings()
	req.LaunchAtLogin, req.MenuBarSpeed, req.QuickLinksTrusted, req.DNSHosts, req.DNSPolicy = p.LaunchAtLogin, p.MenuBarSpeed, p.QuickLinksTrusted, nil, nil
	req.DNSServers = nil
	req.LaunchSilently, req.LightweightWindow = p.LaunchSilently, p.LightweightWindow
	req.HideDockIcon = p.HideDockIcon
	req.UpdateReminders = p.UpdateReminders
	req.LogLevel = ""
	if p.LogLevel != nil {
		req.LogLevel = *p.LogLevel
	}
	req.DryRun = p.DryRun
	req.Android = p.Android
	req.Accent = ""
	if p.Accent != nil {
		if err := checkAccent(*p.Accent); err != nil {
			return api.Change{}, err
		}
		req.Accent = *p.Accent
	}
	req.HomeLayout, req.HomeLayoutReset = p.HomeLayout, p.HomeLayoutReset
	if p.TUNPreserveTailscale != nil {
		req.TUNPreserveTailscale = p.TUNPreserveTailscale
	}
	if p.Listen != nil {
		req.Listen = *p.Listen
	}
	if p.AllowLAN != nil {
		req.AllowLAN = *p.AllowLAN
	}
	if p.LANUser != nil {
		req.LANUser, req.LANPassword = p.LANUser, p.LANPassword
	} else if p.LANPassword != nil {
		// A new password for the saved username.
		req.LANUser, req.LANPassword = ptrTo(""), p.LANPassword
		if a := s.currentLANAuth(); a != nil {
			req.LANUser = ptrTo(a.Username)
		} else {
			return api.Change{}, reason(errorf(api.CodeBadRequest, "give lan_user with it", "lan_password without a username"), api.ReasonLANAuth)
		}
	}
	if p.BrowserListen != nil {
		req.BrowserListen = *p.BrowserListen
	}
	if p.SOCKSListen != nil {
		req.SOCKSListen = p.SOCKSListen
	}
	if p.HTTPListen != nil {
		req.HTTPListen = p.HTTPListen
	}
	req.IPv6, req.IPv6AllowULA, req.TUNStack, req.TUNMTU, req.TUNStrictRoute = p.IPv6, p.IPv6AllowULA, p.TUNStack, p.TUNMTU, p.TUNStrictRoute
	req.FakeIPFilter = p.FakeIPFilter
	if p.TestURL != nil {
		req.TestURL = *p.TestURL
	}
	if p.DNSRemote != nil {
		req.DNSRemote = *p.DNSRemote
	}
	if p.DNSRemoteDetour != nil {
		req.DNSRemoteDetour = cmp.Or(strings.TrimSpace(*p.DNSRemoteDetour), profile.DNSRemoteProxy)
	}
	if p.DNSDirect != nil {
		req.DNSDirect = *p.DNSDirect
	}
	if p.DNSHosts != nil {
		req.DNSHosts = *p.DNSHosts
		if req.DNSHosts == nil {
			req.DNSHosts = map[string]profile.HostValue{}
		}
	}
	if p.DNSPolicy != nil {
		req.DNSPolicy = *p.DNSPolicy
		if req.DNSPolicy == nil {
			req.DNSPolicy = []profile.DNSPolicy{}
		}
	}
	if p.DNSServers != nil {
		req.DNSServers = *p.DNSServers
		if req.DNSServers == nil {
			req.DNSServers = []profile.DNSServer{}
		}
	}
	return s.setSettings(req)
}

// patchDNSAtRevision keeps both the revision check and the collection
// replacement under the profile lock. Other settings have independent
// state and side effects, so do not mix them into this operation.
func (s *Service) patchDNSAtRevision(req api.SettingsPatch) (api.Change, error) {
	other := req
	other.ProfileRevision, other.DryRun = "", false
	other.DNSHosts, other.DNSServers, other.DNSPolicy = nil, nil, nil
	if other != (api.SettingsPatch{}) || req.DNSHosts == nil && req.DNSServers == nil && req.DNSPolicy == nil {
		return api.Change{}, errorf(api.CodeBadRequest, "", "profile_revision applies only to dns_hosts, dns_servers and dns_policy edits")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rev != req.ProfileRevision {
		return api.Change{}, reason(errorf(api.CodeConflict, "read DNS settings again and reapply the edit", "profile changed since the DNS settings were read"), api.ReasonProfileConflict)
	}
	p := s.prof.Clone()
	if req.DNSHosts != nil {
		p.DNS.Hosts = *req.DNSHosts
	}
	if req.DNSServers != nil {
		p.DNS.Servers = slices.Clone(*req.DNSServers)
	}
	if req.DNSPolicy != nil {
		p.DNS.Policy = slices.Clone(*req.DNSPolicy)
	}
	p.DNS.Normalize()
	if err := mergeDNSResolverURLs(p, s.prof); err != nil {
		return api.Change{}, err
	}
	if sameYAML(p.DNS, s.prof.DNS) {
		return unchanged(sum(api.SumSettingsUnchanged, "settings unchanged").change(api.Change{DryRun: req.DryRun, Revision: s.rev})), nil
	}
	return s.apply(p, req.DryRun, sum(api.SumSettingsSaved, "settings saved"))
}

func (s *Service) setSettings(req api.Settings) (api.Change, error) {
	s.proxyMu.Lock()
	defer s.proxyMu.Unlock()
	var loginWarning string
	for field, v := range map[string]string{"listen": req.Listen, "browser_listen": req.BrowserListen, "socks_listen": deref(req.SOCKSListen), "http_listen": deref(req.HTTPListen)} {
		if v == "" {
			continue
		}
		err := checkListen(field, v)
		if err == nil && (field == "socks_listen" || field == "http_listen") {
			// The extra ports take an IP address (an empty host is
			// 127.0.0.1): a name would reach the core as is.
			if h, _, _ := net.SplitHostPort(strings.TrimSpace(v)); h == "localhost" {
				err = fmt.Errorf("%s %q: host must be an IP address, e.g. 127.0.0.1", field, v)
			}
		}
		if err != nil {
			return api.Change{}, reason(errorf(api.CodeBadRequest, "", "%v", err), api.ReasonListenInvalid, "setting", field, "addr", v)
		}
	}
	if req.TestURL != "" {
		if u, err := url.Parse(req.TestURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return api.Change{}, errorf(api.CodeBadRequest, "", "test_url must be an http(s) URL")
		}
	}
	if req.LogLevel != "" && !slices.Contains(LogLevels, req.LogLevel) {
		return api.Change{}, errorf(api.CodeBadRequest, "log_level is "+strings.Join(LogLevels, ", "), "log level %q", req.LogLevel)
	}
	if req.Accent != "" {
		if err := checkAccent(req.Accent); err != nil {
			return api.Change{}, err
		}
	}
	if req.HomeLayout != nil && req.HomeLayoutReset {
		return api.Change{}, errorf(api.CodeBadRequest, "send home_layout or home_layout_reset", "home_layout and home_layout_reset together")
	}
	if req.HomeLayout != nil {
		// No cards at all is a mistake ({} or null), not a request for an
		// empty home page: that is "cards": [].
		if req.HomeLayout.Cards == nil {
			return api.Change{}, errorf(api.CodeBadRequest, `send {"cards": [...]}, or home_layout_reset for the default`, "home_layout without cards")
		}
		req.HomeLayout = cloneHomeLayout(req.HomeLayout)
		if err := checkHomeLayout(req.HomeLayout); err != nil {
			return api.Change{}, err
		}
	}
	if req.LaunchAtLogin != nil && s.appExe == "" {
		return api.Change{}, errorf(api.CodeUnsupported, "launch at login is set from the Linker app", "not running inside the Linker app")
	}
	if req.MenuBarSpeed != nil && s.appExe == "" {
		return api.Change{}, errorf(api.CodeUnsupported, "the menu bar is the Linker app's", "not running inside the Linker app")
	}
	if (req.LaunchSilently != nil || req.LightweightWindow != nil) && s.appExe == "" {
		return api.Change{}, errorf(api.CodeUnsupported, "these are the Linker app's window settings", "not running inside the Linker app")
	}
	if req.HideDockIcon != nil && (s.appExe == "" || !dockOS) {
		return api.Change{}, errorf(api.CodeUnsupported, "the Dock icon setting is the Linker app's, on macOS", "not running inside the Linker app on macOS")
	}
	if req.QuickLinksTrusted != nil {
		if s.appExe == "" {
			return api.Change{}, errorf(api.CodeUnsupported, "linker:// links are handled by the Linker app", "not running inside the Linker app")
		}
		s.mu.Lock()
		trusted := slices.Clone(s.st.QuickLinksTrusted)
		s.mu.Unlock()
		for _, k := range *req.QuickLinksTrusted {
			if !slices.Contains(quickaction.TrustableKinds, k) {
				return api.Change{}, errorf(api.CodeBadRequest, "quick_links_trusted takes "+strings.Join(quickaction.TrustableKinds, ", "), "unknown kind of link %q", k)
			}
			// Trust is given only by the person, in the app's confirmation
			// of a link: settings can take it back, never grant it, so no
			// program can make links run without asking.
			if !slices.Contains(trusted, k) {
				return api.Change{}, errorf(api.CodeBadRequest, "trust is given in the app, when a link asks; settings can only take it back", "%q links are not trusted now", k)
			}
		}
		if !req.DryRun {
			s.mu.Lock()
			s.st.QuickLinksTrusted = slices.Compact(slices.Sorted(slices.Values(*req.QuickLinksTrusted)))
			s.saveState()
			s.mu.Unlock()
		}
	}
	// The log level is this computer's and needs no reload: the buffer
	// and the core filter lines as they come in, so it applies at once.
	// It is compared with the saved one: with LINKER_CORE_LOG set, the
	// level in force is that, and a setting equal to it is still kept.
	s.mu.Lock()
	saved := s.st.LogLevel
	if saved == "" {
		saved = DefaultLogLevel
	}
	logChanged := req.LogLevel != "" && req.LogLevel != saved
	if logChanged && !req.DryRun {
		s.st.LogLevel = req.LogLevel
		s.saveState()
		s.applyLogLevel()
	}
	s.mu.Unlock()
	if req.MenuBarSpeed != nil && !req.DryRun {
		s.mu.Lock()
		s.st.HideMenuBarSpeed = !*req.MenuBarSpeed
		s.saveState()
		s.mu.Unlock()
	}
	if req.UpdateReminders != nil && !req.DryRun {
		s.mu.Lock()
		if s.st.NoUpdateReminders == *req.UpdateReminders {
			s.st.NoUpdateReminders = !*req.UpdateReminders
			s.saveState()
		}
		s.mu.Unlock()
	}
	if req.HideDockIcon != nil && !req.DryRun {
		s.mu.Lock()
		changed := s.st.HideDockIcon != *req.HideDockIcon
		s.st.HideDockIcon = *req.HideDockIcon
		s.saveState()
		hook := s.dockHook
		s.mu.Unlock()
		if changed && hook != nil {
			go hook(*req.HideDockIcon)
		}
	}
	if (req.LaunchSilently != nil || req.LightweightWindow != nil) && !req.DryRun {
		s.mu.Lock()
		changed := req.LaunchSilently != nil && s.st.ShowAtLogin == *req.LaunchSilently
		if req.LaunchSilently != nil {
			s.st.ShowAtLogin = !*req.LaunchSilently
		}
		if req.LightweightWindow != nil {
			s.st.LightweightWindow = *req.LightweightWindow
		}
		s.saveState()
		s.mu.Unlock()
		// The login entry carries the choice: write it again if it is on
		// and the choice changed (unless this request also turns launch at
		// login on or off, below).
		if changed && req.LaunchAtLogin == nil {
			// The setting is saved either way; a login entry that could
			// not be written is said in the answer, and the app writes it
			// again when it next starts.
			if err := s.RefreshLoginItem(); err != nil {
				loginWarning = "launch at login: the entry was not updated: " + err.Error()
			}
		}
	}
	s.mu.Lock()
	p := s.prof.Clone()
	prevListen := s.prof.Listen
	if req.Listen != "" {
		p.Listen = req.Listen
	}
	if req.BrowserListen != "" {
		p.BrowserListen = req.BrowserListen
	}
	if req.SOCKSListen != nil {
		p.SOCKSListen = loopbackDefault(*req.SOCKSListen)
	}
	if req.HTTPListen != nil {
		p.HTTPListen = loopbackDefault(*req.HTTPListen)
	}
	if err := checkPortsApart(p); err != nil {
		s.mu.Unlock()
		return api.Change{}, err
	}
	// Values equal to the defaults are stored as absent: the profile and
	// the compiled config stay as they were.
	if req.IPv6 != nil {
		p.IPv6 = nil
		if !*req.IPv6 {
			p.IPv6 = ptrTo(false)
		}
	}
	if req.IPv6AllowULA != nil {
		p.IPv6AllowULA = *req.IPv6AllowULA
	}
	if req.TUNStack != nil {
		p.TUNStack = strings.TrimSpace(*req.TUNStack)
		if p.TUNStack == profile.TUNStackMixed {
			p.TUNStack = ""
		}
	}
	if req.TUNMTU != nil {
		p.TUNMTU = *req.TUNMTU
	}
	if req.TUNStrictRoute != nil {
		p.TUNStrictRoute = nil
		if !*req.TUNStrictRoute {
			p.TUNStrictRoute = ptrTo(false)
		}
	}
	if req.FakeIPFilter != nil {
		p.FakeIPFilter = clean(*req.FakeIPFilter)
	}
	if ne := p.CheckNetwork(); ne != nil {
		s.mu.Unlock()
		e := errorf(api.CodeInvalid, "", "%v", ne)
		switch ne.Field {
		case "tun_stack":
			reason(e, api.ReasonTUNStack, "value", ne.Args["value"])
		case "tun_mtu":
			reason(e, api.ReasonTUNMTU, "value", ne.Args["value"], "min", profile.MinTUNMTU, "max", profile.MaxTUNMTU)
		case "fake_ip_filter":
			switch {
			case ne.Args["count"] != "":
				reason(e, api.ReasonFakeIPFilterTooMany, "count", ne.Args["count"], "max", profile.MaxFakeIPFilter)
			case ne.Args["name"] != "":
				reason(e, api.ReasonFakeIPFilterRuleSet, "entry", ne.Args["entry"], "name", ne.Args["name"])
			default:
				reason(e, api.ReasonFakeIPFilterEntry, "entry", ne.Args["entry"])
			}
		}
		return api.Change{}, e
	}
	if req.TestURL != "" {
		p.TestURL = req.TestURL
	}
	p.AllowLAN = req.AllowLAN
	if err := checkExtraPortsLocal(p); err != nil {
		s.mu.Unlock()
		return api.Change{}, err
	}
	if req.LANUser != nil {
		a, err := lanAuthFor(*req.LANUser, req.LANPassword, p.LANAuth)
		if err != nil {
			s.mu.Unlock()
			return api.Change{}, err
		}
		p.LANAuth = a
	}
	if req.TUNPreserveTailscale != nil {
		p.TUNPreserveTailscale = *req.TUNPreserveTailscale
	}
	if req.DNSRemote != nil {
		p.DNS.Remote = clean(req.DNSRemote)
	}
	// Empty: an older client, which keeps it.
	switch d := strings.ToLower(strings.TrimSpace(req.DNSRemoteDetour)); d {
	case "":
	case profile.DNSRemoteProxy:
		p.DNS.RemoteDetour = ""
	case profile.DNSRemoteDirect:
		p.DNS.RemoteDetour = d
	default:
		s.mu.Unlock()
		return api.Change{}, errorf(api.CodeBadRequest, "proxy (the default) or direct", "dns_remote_detour %q", req.DNSRemoteDetour)
	}
	if req.DNSDirect != nil {
		p.DNS.Direct = clean(req.DNSDirect)
		if len(p.DNS.Direct) == 0 {
			p.DNS.Direct = []string{"system"}
		}
	}
	if req.DNSHosts != nil {
		p.DNS.Hosts = req.DNSHosts
		if len(p.DNS.Hosts) == 0 {
			p.DNS.Hosts = nil
		}
	}
	if req.DNSServers != nil {
		p.DNS.Servers = slices.Clone(req.DNSServers)
		if len(p.DNS.Servers) == 0 {
			p.DNS.Servers = nil
		}
	}
	if req.DNSPolicy != nil {
		p.DNS.Policy = req.DNSPolicy
		if len(p.DNS.Policy) == 0 {
			p.DNS.Policy = nil
		}
	}
	if req.Android != nil {
		a := *req.Android
		a.Apps = clean(a.Apps)
		if (a.PerApp == "" || a.PerApp == profile.PerAppOff) && len(a.Apps) == 0 {
			p.Android = nil
		} else {
			p.Android = &a
		}
	}
	p.DNS.Normalize()
	if err := mergeDNSResolverURLs(p, s.prof); err != nil {
		s.mu.Unlock()
		return api.Change{}, err
	}
	// The accent colour and the home page layout are this computer's UI
	// preferences: kept in the state, shared by the app and the LAN web UI
	// (they read them from the status and settings), no reload. Choosing
	// the default accent counts as a choice. They are saved below, only
	// when the rest of the request is accepted.
	accentChanged := req.Accent != "" && req.Accent != s.st.Accent
	layoutChanged := (req.HomeLayoutReset && s.st.HomeLayout != nil) || (req.HomeLayout != nil && !sameHomeLayout(req.HomeLayout, s.st.HomeLayout))
	logChanged = logChanged || accentChanged || layoutChanged
	var (
		ch  api.Change
		err error
	)
	if p.TUNPreserveTailscale == s.prof.TUNPreserveTailscale && p.Listen == s.prof.Listen && p.AllowLAN == s.prof.AllowLAN && p.BrowserListen == s.prof.BrowserListen && sameYAML(p.LANAuth, s.prof.LANAuth) &&
		p.SOCKSListen == s.prof.SOCKSListen && p.HTTPListen == s.prof.HTTPListen &&
		p.IPv6Off() == s.prof.IPv6Off() && p.IPv6AllowULA == s.prof.IPv6AllowULA && slices.Equal(p.FakeIPFilter, s.prof.FakeIPFilter) &&
		cmp.Or(p.TUNStack, profile.TUNStackMixed) == cmp.Or(s.prof.TUNStack, profile.TUNStackMixed) &&
		p.TUNMTU == s.prof.TUNMTU && tunStrictRoute(p) == tunStrictRoute(s.prof) &&
		p.TestURL == s.prof.TestURL && strings.Join(p.DNS.Remote, ",") == strings.Join(s.prof.DNS.Remote, ",") &&
		sameYAML(p.DNS, s.prof.DNS) && sameYAML(p.Android, s.prof.Android) {
		ch = unchanged(sum(api.SumSettingsUnchanged, "settings unchanged").change(api.Change{DryRun: req.DryRun, Revision: s.rev}))
		if logChanged {
			ch = sum(api.SumSettingsSaved, "settings saved").change(api.Change{DryRun: req.DryRun, Applied: !req.DryRun, Revision: s.rev})
		}
	} else {
		ch, err = s.apply(p, req.DryRun, sum(api.SumSettingsSaved, "settings saved"))
	}
	listenChanged := err == nil && !req.DryRun && s.st.SystemProxy && p.Listen != prevListen
	if err == nil && !req.DryRun && (accentChanged || layoutChanged) {
		if accentChanged {
			s.st.Accent = req.Accent
		}
		if layoutChanged {
			s.st.HomeLayout = nil
			if !req.HomeLayoutReset {
				s.st.HomeLayout = req.HomeLayout
			}
		}
		s.saveState()
	}
	s.mu.Unlock()
	if err != nil {
		return ch, err
	}
	if listenChanged {
		// Keep the OS proxy pointing at the (maybe new) port.
		if e := s.enableSystemProxy(); e != nil {
			ch.Warnings = append(ch.Warnings, "system proxy: "+e.Error())
			ch.SystemProxyReason = proxyReason(e)
		}
	}
	if req.LaunchAtLogin != nil && !req.DryRun {
		if err := autostart.Set(*req.LaunchAtLogin, s.appExe, s.LaunchSilently()); err != nil {
			return ch, errorf(api.CodeInternal, "", "launch at login: %v", err)
		}
		ch.Applied = true
		// The English text keeps what was said about the other settings.
		if *req.LaunchAtLogin {
			sum(api.SumSettingsLoginOn, ch.Summary+"; opens at login").set(&ch)
		} else {
			sum(api.SumSettingsLoginOff, ch.Summary+"; does not open at login").set(&ch)
		}
	}
	if loginWarning != "" {
		ch.Warnings = append(ch.Warnings, loginWarning)
	}
	return ch, nil
}

func sameYAML(a, b any) bool {
	x, err1 := yaml.Marshal(a)
	y, err2 := yaml.Marshal(b)
	return err1 == nil && err2 == nil && string(x) == string(y)
}

func tunStrictRoute(p *profile.Profile) bool {
	return p.TUNStrictRoute == nil || *p.TUNStrictRoute
}

func clean(xs []string) []string {
	out := []string{}
	for _, x := range xs {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// LaunchSilently reports whether the app, opened at login, starts in the
// tray without its window.
func (s *Service) LaunchSilently() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.st.ShowAtLogin
}

// dockOS: the Dock icon setting exists (macOS); tests switch it.
var dockOS = runtime.GOOS == "darwin"

// HideDockIcon reports whether closing the app's window also hides its
// Dock icon (macOS).
func (s *Service) HideDockIcon() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return dockOS && s.st.HideDockIcon
}

// LightweightWindow reports whether closing the app's window frees it.
func (s *Service) LightweightWindow() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.LightweightWindow
}

// RefreshLoginItem writes the login entry again when launch at login is
// on, so it starts this app (an update may have moved it) the way the
// settings say. The app calls it when it starts.
func (s *Service) RefreshLoginItem() error {
	if s.appExe == "" {
		return nil
	}
	on, err := autostart.Enabled()
	if err != nil || !on {
		return err
	}
	return autostart.Set(true, s.appExe, s.LaunchSilently())
}

// MenuBarSpeed reports whether the menu-bar icon shows the speed.
func (s *Service) MenuBarSpeed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.st.HideMenuBarSpeed
}

// SetDNSHost adds or replaces one hosts entry. Read, change and write
// happen under the settings lock, so concurrent edits of different names
// all stick.
func (s *Service) SetDNSHost(req api.DNSHostSet) (api.Change, error) {
	name := strings.ToLower(strings.TrimSpace(req.Name))
	if name == "" || len(req.Addresses) == 0 {
		return api.Change{}, errorf(api.CodeBadRequest, "give a name and IP addresses or one domain", "name and addresses are required")
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	cur := s.Settings()
	hosts := cur.DNSHosts
	if hosts == nil {
		hosts = map[string]profile.HostValue{}
	}
	hosts[name] = req.Addresses
	return s.setSettings(api.Settings{TUNPreserveTailscale: cur.TUNPreserveTailscale, Listen: cur.Listen, AllowLAN: cur.AllowLAN,
		BrowserListen: cur.BrowserListen, TestURL: cur.TestURL, DNSRemote: cur.DNSRemote, DNSDirect: cur.DNSDirect, DNSHosts: hosts, DryRun: req.DryRun})
}

// RemoveDNSHost drops one hosts entry.
func (s *Service) RemoveDNSHost(req api.DNSHostRemove) (api.Change, error) {
	name := strings.ToLower(strings.TrimSpace(req.Name))
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	cur := s.Settings()
	if _, ok := cur.DNSHosts[name]; !ok {
		return api.Change{}, errorf(api.CodeNotFound, "`linker dns show` lists the entries", "no hosts entry %q", name)
	}
	delete(cur.DNSHosts, name)
	return s.setSettings(api.Settings{TUNPreserveTailscale: cur.TUNPreserveTailscale, Listen: cur.Listen, AllowLAN: cur.AllowLAN,
		BrowserListen: cur.BrowserListen, TestURL: cur.TestURL, DNSRemote: cur.DNSRemote, DNSDirect: cur.DNSDirect, DNSHosts: cur.DNSHosts, DryRun: req.DryRun})
}

// QuickLinkTrusted reports whether linker:// actions of kind run without
// asking (the person chose so in the confirmation).
func (s *Service) QuickLinkTrusted(kind string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.st.QuickLinksTrusted, kind)
}

// TrustQuickLink stops asking about linker:// actions of kind.
func (s *Service) TrustQuickLink(kind string) {
	if !slices.Contains(quickaction.TrustableKinds, kind) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Contains(s.st.QuickLinksTrusted, kind) {
		s.st.QuickLinksTrusted = slices.Sorted(slices.Values(append(s.st.QuickLinksTrusted, kind)))
		s.saveState()
	}
}

// currentLANAuth is a copy of the saved LAN username and password.
func (s *Service) currentLANAuth() *profile.ListenerUser {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.prof.LANAuth; a != nil {
		return &profile.ListenerUser{Username: a.Username, Password: a.Password}
	}
	return nil
}

// lanAuthFor is lan_auth from a settings change: user "" clears it; a
// password left out or *** keeps the saved one, which must exist.
func lanAuthFor(user string, password *string, cur *profile.ListenerUser) (*profile.ListenerUser, error) {
	user = strings.TrimSpace(user)
	if user == "" {
		return nil, nil
	}
	pw := ""
	if password != nil && *password != secretPlaceholder {
		pw = *password
	} else if cur != nil {
		pw = cur.Password
	}
	if err := profile.CheckLANAuth(user, pw, false); err != nil {
		return nil, reason(errorf(api.CodeBadRequest, "a username without a colon and a password, up to "+strconv.Itoa(profile.MaxLANPassword)+" bytes", "LAN password: %v", err),
			api.ReasonLANAuth)
	}
	return &profile.ListenerUser{Username: user, Password: pw}, nil
}
