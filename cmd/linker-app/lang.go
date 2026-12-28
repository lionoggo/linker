package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chenhg5/linker/internal/i18n"
	"github.com/chenhg5/linker/internal/region"
)

// systemLang is the language of the tray menu, notifications and prompts:
// the system's preferred languages (region.Langs, per platform) decide, by
// the same rule as the app's pages.
func systemLang() i18n.Lang {
	systemLangCache.Lock()
	defer systemLangCache.Unlock()
	if systemLangCache.lang == "" || time.Since(systemLangCache.at) >= systemLangTTL {
		systemLangCache.lang, systemLangCache.at = i18n.Detect(region.Langs()), time.Now()
	}
	return systemLangCache.lang
}

// systemLangTTL is how long systemLang's answer is used: on macOS asking
// starts a process, and the tray asks every second.
const systemLangTTL = 5 * time.Minute

var systemLangCache struct {
	sync.Mutex
	lang i18n.Lang
	at   time.Time
}

// langFile keeps the language chosen in the app's Settings, so the tray,
// notifications and prompts use it from the start, before the window opens.
const langFile = "app-lang"

// langPref is that choice ("en", "zh" or "zh-TW"), or "" to follow the
// system. The window keeps its own copy in browser storage and tells the
// app through PUT /v1/app/lang.
var langPref atomic.Value // string

// onLangChange is called (in its own goroutine) after the choice changed.
var onLangChange func()

func validLang(p string) bool {
	switch i18n.Lang(p) {
	case i18n.En, i18n.Zh, i18n.ZhTW:
		return true
	}
	return false
}

// appLang is the language of the tray menu, notifications and prompts:
// the one chosen in Settings, else the system's.
func appLang() i18n.Lang {
	if p, _ := langPref.Load().(string); validLang(p) {
		return i18n.Lang(p)
	}
	return systemLang()
}

// startRegion is the country whose sites a new profile sends directly:
// the system's, else the app language's (see region.Detect).
func startRegion() string {
	langs := region.Langs()
	if p, _ := langPref.Load().(string); validLang(p) {
		langs = append([]string{p}, langs...)
	}
	return region.Detect(region.Country(), langs)
}

// loadLangPref reads the saved choice from home.
func loadLangPref(home string) {
	b, err := os.ReadFile(filepath.Join(home, langFile))
	if err != nil {
		return
	}
	if p := strings.TrimSpace(string(b)); validLang(p) {
		langPref.Store(p)
	}
}

// setLangPref saves p ("system" or "" follows the system again) and
// reports whether the language in use changed.
func setLangPref(home, p string) (bool, error) {
	if p == "system" {
		p = ""
	}
	if p != "" && !validLang(p) {
		return false, fmt.Errorf("unknown language %q", p)
	}
	old, _ := langPref.Load().(string)
	if old == p {
		return false, nil
	}
	path := filepath.Join(home, langFile)
	if p == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return false, err
		}
	} else if err := os.WriteFile(path, []byte(p+"\n"), 0o600); err != nil {
		return false, err
	}
	langPref.Store(p)
	return true, nil
}
