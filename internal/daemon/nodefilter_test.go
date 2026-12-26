package daemon

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

func TestNodeListFilters(t *testing.T) {
	cred := base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:fixture"))
	var body strings.Builder
	for _, n := range []string{"JP 01", "JP 02", "jp 03", "US 01"} {
		body.WriteString("ss://" + cred + "@127.0.0.1:9#" + strings.ReplaceAll(n, " ", "%20") + "\n")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body.String())) }))
	defer srv.Close()
	s, _ := newHistService(t)
	var req api.SubscriptionAdd
	req.Name, req.URL, req.Group, req.Update = "air", srv.URL, "Proxy", true
	if _, err := s.AddSubscription(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	// Home is the profile's own line: another port than the subscription's
	// (a line a subscription serves is not added again).
	if _, err := s.ImportNodes(api.ImportRequest{Text: "ss://" + cred + "@127.0.0.1:10#Home"}); err != nil {
		t.Fatal(err)
	}
	h := InProcessHandler(s)
	get := func(path string) (int, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec.Code, rec.Body.String()
	}
	nodes := func(path string) api.NodeList {
		t.Helper()
		code, b := get(path)
		if code != http.StatusOK {
			t.Fatalf("%s = %d %s", path, code, b)
		}
		var l api.NodeList
		if err := json.Unmarshal([]byte(b), &l); err != nil {
			t.Fatal(err)
		}
		return l
	}
	names := func(l api.NodeList) string {
		var out []string
		for _, n := range l.Nodes {
			out = append(out, n.Name)
		}
		return strings.Join(out, ",")
	}

	if l := nodes("/v1/nodes"); l.Total != 5 || len(l.Nodes) != 5 || l.Truncated {
		t.Fatalf("all: %d %s", l.Total, names(l))
	}
	if l := nodes("/v1/nodes?source=profile"); names(l) != "Home" || l.Total != 1 {
		t.Fatalf("profile: %s", names(l))
	}
	// q matches any case; limit keeps the first and says how many matched.
	if l := nodes("/v1/nodes?source=subscription:air&q=jp&limit=2"); names(l) != "JP 01,JP 02" || l.Total != 3 || !l.Truncated {
		t.Fatalf("jp: %s total %d truncated %v", names(l), l.Total, l.Truncated)
	}
	if l := nodes("/v1/nodes?q=nothing"); len(l.Nodes) != 0 || l.Total != 0 || l.Nodes == nil {
		t.Fatalf("no match: %+v", l)
	}
	if code, b := get("/v1/nodes?source=subscription:nope"); code != http.StatusNotFound || !strings.Contains(b, "subscription:air") {
		t.Fatalf("unknown source: %d %s", code, b)
	}
	if code, _ := get("/v1/nodes?limit=-1"); code != http.StatusBadRequest {
		t.Fatalf("bad limit: %d", code)
	}
	// Secrets stay masked through the filter.
	if code, b := get("/v1/nodes?q=home"); code != http.StatusOK || strings.Contains(b, "fixture") {
		t.Fatalf("secrets: %s", b)
	}

}

func TestBriefStatus(t *testing.T) {
	s, groups, _, _ := newAlertService(t)
	*groups = []core.GroupState{
		{Name: "Proxy", Type: "select", Members: []string{"Auto", "hk", "jp", "us"}, Selected: "Auto"},
		{Name: "Auto", Type: "url-test", Members: []string{"hk", "jp", "us"}, Selected: "hk", Unhealthy: map[string]string{"us": "timeout"}},
	}
	h := InProcessHandler(s)
	get := func(path string) string {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", path, rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	full, b := get("/v1/status"), get("/v1/status?brief=true")
	var st api.Status
	if err := json.Unmarshal([]byte(b), &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Groups) != 2 {
		t.Fatal(st.Groups)
	}
	for _, g := range st.Groups {
		if len(g.Members) != 0 || g.MemberCount == 0 || g.Selected == "" {
			t.Fatalf("brief %s: %+v", g.Name, g)
		}
	}
	if st.Groups[0].MemberCount != 4 || st.Groups[1].Unhealthy["us"] == "" {
		t.Fatalf("brief: %+v", st.Groups)
	}
	if len(b) >= len(full) {
		t.Fatalf("brief is not smaller: %d >= %d", len(b), len(full))
	}
	// The full status still lists members, the core's state is untouched.
	if !strings.Contains(full, `"us"`) || strings.Contains(full, "member_count") || len((*groups)[0].Members) != 4 {
		t.Fatal("full status changed")
	}
}
