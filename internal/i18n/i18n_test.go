package i18n

import "testing"

func TestDetect(t *testing.T) {
	for _, c := range []struct {
		tags []string
		want Lang
	}{
		{nil, En},
		{[]string{"zh-Hans-CN", "en-US"}, Zh},
		{[]string{"zh-Hant-TW"}, ZhTW},
		{[]string{"zh-Hant-HK"}, ZhTW},
		{[]string{"zh-HK"}, ZhTW},
		{[]string{"zh-MO"}, ZhTW},
		{[]string{"zh-TW"}, ZhTW},
		{[]string{"zh-Hant"}, ZhTW},
		{[]string{"zh_TW.UTF-8"}, ZhTW},
		{[]string{"zh_CN.UTF-8"}, Zh},
		{[]string{"zh-SG"}, Zh},
		{[]string{"zh"}, Zh},
		{[]string{"en-US", "zh-TW"}, En},
		{[]string{"ja-JP", "zh-TW", "en"}, ZhTW}, // the first English or Chinese decides
		// Not among our languages: the next one we have decides.
		{[]string{"ru-RU", "zh-CN"}, Zh},
		{[]string{"fa-IR", "zh-TW"}, ZhTW},
		{[]string{"ru_RU.UTF-8"}, En},
		{[]string{"fr-FR", "de"}, En},
		{[]string{"C.UTF-8"}, En},
		{[]string{"zhx"}, En},
	} {
		if got := Detect(c.tags); got != c.want {
			t.Errorf("Detect(%q) = %s, want %s", c.tags, got, c.want)
		}
	}
}

func TestPick(t *testing.T) {
	if Pick(En, "a", "b", "c") != "a" || Pick(Zh, "a", "b", "c") != "b" || Pick(ZhTW, "a", "b", "c") != "c" {
		t.Fatal("Pick chose the wrong text")
	}
}

func TestSimplifiedIn(t *testing.T) {
	if len(simplified) < 200 {
		t.Fatalf("only %d characters in simplified.txt", len(simplified))
	}
	if got := SimplifiedIn("设置网络，設定網路，台北"); got != "设网络" {
		t.Fatalf("SimplifiedIn = %q", got)
	}
	// Characters both scripts write are not in the list.
	if got := SimplifiedIn("台灣 只 公里 皇后 面 系統"); got != "" {
		t.Fatalf("flagged %q", got)
	}
}
