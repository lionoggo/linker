package daemon

import (
	"fmt"
	"slices"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

// ruleEnd is the last insertion point before the final MATCH.
func ruleEnd(lines []string) int { return beforeMatch(lines, len(lines)) }

// sameRuleTarget compares conditions, without the policy or formatting.
// Process, path, regex, list and inbound-user values are case sensitive,
// as they are in the core. Logical rules compare their whole condition tree.
func sameRuleTarget(a, b profile.Rule) bool {
	if a.Type != b.Type || a.NoResolve != b.NoResolve || len(a.Conditions) != len(b.Conditions) {
		return false
	}
	switch a.Type {
	case profile.RuleProcessName, profile.RuleProcessPath, profile.RuleDomainRegex, profile.RuleRuleSet, profile.RuleInboundUser:
		if a.Value != b.Value {
			return false
		}
	default:
		if !strings.EqualFold(a.Value, b.Value) {
			return false
		}
	}
	for i := range a.Conditions {
		if !sameRuleTarget(a.Conditions[i], b.Conditions[i]) {
			return false
		}
	}
	return true
}

func ruleMatch(r profile.Rule) string {
	var body string
	if len(r.Conditions) > 0 {
		parts := make([]string, len(r.Conditions))
		for i, c := range r.Conditions {
			parts[i] = "(" + ruleMatch(c) + ")"
		}
		body = r.Type + ",(" + strings.Join(parts, ",") + ")"
	} else if r.Type == profile.RuleMatch {
		body = r.Type
	} else {
		body = r.Type + "," + r.Value
	}
	if r.NoResolve {
		body += ",no-resolve"
	}
	return body
}

func ruleWithPolicy(r profile.Rule, policy string) string {
	return layerLine(ruleMatch(r), policy)
}

// upsertRule updates the first existing condition in place, removing only
// exact duplicate conditions. Position applies only to a new condition.
func upsertRule(p *profile.Profile, rule profile.Rule, position int) (int, []string) {
	at := -1
	var replaced []string
	lines := make([]string, 0, len(p.Rules)+1)
	for _, line := range p.Rules {
		old, err := profile.ParseRule(line)
		if err == nil && old.Type != profile.RuleMatch && sameRuleTarget(old, rule) {
			replaced = append(replaced, line)
			if at < 0 {
				at = len(lines)
				lines = append(lines, rule.Line)
			}
			continue
		}
		lines = append(lines, line)
	}
	if at < 0 {
		at = position
		end := ruleEnd(lines)
		if at < 0 || at > end {
			at = end
		}
		devs := deviceRun(lines)
		if isDeviceRule(rule) {
			at = min(at, devs)
		} else {
			at = max(at, devs)
		}
		lines = slices.Insert(lines, at, rule.Line)
	}
	p.Rules = lines
	return at, replaced
}

func moveRuleInProfile(p *profile.Profile, req api.RuleMove) error {
	last := ruleEnd(p.Rules)
	if req.From < 0 || req.From >= last || req.To < 0 || req.To >= last {
		return errorf(api.CodeBadRequest, fmt.Sprintf("indexes run 0-%d; the final MATCH rule stays last", last-1), "cannot move rule %d to %d", req.From, req.To)
	}
	before := p.Rules
	line := before[req.From]
	rest := slices.Delete(slices.Clone(before), req.From, req.From+1)
	lines := slices.Insert(rest, req.To, line)
	if devicesFirst(before) && !devicesFirst(lines) {
		devs := deviceRun(before)
		return errorf(api.CodeBadRequest, fmt.Sprintf("device rules stay at 0-%d; move other rules to %d or below", devs-1, devs), "cannot move rule %d to %d: device rules come first", req.From, req.To)
	}
	p.Rules = lines
	return nil
}
