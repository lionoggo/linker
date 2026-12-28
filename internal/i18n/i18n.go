// Package i18n names the languages Linker's own texts come in (the tray
// menu, system notifications, prompts) and picks one from the system's
// preferred languages. The app's pages have their own dictionaries in
// web/src/i18n.tsx and the same rule in systemLang.
package i18n

import (
	_ "embed"
	"strings"
)

// Lang is one of the languages Linker's texts are written in.
type Lang string

const (
	En   Lang = "en"
	Zh   Lang = "zh"    // Simplified Chinese
	ZhTW Lang = "zh-TW" // Traditional Chinese, in Taiwan's words
)

// Detect picks a language from preferred language tags, most preferred
// first: BCP 47 (zh-Hant-TW, en-US) or POSIX locales (zh_TW.UTF-8). The
// first tag in one of our languages decides; Chinese for Taiwan, Hong
// Kong, Macau or the Hant script is Traditional, other Chinese is
// Simplified. Without any, English.
func Detect(tags []string) Lang {
	for _, raw := range tags {
		tag := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), "_", "-"))
		tag, _, _ = strings.Cut(tag, ".") // zh-tw.utf-8
		tag, _, _ = strings.Cut(tag, "@")
		if tag == "en" || strings.HasPrefix(tag, "en-") {
			return En
		}
		if tag != "zh" && !strings.HasPrefix(tag, "zh-") {
			continue
		}
		for _, part := range strings.Split(tag, "-")[1:] {
			switch part {
			case "hant", "tw", "hk", "mo":
				return ZhTW
			}
		}
		return Zh
	}
	return En
}

// Pick returns the text for l: Simplified Chinese, Traditional Chinese or
// English.
func Pick(l Lang, en, zh, zhTW string) string {
	switch l {
	case Zh:
		return zh
	case ZhTW:
		return zhTW
	}
	return en
}

//go:embed simplified.txt
var simplifiedFile string

// simplified is the set of characters only Simplified Chinese uses.
var simplified = func() map[rune]bool {
	m := map[rune]bool{}
	for _, line := range strings.Split(simplifiedFile, "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		for _, r := range line {
			if r > 0x2e80 {
				m[r] = true
			}
		}
	}
	return m
}()

// SimplifiedIn lists the Simplified-only characters in s (internal/i18n/simplified.txt),
// each once, for checking Traditional texts.
func SimplifiedIn(s string) string {
	var out []rune
	seen := map[rune]bool{}
	for _, r := range s {
		if simplified[r] && !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return string(out)
}
