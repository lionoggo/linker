package integration

import (
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/cli"
	"github.com/chenhg5/linker/internal/route"
)

func TestRuleTypesThroughCLIAndAPI(t *testing.T) {
	h := newHarness(t)
	var ch api.Change
	h.ok(&ch, "rule", "add", "--rule", "AND,((SRC-PORT,50000-51000),(PROTOCOL,HTTPS)),REJECT")
	var ex route.Explanation
	h.ok(&ex, "route", "explain", "--host", "example.com", "--src-port", "50500", "--protocol", "HTTPS", "--verbose")
	if ex.Policy != "REJECT" || len(ex.Uncertain) != 0 {
		t.Fatalf("explain new inputs %+v", ex)
	}
	h.ok(&ex, "route", "explain", "--host", "example.com", "--src-port", "50500", "--verbose")
	if len(ex.Uncertain) != 1 || !strings.Contains(ex.Uncertain[0].Note, "protocol") {
		t.Fatalf("missing protocol %+v", ex)
	}
	h.ok(&ch, "rule", "add", "--rule", "IP-ASN,13335,DIRECT", "--position", "0")
	if len(ch.Warnings) == 0 {
		t.Fatal("missing ASN data should warn while accepting profile")
	}
	h.ok(&ex, "route", "explain", "--host", "1.1.1.1", "--src-port", "50500", "--protocol", "HTTPS")
	if len(ex.Uncertain) != 1 || !strings.Contains(ex.Uncertain[0].Note, "ASN") {
		t.Fatalf("missing ASN data %+v", ex)
	}
	code, _, errs := h.run("rule", "add", "--rule", "NOT,((USER-AGENT,Chrome)),DIRECT")
	if code != cli.ExitUsage || !strings.Contains(errs, "MITM") {
		t.Fatalf("USER-AGENT exit=%d error=%s", code, errs)
	}
}
