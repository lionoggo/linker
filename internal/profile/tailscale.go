package profile

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// DefaultTailnetName is the policy name of the embedded tailnet when the
// profile does not set one.
const DefaultTailnetName = "TAILNET"

// Tailscale makes Linker itself a node of a tailnet (the sing-box Tailscale
// endpoint). The tailnet is a policy, not a line: rules, select groups,
// global mode and via can name it; tailnet addresses and names reach it on
// their own. The auth key and node state are never in the profile.
type Tailscale struct {
	// Name is the policy name (default DefaultTailnetName).
	Name string `yaml:"name,omitempty" json:"name,omitempty"`
	// ControlURL is the coordination server; empty: Tailscale's own. Set it
	// for Headscale.
	ControlURL string `yaml:"control_url,omitempty" json:"control_url,omitempty"`
	// Hostname is this node's name in the tailnet; empty: the machine name.
	Hostname string `yaml:"hostname,omitempty" json:"hostname,omitempty"`
	// Ephemeral nodes leave the tailnet when they go offline.
	Ephemeral bool `yaml:"ephemeral,omitempty" json:"ephemeral,omitempty"`
	// AcceptRoutes uses subnets other nodes advertise.
	AcceptRoutes bool `yaml:"accept_routes,omitempty" json:"accept_routes,omitempty"`
	// AcceptSearchDomain resolves short MagicDNS names (no suffix).
	AcceptSearchDomain bool `yaml:"accept_search_domain,omitempty" json:"accept_search_domain,omitempty"`
	// ExitNode is the default exit node (a peer name or tailnet IP). The
	// live choice is kept with other selections; this is where it starts.
	ExitNode string `yaml:"exit_node,omitempty" json:"exit_node,omitempty"`
	// ExitNodeAllowLANAccess keeps the local network reachable while an
	// exit node is in use.
	ExitNodeAllowLANAccess bool `yaml:"exit_node_allow_lan_access,omitempty" json:"exit_node_allow_lan_access,omitempty"`
	// AdvertiseRoutes are subnets this machine offers the tailnet (subnet
	// router). Not a default route: use AdvertiseExitNode for that.
	AdvertiseRoutes []string `yaml:"advertise_routes,omitempty" json:"advertise_routes,omitempty"`
	// AdvertiseExitNode offers this machine as an exit node; peers' traffic
	// then follows this profile's rules.
	AdvertiseExitNode bool `yaml:"advertise_exit_node,omitempty" json:"advertise_exit_node,omitempty"`
	// AdvertiseTags are ACL tags ("tag:name") this node asks for.
	AdvertiseTags []string `yaml:"advertise_tags,omitempty" json:"advertise_tags,omitempty"`
	// AllowLocalPorts are the local ports tailnet peers may reach on this
	// machine when an explicit restriction is wanted. Empty uses native
	// endpoint access to local services. Linker's own ports are always
	// blocked, and this restriction does not cover advertised LAN addresses.
	AllowLocalPorts []int `yaml:"allow_local_ports,omitempty" json:"allow_local_ports,omitempty"`
	// TaildropDir is where files sent with Taildrop go; empty: a folder in
	// Linker's data directory. Absolute, or starting with "~/".
	TaildropDir string `yaml:"taildrop_dir,omitempty" json:"taildrop_dir,omitempty"`
}

// PolicyName is the name rules use for the tailnet.
func (t *Tailscale) PolicyName() string {
	if t == nil || t.Name == "" {
		return DefaultTailnetName
	}
	return t.Name
}

// TailnetPolicy is the tailnet's policy name, or "" without a tailnet.
func (p *Profile) TailnetPolicy() string {
	if p.Tailscale == nil {
		return ""
	}
	return p.Tailscale.PolicyName()
}

// TailscaleError is a tailscale setting Linker refuses: Field is its key
// under tailscale (or the other setting in conflict) and Code which problem
// it is; the daemon names the reason code from them.
type TailscaleError struct {
	Field string
	Code  string
	Args  map[string]string
	msg   string
}

func (e *TailscaleError) Error() string { return e.msg }

// Codes of TailscaleError.
const (
	TailscaleNameInvalid  = "name_invalid"
	TailscaleExternalMode = "external_mode" // with tun_preserve_tailscale
	TailscaleControlURL   = "control_url"
	TailscaleHostname     = "hostname"
	TailscaleExitConflict = "exit_conflict" // exit_node with advertise_exit_node
	TailscaleRoute        = "route"
	TailscaleDefaultRoute = "default_route"
	TailscaleTag          = "tag"
	TailscalePort         = "port"
	TailscalePortReserved = "port_reserved"
	TailscaleTaildropDir  = "taildrop_dir"
)

var (
	tailscaleHostname = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
	tailscaleTag      = regexp.MustCompile(`^tag:[A-Za-z0-9][A-Za-z0-9_-]*$`)
)

func tailscaleErr(field, code string, args map[string]string, format string, a ...any) *TailscaleError {
	return &TailscaleError{Field: field, Code: code, Args: args, msg: "tailscale: " + fmt.Sprintf(format, a...)}
}

// CheckTailscale checks the tailscale block on its own (names used by other
// policies are checked in Resolve). Nil without a tailscale block.
func (p *Profile) CheckTailscale() []*TailscaleError {
	t := p.Tailscale
	if t == nil {
		return nil
	}
	var errs []*TailscaleError
	add := func(e *TailscaleError) { errs = append(errs, e) }
	if n := t.PolicyName(); n != strings.TrimSpace(n) || strings.ContainsAny(n, ",/\\\"'\n\t") {
		add(tailscaleErr("name", TailscaleNameInvalid, map[string]string{"value": n},
			"name %q: no spaces at the ends, commas, slashes or quotes", n))
	}
	if p.TUNPreserveTailscale {
		add(tailscaleErr("tun_preserve_tailscale", TailscaleExternalMode, nil,
			"cannot be used with tun_preserve_tailscale (which leaves the tailnet to an installed Tailscale app); turn one of them off"))
	}
	if t.ControlURL != "" {
		u, err := url.Parse(t.ControlURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
			add(tailscaleErr("control_url", TailscaleControlURL, map[string]string{"value": t.ControlURL},
				"control_url %q: want an http or https URL", t.ControlURL))
		}
	}
	if t.Hostname != "" && !tailscaleHostname.MatchString(t.Hostname) {
		add(tailscaleErr("hostname", TailscaleHostname, map[string]string{"value": t.Hostname},
			"hostname %q: letters, digits and hyphens, at most 63, not starting or ending with a hyphen", t.Hostname))
	}
	if t.ExitNode != "" && t.AdvertiseExitNode {
		add(tailscaleErr("exit_node", TailscaleExitConflict, nil,
			"exit_node and advertise_exit_node cannot both be set: a node cannot use an exit node and be one"))
	}
	for _, r := range t.AdvertiseRoutes {
		pfx, err := netip.ParsePrefix(r)
		switch {
		case err != nil || pfx != pfx.Masked():
			add(tailscaleErr("advertise_routes", TailscaleRoute, map[string]string{"value": r},
				"advertise_routes %q: want a network such as 192.168.1.0/24", r))
		case pfx.Bits() == 0:
			add(tailscaleErr("advertise_routes", TailscaleDefaultRoute, map[string]string{"value": r},
				"advertise_routes %q: a default route; set advertise_exit_node instead", r))
		}
	}
	for _, tag := range t.AdvertiseTags {
		if !tailscaleTag.MatchString(tag) {
			add(tailscaleErr("advertise_tags", TailscaleTag, map[string]string{"value": tag},
				"advertise_tags %q: want tag:name", tag))
		}
	}
	reserved := p.OwnPorts()
	seen := map[int]bool{}
	for _, port := range t.AllowLocalPorts {
		switch {
		case port < 1 || port > 65535 || seen[port]:
			add(tailscaleErr("allow_local_ports", TailscalePort, map[string]string{"value": strconv.Itoa(port)},
				"allow_local_ports %d: want distinct ports from 1 to 65535", port))
		case reserved[port] != "":
			add(tailscaleErr("allow_local_ports", TailscalePortReserved, map[string]string{"value": strconv.Itoa(port), "setting": reserved[port]},
				"allow_local_ports %d: Linker's own %s; tailnet peers cannot be let in there", port, reserved[port]))
		}
		seen[port] = true
	}
	if d := t.TaildropDir; d != "" && !strings.HasPrefix(d, "~/") && !filepath.IsAbs(d) {
		add(tailscaleErr("taildrop_dir", TailscaleTaildropDir, map[string]string{"value": d},
			"taildrop_dir %q: want an absolute folder or one starting with ~/", d))
	}
	return errs
}

// OwnPorts are the ports of Linker's own local proxies in this profile, the
// listeners among them, by setting name. (The daemon adds its API and the core's controller.)
func (p *Profile) OwnPorts() map[int]string {
	out := map[int]string{}
	for _, l := range []struct{ setting, addr string }{
		{"listen", p.Listen}, {"socks_listen", p.SOCKSListen},
		{"http_listen", p.HTTPListen}, {"browser_listen", p.BrowserListen},
	} {
		if _, port, err := net.SplitHostPort(l.addr); err == nil {
			if n, err := strconv.Atoi(port); err == nil && out[n] == "" {
				out[n] = l.setting
			}
		}
	}
	for _, l := range p.Listeners {
		if _, port, err := ListenerPort(l.Listen); err == nil && out[port] == "" {
			out[port] = "listener " + l.Name
		}
	}
	return out
}

// tailnetGroupTypes are the group types the tailnet can be a member of:
// only chosen by hand, never tested, scored or balanced.
var tailnetGroupTypes = []string{GroupSelect}

func tailnetInGroupError(g Group, tailnet string) error {
	if slices.Contains(tailnetGroupTypes, g.Type) && g.Pick == "" {
		return nil
	}
	return fmt.Errorf("group %q: %s can only be in select groups without pick (it is not tested or scored)", g.Name, tailnet)
}
