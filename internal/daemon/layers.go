package daemon

import (
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/route"
)

// A layer is a set of rules, with the groups they need, laid over the
// profile when Linker builds the core's configuration, without changing
// the profile: a temporary rule now (source "temp"), a module later
// ("module:<name>", without an expiry). Layers are kept in state.json.
//
// Their rules go after the device rules and before the person's own, the
// newest layer first. A network policy changes the mode and the lines
// groups use; a layer changes where particular sites or apps go: the two
// apply together.
type layer struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	// Subject is what the layer is about, one layer per subject: a new
	// one replaces it. site:<domain>, category:<id>, list:<name>,
	// app:<name> or rule:<match>.
	Subject string `json:"subject"`
	// Matches are the rules' TYPE,VALUE[,options], without the policy;
	// Via is the policy they go to.
	Matches []string `json:"matches"`
	Via     string   `json:"via"`
	// Groups are groups Via needs that the profile may not have (a
	// country's automatic group); the profile's own win.
	Groups []profile.Group `json:"groups,omitempty"`
	// Lines are whole rules, each with its own policy (a module's); they
	// follow Matches. DNSHosts and DNSPolicy are hosts entries and
	// per-domain DNS servers: the profile's own entries win.
	Lines     []string                     `json:"lines,omitempty"`
	DNSHosts  map[string]profile.HostValue `json:"dns_hosts,omitempty"`
	DNSPolicy []profile.DNSPolicy          `json:"dns_policy,omitempty"`
	// Hosts are domains whose fallback (where they go without this layer)
	// can be worked out offline: then expiry switches them over without
	// restarting other connections. Empty: expiry reloads.
	Hosts []string `json:"hosts,omitempty"`
	// What says what it does: a summary code, values and English text.
	Code string            `json:"code"`
	Args map[string]string `json:"args,omitempty"`
	Text string            `json:"text"`

	Created time.Time `json:"created"`
	Expires time.Time `json:"expires,omitempty"` // zero: no expiry
	// Expired: the layer was switched to its fallback; it is left out of
	// the next build.
	Expired bool `json:"expired,omitempty"`
}

// tempGroupPrefix names the group a layer's rules go through when its
// fallback is known: members are Via and the fallback.
const tempGroupPrefix = "⏱ "

// live says whether the layer applies at now.
func (l layer) live(now time.Time) bool {
	return !l.Expired && (l.Expires.IsZero() || now.Before(l.Expires))
}

// layOver lays layers (in order: the first wins) over p, after its device
// rules. A layer with a fallback in fb goes through its own select group
// [Via, fallback]. It returns the new profile and, for each rule line it
// added, the layer it came from, starting at index at.
func layOver(p *profile.Profile, layers []layer, fb map[string]string) (out *profile.Profile, owners []string, at int) {
	cp := p.Clone()
	have := map[string]bool{}
	for _, g := range cp.Groups {
		have[g.Name] = true
	}
	var lines []string
	for _, l := range layers {
		for _, g := range l.Groups {
			if !have[g.Name] {
				cp.Groups = append(cp.Groups, g)
				have[g.Name] = true
			}
		}
		policy := l.Via
		if f := fb[l.ID]; f != "" {
			tg := tempGroupPrefix + l.ID
			cp.Groups = append(cp.Groups, profile.Group{Name: tg, Type: profile.GroupSelect, Proxies: []string{l.Via, f}})
			policy = tg
		}
		for _, m := range l.Matches {
			lines = append(lines, layerLine(m, policy))
			owners = append(owners, l.ID)
		}
		for _, line := range l.Lines {
			lines = append(lines, line)
			owners = append(owners, l.ID)
		}
		for name, v := range l.DNSHosts {
			if _, mine := cp.DNS.Hosts[name]; mine {
				continue
			}
			if cp.DNS.Hosts == nil {
				cp.DNS.Hosts = map[string]profile.HostValue{}
			}
			cp.DNS.Hosts[name] = v
		}
		// After the profile's own: the first match wins, so theirs do.
		cp.DNS.Policy = append(cp.DNS.Policy, l.DNSPolicy...)
	}
	at = deviceRun(cp.Rules)
	cp.Rules = slices.Insert(cp.Rules, at, lines...)
	return cp, owners, at
}

// liveLayers returns the layers that apply now, newest first.
func (s *Service) liveLayers() []layer {
	now := s.now()
	var out []layer
	// Later in the list is newer: walk it backwards, so layers made at the
	// same moment keep that order too.
	for i := len(s.st.Layers) - 1; i >= 0; i-- {
		if l := s.st.Layers[i]; l.live(now) {
			out = append(out, l)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out
}

// layerView is what the last withLayers laid over the profile: the
// fallback of each layer that has one, and which rule lines are whose.
type layerView struct {
	fallback map[string]string
	owners   []string
	at       int
}

// overrideView is what the last withLayers applied of the overrides'
// groups and rules: which rules are theirs, where the person's rules went,
// warnings and clashes (resolving the applied copy cannot see them).
type overrideView struct {
	owner    profile.OverrideOwner
	warnings []profile.OverrideWarning
}

// withLayers lays the live layers over p. A layer whose rules or groups no
// longer work with p (its line was removed, say) is left out and noted
// once. Callers hold s.mu.
func (s *Service) withLayers(p *profile.Profile) *profile.Profile {
	// Overrides' groups and rules are the person's own: applied first, so
	// the layers (temporary rules, modules) go before their rules, as they
	// go before the profile's.
	s.fixedFor = "" // whatever this lays over, it is not a fixup to reuse
	p, owner, warns := p.WithOverrideRoutes()
	s.ovr = overrideView{owner: owner, warnings: warns}
	// Layers that ended (switched to their fallback, or ran out while
	// Linker was off) are left out from now on. A check-only build
	// (checkBuildLocked) leaves them out too but keeps them in the state:
	// expireTemp still has to end them, and reload the core for them.
	if n := len(s.st.Layers); n > 0 && !s.checkOnlyBuild {
		s.pruneLayers()
		if len(s.st.Layers) != n {
			s.saveState()
		}
	}
	// Modules follow the temporary rules, in list order.
	live := append(s.liveLayers(), s.moduleLayers(p)...)
	if len(live) == 0 {
		s.layers = layerView{}
		return p
	}
	// A layer naming a line that is gone is left out too (its traffic
	// follows the rules again), not sent to the main group or rejected as
	// the person's own rules are (profile.GoneRef).
	baseGone := map[string]bool{}
	if r, err := s.resolve(p); err == nil {
		for _, g := range r.Gone {
			baseGone[g.GoneKey()] = true
		}
	}
	var applied []layer
	for _, l := range live {
		trial, _, _ := layOver(p, append(slices.Clone(applied), l), nil)
		r, err := s.resolve(trial)
		if err == nil {
			for _, g := range r.Gone {
				if !baseGone[g.GoneKey()] {
					err = errors.New(g.Unknown())
					break
				}
			}
		}
		if err != nil {
			s.layerInvalid(l, err)
			continue
		}
		applied = append(applied, l)
	}
	fb := map[string]string{}
	for i, l := range applied {
		if len(l.Hosts) == 0 {
			continue
		}
		others := slices.Delete(slices.Clone(applied), i, i+1)
		base, _, _ := layOver(p, others, nil)
		if f := fallbackFor(s, base, l); f != "" {
			fb[l.ID] = f
		}
	}
	out, owners, at := layOver(p, applied, fb)
	s.layers = layerView{fallback: fb, owners: owners, at: at}
	return out
}

// fallbackFor is where l's hosts go in base (the profile without l): the
// policy of the rule they match, when every host agrees, the answer is
// certain offline, and it is not REJECT (a select group cannot hold it)
// or l's own policy.
func fallbackFor(s *Service, base *profile.Profile, l layer) string {
	r, err := s.resolve(base)
	if err != nil {
		return ""
	}
	none := func(string) string { return "" }
	policy := ""
	for _, h := range l.Hosts {
		ex, err := route.Explain(r, route.Request{Host: h}, none, false)
		if err != nil || len(ex.Uncertain) > 0 || ex.Policy == "" {
			return ""
		}
		if policy != "" && ex.Policy != policy {
			return ""
		}
		policy = ex.Policy
	}
	if policy == profile.PolicyReject || policy == l.Via {
		return ""
	}
	return policy
}

// layerInvalid notes once that a layer was left out of the build.
func (s *Service) layerInvalid(l layer, err error) {
	if s.checkOnlyBuild {
		return // a check is not a build the core loads: note nothing
	}
	if s.layerSkipped == nil {
		s.layerSkipped = map[string]bool{}
	}
	if s.layerSkipped[l.ID] {
		return
	}
	s.layerSkipped[l.ID] = true
	what := "temporary rule"
	if l.Source == "module" {
		what = "module"
	}
	s.event("rules", "%s %q left out: %s", what, l.Text, strings.TrimSpace(err.Error()))
}

// layerOf is the layer a rule index of the built profile belongs to
// (a temporary rule or module, or "override:<name>"), and the index in the
// person's rules otherwise (-1 for a layer's or an override's line).
func (v layerView) layerOf(i int, ov profile.OverrideOwner) (string, int) {
	if i >= v.at && i < v.at+len(v.owners) {
		return v.owners[i-v.at], -1
	}
	if i >= v.at+len(v.owners) {
		i -= len(v.owners)
	}
	// i is now an index into the rules with the overrides applied.
	if ov.Origin == nil || i >= len(ov.Origin) {
		return "", i
	}
	if o := ov.Origin[i]; o >= 0 {
		return "", o
	}
	return overrideLayer + ov.Rules[i], -1
}

// overrideLayer prefixes the layer route explain reports for a rule an
// override added.
const overrideLayer = "override:"

// layerLine is the rule for a match (TYPE,VALUE[,no-resolve], VALUE may be
// a logical rule's conditions, commas and all) and a policy.
func layerLine(spec, policy string) string {
	body, nr := strings.CutSuffix(spec, ",no-resolve")
	line := body + "," + policy
	if nr {
		line += ",no-resolve"
	}
	return line
}

// matchOf is a rule line without its policy: the inverse of layerLine.
func matchOf(r profile.Rule) string {
	body, nr := strings.CutSuffix(r.Line, ",no-resolve")
	body = strings.TrimSuffix(body, ","+r.Policy)
	if nr {
		body += ",no-resolve"
	}
	return body
}
