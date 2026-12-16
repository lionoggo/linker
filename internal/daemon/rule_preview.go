package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/route"
)

const rulePreviewTTL = 10 * time.Minute
const maxRulePreviews = 64

type ruleEditPreview struct {
	Edit  api.RuleEdit
	Base  string
	Until time.Time
}

type ruleView struct {
	Resolved *profile.Resolved
	Layers   layerView
	Owner    profile.OverrideOwner
}

// ruleEditBase binds the draft to configuration, live group selections,
// modules, network choices and temporary rules (including their expiry).
func (s *Service) ruleEditBase() string {
	network := ""
	if n := s.buildNetwork(); n != nil {
		network = n.Fingerprint()
	}
	b, _ := json.Marshal(struct {
		Base     string
		Rules    string
		Selected map[string]string
		Network  string
	}{s.backupBaseLocked(), s.ruleConfigBase(), s.netOv.sel, network})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func (s *Service) ruleView(p *profile.Profile) (ruleView, error) {
	oldLayers, oldOverride, oldModules, oldCheck := s.layers, s.ovr, s.modView, s.checkOnlyBuild
	s.checkOnlyBuild = true
	defer func() {
		s.layers, s.ovr, s.modView, s.checkOnlyBuild = oldLayers, oldOverride, oldModules, oldCheck
	}()
	r, err := s.resolve(s.withOverlay(p))
	return ruleView{Resolved: r, Layers: s.layers, Owner: s.ovr.owner}, err
}

func (v ruleView) explain(req route.Request, selected map[string]string) *route.Explanation {
	ex, err := route.Explain(v.Resolved, req, func(group string) string { return selected[group] }, false)
	if err != nil {
		return nil
	}
	if ex.RuleIndex != nil {
		layer, index := v.Layers.layerOf(*ex.RuleIndex, v.Owner)
		if layer != "" {
			ex.Layer, ex.RuleIndex = layer, nil
		} else {
			ex.RuleIndex = &index
		}
	}
	return ex
}

// ruleCovers proves containment only for conditions whose semantics are
// available locally. Complex and dynamic partial overlaps remain uncertain.
func ruleCovers(a, b profile.Rule) bool {
	if a.Type == profile.RuleMatch {
		return true
	}
	if a.NoResolve != b.NoResolve {
		return false
	}
	if sameRuleTarget(a, b) {
		return true
	}
	if a.Type == profile.RuleDomainSuffix && (b.Type == profile.RuleDomain || b.Type == profile.RuleDomainSuffix) {
		x, y := strings.ToLower(a.Value), strings.ToLower(b.Value)
		if strings.ContainsAny(x+y, "*:/") || strings.HasPrefix(x, ".") || strings.HasPrefix(y, ".") {
			return false
		}
		return y == x || strings.HasSuffix(y, "."+x)
	}
	if a.Type == b.Type && (a.Type == profile.RuleIPCIDR || a.Type == profile.RuleSrcIPCIDR) {
		x, e1 := netip.ParsePrefix(a.Value)
		y, e2 := netip.ParsePrefix(b.Value)
		return e1 == nil && e2 == nil && x.Addr().BitLen() == y.Addr().BitLen() && x.Bits() <= y.Bits() && x.Masked().Contains(y.Masked().Addr())
	}
	if a.Type == b.Type && (a.Type == profile.RuleDstPort || a.Type == profile.RuleSrcPort) {
		x1, x2, e1 := profile.PortRange(a.Value)
		y1, y2, e2 := profile.PortRange(b.Value)
		return e1 == nil && e2 == nil && x1 <= y1 && x2 >= y2
	}
	return false
}

func (v ruleView) shadow(index int) *api.RuleShadow {
	if name := v.Owner.Removed[index]; name != "" {
		return &api.RuleShadow{Kind: "removed", Layer: "override:" + name}
	}
	at := -1
	for i := range v.Resolved.Rules {
		layer, own := v.Layers.layerOf(i, v.Owner)
		if layer == "" && own == index {
			at = i
			break
		}
	}
	if at < 0 {
		return nil
	}
	for i, r := range v.Resolved.Rules[:at] {
		if !ruleCovers(r, v.Resolved.Rules[at]) {
			continue
		}
		layer, own := v.Layers.layerOf(i, v.Owner)
		out := &api.RuleShadow{Kind: "covered", Rule: r.Line, Layer: layer, Ordinal: i + 1}
		if layer == "" {
			out.Index, out.Position = &own, &own
		}
		return out
	}
	return nil
}

func (s *Service) ruleCandidate(edit api.RuleEdit) (*profile.Profile, api.RuleEditPreview, summary, error) {
	p := s.prof.Clone()
	out := api.RuleEditPreview{Kind: edit.Kind, Index: -1, CanApply: true, Impacts: []api.RuleImpact{}, Changes: []api.ChangeItem{}}
	var sm summary
	if edit.Kind == "" {
		edit.Kind, out.Kind = "add", "add"
	}
	bad := func() (*profile.Profile, api.RuleEditPreview, summary, error) {
		return nil, out, sm, errorf(api.CodeBadRequest, "pass one add, update, move, remove or category operation", "incomplete or conflicting rule edit")
	}
	if (edit.Kind != "add" && edit.BeforeRule != "") || (edit.BeforeRule != "" && edit.Position != nil) {
		return bad()
	}
	switch edit.Kind {
	case "add", "update":
		if edit.Rule == "" || edit.From != nil || edit.To != nil || edit.Category != "" || edit.Policy != "" || (edit.Kind == "add" && edit.Index != nil) || (edit.Kind == "update" && (edit.Index == nil || edit.Position != nil)) {
			return bad()
		}
		r, err := s.checkRule(p, edit.Rule, edit.Index)
		if err != nil {
			return nil, out, sm, err
		}
		r.Line = ruleWithPolicy(r, r.Policy)
		out.Rule = &r
		if edit.Kind == "add" {
			position := -1
			if edit.Position != nil {
				position = *edit.Position
			}
			if edit.BeforeRule != "" {
				anchor, err := profile.ParseRule(edit.BeforeRule)
				if err != nil {
					return bad()
				}
				position = slices.IndexFunc(p.Rules, func(line string) bool {
					r, e := profile.ParseRule(line)
					return e == nil && sameRuleTarget(r, anchor)
				})
				if position < 0 {
					return nil, out, sm, errorf(api.CodeConflict, "choose the insertion point again", "the selected condition no longer exists")
				}
			}
			at, replaced := upsertRule(p, r, position)
			out.Index = at
			sm = sum(api.SumRuleAdded, "rule %q added at %d", "rule", r.Line, "pos", at)
			if len(replaced) > 0 {
				out.Kind = "update"
				sm = sum(api.SumRuleAddedReplacing, "rule %q updated at %d, replacing %s", "rule", r.Line, "pos", at, "replaced", strings.Join(replaced, "; "))
			}
		} else {
			out.Index = *edit.Index
			old := p.Rules[out.Index]
			p.Rules[out.Index] = r.Line
			if devicesFirst(s.prof.Rules) && !devicesFirst(p.Rules) {
				return nil, out, sm, errorf(api.CodeBadRequest, "device rules stay first", "the edit would move a non-device condition above device rules")
			}
			sm = sum(api.SumRuleReplaced, "rule %d %q replaced by %q", "index", out.Index, "old", old, "rule", r.Line)
		}
	case "move":
		if edit.From == nil || edit.To == nil || edit.Rule != "" || edit.Index != nil || edit.Position != nil || edit.Category != "" || edit.Policy != "" {
			return bad()
		}
		if err := moveRuleInProfile(p, api.RuleMove{From: *edit.From, To: *edit.To}); err != nil {
			return nil, out, sm, err
		}
		out.Index = *edit.To
		r, _ := profile.ParseRule(p.Rules[out.Index])
		out.Rule = &r
		sm = sum(api.SumRuleMoved, "rule %q moved to %d", "rule", r.Line, "to", out.Index)
	case "remove":
		if edit.Index == nil || edit.Rule != "" || edit.From != nil || edit.To != nil || edit.Position != nil || edit.Category != "" || edit.Policy != "" {
			return bad()
		}
		out.Index = *edit.Index
		if out.Index < 0 || out.Index >= ruleEnd(p.Rules) {
			return nil, out, sm, errorf(api.CodeBadRequest, "edit the final rule to change its policy", "cannot remove rule %d", out.Index)
		}
		r, _ := profile.ParseRule(p.Rules[out.Index])
		out.Rule = &r
		p.Rules = slices.Delete(p.Rules, out.Index, out.Index+1)
		sm = sum(api.SumRuleRemoved, "rule %q removed", "rule", r.Line)
	case "category":
		if edit.Category == "" || edit.Policy == "" || edit.Rule != "" || edit.Index != nil || edit.From != nil || edit.To != nil || edit.Position != nil {
			return bad()
		}
		i := slices.IndexFunc(SiteCategories, func(c siteCategory) bool { return c.ID == edit.Category })
		if i < 0 {
			return nil, out, sm, errorf(api.CodeBadRequest, "choose a category from rule types", "unknown category %q", edit.Category)
		}
		policy := edit.Policy
		if strings.EqualFold(policy, "off") {
			policy = ""
		}
		for _, spec := range SiteCategories[i].Rules {
			if policy != "" {
				if _, err := s.checkRule(p, catLine(spec, policy), nil); err != nil {
					return nil, out, sm, err
				}
			}
		}
		p.Rules = setCategory(p.Rules, SiteCategories[i], policy)
		sm = sum(api.SumSiteCategory, "category %s goes through %s", "category", edit.Category, "via", policy)
		if policy == "" {
			sm = sum(api.SumSiteCategoryClear, "category %s has no rule of its own now", "category", edit.Category)
		}
	default:
		return bad()
	}
	out.Changed = !slices.Equal(p.Rules, s.prof.Rules)
	out.Changes = profileChanges(s.prof, p)
	if len(out.Changes) > api.MaxChangeItems {
		out.Changes = out.Changes[:api.MaxChangeItems]
	}
	return p, out, sm, nil
}

func (s *Service) inspectRuleEdit(edit api.RuleEdit) (*profile.Profile, api.RuleEditPreview, summary, error) {
	p, out, sm, err := s.ruleCandidate(edit)
	if err != nil {
		return nil, out, sm, err
	}
	if _, err := s.checkOnlyBuildLocked(p, nil); err != nil {
		return nil, out, sm, err
	}
	before, err := s.ruleView(s.prof)
	if err != nil {
		return nil, out, sm, err
	}
	after, err := s.ruleView(p)
	if err != nil {
		return nil, out, sm, err
	}
	positionView := after
	if edit.Kind == "remove" {
		positionView = before
	}
	if out.Rule != nil {
		for i := range positionView.Resolved.Rules {
			layer, own := positionView.Layers.layerOf(i, positionView.Owner)
			if layer == "" && own == out.Index {
				out.Ordinal = i + 1
				break
			}
		}
	}
	if out.Rule != nil && edit.Kind != "remove" {
		out.Shadow = after.shadow(out.Index)
		out.CanApply = out.Kind != "add" || out.Shadow == nil
	}
	if edit.Kind == "category" && out.Changed {
		for index, line := range p.Rules {
			if slices.Contains(s.prof.Rules, line) {
				continue
			}
			shadow := after.shadow(index)
			if shadow == nil {
				continue
			}
			r, _ := profile.ParseRule(line)
			existing := slices.ContainsFunc(s.prof.Rules, func(old string) bool {
				prev, err := profile.ParseRule(old)
				return err == nil && sameRuleTarget(prev, r)
			})
			if out.Shadow == nil || !existing {
				out.Shadow = shadow
			}
			if !existing {
				out.CanApply = false
			}
		}
	}
	selected := maps.Clone(s.personalSelectionsLocked())
	s.overlaySelections(after.Resolved, selected)
	var samples []route.Request
	if edit.Sample != nil && edit.Sample.Host != "" {
		samples = append(samples, *edit.Sample)
	}
	if out.Rule != nil {
		r := out.Rule
		switch r.Type {
		case profile.RuleDomain, profile.RuleDomainSuffix:
			samples = append(samples, route.Request{Host: r.Value})
		case profile.RuleProcessName, profile.RuleProcessPath:
			samples = append(samples, route.Request{Host: "example.invalid", Process: r.Value})
		}
	}
	for _, line := range s.prof.Rules {
		r, e := profile.ParseRule(line)
		if e == nil && (r.Type == profile.RuleDomain || r.Type == profile.RuleDomainSuffix) {
			samples = append(samples, route.Request{Host: r.Value})
		}
		if len(samples) >= 8 {
			break
		}
	}
	seen := map[string]bool{}
	process := ""
	if out.Rule != nil && (out.Rule.Type == profile.RuleProcessName || out.Rule.Type == profile.RuleProcessPath) {
		process = out.Rule.Value
		if edit.Sample != nil && edit.Sample.Process != "" {
			process = edit.Sample.Process
		}
	}
	for _, req := range samples {
		if req.Process == "" {
			req.Process = process
		}
		key := req.Host + "\x00" + req.Process
		if seen[key] {
			continue
		}
		seen[key] = true
		req.ASNPrefixes, req.NetworkSnapshot, req.TailnetSuffix = s.asnPrefixes(p), s.buildNetwork(), s.tn.suffix
		b, a := before.explain(req, selected), after.explain(req, selected)
		if b != nil && a != nil {
			certain := len(b.Uncertain) == 0 && len(a.Uncertain) == 0
			for _, v := range []struct {
				view ruleView
				ex   *route.Explanation
			}{{before, b}, {after, a}} {
				for _, name := range v.ex.Chain {
					if g, ok := v.view.Resolved.Group(name); ok && g.Type != profile.GroupSelect {
						certain = false
					}
				}
			}
			out.Impacts = append(out.Impacts, api.RuleImpact{Host: req.Host, Process: req.Process, Before: b, After: a, Certain: certain})
		}
	}
	return p, out, sm, nil
}

func (s *Service) PreviewRuleEdit(edit api.RuleEdit) (api.RuleEditPreview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	base := s.ruleEditBase()
	_, out, _, err := s.inspectRuleEdit(edit)
	if err != nil {
		return out, err
	}
	if base != s.ruleEditBase() {
		return out, errorf(api.CodeConflict, "preview the edit again", "active routing choices changed during the preview")
	}
	// A caller cannot change a stored operation by mutating its pointer fields.
	b, _ := json.Marshal(edit)
	var stored api.RuleEdit
	_ = json.Unmarshal(b, &stored)
	now := s.now()
	if s.rulePreviews == nil {
		s.rulePreviews = map[string]ruleEditPreview{}
	}
	for id, p := range s.rulePreviews {
		if !now.Before(p.Until) {
			delete(s.rulePreviews, id)
		}
	}
	if len(s.rulePreviews) >= maxRulePreviews {
		var oldest string
		for id, p := range s.rulePreviews {
			if oldest == "" || p.Until.Before(s.rulePreviews[oldest].Until) {
				oldest = id
			}
		}
		delete(s.rulePreviews, oldest)
	}
	out.PreviewID, out.ExpiresAt, out.Revision = newLayerID()+newLayerID(), now.Add(rulePreviewTTL), s.rev
	s.rulePreviews[out.PreviewID] = ruleEditPreview{Edit: stored, Base: base, Until: out.ExpiresAt}
	return out, nil
}

func (s *Service) ApplyRuleEdit(req api.RuleEditApply) (api.RuleEditResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pv, ok := s.rulePreviews[req.PreviewID]
	if !ok || !s.now().Before(pv.Until) || pv.Base != s.ruleEditBase() {
		delete(s.rulePreviews, req.PreviewID)
		return api.RuleEditResult{}, errorf(api.CodeConflict, "preview the current edit again", "the rule preview expired or the configuration, network, group choices or active layers changed")
	}
	p, inspected, sm, err := s.inspectRuleEdit(pv.Edit)
	if err != nil {
		return api.RuleEditResult{}, err
	}
	if !inspected.CanApply {
		return api.RuleEditResult{}, errorf(api.CodeConflict, "adjust the insertion point or the source that covers this rule, then preview again", "the new condition is completely covered by an earlier rule")
	}
	if pv.Base != s.ruleEditBase() {
		return api.RuleEditResult{}, errorf(api.CodeConflict, "preview the edit again", "active routing choices changed while checking the edit")
	}
	if !inspected.Changed {
		if !req.DryRun {
			delete(s.rulePreviews, req.PreviewID)
		}
		return api.RuleEditResult{Change: unchanged(sm.change(api.Change{DryRun: req.DryRun, Revision: s.rev})), Mode: s.effectiveMode(p), Shadow: inspected.Shadow}, nil
	}
	ch, err := s.applyConfig(p, req.DryRun, sm, "before rule edit: "+sm.text)
	out := api.RuleEditResult{Change: ch, Saved: ch.Applied && s.rev == ch.Revision, Live: ch.Applied && ch.Reloaded && err == nil, Mode: s.effectiveMode(p), Shadow: inspected.Shadow}
	if out.Saved {
		out.UndoBase = s.backupBaseLocked()
	}
	if !req.DryRun && (ch.Applied || err == nil) {
		delete(s.rulePreviews, req.PreviewID)
	}
	if err != nil {
		if !ch.Applied {
			return out, err
		}
		var e *api.Error
		if !errors.As(err, &e) {
			e = errorf(api.CodeUnavailable, "inspect the core, or restore the recovery point", "%v", err)
		}
		out.Error = e
	}
	return out, nil
}
