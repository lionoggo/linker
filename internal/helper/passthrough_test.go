package helper

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/remote"
)

// probingCore is a core that can check services and probe groups.
type probingCore struct {
	fakeCore
	probed  []string
	grouped []string
}

func (c *probingCore) Probe(_ context.Context, outbound string, req core.ProbeRequest) (core.ProbeResponse, error) {
	c.probed = append(c.probed, outbound+" "+req.URL)
	return core.ProbeResponse{Status: 200, FinalURL: req.URL, Body: []byte("ok")}, nil
}

func (c *probingCore) ProbeGroup(_ context.Context, group, dest string, dryRun bool) (core.GroupProbe, error) {
	c.grouped = append(c.grouped, group+" "+dest)
	return core.GroupProbe{Group: group, Dest: dest}, nil
}

// #315: with the core in the Linker Helper (enhanced mode, or handed over
// for an update), every service check failed at once with "core cannot
// check services": the Helper's wrapper did not pass Probe on. Service
// checks and group probes now reach the core through the Helper.
func TestHelperPassesServiceChecksAndGroupProbes(t *testing.T) {
	c := &probingCore{}
	server := httptest.NewServer(remote.Handler(&filtered{Core: c}))
	defer server.Close()
	post := func(path, body string) int {
		t.Helper()
		res, err := http.Post(server.URL+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}

	res, err := http.Post(server.URL+"/probe", "application/json",
		strings.NewReader(`{"Outbound":"TW home","Req":{"method":"GET","url":"https://chatgpt.com/"}}`))
	if err != nil {
		t.Fatal(err)
	}
	var got core.ProbeResponse
	if err := json.NewDecoder(res.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 || got.Status != 200 || string(got.Body) != "ok" {
		t.Fatalf("probe through the Helper: %d %+v", res.StatusCode, got)
	}
	if len(c.probed) != 1 || c.probed[0] != "TW home https://chatgpt.com/" {
		t.Fatalf("the core was asked %q", c.probed)
	}
	// What a check may ask for is still checked in the Helper.
	if code := post("/probe", `{"Outbound":"TW home","Req":{"method":"POST","url":"https://chatgpt.com/"}}`); code == 200 || len(c.probed) != 1 {
		t.Fatalf("a POST probe went through: %d %q", code, c.probed)
	}

	if code := post("/group-probe", `{"Group":"Smart","Dest":"example.com"}`); code != 200 || len(c.grouped) != 1 || c.grouped[0] != "Smart example.com" {
		t.Fatalf("group probe through the Helper: %d %q", code, c.grouped)
	}
}

// A core without them still gets a clear answer, not a crash.
func TestHelperWithoutProbesSaysSo(t *testing.T) {
	server := httptest.NewServer(remote.Handler(&filtered{Core: &fakeCore{}}))
	defer server.Close()
	res, err := http.Post(server.URL+"/probe", "application/json",
		strings.NewReader(`{"Outbound":"x","Req":{"method":"GET","url":"https://chatgpt.com/"}}`))
	if err != nil {
		t.Fatal(err)
	}
	var e struct{ Error string }
	_ = json.NewDecoder(res.Body).Decode(&e)
	res.Body.Close()
	if res.StatusCode == 200 || !strings.Contains(e.Error, "cannot check services") {
		t.Fatalf("%d %q", res.StatusCode, e.Error)
	}
}
