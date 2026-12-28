package daemon

import (
	"fmt"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

// ImportSurge uses the same backup transaction as every whole-profile editor.
// It replaces nodes, groups and rules, adds the config's subscriptions, and
// keeps the settings of this computer (profile.ImportLocal) unless
// req.Override names them.
func (s *Service) ImportSurge(req api.SurgeImport) (api.SurgeImportResult, error) {
	if err := profile.CheckLocalKeys(req.Override); err != nil {
		return api.SurgeImportResult{}, errorf(api.CodeBadRequest, "override takes "+strings.Join(profile.LocalKeys, ", "), "%v", err)
	}
	p, warns, err := profile.SurgeForImport([]byte(req.Conf))
	if err != nil {
		return api.SurgeImportResult{}, errorf(api.CodeInvalid, "pass a Surge .conf with supported proxies or groups", "%v", err)
	}
	s.mu.Lock()
	before := s.prof
	s.mu.Unlock()
	var settings []profile.LocalSetting
	var result *profile.Profile
	var off map[string]string
	var folded []api.DuplicateLine
	ch, err := s.ChangeProfileWithBackup(sum(api.SumProfileSurge, "before Surge import"), req.DryRun, func(current *profile.Profile) error {
		merged, local := profile.ImportLocal(current, p, req.Override)
		settings = local
		keepTailnet(merged, current)
		merged.Subscriptions = current.Subscriptions
		*current = *merged
		taken := map[string]bool{}
		for _, sub := range current.Subscriptions {
			taken[sub.Name] = true
		}
		for _, sub := range p.Subscriptions {
			original := sub.Name
			for i := 2; taken[sub.Name]; i++ {
				sub.Name = fmt.Sprintf("%s %d", original, i)
			}
			for i := range p.Groups {
				for j, name := range p.Groups[i].Use {
					if name == original {
						p.Groups[i].Use[j] = sub.Name
					}
				}
			}
			taken[sub.Name] = true
			current.Subscriptions = append(current.Subscriptions, sub)
		}
		// The config's groups name renamed subscriptions: take them again.
		current.Groups = p.Groups
		// Lines a subscription serves are not copied (as for Clash).
		folded, _, _ = s.foldDuplicates(current, nil)
		off = s.fitOverrides(current)
		result = current.Clone()
		return nil
	})
	if err != nil {
		return api.SurgeImportResult{}, errorf(api.CodeInvalid, "review policy references and supported parameters", "Surge import: %s", scrubURLs(err.Error()))
	}
	if ch.Applied {
		s.mu.Lock()
		if sel := s.autoPick(before, "Surge config imported"); sel != nil {
			ch.Selected = sel
			ch.Summary += fmt.Sprintf("; %s now uses %s", sel.Group, sel.Member)
		}
		s.mu.Unlock()
	}
	res := api.SurgeImportResult{Change: ch, Proxies: len(p.Proxies) - len(folded), Groups: len(p.Groups), Rules: len(p.Rules), Dropped: warns, Settings: settings, InSubscription: folded,
		Replaces: api.ClashReplaced{Proxies: len(before.Proxies), Groups: len(before.Groups), Rules: len(before.Rules)}}
	if result != nil {
		s.mu.Lock()
		res.Overrides = s.keptOverrides(result, off)
		s.mu.Unlock()
	}
	return res, nil
}
