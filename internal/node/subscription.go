package node

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/chenhg5/linker/internal/surgeconf"
	"gopkg.in/yaml.v3"
)

// Format of a subscription body.
const (
	FormatURIList = "uri-list" // one share link per line, optionally base64-wrapped
	FormatClash   = "clash"    // Clash / mihomo YAML with a proxies: list
)

// ImportResult is the outcome of parsing a subscription or a pasted blob.
type ImportResult struct {
	Format  string        `json:"format"`
	Nodes   []Node        `json:"nodes"`
	Skipped []SkippedItem `json:"skipped,omitempty"`
}

// SkippedItem is an entry that could not be imported, with the reason.
type SkippedItem struct {
	Item   string `json:"item"`
	Reason string `json:"reason"`
}

// ParseSubscription detects the format of body and returns its nodes.
// Entries that fail to parse are reported in Skipped instead of failing the
// whole import, because real subscriptions often carry a few odd entries.
func ParseSubscription(body []byte) (*ImportResult, error) {
	body = bytes.TrimSpace(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf")))
	if len(body) == 0 {
		return nil, fmt.Errorf("subscription is empty")
	}
	if surgeconf.LooksLike(string(body)) {
		return parseSurgeProxies(body)
	}
	if looksLikeClash(body) {
		return parseClashProxies(body)
	}
	text := string(body)
	if !strings.Contains(text, "://") {
		dec, err := decodeB64(strings.Join(strings.Fields(text), ""))
		if err != nil {
			return nil, fmt.Errorf("subscription is neither share links, base64 nor Clash YAML")
		}
		text = string(dec)
	}
	res := &ImportResult{Format: FormatURIList}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		n, err := ParseURI(line)
		if err != nil {
			res.Skipped = append(res.Skipped, SkippedItem{Item: truncate(line), Reason: err.Error()})
			continue
		}
		res.Nodes = append(res.Nodes, *n)
	}
	if len(res.Nodes) == 0 && len(res.Skipped) == 0 {
		return nil, fmt.Errorf("subscription has no entries")
	}
	return res, nil
}

func looksLikeClash(body []byte) bool {
	for _, line := range bytes.Split(body, []byte("\n")) {
		if bytes.HasPrefix(line, []byte("proxies:")) {
			return true
		}
	}
	return false
}

// ClashConfig is the subset of a Clash / mihomo config that Linker imports.
type ClashConfig struct {
	Mode        string           `yaml:"mode"`
	Proxies     []ClashProxy     `yaml:"proxies"`
	ProxyGroups []map[string]any `yaml:"proxy-groups"`
	Rules       []string         `yaml:"rules"`
	// RuleProviders are remote rule lists that RULE-SET rules name.
	RuleProviders map[string]map[string]any `yaml:"rule-providers"`
	// Hosts and DNS are kept as YAML nodes: their key order matters.
	Hosts yaml.Node `yaml:"hosts"`
	DNS   struct {
		NameserverPolicy yaml.Node            `yaml:"nameserver-policy"`
		FakeIPFilter     []string             `yaml:"fake-ip-filter"`
		RespectRules     bool                 `yaml:"respect-rules"`
		PreferH3         bool                 `yaml:"prefer-h3"`
		Other            map[string]yaml.Node `yaml:",inline"`
	} `yaml:"dns"`
}

// ParseClash parses a Clash YAML config.
func ParseClash(body []byte) (*ClashConfig, error) {
	var c ClashConfig
	if err := yaml.Unmarshal(body, &c); err != nil {
		return nil, fmt.Errorf("clash yaml: %w", err)
	}
	return &c, nil
}

func parseClashProxies(body []byte) (*ImportResult, error) {
	c, err := ParseClash(body)
	if err != nil {
		return nil, err
	}
	res := &ImportResult{Format: FormatClash}
	for _, p := range c.Proxies {
		n, err := FromClash(p)
		if err != nil {
			res.Skipped = append(res.Skipped, SkippedItem{Item: p.str("name"), Reason: err.Error()})
			continue
		}
		res.Nodes = append(res.Nodes, *n)
	}
	return res, nil
}

// Dedupe makes node names unique by appending " 2", " 3", ...
func Dedupe(nodes []Node, taken map[string]bool) []Node {
	if taken == nil {
		taken = map[string]bool{}
	}
	out := make([]Node, 0, len(nodes))
	for _, n := range nodes {
		base, name := n.Name, n.Name
		for i := 2; taken[name]; i++ {
			name = fmt.Sprintf("%s %d", base, i)
		}
		taken[name] = true
		n.Name = name
		out = append(out, n)
	}
	return out
}
