package daemon

import (
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/sysproxy"
)

// Changes carry a summary code and values, and the English summary the
// CLI and MCP print is exactly what it was before codes.
func TestChangeSummaryCodes(t *testing.T) {
	s := newGroupService(t)
	check := func(ch api.Change, err error, code, text string, args map[string]string) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if ch.SummaryCode != code || ch.Summary != text || !maps.Equal(ch.SummaryArgs, args) {
			t.Fatalf("got %q %q %v, want %q %q %v", ch.SummaryCode, ch.Summary, ch.SummaryArgs, code, text, args)
		}
	}
	ch, err := s.AddRule(api.RuleAdd{Rule: "DOMAIN,a.example,DIRECT"})
	check(ch, err, api.SumRuleAdded, `rule "DOMAIN,a.example,DIRECT" added at 0`, map[string]string{"rule": "DOMAIN,a.example,DIRECT", "pos": "0"})
	ch, err = s.SetVia(api.Via{Name: "hk", Via: "jp"})
	check(ch, err, api.SumViaSet, `"hk" connects via "jp"`, map[string]string{"name": "hk", "via": "jp"})
	ch, err = s.SetNickname(api.Nickname{Name: "hk", Nickname: "Hong Kong"})
	check(ch, err, api.SumNickname, `"hk" is shown as "Hong Kong"`, map[string]string{"name": "hk", "nickname": "Hong Kong"})
	ch, err = s.SetGroup(api.GroupSet{Group: profile.Group{Name: "Spare", Type: profile.GroupSelect, Proxies: []string{"jp"}}})
	check(ch, err, api.SumGroupSet, "group Spare set", map[string]string{"name": "Spare"})
	ch, err = s.PatchSettings(api.SettingsPatch{})
	check(ch, err, api.SumSettingsUnchanged, "settings unchanged", nil)
	ch, err = s.SetMode(api.ModeRequest{Mode: profile.ModeGlobal, DryRun: true})
	check(ch, err, api.SumModeSet, "mode -> global", map[string]string{"mode": "global"})
}

// A mode the API does not know is a bad request naming the modes, not an
// invalid profile (whose suggestion is to run linker profile check).
func TestSetModeRefusesUnknownMode(t *testing.T) {
	s := newGroupService(t)
	_, err := s.SetMode(api.ModeRequest{Mode: "turbo"})
	var e *api.Error
	if !errors.As(err, &e) || e.Code != api.CodeBadRequest || !strings.Contains(e.Suggestion, "rule, global or direct") || strings.Contains(e.Suggestion, "profile check") {
		t.Fatalf("%#v", err)
	}
}

// Known problems carry a reason code and values; the error code (and so
// the CLI's exit code) and message stay as they were.
func TestErrorReasonCodes(t *testing.T) {
	s := newGroupService(t)
	want := func(err error, category, code string, args map[string]string) *api.Error {
		t.Helper()
		var e *api.Error
		if !errors.As(err, &e) || e.Code != category || e.ReasonCode != code || !maps.Equal(e.ReasonArgs, args) {
			t.Fatalf("error %#v, want %s %s %v", err, category, code, args)
		}
		return e
	}
	_, err := s.RemoveGroup(api.GroupRemove{Name: "Proxy"})
	e := want(err, api.CodeInvalid, api.ReasonGroupInUse, map[string]string{"name": "Proxy", "count": "1"})
	if len(e.Details) != 1 {
		t.Fatalf("details %v", e.Details)
	}
	_, err = s.RemoveGroup(api.GroupRemove{Name: "Nope"})
	want(err, api.CodeNotFound, api.ReasonGroupNotFound, map[string]string{"name": "Nope"})
	_, err = s.SetNickname(api.Nickname{Name: "nope", Nickname: "x"})
	want(err, api.CodeNotFound, api.ReasonNodeNotFound, map[string]string{"name": "nope"})
	if _, err := s.SetVia(api.Via{Name: "hk", Via: "jp"}); err != nil {
		t.Fatal(err)
	}
	_, err = s.SetVia(api.Via{Name: "jp", Via: "hk"})
	e = want(err, api.CodeInvalid, api.ReasonViaCycle, nil)
	if e.Message == "" || !errors.Is(profileCycle(t), profile.ErrCycle) {
		t.Fatalf("cycle message %q", e.Message)
	}
	want(sysErr(sysproxy.ErrUnsupported), api.CodeUnsupported, api.ReasonSysProxyNA, nil)
}

// profileCycle is a cycle error as the profile reports it.
func profileCycle(t *testing.T) error {
	t.Helper()
	p, err := profile.Parse([]byte(groupProfile + "via: {hk: jp, jp: hk}\n"))
	if err == nil {
		_, err = p.Resolve(nil)
	}
	if err == nil {
		t.Fatal("no cycle error")
	}
	return err
}

// A failed subscription fetch says why, when adding it and as the
// stored last error.
func TestSubscriptionFetchReasons(t *testing.T) {
	s := newGroupService(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gone":
			http.NotFound(w, r)
		case "/page":
			io.WriteString(w, "<html>not a subscription</html>")
		default:
			io.WriteString(w, "socks5://127.0.0.1:1080#a\n")
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	for _, c := range []struct {
		path, code string
		args       map[string]string
	}{
		{"/gone", api.ReasonSubHTTP, map[string]string{"status": "404"}},
		{"/page", api.ReasonSubFormatHTML, nil}, // what came back
	} {
		_, err := s.AddSubscription(ctx, api.SubscriptionAdd{Subscription: profile.Subscription{Name: "x", URL: srv.URL + c.path}, Update: true})
		var e *api.Error
		if !errors.As(err, &e) || e.ReasonCode != c.code || !maps.Equal(e.ReasonArgs, c.args) {
			t.Fatalf("%s: %#v", c.path, err)
		}
	}
	// Unreachable: nothing listens there any more.
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()
	_, err := s.AddSubscription(ctx, api.SubscriptionAdd{Subscription: profile.Subscription{Name: "x", URL: deadURL + "/sub"}, Update: true})
	var e *api.Error
	if !errors.As(err, &e) || e.ReasonCode != api.ReasonSubNetwork {
		t.Fatalf("unreachable: %#v", err)
	}

	// Added fine, then its address goes away: the update result and the
	// subscription's last error say HTTP 404.
	if _, err := s.AddSubscription(ctx, api.SubscriptionAdd{Subscription: profile.Subscription{Name: "air", URL: srv.URL + "/sub"}, Update: true}); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	for i := range s.prof.Subscriptions {
		if s.prof.Subscriptions[i].Name == "air" {
			s.prof.Subscriptions[i].URL = srv.URL + "/gone"
		}
	}
	s.mu.Unlock()
	res, err := s.UpdateSubscriptions(ctx, []string{"air"})
	if err != nil || len(res) != 1 || res[0].ErrorCode != api.ReasonSubHTTP || res[0].ErrorArgs["status"] != "404" || res[0].Error != "HTTP 404 Not Found" {
		t.Fatalf("update: %+v %v", res, err)
	}
	for _, info := range s.Subscriptions(false) {
		if info.Name == "air" && (info.LastErrorCode != api.ReasonSubHTTP || info.LastErrorArgs["status"] != "404") {
			t.Fatalf("stored: %+v", info)
		}
	}
}
