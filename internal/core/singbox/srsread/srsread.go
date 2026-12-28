// Package srsread reads sing-box binary rule sets (.srs) for Linker's
// offline checks (route explain, internal/rulematch). It is apart from
// internal/core/singbox so that the Linker Helper, which runs the core,
// does not include it: changing it never needs a Helper update. Importing
// it registers the reader.
package srsread

import (
	"bytes"

	"github.com/sagernet/sing-box/common/srs"
	C "github.com/sagernet/sing-box/constant"

	"github.com/chenhg5/linker/internal/rulematch"
)

func init() { rulematch.ReadBinary = Read }

// Read reads a .srs: the domain and IP conditions of each rule, which the
// core matches as any of them; a rule with any other condition, or a
// logical one, is marked Other.
func Read(b []byte) ([]rulematch.Rule, error) {
	compat, err := srs.Read(bytes.NewReader(b), true)
	if err != nil {
		return nil, err
	}
	plain, err := compat.Upgrade()
	if err != nil {
		return nil, err
	}
	var rules []rulematch.Rule
	for _, r := range plain.Rules {
		if r.Type != C.RuleTypeDefault && r.Type != "" {
			rules = append(rules, rulematch.Rule{Other: true})
			continue
		}
		d := r.DefaultOptions
		rest := d
		rest.Domain, rest.DomainSuffix, rest.DomainKeyword, rest.DomainRegex, rest.IPCIDR = nil, nil, nil, nil, nil
		rest.DomainMatcher, rest.IPSet = nil, nil
		rules = append(rules, rulematch.Rule{
			Domain:        d.Domain,
			DomainSuffix:  d.DomainSuffix,
			DomainKeyword: d.DomainKeyword,
			DomainRegex:   d.DomainRegex,
			IPCIDR:        d.IPCIDR,
			Other:         rest.IsValid() || rest.Invert,
		})
	}
	return rules, nil
}
