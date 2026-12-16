package profile

import "strings"

// ASNRuleSetPrefix reserves cache names for automatically subscribed ASN data.
const ASNRuleSetPrefix = "__linker_ip_asn_"

// ASNRuleSetName is the cache key shared by the compiler and rule-list updater.
func ASNRuleSetName(asn string) string { return ASNRuleSetPrefix + asn }

// DownloadRuleSets includes implicit ASN subscriptions without editing the profile.
// ASN lists use the existing downloader, on-disk format and daily update schedule.
func (p *Profile) DownloadRuleSets() []RuleSet {
	sets := append([]RuleSet(nil), p.RuleSets...)
	seen := map[string]bool{}
	for _, line := range p.Rules {
		rule, err := ParseRule(line)
		if err != nil {
			continue
		}
		rule.Walk(func(c Rule) {
			if c.Type != RuleIPASN || seen[c.Value] {
				return
			}
			seen[c.Value] = true
			sets = append(sets, RuleSet{Name: ASNRuleSetName(c.Value),
				URL:    "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/asn/AS" + c.Value + ".json",
				Format: RuleSetList, Interval: "24h"})
		})
	}
	return sets
}

// IsASNRuleSet identifies generated subscriptions, whose content must be IP-only.
func IsASNRuleSet(name string) bool { return strings.HasPrefix(name, ASNRuleSetPrefix) }

// GeoRuleSetPrefix reserves cache names for the GeoIP and GeoSite rule sets
// (geoip-cn, geosite-apple) Linker downloads for the core.
const GeoRuleSetPrefix = "__linker_geo_"

// GeoRuleSetName is the cache key of a geo rule set's local copy.
func GeoRuleSetName(tag string) string { return GeoRuleSetPrefix + tag }

// IsGeoRuleSet identifies those copies.
func IsGeoRuleSet(name string) bool { return strings.HasPrefix(name, GeoRuleSetPrefix) }
