package daemon

import (
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

// filterNodes narrows GET /v1/nodes by ?source=, ?q= and ?limit=, so an
// agent can read a few lines out of thousands. Total counts the matches
// before the limit; Truncated says the limit cut them.
func (s *Service) filterNodes(list api.NodeList, v url.Values) (api.NodeList, error) {
	source, q := v.Get("source"), strings.ToLower(strings.TrimSpace(v.Get("q")))
	limit := 0
	if l := v.Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 0 {
			return api.NodeList{}, errorf(api.CodeBadRequest, "limit is a whole number; 0 means no limit", "limit %q", l)
		}
		limit = n
	}
	if source != "" && source != "profile" {
		name, ok := strings.CutPrefix(source, "subscription:")
		s.mu.Lock()
		known := ok && slices.ContainsFunc(s.prof.Subscriptions, func(sub profile.Subscription) bool { return sub.Name == name })
		var names []string
		for _, sub := range s.prof.Subscriptions {
			names = append(names, "subscription:"+sub.Name)
		}
		s.mu.Unlock()
		if !known {
			return api.NodeList{}, errorf(api.CodeNotFound, "sources: "+strings.Join(append([]string{"profile"}, names...), ", "), "no source %q", source)
		}
	}
	out := api.NodeList{Nodes: []api.NodeInfo{}}
	for _, n := range list.Nodes {
		if source != "" && n.Source != source {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(n.Name), q) {
			continue
		}
		out.Total++
		if limit > 0 && len(out.Nodes) >= limit {
			out.Truncated = true
			continue
		}
		out.Nodes = append(out.Nodes, n)
	}
	return out, nil
}

// briefGroups drops member lists and smart-group scores (GET /v1/status?brief=true), keeping
// their count: a status that stays small with thousands of lines.
func briefGroups(groups []core.GroupState) []core.GroupState {
	groups = slices.Clone(groups)
	for i := range groups {
		groups[i].MemberCount = len(groups[i].Members)
		groups[i].Members = []string{}
		groups[i].Scores = nil
	}
	return groups
}
