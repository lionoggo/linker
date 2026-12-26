package daemon

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	if len(files) != 3 || files["diagnostics.json"] == "" || files["heap.pprof"] == "" || !strings.Contains(files["logs.txt"], "ERROR [core] outbound/shadowsocks[hk]: password *** rejected by server#1") ||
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

func TestReadCrashLogKeepsTheEnd(t *testing.T) {
	home := t.TempDir()
	if got := readCrashLog(home); got != "" {
		t.Fatalf("no crash.log: %q", got)
	}
	body := strings.Repeat("x", crashLogMax) + "fatal error: the end\n"
	if err := os.WriteFile(filepath.Join(home, "crash.log"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	got := readCrashLog(home)
	if len(got) != crashLogMax || !strings.HasSuffix(got, "fatal error: the end\n") {
		t.Fatalf("got %d bytes, suffix ok %v", len(got), strings.HasSuffix(got, "fatal error: the end\n"))
	}
}

// The desktop app's hang.log goes into the report like crash.log: its end,
// cleaned the same way, and hang.txt in the zip.
func TestDiagnosticsHang(t *testing.T) {
	s, _ := logService(t)
	s.mu.Lock()
	s.updateLogSecrets()
	s.mu.Unlock()
	body := "=== 2026-01-02T03:04:05Z: the UI thread has not answered for 31s ===\ngoroutine 1 [semacquire]:\nmain.(*mainWindow).ensure(...) dial 203.0.113.5:443 password " + secretPassword + "\n"
	if err := os.WriteFile(filepath.Join(s.home, "hang.log"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	d := s.Diagnostics()
	if !strings.Contains(d.Hang, "the UI thread has not answered for 31s") || !strings.Contains(d.Hang, "main.(*mainWindow).ensure") {
		t.Fatalf("hang: %q", d.Hang)
	}
	if strings.Contains(d.Hang, secretPassword) || strings.Contains(d.Hang, "203.0.113.5") {
		t.Fatalf("hang not cleaned: %q", d.Hang)
	}
	rec := httptest.NewRecorder()
	InProcessHandler(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/diagnostics?format=zip", nil))
	z, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range z.File {
		found = found || f.Name == "hang.txt"
	}
	if !found {
		t.Fatal("no hang.txt in the zip")
	}
}

// helperLogsCore is a core whose Linker Helper hands over logs (or says
// it is too old to).
type helperLogsCore struct {
	core.Core
	logs core.HelperLogs
	err  error
}

func (c helperLogsCore) HelperLogs(context.Context) (core.HelperLogs, error) { return c.logs, c.err }

// The Helper's crash.log and helper.log go into the report, cleaned like
// the rest, and into the zip; an old Helper is named, not an error.
func TestDiagnosticsHelperLogs(t *testing.T) {
	s, _ := logService(t)
	s.mu.Lock()
	s.updateLogSecrets()
	s.mu.Unlock()
	mod := time.Date(2026, 12, 21, 2, 5, 28, 0, time.UTC)
	s.core = helperLogsCore{Core: s.core, logs: core.HelperLogs{
		Crash: "fatal error: concurrent map read and map write\ngoroutine 9 [running]:\nnet.dial 203.0.113.5:8388 " + secretPassword + "\n", CrashModified: &mod,
		Log: "linker helper: starting pid 7, revision abc\nlinker helper: stopped with error: dial 203.0.113.5:8388\n",
	}}
	d := s.Diagnostics()
	if !strings.Contains(d.HelperCrash, "concurrent map read and map write") || d.HelperCrashModified == nil || !d.HelperCrashModified.Equal(mod) {
		t.Fatalf("helper crash: %q at %v", d.HelperCrash, d.HelperCrashModified)
	}
	if !strings.Contains(d.HelperLog, "starting pid 7") {
		t.Fatalf("helper log: %q", d.HelperLog)
	}
	for _, text := range []string{d.HelperCrash, d.HelperLog} {
		if strings.Contains(text, secretPassword) || strings.Contains(text, "203.0.113.5") {
			t.Fatalf("not cleaned: %q", text)
		}
	}
	rec := httptest.NewRecorder()
	InProcessHandler(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/diagnostics?format=zip", nil))
	z, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range z.File {
		names[f.Name] = true
	}
	if !names["helper-crash.txt"] || !names["helper-log.txt"] {
		t.Fatalf("zip: %v", names)
	}

	s.core = helperLogsCore{Core: s.core.(helperLogsCore).Core, err: core.ErrHelperTooOld}
	d = s.Diagnostics()
	if d.HelperCrash != "" || d.HelperLog != "" || !strings.Contains(d.HelperLogsError, "update Linker") {
		t.Fatalf("old Helper: crash %q log %q error %q", d.HelperCrash, d.HelperLog, d.HelperLogsError)
	}
	// No Helper answering: nothing, and no error in the report.
	s.core = helperLogsCore{Core: s.core.(helperLogsCore).Core, err: errors.New("dial unix: no such file")}
	if d = s.Diagnostics(); d.HelperLogsError != "" || d.HelperCrash != "" {
		t.Fatalf("no Helper: %+v", d.HelperLogsError)
	}
}
