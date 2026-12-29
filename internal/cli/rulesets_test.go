package cli

import (
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

func TestRuleSetListSaysTheHelperIsOutdated(t *testing.T) {
	l := api.RuleSetList{RuleSets: []api.RuleSetInfo{{Name: "Ads", Kind: "list", Loaded: "local"}}}
	for _, outdated := range []bool{false, true} {
		l.HelperOutdated = outdated
		var b strings.Builder
		humanRuleSets(&b, l)
		if strings.Contains(b.String(), "linker helper update") != outdated || !strings.Contains(b.String(), "Ads") {
			t.Errorf("helper_outdated %v:\n%s", outdated, b.String())
		}
	}
}
