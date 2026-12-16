package notify

import (
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/i18n"
)

func ev(code string, args map[string]string, at time.Time) api.Event {
	return api.Event{Time: at, Kind: "x", Text: "english text", Code: code, Args: args}
}

func TestDecideCategoriesAndDefaults(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		code string
		args map[string]string
		on   bool // with the defaults
		page string
	}{
		{api.EvSubExpiring, map[string]string{"name": "air", "date": "2026-12-05"}, true, "subscriptions"},
		{api.EvSubLow, map[string]string{"name": "air"}, true, "subscriptions"},
		{api.EvTUNFailed, map[string]string{"error": "x"}, true, "home"},
		{api.EvHelperLost, nil, true, "home"},
		{api.EvUpdateAvailable, map[string]string{"version": "v9.9.9", "current": "v0.3.5"}, true, "whats-new"},
		{api.EvGroupFailover, map[string]string{"group": "Auto", "from": "a", "to": "b"}, false, "locations"},
		{api.EvNetPolicy, map[string]string{"name": "Home"}, false, "settings"},
		{"", nil, false, ""},            // events without a code are only logged
		{"sub.unknown", nil, false, ""}, // a code with no rule
	} {
		n, _, ok := Decide(ev(c.code, c.args, now), nil, nil, now)
		if ok != c.on {
			t.Errorf("%q with defaults: notify %v, want %v", c.code, ok, c.on)
			continue
		}
		if ok && (n.Page != c.page || n.Code != c.code || n.Text != "english text" || n.Category == "") {
			t.Errorf("%q: %+v", c.code, n)
		}
		// Every coded event follows its category's switch.
		if cat, known := Category(c.code); known {
			_, _, on := Decide(ev(c.code, c.args, now), map[string]bool{cat: !api.NoteDefaults[cat]}, nil, now)
			if on == c.on {
				t.Errorf("%q: switching %s did not change it", c.code, cat)
			}
		}
	}
	// Every event code has a rule, and every rule a known category.
	for code := range api.Events {
		cat, ok := Category(code)
		if _, def := api.NoteDefaults[cat]; !ok || !def {
			t.Errorf("event code %q: category %q", code, cat)
		}
	}
}

func TestDecideThrottles(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	last := map[string]time.Time{}
	send := func(name string, at time.Time) bool {
		_, key, ok := Decide(ev(api.EvSubLow, map[string]string{"name": name}, at), nil, last, at)
		if ok {
			last[key] = at
		}
		return ok
	}
	if !send("air", t0) {
		t.Fatal("first one not sent")
	}
	if send("air", t0.Add(59*time.Minute)) {
		t.Fatal("the same thing again within an hour")
	}
	if !send("sky", t0.Add(time.Minute)) {
		t.Fatal("another subscription was throttled with it")
	}
	if !send("air", t0.Add(Window)) {
		t.Fatal("not sent again after an hour")
	}
	// Different codes about the same subscription are different things.
	_, _, ok := Decide(ev(api.EvSubExpiring, map[string]string{"name": "air", "date": "d"}, t0), nil, last, t0.Add(Window+time.Minute))
	if !ok {
		t.Fatal("expiring throttled by low")
	}
}

func TestTexts(t *testing.T) {
	for code, args := range api.Events {
		tx, ok := Texts()[code]
		if !ok {
			t.Errorf("no text for %q", code)
			continue
		}
		vals := map[string]string{}
		for _, a := range args {
			vals[a] = "<" + a + ">"
		}
		for i, lang := range tx {
			for _, s := range lang {
				for _, m := range strings.Split(s, "{")[1:] {
					name := strings.SplitN(m, "}", 2)[0]
					if _, ok := vals[name]; !ok {
						t.Errorf("%q text %d uses {%s}, not one of %v", code, i, name, args)
					}
				}
			}
		}
		n := api.Notification{Code: code, Args: vals}
		for _, lang := range []i18n.Lang{i18n.En, i18n.Zh, i18n.ZhTW} {
			title, body := Text(n, lang)
			if title == "" || body == "" || strings.Contains(title+body, "{") {
				t.Errorf("%q %s: %q / %q", code, lang, title, body)
			}
		}
	}
	low := api.Notification{Code: api.EvSubLow, Args: map[string]string{"name": "air"}}
	if title, _ := Text(low, i18n.Zh); title != "订阅流量快用完" {
		t.Fatalf("zh title %q", title)
	}
	if title, _ := Text(low, i18n.ZhTW); title != "訂閱流量快用完" {
		t.Fatalf("zh-TW title %q", title)
	}
	for code, tx := range Texts() {
		if bad := i18n.SimplifiedIn(tx[2][0] + tx[2][1]); bad != "" {
			t.Errorf("%s zh-TW: Simplified %q", code, bad)
		}
	}
}

// Temporary rules for different sites or apps ending within the hour are
// each told about; the same one again is not.
func TestDecideTemporaryBySubject(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	settings := map[string]bool{api.NoteTemporary: true}
	last := map[string]time.Time{}
	send := func(subject string, at time.Time) bool {
		_, key, ok := Decide(ev(api.EvTempExpired, map[string]string{"subject": subject}, at), settings, last, at)
		if ok {
			last[key] = at
		}
		return ok
	}
	if !send("chatgpt.com", t0) || !send("Telegram", t0.Add(time.Minute)) {
		t.Fatal("a second temporary rule ending was not told about")
	}
	if send("chatgpt.com", t0.Add(30*time.Minute)) {
		t.Fatal("the same temporary rule again within an hour")
	}
}
