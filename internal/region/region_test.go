package region

import (
	"slices"
	"testing"
)

func TestDetect(t *testing.T) {
	for _, c := range []struct {
		country string
		langs   []string
		want    string
	}{
		{"RU", []string{"en-US"}, Russia}, // the country comes before the language
		{"ir", []string{"en-US"}, Iran},
		{"CN", []string{"ru-RU"}, China},
		{"DE", []string{"ru-DE", "de-DE"}, Russia},
		{"DE", []string{"de-DE", "fa-IR"}, Iran}, // Linker has no German
		{"US", []string{"en-US", "ru-RU"}, China},
		{"", []string{"fa_IR.UTF-8"}, Iran},
		{"", []string{"ru.UTF-8"}, Russia},
		{"TW", []string{"zh-Hant-TW"}, China},
		{"", []string{"C.UTF-8"}, China},
		{"", nil, China},
	} {
		if got := Detect(c.country, c.langs); got != c.want {
			t.Errorf("%q %v: %s, want %s", c.country, c.langs, got, c.want)
		}
	}
}

func TestLocaleCountry(t *testing.T) {
	for in, want := range map[string]string{
		"ru_RU.UTF-8": "RU", "zh-Hans_CN": "CN", "en_RU\n": "RU", "fa-IR": "IR", "en_US@rg=ruzzzz": "RU",
		"ru_RU@currency=RUB;rg=irzzzz": "IR", "en_US@calendar=gregorian": "US", "C.UTF-8": "", "POSIX": "", "ru": "", "": "",
	} {
		if got := localeCountry(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestEnv(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	// GNOME: English texts, Russian formats.
	if c := envCountry(env(map[string]string{"LANG": "en_US.UTF-8", "LC_TIME": "ru_RU.UTF-8"})); c != "RU" {
		t.Errorf("formats: %q", c)
	}
	if c := envCountry(env(map[string]string{"LANG": "C.UTF-8"})); c != "" {
		t.Errorf("no locale: %q", c)
	}
	if l := envLangs(env(map[string]string{"LANGUAGE": "zh_TW:en", "LANG": "ru_RU.UTF-8"})); !slices.Equal(l, []string{"zh_TW", "en", "ru_RU.UTF-8"}) {
		t.Errorf("languages: %v", l)
	}
	if l := plistStrings("(\n    \"zh-Hant-TW\",\n    \"en-US\"\n)\n"); !slices.Equal(l, []string{"zh-Hant-TW", "en-US"}) {
		t.Errorf("AppleLanguages: %v", l)
	}
	System() // reads this computer without failing
}

func TestGet(t *testing.T) {
	if Get("ru").ID != Russia || Get("").ID != China || Get("us").ID != China {
		t.Error("regions")
	}
}
