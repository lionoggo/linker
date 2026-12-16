package daemon

import (
	"errors"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/export"
	"github.com/chenhg5/linker/internal/node"
)

// subscriptionOf names the subscription of a node source
// ("subscription:<name>"); "" for profile nodes.
func subscriptionOf(source string) string {
	if !strings.HasPrefix(source, "subscription") {
		return ""
	}
	if name := strings.TrimPrefix(strings.TrimPrefix(source, "subscription"), ":"); name != "" {
		return name
	}
	return "unknown"
}

// NodeShare returns one node's share link; secrets are placeholders
// unless secrets.
func (s *Service) NodeShare(name string, secrets bool) (*api.NodeShare, error) {
	if name == "" {
		return nil, errorf(api.CodeBadRequest, "pass the node name", "name is required")
	}
	list, err := s.Nodes(true)
	if err != nil {
		return nil, err
	}
	for _, ni := range list.Nodes {
		if ni.Name != name {
			continue
		}
		uri, warns, err := export.Share(ni.Node, secrets)
		if errors.Is(err, export.ErrMissingCredentials) {
			return nil, errorf(api.CodeInvalid, "import the node's link again, with its credentials", "%v", err)
		}
		if err != nil {
			var noLink node.ErrNoShareLink
			if errors.As(err, &noLink) {
				return nil, errorf(api.CodeUnsupported, "export it as Clash YAML: linker node export --format clash --name "+name, "%v", err)
			}
			return nil, errorf(api.CodeUnsupported, "", "%v", err)
		}
		if sub := subscriptionOf(ni.Source); sub != "" {
			warns = append(warns, export.SubscriptionNote(sub))
		}
		return &api.NodeShare{Name: name, URI: uri, Secrets: secrets, Source: ni.Source, Warnings: warns}, nil
	}
	return nil, errorf(api.CodeNotFound, "run `linker node list`", "no node %q", name)
}

// NodesExport writes nodes as Clash YAML, sing-box outbounds or a base64
// link list; secrets are placeholders unless secrets.
func (s *Service) NodesExport(req api.NodesExport, secrets bool) (*export.Result, error) {
	list, err := s.Nodes(true)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, n := range req.Names {
		want[n] = true
	}
	var items []export.Item
	for _, ni := range list.Nodes {
		if len(want) > 0 && !want[ni.Name] {
			continue
		}
		delete(want, ni.Name)
		items = append(items, export.Item{Node: ni.Node, Subscription: subscriptionOf(ni.Source)})
	}
	for n := range want {
		return nil, errorf(api.CodeNotFound, "run `linker node list`", "no node %q", n)
	}
	res, err := export.Export(items, req.Format, secrets)
	if err != nil {
		return nil, errorf(api.CodeBadRequest, "format is clash, singbox or links", "%v", err)
	}
	return res, nil
}
