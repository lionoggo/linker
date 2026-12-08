package daemon

import (
	"strings"
	"unicode/utf8"

	"github.com/chenhg5/linker/internal/api"
)

// SetNickname gives a node a display name (empty removes it). Only the
// profile file changes: the running core is not reloaded, so connections
// stay up.
func (s *Service) SetNickname(req api.Nickname) (api.Change, error) {
	nick := strings.Join(strings.Fields(req.Nickname), " ")
	if utf8.RuneCountInString(nick) > 40 {
		return api.Change{}, errorf(api.CodeBadRequest, "use at most 40 characters", "nickname too long")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.resolve(s.prof)
	if err != nil {
		return api.Change{}, errorf(api.CodeInvalid, "", "%v", err)
	}
	if _, ok := r.Node(req.Name); !ok {
		return api.Change{}, reason(errorf(api.CodeNotFound, "node names: linker node list", "no node %q", req.Name), api.ReasonNodeNotFound, "name", req.Name)
	}
	p := s.prof.Clone()
	prev := p.Nicknames[req.Name]
	if nick == "" || nick == req.Name {
		delete(p.Nicknames, req.Name)
	} else {
		if p.Nicknames == nil {
			p.Nicknames = map[string]string{}
		}
		p.Nicknames[req.Name] = nick
	}
	sm := sum(api.SumNickname, "%q is shown as %q", "name", req.Name, "nickname", nick)
	if nick == "" || nick == req.Name {
		sm = sum(api.SumNicknameCleared, "%q is shown by its name", "name", req.Name)
	}
	ch := sm.change(api.Change{DryRun: req.DryRun, Revision: s.rev})
	ch.Changed = prev != p.Nicknames[req.Name]
	if req.DryRun {
		return ch, nil
	}
	if err := p.Save(s.profilePath()); err != nil {
		return api.Change{}, errorf(api.CodeInternal, "", "save profile: %v", err)
	}
	oldRev := s.rev
	s.prof, s.rev = p, revision(p)
	if !s.dnsReloadSuspended && s.runDNSRevision == oldRev {
		s.runDNSRevision = s.rev // display metadata does not change the core config
	}
	s.updateLogSecrets()
	s.gatewayOn.Store(p.GatewayOn())
	ch.Revision, ch.Applied = s.rev, true
	return ch, nil
}
