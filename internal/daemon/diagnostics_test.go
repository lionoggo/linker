package daemon

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

// The diagnostics report carries the profile's shape and the latest logs
// and events, and none of the secrets: node passwords and UUIDs, share
// links, subscription and module URLs with their tokens, a DoH path, a
// test URL's query or the LAN web password.
func TestDiagnosticsHaveNoSecrets(t *testing.T) {
	const (
		dohPath    = "doh-account-id-0123456789"
		testToken  = "test-url-key-55aa66bb"
		moduleTok  = "module-token-zz99yy88"
		webSecret  = "lan-web-password-31337"
		eventToken = "event-token-qq11ww22"
		ruleTok    = "ruleset-key-77gg88hh"
		nextDNSID  = "a1b2c3"
	)
	s, sink := logService(t)
	s.mu.Lock()
	s.prof.DNS.Remote = []string{"https://dns.example.net/" + dohPath, "1.1.1.1", "tls://" + nextDNSID + ".dns.nextdns.io"}
	s.prof.RuleSets = append(s.prof.RuleSets, profile.RuleSet{Name: "ads-list", URL: "https://lists.example.org/ads.txt?key=" + ruleTok})
	s.prof.TestURL = "https://probe.example.com/generate_204?key=" + testToken
	s.st.Modules = append(s.st.Modules, moduleMeta{Name: "ads", URL: "https://rules.example.com/ads.sgmodule?token=" + moduleTok, Enabled: true})
	s.updateLogSecrets()
	s.lastDiagnosis = &api.Diagnosis{Verdict: "line", Node: "hk", CheckedAt: time.Now()}
	s.mu.Unlock()
	if err := SetWebPassword(s.home, webSecret); err != nil {
		t.Fatal(err)
	}
	sink(core.LogLine{Time: time.Now(), Level: "error", Text: "outbound/shadowsocks[hk]: password " + secretPassword + " rejected by 203.0.113.5"})
	sink(core.LogLine{Time: time.Now(), Level: "info", Text: "vless://" + secretUUID + "@203.0.113.7:443 handshake failed"})
	sink(core.LogLine{Time: time.Now(), Level: "warn", Text: "module fetch https://rules.example.com/ads.sgmodule?token=" + moduleTok + " failed"})
	sink(core.LogLine{Time: time.Now(), Level: "warn", Text: "rule-set ads-list: key " + ruleTok + " expired; dns/quic: h3://" + nextDNSID + ".dns.nextdns.io timeout"})
	sink(core.LogLine{Time: time.Now(), Level: "warn", Text: "outbound/trojan[air-1]: dial tcp 203.0.113.9:443: i/o timeout"})
	s.events.add("subscription", `update "air" failed: Get "https://sub.example.com/`+secretPath+`/api?token=`+secretToken+`"`, "sub.failed",
		map[string]string{"url": "https://other.example.com/?k=" + eventToken, "name": "air"})

	rec := httptest.NewRecorder()
	InProcessHandler(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/diagnostics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("%d: %s", rec.Code, rec.Body)
	}
	jsonOut := rec.Body.String()
	rec = httptest.NewRecorder()
	InProcessHandler(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/diagnostics?format=zip", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("zip: %d %s", rec.Code, rec.Header())
	}
	z, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r)
		r.Close()
		files[f.Name] = string(b)
	}
	if len(files) != 2 || files["diagnostics.json"] == "" || !strings.Contains(files["logs.txt"], "ERROR [core] outbound/shadowsocks[hk]: password *** rejected by server#1") ||
		!strings.Contains(files["logs.txt"], "dial tcp server#3: i/o timeout") {
		t.Fatalf("zip files: %v", files)
	}

	secrets := []string{secretPassword, secretUUID, secretToken, secretSubPass, secretPath, dohPath, testToken, moduleTok, webSecret, eventToken,
		ruleTok, nextDNSID, "203.0.113.5", "203.0.113.7", "203.0.113.9" /* node servers */, "sub.example.com/" + secretPath, "aes-128-gcm"}
	for name, out := range map[string]string{"json": jsonOut, "diagnostics.json": files["diagnostics.json"], "logs.txt": files["logs.txt"]} {
		for _, secret := range secrets {
			if strings.Contains(out, secret) {
				t.Errorf("%s: %q in it:\n%s", name, secret, out)
			}
		}
	}

	var d api.Diagnostics
	if err := json.Unmarshal([]byte(jsonOut), &d); err != nil {
		t.Fatal(err)
	}
	names := func(ns []api.DiagNode) (out []string) {
		for _, n := range ns {
			out = append(out, n.Name+"/"+n.Type+"/"+n.Source)
		}
		return out
	}
	if got := strings.Join(names(d.Profile.Nodes), ","); got != "hk/shadowsocks/profile,Share/vless/profile,air-1/trojan/subscription:air" {
		t.Errorf("nodes: %s", got)
	}
	if len(d.Profile.Groups) != 1 || d.Profile.Groups[0].Members != 2 || len(d.Profile.Subscriptions) != 1 || d.Profile.Subscriptions[0].Nodes != 1 ||
		len(d.Profile.Modules) != 1 || !d.Profile.Modules[0].Remote || d.Profile.Rules != 1 {
		t.Errorf("profile: %+v", d.Profile)
	}
	if !d.Settings.WebPassword || d.Settings.Listen != "127.0.0.1:7890" || d.Settings.DNSRemote[1] != "1.1.1.1" || d.Settings.DNSRemote[2] != "tls://***.dns.nextdns.io" ||
		d.Settings.LogLevel != DefaultLogLevel {
		t.Errorf("settings: %+v", d.Settings)
	}
	if d.Version == "" || d.OS == "" || len(d.Logs) != 5 || len(d.Events) == 0 || d.LastDiagnosis == nil || d.LastDiagnosis.Verdict != "line" {
		t.Errorf("report: version %q os %q, %d logs, %d events, diagnosis %+v", d.Version, d.OS, len(d.Logs), len(d.Events), d.LastDiagnosis)
	}
	// What is not secret stays readable.
	if !strings.Contains(jsonOut, "handshake failed") || !strings.Contains(jsonOut, "dns.example.net") || !strings.Contains(jsonOut, `update \"air\" failed`) {
		t.Errorf("readable parts missing: %s", jsonOut)
	}

	rec = httptest.NewRecorder()
	InProcessHandler(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/diagnostics?format=tar", nil))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("format=tar: %d", rec.Code)
	}
}
