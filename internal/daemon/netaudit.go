package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/netaudit"
	"github.com/chenhg5/linker/internal/profile"
)

// tailnetInboundProtection compiles the profile in force (a copy: the
// audit creates nothing) and reports whether tailnet peers are kept out of
// this computer's own services: the rules the compiler puts before every
// other route rule. The second value is the finding's text.
func (s *Service) tailnetInboundProtection(t *profile.Tailscale) (bool, string) {
	open, offers := 0, ""
	if t != nil {
		open = len(t.AllowLocalPorts)
		switch {
		case t.AdvertiseExitNode:
			offers = " It offers itself as an exit node, so peers' traffic follows this profile's rules; that includes this computer's services on its other addresses (its LAN address, say) unless a REJECT rule stops it."
		case len(t.AdvertiseRoutes) > 0:
			offers = fmt.Sprintf(" It advertises %d subnet(s) to the tailnet; if one holds an address of this computer, peers reach its services on that address unless a REJECT rule stops it.", len(t.AdvertiseRoutes))
		}
	}
	text := fmt.Sprintf("Through its tailnet address, tailnet peers reach this computer only on %d allowed local port(s); every other local port, and Linker's own ports on any address, are refused to them.%s", open, offers)
	s.mu.Lock()
	cfg, err := s.checkOnlyBuildLocked(s.prof.Clone(), nil) // an audit changes nothing
	s.mu.Unlock()
	if err != nil {
		return false, "The profile could not be compiled, so the rules that keep tailnet peers out of this computer's own services could not be checked."
	}
	var parsed struct {
		Route struct {
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
	}
	if json.Unmarshal(cfg, &parsed) != nil {
		return false, "The compiled configuration could not be read, so the rules that keep tailnet peers out of this computer's own services could not be checked."
	}
	for _, rule := range parsed.Route.Rules {
		action, _ := rule["action"].(string)
		if action == "sniff" {
			break // the guard rules come before sniffing
		}
		if action != "reject" {
			continue
		}
		inbound, _ := rule["inbound"].([]any)
		cidrs, _ := rule["ip_cidr"].([]any)
		loopback := false
		for _, c := range cidrs {
			if text, _ := c.(string); text == "127.0.0.0/8" || text == "::1/128" {
				loopback = true
			}
		}
		if len(inbound) > 0 && loopback {
			return true, text
		}
	}
	return false, "The rules that keep tailnet peers out of this computer's own services are missing from the compiled configuration."
}

// NetworkAudit observes the host and helper journal; it never reconfigures them.
func (s *Service) NetworkAudit(ctx context.Context, targets []string, redact bool) (netaudit.Report, error) {
	if len(targets) > 16 {
		return netaudit.Report{}, errorf(api.CodeBadRequest, "use at most 16 IP addresses", "too many audit targets")
	}
	for _, target := range targets {
		if _, err := netip.ParseAddr(target); err != nil {
			return netaudit.Report{}, errorf(api.CodeBadRequest, "pass IP literals; this read-only audit does not resolve names", "invalid audit target")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	collect := s.collectNetwork
	if collect == nil {
		collect = netaudit.Collect
	}
	r := collect(ctx, targets)
	if h, ok := s.core.(interface {
		NetworkState() (json.RawMessage, error)
	}); ok {
		b, err := h.NetworkState()
		if err != nil {
			r.Findings = append(r.Findings, netaudit.Finding{ID: "helper_journal_unavailable", Severity: "info", Summary: "The helper change record is unavailable; it may need an update or may not have run."})
		} else {
			var c netaudit.Changes
			if json.Unmarshal(b, &c) == nil {
				r.Changes = &c
				if c.Session != nil {
					r.Findings = append(r.Findings, c.Session.Residuals...)
				}
				if c.DNS != nil {
					for _, e := range c.DNS.Services {
						if e.Status == "failed" || e.Status == "pending" || e.Status == "external_change" {
							r.Findings = append(r.Findings, netaudit.Finding{ID: "dns_recovery", Severity: "warning", Summary: fmt.Sprintf("DNS change record: %s. Inspect the service recovery record.", e.Status)})
						}
					}
				}
			}
		}
	}
	s.mu.Lock()
	bypass := s.prof.TUNPreserveTailscale
	enhanced := s.prof.TUN
	tailnet := s.prof.Tailscale
	coreRunning := s.core.Running()
	r.TailscaleBypass = bypass
	s.mu.Unlock()
	// The built-in tailnet (profile tailscale). No address, device name or
	// login page goes into a finding: the report is shared redacted.
	st := s.Tailscale(ctx)
	if st.Configured {
		switch {
		case st.Error != "":
			r.Findings = append(r.Findings, netaudit.Finding{ID: "tailnet_state", Severity: "warning",
				Summary: "The built-in tailnet could not be read; `linker tailscale status` says why."})
		case st.State == core.TailnetNeedsLogin || st.State == core.TailnetNeedsMachineAuth:
			r.Findings = append(r.Findings, netaudit.Finding{ID: "tailnet_state", Severity: "warning",
				Summary: "The built-in tailnet is not logged in yet, so Linker cannot reach its devices."})
		case st.Running && st.State == core.TailnetRunning:
			r.Findings = append(r.Findings, netaudit.Finding{ID: "tailnet_state", Severity: "info",
				Summary: "The built-in tailnet is running."})
		case coreRunning && !st.Running:
			r.Findings = append(r.Findings, netaudit.Finding{ID: "tailnet_state", Severity: "warning",
				Summary: "Linker is running, but its built-in tailnet is not."})
		default:
			r.Findings = append(r.Findings, netaudit.Finding{ID: "tailnet_state", Severity: "info",
				Summary: "The built-in tailnet is " + st.State + "."})
		}
		if st.ExternalClient != "" {
			severity, summary := "info", "A Tailscale app is running on this computer as well as the built-in tailnet. In normal mode both can run, but apps that do not use Linker's ports reach the tailnet through the app."
			if enhanced {
				severity, summary = "warning", "A Tailscale app is connected on this computer: enhanced mode is refused while it is connected, because the built-in tailnet and the app cannot both own the tailnet's routes. Disconnect it in its menu; quitting the app leaves its VPN connected."
			}
			r.Findings = append(r.Findings, netaudit.Finding{ID: "tailnet_external_client", Severity: severity, Summary: summary})
		}
		if st.ExitNodeWant != "" && st.ExitNodeError != "" {
			r.Findings = append(r.Findings, netaudit.Finding{ID: "tailnet_exit_node", Severity: "warning",
				Summary: "The tailnet's chosen exit node is not in use (unknown or offline); `linker tailscale status` says which."})
		}
		if st.TaildropError != "" {
			r.Findings = append(r.Findings, netaudit.Finding{ID: "taildrop_pending", Severity: "warning",
				Summary: "Files received over the tailnet are not in the Taildrop folder yet (they wait in the Linker Helper, or there is no room); `linker tailscale status` says why."})
		}
		if ok, detail := s.tailnetInboundProtection(tailnet); ok {
			r.Findings = append(r.Findings, netaudit.Finding{ID: "tailnet_inbound_protection", Severity: "info", Summary: detail})
		} else {
			r.Findings = append(r.Findings, netaudit.Finding{ID: "tailnet_inbound_protection", Severity: "warning", Summary: detail})
		}
	}
	for _, name := range r.KnownSoftware {
		// With a built-in tailnet the finding above replaces this note:
		// its advice (review the bypass) is the opposite of what applies.
		if name == "tailscale" && !st.Configured {
			summary := "Tailscale is running. Its own outbound connections and DNS need coexistence testing; exit-node mode is not supported alongside enhanced mode."
			if bypass {
				summary += " The opt-in Tailscale bypass is configured."
			} else {
				summary += " Tailscale bypass is not configured; review settings before enabling enhanced mode."
			}
			r.Findings = append(r.Findings, netaudit.Finding{ID: "tailscale_coexistence", Severity: "warning", Summary: summary})
		}
	}
	if redact {
		return netaudit.Redact(r), nil
	}
	return r, nil
}

// recordNetworkRecovery records a small, non-sensitive summary after a stop.
// It never attempts a repair or claims concurrent route changes as Linker's.
func (s *Service) recordNetworkRecovery() {
	h, ok := s.core.(interface {
		NetworkState() (json.RawMessage, error)
	})
	if !ok {
		return
	}
	b, err := h.NetworkState()
	if err != nil {
		return
	}
	var c netaudit.Changes
	if json.Unmarshal(b, &c) != nil {
		return
	}
	restored, external, pending := 0, 0, 0
	if c.DNS != nil {
		for _, e := range c.DNS.Services {
			switch e.Status {
			case "restored":
				restored++
			case "external_change":
				external++
			case "pending", "failed":
				pending++
			}
		}
	}
	s.event("network", "DNS recovery record: %d restored, %d external changes preserved, %d pending; inspect network audit for details", restored, external, pending)
}
