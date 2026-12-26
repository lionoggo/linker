package daemon

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/compile"
)

// Updates go through the line chosen on Home first (Linker's port for its
// own downloads, whatever the rules say: V2EX #333), then the proxy port,
// then directly.
func TestUpdateGoesThroughTheChosenLineFirst(t *testing.T) {
	var lineCalls, proxyCalls, directCalls atomic.Int32
	var lineHangs, proxyHangs atomic.Bool
	var s *Service
	api := func(w http.ResponseWriter) { w.Write([]byte(`{"tag_name":"v9.0.0","assets":[]}`)) }
	line := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lineCalls.Add(1)
		want := "Basic " + base64.StdEncoding.EncodeToString([]byte(compile.FetchUser+":"+s.fetchPass))
		if r.Header.Get("Proxy-Authorization") != want {
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		if lineHangs.Load() {
			<-r.Context().Done()
			return
		}
		api(w)
	}))
	defer line.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyCalls.Add(1)
		if proxyHangs.Load() {
			<-r.Context().Done()
			return
		}
		api(w)
	}))
	defer proxy.Close()
	direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directCalls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer direct.Close()
	on := true
	s, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, HTTPClient: direct.Client(), UpdateAPI: direct.URL + "/api", UpdateSums: direct.URL + "/sums"})
	if err != nil {
		t.Fatal(err)
	}
	s.prof.Listen = strings.TrimPrefix(proxy.URL, "http://")
	lineAddr := strings.TrimPrefix(line.URL, "http://")
	s.fetchVia.Store(&lineAddr)
	s.updateAttemptTimeout = 100 * time.Millisecond
	count := func() [3]int32 { return [3]int32{lineCalls.Swap(0), proxyCalls.Swap(0), directCalls.Swap(0)} }

	// The way the download goes, in order.
	var ways []string
	for _, r := range s.updateClients() {
		ways = append(ways, r.way)
	}
	if strings.Join(ways, ", ") != "via the line chosen on Home, via Linker, " {
		t.Fatalf("download ways: %q", ways)
	}

	// The line answers: nothing else is asked.
	if info := s.UpdateInfo(context.Background(), true); info.Error != "" || info.Latest != "v9.0.0" {
		t.Fatalf("through the line: %+v", info)
	}
	if got := count(); got != [3]int32{1, 0, 0} {
		t.Fatalf("through the line: line, proxy, direct = %v", got)
	}
	if body, err := s.updateGet(context.Background(), direct.URL+"/api"); err != nil || !strings.Contains(string(body), "v9.0.0") {
		t.Fatalf("updateGet: %q, %v", body, err)
	}
	if got := count(); got != [3]int32{1, 0, 0} {
		t.Fatalf("updateGet: line, proxy, direct = %v", got)
	}

	// The line does not answer: the proxy port, by the rules.
	lineHangs.Store(true)
	if info := s.UpdateInfo(context.Background(), true); info.Error != "" || info.Latest != "v9.0.0" {
		t.Fatalf("through the proxy port: %+v", info)
	}
	if got := count(); got != [3]int32{1, 1, 0} {
		t.Fatalf("through the proxy port: line, proxy, direct = %v", got)
	}

	// Neither: directly, and the error names every way.
	proxyHangs.Store(true)
	info := s.UpdateInfo(context.Background(), true)
	want := "GitHub API: via the line chosen on Home: timeout; via Linker: timeout; direct: HTTP 503"
	if !strings.HasPrefix(info.Error, want) {
		t.Fatalf("all ways: %q", info.Error)
	}

	// No line chosen (Home on DIRECT): the proxy port, then directly.
	none := ""
	s.fetchVia.Store(&none)
	if ways := s.linkerWays(); len(ways) != 1 || ways[0].way != wayLinker {
		t.Fatalf("without a line: %+v", ways)
	}
	// Linker off: directly only.
	on = false
	if ways := s.updateClients(); len(ways) != 1 || ways[0].viaLinker {
		t.Fatalf("Linker off: %+v", ways)
	}
}
