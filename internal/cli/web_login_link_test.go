package cli

import (
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

// The human answer of `linker web login-link` says where the page is
// served, or why it is not (#317: an interface that is not there).
func TestHumanWebLoginLink(t *testing.T) {
	for _, c := range []struct {
		in   api.WebLoginLink
		want string
	}{
		{api.WebLoginLink{Path: "/login#code=x", ExpiresIn: 60}, "open http://<router>:<web port>/login#code=x within 60 s; it works once\n"},
		{api.WebLoginLink{Path: "/login#code=x", ExpiresIn: 60, Web: &api.WebServing{Addr: "br-lan:9099", Listening: []string{"192.168.1.1:9099"}}}, "the web UI is on 192.168.1.1:9099\n"},
		{api.WebLoginLink{ExpiresIn: 60, DryRun: true, Web: &api.WebServing{Addr: "br-lan:9099", Error: "no interface named br-lan (waiting for it)"}}, "would make a sign-in link that works once within 60 s\nthe web UI is not served yet (br-lan:9099): no interface named br-lan (waiting for it)\n"},
		{api.WebLoginLink{ExpiresIn: 60, DryRun: true, Web: &api.WebServing{Addr: "lan0:9099", Listening: []string{"10.0.0.1:9099"}, Error: "listen tcp [fd00::1]:9099: bind: address already in use"}}, "the web UI is on 10.0.0.1:9099, not everywhere lan0:9099 asks for: listen tcp"},
	} {
		var b strings.Builder
		humanWebLoginLink(&b, c.in)
		if !strings.Contains(b.String(), c.want) {
			t.Errorf("%+v:\n%q\nwant %q", c.in, b.String(), c.want)
		}
	}
}
