package daemon

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

var groupTypes = []string{profile.GroupSelect, profile.GroupURLTest, profile.GroupFallback, profile.GroupLoadBalance, profile.GroupSmart}

// SetGroup adds a policy group or replaces the one with the same name, so
// agents can build groups (load balancing included) without editing the
// profile YAML. The profile's checks apply (members must exist, no loops),
// and a recovery point is saved first.
func (s *Service) SetGroup(req api.GroupSet) (api.Change, error) {
	g := req.Group
	g.Name = strings.TrimSpace(g.Name)
	switch {
	case g.Name == "":
		return api.Change{}, errorf(api.CodeBadRequest, "pass the group's name", "a group needs a name")
	case strings.HasPrefix(g.Name, "App: "):
		return api.Change{}, errorf(api.CodeInvalid, "per-app groups are made by `linker app route`", "group names starting with \"App: \" are Linker's")
	case !slices.Contains(groupTypes, g.Type):
		return api.Change{}, errorf(api.CodeBadRequest, "use "+strings.Join(groupTypes, ", "), "unknown group type %q", g.Type)
	case len(g.Proxies) == 0 && len(g.Use) == 0 && !g.IncludeAll && g.Country == "":
		return api.Change{}, errorf(api.CodeBadRequest, "give proxies, use (subscriptions), include_all or country", "group %q has no members", g.Name)
	case slices.Contains(g.Proxies, g.Name):
		return api.Change{}, errorf(api.CodeInvalid, "", "group %q cannot contain itself", g.Name)
	case g.Strategy != "" && g.Type != profile.GroupLoadBalance:
		return api.Change{}, errorf(api.CodeBadRequest, "strategy is for load-balance groups", "group %q is %s", g.Name, g.Type)
	}
	return s.ChangeProfileWithBackup(sum(api.SumGroupSet, "group %s set", "name", g.Name), req.DryRun, func(p *profile.Profile) error {
		for _, n := range p.Proxies {
			if n.Name == g.Name {
				return errorf(api.CodeInvalid, "pick another name", "%q is a node", g.Name)
			}
		}
		if i := slices.IndexFunc(p.Groups, func(x profile.Group) bool { return x.Name == g.Name }); i >= 0 {
			p.Groups[i] = g
		} else {
			p.Groups = append(p.Groups, g)
		}
		return nil
	})
}

// RemoveGroup removes a policy group nothing refers to any more.
func (s *Service) RemoveGroup(req api.GroupRemove) (api.Change, error) {
	return s.ChangeProfileWithBackup(sum(api.SumGroupRemoved, "group %s removed", "name", req.Name), req.DryRun, func(p *profile.Profile) error {
		i := slices.IndexFunc(p.Groups, func(x profile.Group) bool { return x.Name == req.Name })
		if i < 0 {
			return reason(errorf(api.CodeNotFound, "`linker group list` shows groups", "no group %q", req.Name), api.ReasonGroupNotFound, "name", req.Name)
		}
		if refs := groupRefs(p, req.Name); len(refs) > 0 {
			e := errorf(api.CodeInvalid, "change or remove these first", "group %q is still in use (%d reference(s))", req.Name, len(refs))
			e.Details = refs
			return reason(e, api.ReasonGroupInUse, "name", req.Name, "count", len(refs))
		}
		p.Groups = slices.Delete(p.Groups, i, i+1)
		return nil
	})
}

// groupRefs lists what in p refers to group g by name.
func groupRefs(p *profile.Profile, g string) []string {
	var refs []string
	for _, o := range p.Groups {
		if o.Name != g && slices.Contains(o.Proxies, g) {
			refs = append(refs, "group "+o.Name)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(p.Via)) {
		if p.Via[k] == g {
			refs = append(refs, fmt.Sprintf("via: %s goes via it", k))
		}
	}
	for _, line := range p.Rules {
		r, err := profile.ParseRule(line)
		if err == nil && r.Policy == g {
			refs = append(refs, "rule "+line)
		}
	}
	if p.Global == g {
		refs = append(refs, "global policy")
	}
	for _, s := range p.DNS.Servers {
		if s.Via == g {
			refs = append(refs, "DNS resolver "+s.Name)
		}
	}
	for _, np := range p.NetworkPolicies {
		if _, ok := np.Select[g]; ok {
			refs = append(refs, "network policy "+np.Name)
		}
	}
	return refs
}
