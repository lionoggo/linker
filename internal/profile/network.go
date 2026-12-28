package profile

import (
	"fmt"
	"slices"

	"github.com/chenhg5/linker/internal/netinfo"
)

// NetworkPolicy changes the mode or lines while the computer is on a
// given network, like Surge's SSID policies: home Wi-Fi direct, the office
// through one line. The first policy whose Match matches applies; on any
// other network the profile's own mode and the lines picked by hand apply.
// A policy only overlays: it never rewrites the profile or the saved
// choices, and a choice made by hand on that network wins until the
// network changes.
type NetworkPolicy struct {
	Name  string          `yaml:"name" json:"name"`
	Match netinfo.Matcher `yaml:"match" json:"match"`
	// Mode is rule, global or direct; empty keeps the profile's.
	Mode string `yaml:"mode,omitempty" json:"mode,omitempty"`
	// Select picks a member of select groups, by group name.
	Select map[string]string `yaml:"select,omitempty" json:"select,omitempty"`
}

// validatePolicies checks network policies against the resolved groups.
// select may also name the tailnet (tailnet, its policy name; "" without
// one): its value is the exit node there, a peer name or "" for none,
// which only the running tailnet can check.
// A pick of a member that is gone now (a line a subscription dropped) is
// not an error: it is listed in gone, and the group keeps its own choice.
func validatePolicies(ps []NetworkPolicy, groups []ResolvedGroup, names map[string]string, tailnet string, refused func(string) bool) (errs []error, gone []GoneRef) {
	seen := map[string]bool{}
	for i, p := range ps {
		what := fmt.Sprintf("network_policies[%d]", i)
		if p.Name != "" {
			what = fmt.Sprintf("network policy %q", p.Name)
		}
		switch {
		case p.Name == "":
			errs = append(errs, fmt.Errorf("%s: needs a name", what))
		case seen[p.Name]:
			errs = append(errs, fmt.Errorf("%s: name used twice", what))
		}
		seen[p.Name] = true
		if p.Match.Empty() {
			errs = append(errs, fmt.Errorf("%s: match needs ssid, router, gateway, cidr or type", what))
		} else if err := p.Match.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", what, err))
		}
		switch p.Mode {
		case "", ModeRule, ModeGlobal, ModeDirect:
		default:
			errs = append(errs, fmt.Errorf("%s: mode %q, want rule, global or direct", what, p.Mode))
		}
		if p.Mode == "" && len(p.Select) == 0 {
			errs = append(errs, fmt.Errorf("%s: set mode, select or both", what))
		}
		for g, m := range p.Select {
			if tailnet != "" && g == tailnet {
				continue
			}
			i := slices.IndexFunc(groups, func(x ResolvedGroup) bool { return x.Name == g })
			switch {
			case i < 0:
				errs = append(errs, fmt.Errorf("%s: no group %q", what, g))
			case groups[i].Type != GroupSelect:
				errs = append(errs, fmt.Errorf("%s: group %q is %s; only select groups can be picked", what, g, groups[i].Type))
			case !slices.Contains(groups[i].Members, m):
				if _, ok := names[m]; ok || refused(m) {
					errs = append(errs, fmt.Errorf("%s: group %q has no member %q", what, g, m))
				} else {
					gone = append(gone, GoneRef{Where: "network_policy", Name: p.Name, Policy: m})
				}
			}
		}
	}
	return errs, gone
}

// PolicyFor returns the first policy matching the network, or nil. A
// condition that cannot be decided (a hidden Wi-Fi name) does not match.
func (p *Profile) PolicyFor(s netinfo.Snapshot) *NetworkPolicy {
	for i := range p.NetworkPolicies {
		if p.NetworkPolicies[i].Match.Eval(s) == netinfo.Match {
			return &p.NetworkPolicies[i]
		}
	}
	return nil
}
