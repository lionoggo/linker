package main

import (
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/i18n"
)

func TestDoubleClickText(t *testing.T) {
	for _, l := range []i18n.Lang{i18n.En, i18n.Zh, i18n.ZhTW} {
		if s := doubleClickText(l); !strings.Contains(s, "Linker.exe") || !strings.Contains(s, "linker --help") || strings.Contains(s, "://") {
			t.Errorf("%s: %q", l, s)
		}
	}
	// With arguments it is a command, whoever started it.
	if explainDoubleClick([]string{"status"}) {
		t.Error("a command was taken for a double-click")
	}
}
