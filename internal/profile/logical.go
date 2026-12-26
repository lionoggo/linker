package profile

import (
	"fmt"
	"strings"
)

// Logical rule types: AND,((COND),(COND)...),POLICY; OR likewise;
// NOT,((COND)),POLICY. A condition is any other rule without its policy
// (MATCH aside), or a logical rule itself.
const (
	RuleAnd = "AND"
	RuleOr  = "OR"
	RuleNot = "NOT"
)

func isLogical(typ string) bool { return typ == RuleAnd || typ == RuleOr || typ == RuleNot }

// parseLogical parses TYPE,((...),(...)),POLICY[,options].
func parseLogical(typ, line string) (Rule, error) {
	r := Rule{Type: typ, Line: strings.TrimSpace(line)}
	rest := strings.TrimSpace(line[strings.Index(line, ",")+1:])
	if !strings.HasPrefix(rest, "(") {
		return r, fmt.Errorf("want %s,((CONDITION),(CONDITION)),POLICY", typ)
	}
	end, err := closing(rest, 0)
	if err != nil {
		return r, err
	}
	inner := rest[1:end]
	after := strings.TrimSpace(rest[end+1:])
	if !strings.HasPrefix(after, ",") {
		return r, fmt.Errorf("%s: want a policy after the conditions", typ)
	}
	tail := strings.Split(after[1:], ",")
	r.Policy = normalizePolicy(strings.TrimSpace(tail[0]))
	if r.Policy == "" {
		return r, fmt.Errorf("%s: want a policy after the conditions", typ)
	}
	for _, opt := range tail[1:] {
		if o := strings.TrimSpace(opt); o != "" && !strings.EqualFold(o, "no-resolve") {
			return r, fmt.Errorf("unknown option %q", o)
		}
	}
	conds, err := conditions(inner)
	if err != nil {
		return r, fmt.Errorf("%s: %w", typ, err)
	}
	switch {
	case typ == RuleNot && len(conds) != 1:
		return r, fmt.Errorf("NOT takes one condition, got %d", len(conds))
	case len(conds) == 0:
		return r, fmt.Errorf("%s needs at least one condition", typ)
	}
	r.Conditions = conds
	r.Value = "(" + inner + ")"
	return r, nil
}

// parseSubRule parses SUB-RULE,(CONDITION),TABLE (Clash Meta's syntax).
func parseSubRule(line string) (Rule, error) {
	r := Rule{Type: RuleSubRule, Line: strings.TrimSpace(line)}
	const want = "want SUB-RULE,(CONDITION),TABLE"
	rest := strings.TrimSpace(line[strings.Index(line, ",")+1:])
	if !strings.HasPrefix(rest, "(") {
		return r, fmt.Errorf(want)
	}
	end, err := closing(rest, 0)
	if err != nil {
		return r, err
	}
	inner := strings.TrimSpace(rest[1:end])
	after := strings.TrimSpace(rest[end+1:])
	if !strings.HasPrefix(after, ",") {
		return r, fmt.Errorf("SUB-RULE: want a sub-rule table after the condition")
	}
	r.Sub = strings.TrimSpace(after[1:])
	if r.Sub == "" || strings.Contains(r.Sub, ",") {
		return r, fmt.Errorf(want)
	}
	if inner == "" {
		return r, fmt.Errorf("SUB-RULE needs a condition")
	}
	c, err := condition(inner)
	if err != nil {
		return r, fmt.Errorf("SUB-RULE: %w", err)
	}
	r.Conditions = []Rule{c}
	r.Value = "(" + inner + ")"
	return r, nil
}

// closing finds the parenthesis that closes the one at s[open].
func closing(s string, open int) (int, error) {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i, nil
			}
		}
	}
	return 0, fmt.Errorf("unbalanced parentheses")
}

// conditions splits "(A,x),(B,y)" into parsed conditions.
func conditions(inner string) ([]Rule, error) {
	var out []Rule
	s := strings.TrimSpace(inner)
	for s != "" {
		if s[0] != '(' {
			return nil, fmt.Errorf("want (CONDITION), got %q", s)
		}
		end, err := closing(s, 0)
		if err != nil {
			return nil, err
		}
		c, err := condition(strings.TrimSpace(s[1:end]))
		if err != nil {
			return nil, err
		}
		out = append(out, c)
		s = strings.TrimSpace(s[end+1:])
		if s != "" {
			if s[0] != ',' {
				return nil, fmt.Errorf("want , between conditions, got %q", s)
			}
			s = strings.TrimSpace(s[1:])
		}
	}
	return out, nil
}

// condition parses one rule without a policy.
func condition(s string) (Rule, error) {
	typ := strings.ToUpper(strings.TrimSpace(strings.SplitN(s, ",", 2)[0]))
	if a, ok := ruleAliases[typ]; ok {
		typ = a
	}
	var line string
	if isLogical(typ) {
		line = s + ",_"
	} else {
		parts := strings.Split(s, ",")
		if len(parts) < 2 {
			return Rule{}, fmt.Errorf("condition %q: want TYPE,VALUE", s)
		}
		// TYPE,VALUE[,options] -> TYPE,VALUE,_[,options]
		line = strings.Join(append(append(append([]string{}, parts[:2]...), "_"), parts[2:]...), ",")
	}
	if typ == RuleMatch || typ == RuleSubRule {
		return Rule{}, fmt.Errorf("%s cannot be a condition", typ)
	}
	r, err := ParseRule(line)
	if err != nil {
		return r, fmt.Errorf("condition %q: %w", s, err)
	}
	r.Policy, r.Line = "", s
	return r, nil
}

// Walk calls fn for r and, for logical rules, every condition within.
func (r Rule) Walk(fn func(Rule)) {
	fn(r)
	for _, c := range r.Conditions {
		c.Walk(fn)
	}
}
