package singbox

import (
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/route"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/trafficcontrol"
	R "github.com/sagernet/sing-box/route/rule"
)

func TestProcessExplanationMatchesEmbeddedCoreExactly(t *testing.T) {
	for _, tc := range []struct{ name, base string }{{"Google Chrome Helper", "Google Chrome Helper (Aperitif)"}, {"Google Chrome Helper (Aperitif)", "Google Chrome Helper (Aperitif)"}, {"Google Chrome Helper (Aperitif Renderer)", "Google Chrome Helper (Aperitif Renderer)"}, {"helper", "Helper"}, {"helper", "helper.exe"}, {"helper.exe", "helper.exe"}} {
		path := filepath.Join("fixtures", tc.base)
		item := R.NewProcessItem([]string{tc.name})
		actual := item.Match(&adapter.InboundContext{ProcessInfo: &adapter.ConnectionOwner{ProcessPath: path}})
		p, err := profile.Parse([]byte("rules:\n - PROCESS-NAME," + tc.name + ",REJECT\n - MATCH,DIRECT\n"))
		if err != nil {
			t.Fatal(err)
		}
		r, err := p.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		ex, err := route.Explain(r, route.Request{Host: "example.invalid", Process: path}, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if (ex.Policy == profile.PolicyReject) != actual {
			t.Fatalf("explanation disagrees for %q with %q", tc.name, tc.base)
		}
	}
}

func TestProcessDecorationKeepsRealHelperNames(t *testing.T) {
	p := filepath.Join(t.TempDir(), "Google Chrome Helper (Aperitif)")
	if err := os.WriteFile(p, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if stripUser(p) != p {
		t.Fatal("real parenthesized executable was shortened")
	}
	u, err := user.Current()
	if err != nil {
		t.Skip("account identity unavailable")
	}
	if _, err := strconv.ParseUint(u.Uid, 10, 32); err == nil {
		if stripUser(p+" ("+u.Uid+")") != p {
			t.Fatal("numeric account decoration remained")
		}
	}
	if _, err := user.Lookup(u.Username); err == nil && stripUser(p+" ("+u.Username+")") != p {
		t.Fatal("account decoration remained")
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if stripUser(p) != p {
		t.Fatal("a missing helper path was treated as a username")
	}
	md := tracked("example.invalid", 1)
	md.Metadata.ProcessInfo = &adapter.ConnectionOwner{ProcessPath: p}
	log := newClosedLog()
	log.sync([]*trafficcontrol.TrackerMetadata{md}, nil)
	cs, _ := log.since(0)
	if len(cs) != 1 || cs[0].Process != p {
		t.Fatal("history lost the raw process identity")
	}
}
