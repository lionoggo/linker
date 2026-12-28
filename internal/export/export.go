// Package export writes nodes out for other clients: Clash YAML, sing-box
// outbounds and base64 share-link lists. Secrets are replaced by
// placeholders unless asked for; subscription addresses are never written.
package export

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/node"
)

// Formats.
const (
	FormatClash   = "clash"
	FormatSingBox = "singbox"
	FormatLinks   = "links"
)

// Formats lists the export formats.
var Formats = []string{FormatClash, FormatSingBox, FormatLinks}

// Item is a node to export and where it came from.
type Item struct {
	Node node.Node
	// Subscription names the subscription the node came from ("" for
	// profile nodes).
	Subscription string
}

// Skipped is a node the format cannot hold.
type Skipped struct {
	Name   string `json:"name"`
	Reason string `json:"reason"` // English, for the CLI and agents
	// Code lets apps translate: "no-link" (the type has no share-link
	// format), "no-clash" (no Clash form) or "unsupported".
	Code string `json:"code"`
}

// Skip reason codes.
const (
	SkipNoLink      = "no-link"
	SkipNoClash     = "no-clash"
	SkipUnsupported = "unsupported"
	// SkipMissingCredentials: restored without its credentials; it has
	// nothing to export until they are given.
	SkipMissingCredentials = "missing-credentials"
)

// FromSubscription is an exported node that came from a subscription.
type FromSubscription struct {
	Name         string `json:"name"`
	Subscription string `json:"subscription"`
}

// Result is one export.
type Result struct {
	Format   string `json:"format"`
	Filename string `json:"filename"`
	Content  string `json:"content"`
	Secrets  bool   `json:"secrets"`
	// Nodes are the names written.
	Nodes            []string           `json:"nodes"`
	Skipped          []Skipped          `json:"skipped,omitempty"`
	FromSubscription []FromSubscription `json:"from_subscription,omitempty"`
	// Warnings are settings the format could not carry, by node.
	Warnings []string `json:"warnings,omitempty"`
}

// SubscriptionNote is what exports say about a subscription node.
func SubscriptionNote(sub string) string {
	return fmt.Sprintf("from subscription %q: better to share the subscription itself", sub)
}

// Export writes items in format. Without secrets, every secret is a
// placeholder (node.Placeholder*).
func Export(items []Item, format string, secrets bool) (*Result, error) {
	res := &Result{Format: format, Secrets: secrets, Nodes: []string{}}
	kept := items[:0:0]
	for _, it := range items {
		if it.Node.MissingCredentials {
			res.Skipped = append(res.Skipped, Skipped{Name: it.Node.Name, Reason: "it has no password, UUID or key yet", Code: SkipMissingCredentials})
			continue
		}
		kept = append(kept, it)
	}
	items = kept
	nodes := make([]node.Node, len(items))
	for i, it := range items {
		nodes[i] = it.Node
		if !secrets {
			nodes[i] = it.Node.WithPlaceholders()
		}
	}
	keep := func(i int) {
		res.Nodes = append(res.Nodes, items[i].Node.Name)
		if s := items[i].Subscription; s != "" {
			res.FromSubscription = append(res.FromSubscription, FromSubscription{Name: items[i].Node.Name, Subscription: s})
		}
	}
	switch format {
	case FormatClash:
		res.Filename = "linker-nodes.yaml"
		seq := &yaml.Node{Kind: yaml.SequenceNode}
		for i, n := range nodes {
			p, err := node.ToClash(n)
			if err != nil {
				res.Skipped = append(res.Skipped, Skipped{Name: n.Name, Reason: err.Error(), Code: SkipNoClash})
				continue
			}
			item := orderedMap(p)
			if s := items[i].Subscription; s != "" {
				item.HeadComment = SubscriptionNote(s)
			}
			seq.Content = append(seq.Content, item)
			keep(i)
		}
		doc := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Value: "proxies"}, seq}}
		if !secrets {
			doc.HeadComment = "Secrets are placeholders (YOUR_PASSWORD, YOUR_UUID, ...): fill them in before use."
		}
		var buf bytes.Buffer
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(doc); err != nil {
			return nil, err
		}
		res.Content = buf.String()
	case FormatSingBox:
		res.Filename = "linker-nodes.json"
		outbounds, endpoints := []any{}, []any{}
		for i, n := range nodes {
			if n.Transport != nil && n.Transport.Type == "xhttp" {
				res.Skipped = append(res.Skipped, Skipped{Name: n.Name, Reason: "sing-box has no xhttp transport", Code: SkipUnsupported})
				continue
			}
			if n.WireGuard != nil && !n.WireGuard.Amnezia.Plain() {
				// Linker's own endpoint type: no other sing-box reads it.
				res.Skipped = append(res.Skipped, Skipped{Name: n.Name, Code: SkipUnsupported,
					Reason: "sing-box has no AmneziaWG; export the line as Clash (mihomo) instead"})
				continue
			}
			nc, err := compile.NodeConfig(n)
			if err != nil {
				res.Skipped = append(res.Skipped, Skipped{Name: n.Name, Reason: err.Error(), Code: SkipUnsupported})
				continue
			}
			for _, w := range nc.Warnings {
				res.Warnings = append(res.Warnings, n.Name+": "+w)
			}
			for _, o := range nc.Outbounds {
				outbounds = append(outbounds, o)
			}
			if nc.Endpoint != nil {
				endpoints = append(endpoints, nc.Endpoint)
			}
			keep(i)
		}
		out := map[string]any{"outbounds": outbounds}
		if len(endpoints) > 0 {
			out["endpoints"] = endpoints
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		res.Content = string(b) + "\n"
	case FormatLinks:
		res.Filename = "linker-nodes.txt"
		var links []string
		for i, n := range nodes {
			link, warns, err := node.ShareURI(n)
			if err != nil {
				code := SkipUnsupported
				if errors.As(err, new(node.ErrNoShareLink)) {
					code = SkipNoLink
				}
				res.Skipped = append(res.Skipped, Skipped{Name: n.Name, Reason: err.Error(), Code: code})
				continue
			}
			for _, w := range warns {
				res.Warnings = append(res.Warnings, n.Name+": "+w)
			}
			links = append(links, link)
			keep(i)
		}
		res.Content = base64.StdEncoding.EncodeToString([]byte(strings.Join(links, "\n")))
	default:
		return nil, fmt.Errorf("format %q: want %s", format, strings.Join(Formats, ", "))
	}
	return res, nil
}

// ErrMissingCredentials: the node was restored without its credentials
// and has no link until they are given.
var ErrMissingCredentials = errors.New("this node was restored without its password, UUID or key; give them first (import its link again)")

// Share returns one node's share link (placeholders unless secrets).
func Share(n node.Node, secrets bool) (string, []string, error) {
	if n.MissingCredentials {
		// A link with empty credentials would look usable and isn't.
		return "", nil, ErrMissingCredentials
	}
	if !secrets {
		n = n.WithPlaceholders()
	}
	return node.ShareURI(n)
}

// orderedMap encodes a Clash proxy with name, type, server and port first.
func orderedMap(m map[string]any) *yaml.Node {
	first := []string{"name", "type", "server", "port"}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	rank := func(k string) int {
		for i, f := range first {
			if f == k {
				return i
			}
		}
		return len(first)
	}
	sort.Slice(keys, func(i, j int) bool {
		if ri, rj := rank(keys[i]), rank(keys[j]); ri != rj {
			return ri < rj
		}
		return keys[i] < keys[j]
	})
	out := &yaml.Node{Kind: yaml.MappingNode}
	for _, k := range keys {
		var v yaml.Node
		_ = v.Encode(m[k])
		out.Content = append(out.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: k}, &v)
	}
	return out
}
