package webdict

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/i18n"
)

// Every language has every key, and no key twice.
func TestSameKeys(t *testing.T) {
	d, err := Load(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if len(d[i18n.En]) < 1000 {
		t.Fatalf("only %d English texts: the dictionaries were not found", len(d[i18n.En]))
	}
	for _, l := range Langs[1:] {
		for k := range d[i18n.En] {
			if _, ok := d[l][k]; !ok {
				t.Errorf("%s: no %q", l, k)
			}
		}
		for k := range d[l] {
			if _, ok := d[i18n.En][k]; !ok {
				t.Errorf("%s: %q is not an English key", l, k)
			}
		}
	}
}

func TestParse(t *testing.T) {
	src := "const en = {\n  \"a\": \"A \\\"q\\\"\",\n};\nconst zh: Record<Key, string> = {\n  \"a\": \"甲\",\n};\nconst zhTW: Record<Key, string> = {\n  \"a\": \"乙\",\n};\n"
	d, err := Parse(src)
	if err != nil || d[i18n.En]["a"] != `A "q"` || d[i18n.Zh]["a"] != "甲" || d[i18n.ZhTW]["a"] != "乙" {
		t.Fatalf("%v %v", d, err)
	}
	if _, err := Parse(strings.Replace(src, "zhTW", "zhHK", 1)); err == nil {
		t.Fatal("a missing dictionary passed")
	}
}

// Traditional texts use no Simplified-only characters.
func TestTraditionalHasNoSimplified(t *testing.T) {
	d, err := Load(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range d[i18n.ZhTW] {
		if bad := i18n.SimplifiedIn(v); bad != "" {
			t.Errorf("zh-TW %s: Simplified %q in %q", k, bad, v)
		}
	}
}

var (
	placeholder = regexp.MustCompile(`\{(\w+)[,}]`)
	pluralForm  = regexp.MustCompile(`\b(zero|one|two|few|many|other) \{`)
	pluralHead  = regexp.MustCompile(`\{\w+, plural,`)
)

// names are the placeholders a text uses, each once, sorted.
func names(s string) []string {
	var out []string
	// "one {update}" is a form's text, not a placeholder.
	s = pluralForm.ReplaceAllString(s, " ")
	for _, m := range placeholder.FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Every Chinese text uses the English text's placeholders, and its counts
// have the one plural form the language needs.
func TestPlaceholdersAndPlurals(t *testing.T) {
	d, err := Load(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for lang, need := range map[i18n.Lang][]string{i18n.Zh: {"other"}, i18n.ZhTW: {"other"}} {
		for k, text := range d[lang] {
			en := d[i18n.En][k]
			want := slices.DeleteFunc(names(en), func(n string) bool {
				// A count that only picks the English form ("countries",
				// next to the number) has nothing to pick in Chinese.
				return !slices.Contains(names(text), n) && strings.Contains(en, "{"+n+", plural,")
			})
			if !slices.Equal(want, names(text)) {
				t.Errorf("%s %s: placeholders %v, the English text has %v", lang, k, names(text), names(en))
			}
			forms := map[string]int{}
			for _, m := range pluralForm.FindAllStringSubmatch(text, -1) {
				forms[m[1]]++
			}
			n := len(pluralHead.FindAllString(text, -1))
			for _, f := range need {
				if forms[f] != n {
					t.Errorf("%s %s: %d counts but %d %q forms", lang, k, n, forms[f], f)
				}
			}
		}
	}
}
