package daemon

import (
	"testing"

	"github.com/chenhg5/linker/internal/compile"
)

func TestTailnetRequestIsClassifiedAsDirect(t *testing.T) {
	if got := viaOf([]string{"DIRECT"}); got != "direct" {
		t.Fatalf("bound tailnet connection classified as %q", got)
	}
	if got := viaOf([]string{compile.TagTailscaleDirect}); got != "proxy" {
		t.Fatalf("user-controlled outbound tag classified as %q", got)
	}
}
