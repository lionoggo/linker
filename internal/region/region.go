// Package region holds the countries Linker has default rules for, where
// a new profile sends that country's sites directly, and finds the one a
// new profile starts with. Everything is read on this device: nothing is
// asked of the network.
package region

import (
	"slices"
	"strings"
)

// The regions, by ISO 3166 code in lower case.
const (
	China  = "cn"
	Russia = "ru"
	Iran   = "ir"
)

// A Region is a country and the lists of its sites and addresses.
type Region struct {
	ID string
	// Rules are the rules without their policy: SagerNet's sing-geosite
	// and sing-geoip lists. sing-geosite calls the Russian and Iranian
	// lists category-ru and category-ir; both hold the country's own
	// top-level domains too.
	Rules []string
}

// All lists the regions, the default one first.
var All = []Region{
	{China, []string{"GEOSITE,cn", "GEOIP,cn"}},
	{Russia, []string{"GEOSITE,category-ru", "GEOIP,ru"}},
	{Iran, []string{"GEOSITE,category-ir", "GEOIP,ir"}},
}

// Get returns the region with this id; China for any other.
func Get(id string) Region {
	if i := slices.IndexFunc(All, func(r Region) bool { return r.ID == id }); i >= 0 {
		return All[i]
	}
	return All[0]
}

// Detect picks a new profile's region: the country set on the device when
// it is one of the regions, else the language (Russian: Russia, Persian:
// Iran), else China. langs are language tags (ru-RU, fa_IR.UTF-8), the
// preferred one first; the first that Linker speaks decides, as for the
// app's own language.
func Detect(country string, langs []string) string {
	c := strings.ToLower(strings.TrimSpace(country))
	if slices.ContainsFunc(All, func(r Region) bool { return r.ID == c }) {
		return c
	}
	for _, tag := range langs {
		base, _, _ := strings.Cut(strings.ReplaceAll(strings.ToLower(strings.TrimSpace(tag)), "_", "-"), "-")
		base, _, _ = strings.Cut(base, ".")
		switch base {
		case "ru":
			return Russia
		case "fa":
			return Iran
		case "zh", "en":
			return China
		}
	}
	return China
}

// System is Detect for this computer: macOS, Windows and Linux. The phone
// apps say theirs (linkerkit.SetSystemRegion).
func System() string { return Detect(Country(), Langs()) }

// Country is the country set in this computer's settings ("RU"), or "".
func Country() string { return systemCountry() }

// Langs are the languages set in this computer's settings, the preferred
// one first.
func Langs() []string { return systemLangs() }

// localeCountry is the country of a locale name: ru_RU.UTF-8, zh-Hans_CN,
// en_US@rg=ruzzzz (macOS: English with the region set to Russia).
func localeCountry(locale string) string {
	name, attrs, _ := strings.Cut(strings.TrimSpace(locale), "@")
	for _, a := range strings.Split(attrs, ";") {
		if rg, ok := strings.CutPrefix(strings.ToLower(a), "rg="); ok && len(rg) >= 2 {
			return strings.ToUpper(rg[:2])
		}
	}
	name, _, _ = strings.Cut(name, ".")
	parts := strings.FieldsFunc(name, func(r rune) bool { return r == '_' || r == '-' })
	for i, p := range parts {
		if i > 0 && len(p) == 2 {
			return strings.ToUpper(p)
		}
	}
	return ""
}

// envCountry reads the POSIX locale variables. The regional formats
// (LC_MONETARY, LC_TIME) come before LANG: desktops set them to the
// country while LANG keeps the language's (en_US).
func envCountry(getenv func(string) string) string {
	for _, k := range []string{"LC_ALL", "LC_MONETARY", "LC_TIME", "LANG"} {
		if c := localeCountry(getenv(k)); c != "" {
			return c
		}
	}
	return ""
}

// envLangs reads the POSIX locale variables, most specific first. LANGUAGE
// is a list (zh_TW:zh_CN:en).
func envLangs(getenv func(string) string) []string {
	var tags []string
	if v := getenv("LANGUAGE"); v != "" {
		tags = append(tags, strings.Split(v, ":")...)
	}
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := getenv(k); v != "" {
			tags = append(tags, v)
		}
	}
	return tags
}

// plistStrings reads the strings of a list `defaults read` prints:
// ( "zh-Hant-TW", "en-US" ).
func plistStrings(out string) []string {
	var tags []string
	for _, line := range strings.Split(out, "\n") {
		if l := strings.Trim(strings.TrimSpace(line), `",()`); l != "" {
			tags = append(tags, l)
		}
	}
	return tags
}
