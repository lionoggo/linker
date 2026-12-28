package profile

import (
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// clashProviders turns a Clash config's proxy-providers into
// subscriptions: those with an http(s) URL, so their lines follow the
// provider as they do in Clash instead of a copy that goes stale. The
// result maps each imported provider's name to its subscription; the
// rest are reported. A provider is downloaded with its header's
// User-Agent, else globalUA (the config's global-ua), as mihomo does.
func clashProviders(pp map[string]map[string]any, globalUA string) ([]Subscription, []ImportWarning) {
	var subs []Subscription
	var warns []ImportWarning
	for _, name := range slices.Sorted(maps.Keys(pp)) {
		p := pp[name]
		item := "proxy-provider " + name
		typ, _ := p["type"].(string)
		raw, _ := p["url"].(string)
		switch {
		case typ == "file":
			warns = append(warns, ImportWarning{Item: item, Reason: "a file on the computer the config came from; import its lines with node import"})
			continue
		case typ == "inline":
			warns = append(warns, ImportWarning{Item: item, Reason: "inline providers are not imported; move their lines to proxies"})
			continue
		case typ != "" && typ != "http":
			warns = append(warns, ImportWarning{Item: item, Reason: fmt.Sprintf("type %q is not imported", typ)})
			continue
		}
		if u, err := url.Parse(raw); raw == "" || err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			warns = append(warns, ImportWarning{Item: item, Reason: "no http or https url"})
			continue
		}
		sub := Subscription{Name: name, URL: raw, Interval: clashInterval(p["interval"])}
		var err error
		if sub.Filter, err = clashFilter(p["filter"]); err != nil {
			warns = append(warns, ImportWarning{Item: item, Reason: "filter not imported (every line is kept): " + err.Error()})
		}
		if sub.Exclude, err = clashFilter(p["exclude-filter"]); err != nil {
			warns = append(warns, ImportWarning{Item: item, Reason: "exclude-filter not imported (no line is left out): " + err.Error()})
		}
		if t, ok := p["exclude-type"]; ok && fmt.Sprint(t) != "" {
			warns = append(warns, ImportWarning{Item: item, Reason: "exclude-type is not imported: lines of every type are kept"})
		}
		ua, others := clashHeaderUA(p["header"])
		if ua == "" {
			ua = strings.TrimSpace(globalUA)
		}
		if err := CheckUserAgent(ua); err != nil {
			warns = append(warns, ImportWarning{Item: item, Reason: err.Error() + "; Linker's own is sent"})
			ua = ""
		}
		sub.UserAgent = ua
		if len(others) > 0 {
			warns = append(warns, ImportWarning{Item: item, Reason: "request headers other than User-Agent are not imported: " + strings.Join(others, ", ")})
		}
		if ov, ok := p["override"].(map[string]any); ok {
			rename, ow := clashOverride(ov)
			sub.Rename = rename
			for _, w := range ow {
				warns = append(warns, ImportWarning{Item: item, Reason: w})
			}
		}
		subs = append(subs, sub)
	}
	return subs, warns
}

// clashHeaderUA reads a provider's header map (mihomo: each name to a list
// of values): the first User-Agent, and the other names, sorted.
func clashHeaderUA(v any) (ua string, others []string) {
	h, _ := v.(map[string]any)
	for _, k := range slices.Sorted(maps.Keys(h)) {
		if !strings.EqualFold(k, "User-Agent") {
			others = append(others, k)
			continue
		}
		switch x := h[k].(type) {
		case string:
			ua = x
		case []any:
			if len(x) > 0 {
				ua = fmt.Sprint(x[0])
			}
		}
	}
	return strings.TrimSpace(ua), others
}

// clashInterval is a provider's interval (seconds) as a duration; none:
// a day, Linker's default.
func clashInterval(v any) string {
	n := clashInt(v)
	if s, ok := v.(string); ok && n == 0 {
		n, _ = strconv.Atoi(strings.TrimSpace(s))
	}
	switch {
	case n <= 0:
		return "24h"
	case n%3600 == 0:
		return strconv.Itoa(n/3600) + "h"
	case n%60 == 0:
		return strconv.Itoa(n/60) + "m"
	}
	return strconv.Itoa(n) + "s"
}

// clashFilter is a mihomo filter as one regular expression: mihomo takes
// several separated by a backtick, any of which matches. mihomo's
// expressions may use what Go's do not (lookaround): those are reported.
func clashFilter(v any) (string, error) {
	s, _ := v.(string)
	if s == "" {
		return "", nil
	}
	parts := strings.Split(s, "`")
	for _, part := range parts {
		if _, err := regexp.Compile(part); err != nil {
			return "", fmt.Errorf("%q is not a regular expression Linker reads", part)
		}
	}
	if len(parts) == 1 {
		return s, nil
	}
	for i, part := range parts {
		parts[i] = "(?:" + part + ")"
	}
	return strings.Join(parts, "|"), nil
}

// clashOverride turns a provider's override into renames: additional-
// prefix and -suffix, and proxy-name (pattern and target). What else it
// sets per line is reported.
func clashOverride(ov map[string]any) ([]RenameRule, []string) {
	var out []RenameRule
	var warns []string
	if list, ok := ov["proxy-name"].([]any); ok {
		for _, raw := range list {
			m, _ := raw.(map[string]any)
			pat, _ := m["pattern"].(string)
			target, _ := m["target"].(string)
			if _, err := regexp.Compile(pat); pat == "" || err != nil {
				warns = append(warns, fmt.Sprintf("override proxy-name %q is not a regular expression Linker reads", pat))
				continue
			}
			out = append(out, RenameRule{Pattern: pat, Replace: target})
		}
	}
	if s, _ := ov["additional-prefix"].(string); s != "" {
		out = append(out, RenameRule{Pattern: "^", Replace: strings.ReplaceAll(s, "$", "$$")})
	}
	if s, _ := ov["additional-suffix"].(string); s != "" {
		out = append(out, RenameRule{Pattern: "$", Replace: strings.ReplaceAll(s, "$", "$$")})
	}
	for _, k := range slices.Sorted(maps.Keys(ov)) {
		switch k {
		case "proxy-name", "additional-prefix", "additional-suffix":
		default:
			warns = append(warns, fmt.Sprintf("override %s is not imported: the lines keep the provider's setting", k))
		}
	}
	return out, warns
}
