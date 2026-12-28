package daemon

import (
	"errors"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/node"
)

// Pasting only lines Linker cannot connect with: the preview says why for
// each, the import refuses with the first reason, and no link is shown.
func TestImportOfOnlySkippedLinesSaysWhy(t *testing.T) {
	s := newGroupService(t)
	const uuid = "8d5b1f3e-2c4a-4f1b-9e7d-6a0c3b2e1f00"
	// Trojan over XHTTP is skipped in every build (VLESS over XHTTP only
	// without with_xhttp).
	text := "trojan://" + uuid + "@ru.example.com:443?type=xhttp&security=reality#RU-XHTTP\ntrojan://" + uuid + "@nl.example.com:443?type=xhttp"
	rev := s.rev
	res, err := s.ImportNodes(api.ImportRequest{Text: text, DryRun: true})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if len(res.Imported) != 0 || len(res.Skipped) != 2 || res.Changed || s.rev != rev {
		t.Fatalf("preview: %+v", res)
	}
	for i, want := range []string{"RU-XHTTP", "trojan line to nl.example.com:443"} {
		if sk := res.Skipped[i]; sk.Item != want || sk.Code != node.SkipXHTTP {
			t.Errorf("skipped %d: %+v, want %q", i, sk, want)
		}
	}
	_, err = s.ImportNodes(api.ImportRequest{Text: text})
	var e *api.Error
	if !errors.As(err, &e) || e.Code != api.CodeBadRequest {
		t.Fatalf("import: %v", err)
	}
	if !strings.HasPrefix(e.Message, "nothing to import: RU-XHTTP: trojan link uses the XHTTP transport") || !strings.HasSuffix(e.Message, "(and 1 more skipped)") || len(e.Details) != 2 {
		t.Errorf("import error: %q %v", e.Message, e.Details)
	}
	if strings.Contains(e.Message+strings.Join(e.Details, ""), uuid[:8]) {
		t.Errorf("the error shows the UUID: %q %v", e.Message, e.Details)
	}
	if s.rev != rev {
		t.Errorf("the profile changed")
	}
}
