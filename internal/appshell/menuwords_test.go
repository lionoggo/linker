package appshell

import (
	"testing"

	"github.com/chenhg5/linker/internal/i18n"
)

func TestMenuLabel(t *testing.T) {
	for _, c := range []struct {
		lang        i18n.Lang
		label, want string
	}{
		{i18n.En, "Copy", "Copy"},
		{i18n.Zh, "Copy", "拷贝"},
		{i18n.ZhTW, "Copy", "拷貝"},
		{i18n.En, "Quit Linker Preview", "Quit Linker Preview"},
		{i18n.Zh, "Quit Linker Preview", "退出 Linker Preview"},
		{i18n.ZhTW, "Hide Linker Preview", "隱藏 Linker Preview"},
		{i18n.Zh, "Hide Others", "隐藏其他"},
		{i18n.Zh, "Linker Preview", "Linker Preview"},
		{i18n.Zh, "Something new", "Something new"},
	} {
		if got := MenuLabel(c.lang, c.label, "Linker Preview"); got != c.want {
			t.Errorf("%s %q = %q, want %q", c.lang, c.label, got, c.want)
		}
	}
	for _, words := range []map[string][2]string{menuWords, menuAppWords} {
		for en, w := range words {
			if w[0] == "" || w[1] == "" {
				t.Errorf("%q has no Chinese text", en)
			}
			if bad := i18n.SimplifiedIn(w[1]); bad != "" {
				t.Errorf("%q: Simplified characters %s in %q", en, bad, w[1])
			}
		}
	}
	if bad := i18n.SimplifiedIn(HelpTitle(i18n.ZhTW) + HelpItem(i18n.ZhTW, "Linker")); bad != "" {
		t.Errorf("Help: Simplified characters %s", bad)
	}
}

func TestWebURL(t *testing.T) {
	for _, ok := range []string{HelpURL, "http://192.168.1.1:9090/ui?x=1#y"} {
		if got, err := WebURL(ok); err != nil || got != ok {
			t.Errorf("WebURL(%q) = %q, %v", ok, got, err)
		}
	}
	for _, bad := range []string{"", "file:///etc/passwd", "/Applications/Calculator.app", "javascript:alert(1)", "linker://open", "https://", "https:foo", "http://user:pw@host/", "-a Calculator", "ht\ntp://x"} {
		if got, err := WebURL(bad); err == nil {
			t.Errorf("WebURL(%q) = %q, want an error", bad, got)
		}
	}
}
