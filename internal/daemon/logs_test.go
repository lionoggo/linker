package daemon

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

func TestLogRing(t *testing.T) {
	r := newLogRing()
	add := func(level, source, text string) { r.add(api.LogEntry{Level: level, Source: source, Text: text}) }
	add("debug", "core", "dns: lookup a.example")
	add("info", "core", "inbound/mixed started")
	add("warn", "linker", "subscription air: fetch failed")
	add("error", "core", "outbound/hk: dial tcp: refused")
	texts := func(l []api.LogEntry) string {
		var out []string
		for _, e := range l {
			out = append(out, e.Text)
		}
		return strings.Join(out, "|")
	}
	if l, next := r.query(0, "", "", "", 10); len(l) != 3 || next != 4 || l[0].ID != 2 {
		t.Fatalf("default info: %s next %d", texts(l), next) // debug is below info
	}
	if l, _ := r.query(0, "trace", "", "", 10); len(l) != 4 {
		t.Fatalf("trace: %s", texts(l))
	}
	if l, _ := r.query(0, "warn", "core", "", 10); texts(l) != "outbound/hk: dial tcp: refused" {
		t.Fatalf("warn core: %s", texts(l))
	}
	if l, _ := r.query(0, "trace", "", "FETCH", 10); texts(l) != "subscription air: fetch failed" {
		t.Fatalf("q: %s", texts(l))
	}
	if l, _ := r.query(2, "trace", "", "", 10); len(l) != 2 || l[0].ID != 3 {
		t.Fatalf("since: %s", texts(l))
	}
	// limit keeps the latest.
	if l, _ := r.query(0, "trace", "", "", 2); texts(l) != "subscription air: fetch failed|outbound/hk: dial tcp: refused" {
		t.Fatalf("limit: %s", texts(l))
	}
	// Bounded by lines and by bytes; numbers keep growing.
	for i := range logMaxLines + 10 {
		add("info", "core", fmt.Sprint("line ", i))
	}
	if len(r.lines) != logMaxLines || r.lines[len(r.lines)-1].ID != int64(4+logMaxLines+10) {
		t.Fatalf("%d lines, last %d", len(r.lines), r.lines[len(r.lines)-1].ID)
	}
	big := strings.Repeat("x", 300<<10)
	for range 5 {
		add("info", "core", big)
	}
	if r.bytes > logMaxBytes {
		t.Fatalf("%d bytes kept", r.bytes)
	}
}

// fakeLogCore is a core that hands lines to its sink.
type fakeLogCore struct {
	fakeCore
	sink *func(core.LogLine)
}

func (c fakeLogCore) SetLogSink(fn func(core.LogLine)) { *c.sink = fn }

const (
	secretPassword = "Pa55-word-for-node-hk"
	secretUUID     = "6a3c2f8e-1b2d-4e5f-9a0b-c1d2e3f4a5b6"
	secretToken    = "tok3n-S3cret-subscription-9f8e7d"
	secretSubPass  = "sub-node-password-77"
	secretPath     = "path-token-abcdefghijklmnop"
)

func logService(t *testing.T) (*Service, func(core.LogLine)) {
	t.Helper()
	home := t.TempDir()
	vless := "vless://" + secretUUID + "@203.0.113.7:443?security=tls#Share"
	prof := fmt.Sprintf(`mode: rule
listen: 127.0.0.1:7890
proxies:
  - {name: hk, type: shadowsocks, server: 203.0.113.5, port: 8388, method: aes-128-gcm, password: %s}
  - {uri: %q}
subscriptions:
  - {name: air, url: "https://sub.example.com/%s/api?token=%s"}
groups:
  - {name: Proxy, type: select, proxies: [hk, Share]}
rules:
  - MATCH,Proxy
`, secretPassword, vless, secretPath, secretToken)
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	cache := fmt.Sprintf("nodes:\n  - {name: air-1, type: trojan, server: 203.0.113.9, port: 443, password: %s}\n", secretSubPass)
	if err := os.MkdirAll(filepath.Join(home, "subscriptions"), 0o700); err != nil {
		t.Fatal(err)
	}
	on := true
	var sink func(core.LogLine)
	s, err := New(Config{Home: home, Core: fakeLogCore{fakeCore: fakeCore{on: &on}, sink: &sink}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.saveSub("air", &subCache{}); err != nil { // where the cache lives
		t.Fatal(err)
	}
	if err := os.WriteFile(s.subPath("air"), []byte(cache), 0o600); err != nil {
		t.Fatal(err)
	}
	delete(s.subs, "air")
	s.mu.Lock()
	s.loadSub("air")
	s.updateLogSecrets()
	s.mu.Unlock()
	if sink == nil {
		t.Fatal("no log sink set on the core")
	}
	return s, sink
}

// Lines are masked as they come in: no password, UUID, subscription URL
// or token reaches the API, whatever line carries them.
func TestLogsMaskSecrets(t *testing.T) {
	s, sink := logService(t)
	lines := []string{
		"outbound/shadowsocks[hk]: password " + secretPassword + " rejected",
		"vless://" + secretUUID + "@203.0.113.7:443 handshake failed",
		"uuid " + secretUUID + " in a config dump",
		`Get "https://sub.example.com/` + secretPath + `/api?token=` + secretToken + `": dial tcp: timeout`,
		"token=" + secretToken + " seen on its own",
		"path segment " + secretPath + " on its own",
		"trojan air-1 password " + secretSubPass,
		"socks5://user:" + secretPassword + "@10.0.0.1:1080 used",
		"https://other.example.com/x?key=abc unrelated link",
	}
	for _, l := range lines {
		sink(core.LogLine{Time: time.Now(), Level: "warn", Text: l})
	}
	rec := httptest.NewRecorder()
	InProcessHandler(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/logs?limit=100", nil))
	out := rec.Body.String()
	for _, secret := range []string{secretPassword, secretUUID, secretToken, secretSubPass, secretPath, "sub.example.com/" + secretPath, "key=abc"} {
		if strings.Contains(out, secret) {
			t.Errorf("%q in %s", secret, out)
		}
	}
	var list api.LogList
	if err := json.Unmarshal([]byte(out), &list); err != nil || len(list.Logs) != len(lines) || list.Level != DefaultLogLevel {
		t.Fatalf("%d lines, level %q, %v: %s", len(list.Logs), list.Level, err, out)
	}
	// What is not secret stays readable.
	if !strings.Contains(out, "handshake failed") || !strings.Contains(out, "https://sub.example.com/…") || !strings.Contains(out, "outbound/shadowsocks[hk]") {
		t.Fatal(out)
	}
	// A secret added later (a new node) is masked from then on.
	link := "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:later-secret-42")) + "@203.0.113.10:8388#Later"
	if _, err := s.ImportNodes(api.ImportRequest{Text: link}); err != nil {
		t.Fatal(err)
	}
	sink(core.LogLine{Time: time.Now(), Level: "warn", Text: "auth later-secret-42 failed"})
	if l := s.Logs(api.LogQuery{Q: "auth"}); len(l.Logs) != 1 || strings.Contains(l.Logs[0].Text, "later-secret-42") {
		t.Fatalf("new secret: %+v", l.Logs)
	}
}

// The level filters lines as they come in; changing it applies at once,
// is kept in state.json (not the profile), and LINKER_CORE_LOG wins.
func TestLogLevelSetting(t *testing.T) {
	s, sink := logService(t)
	line := func(level, text string) { sink(core.LogLine{Time: time.Now(), Level: level, Text: text}) }
	line("debug", "before")
	if l := s.Logs(api.LogQuery{Level: "trace"}); len(l.Logs) != 0 {
		t.Fatalf("debug kept at info: %+v", l.Logs)
	}
	ch, err := s.PatchSettings(api.SettingsPatch{LogLevel: ptr("debug")})
	if err != nil || !ch.Changed {
		t.Fatalf("patch: %+v %v", ch, err)
	}
	line("debug", "after")
	if l := s.Logs(api.LogQuery{Level: "trace"}); len(l.Logs) != 1 || l.Logs[0].Text != "after" || l.Level != "debug" {
		t.Fatalf("debug: %+v", l)
	}
	if s.Settings().LogLevel != "debug" {
		t.Fatal("settings do not say debug")
	}
	b, _ := os.ReadFile(s.statePath())
	p, _ := os.ReadFile(s.profilePath())
	if !strings.Contains(string(b), `"log_level": "debug"`) || strings.Contains(string(p), "log_level") {
		t.Fatalf("stored where? state %s", b)
	}
	if _, err := s.PatchSettings(api.SettingsPatch{LogLevel: ptr("loud")}); err == nil {
		t.Fatal("unknown level taken")
	}
	t.Setenv("LINKER_CORE_LOG", "error")
	s.mu.Lock()
	s.applyLogLevel()
	s.mu.Unlock()
	line("warn", "hidden by the environment")
	if l := s.Logs(api.LogQuery{Q: "hidden"}); len(l.Logs) != 0 || l.Level != "error" {
		t.Fatalf("env: %+v", l)
	}
	// A setting equal to the environment's level is still saved, for when
	// the variable is gone.
	if ch, err := s.PatchSettings(api.SettingsPatch{LogLevel: ptr("error")}); err != nil || !ch.Changed {
		t.Fatalf("patch to the env's level: %+v %v", ch, err)
	}
	s.mu.Lock()
	saved := s.st.LogLevel
	s.mu.Unlock()
	if saved != "error" {
		t.Fatalf("saved %q", saved)
	}
}

// follow=true streams new lines as NDJSON.
func TestLogsFollow(t *testing.T) {
	s, sink := logService(t)
	srv := httptest.NewServer(InProcessHandler(s))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/v1/logs?follow=true&source=core&q=hello", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "application/x-ndjson" {
		t.Fatal(ct)
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		sink(core.LogLine{Time: time.Now(), Level: "info", Text: "not this one"})
		sink(core.LogLine{Time: time.Now(), Level: "info", Text: "hello " + secretPassword})
	}()
	sc := bufio.NewScanner(resp.Body)
	if !sc.Scan() {
		t.Fatal("no line", sc.Err())
	}
	var e api.LogEntry
	if err := json.Unmarshal(sc.Bytes(), &e); err != nil || !strings.HasPrefix(e.Text, "hello ") || strings.Contains(e.Text, secretPassword) || e.Source != "core" {
		t.Fatalf("%s %v", sc.Text(), err)
	}
}

func TestLogQueryErrors(t *testing.T) {
	s, _ := logService(t)
	for _, q := range []string{"level=loud", "source=kernel", "since=-1", "limit=x"} {
		rec := httptest.NewRecorder()
		InProcessHandler(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/logs?"+q, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", q, rec.Code)
		}
	}
}

// Linker's own lines: the log package's timestamp is dropped and the level
// guessed from the words.
func TestLinkerLogWriter(t *testing.T) {
	s, _ := logService(t)
	w := s.LinkerLogWriter()
	fmt.Fprintf(w, "2026/12/03 10:00:00 linkerd: API on http://127.0.0.1:9097\n2026/12/03 10:00:01 subscription air: fetch failed: token=%s\n", secretToken)
	var l api.LogList
	for i := 0; i < 100; i++ {
		if l = s.Logs(api.LogQuery{Source: "linker"}); len(l.Logs) == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(l.Logs) != 2 || l.Logs[0].Text != "linkerd: API on http://127.0.0.1:9097" || l.Logs[0].Level != "info" || l.Logs[1].Level != "warn" || strings.Contains(l.Logs[1].Text, secretToken) {
		t.Fatalf("%+v", l.Logs)
	}
}

// An over-long line neither blocks the log nor is kept whole: it is cut
// (a 2 MB log.Print used to hang every later one), lines written in
// pieces are joined, and later lines still arrive.
func TestLinkerLogWriterLongLines(t *testing.T) {
	s, _ := logService(t)
	logger := log.New(s.LinkerLogWriter(), "", log.LstdFlags)
	done := make(chan struct{})
	go func() {
		logger.Print("huge " + strings.Repeat("y", 2<<20))
		logger.Print("after the huge one")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a 2 MB line blocked the log")
	}
	w := s.LinkerLogWriter()
	fmt.Fprint(w, "split ")
	fmt.Fprint(w, "line\nlast\r\n")
	l := s.Logs(api.LogQuery{Source: "linker"})
	if len(l.Logs) != 4 {
		t.Fatalf("%d lines", len(l.Logs))
	}
	if huge := l.Logs[0].Text; len(huge) > logMaxLine+20 || !strings.HasPrefix(huge, "huge yyy") || !strings.HasSuffix(huge, "…(cut)") {
		t.Fatalf("huge line: %d bytes, ends %q", len(huge), huge[max(0, len(huge)-20):])
	}
	if l.Logs[1].Text != "after the huge one" || l.Logs[2].Text != "split line" || l.Logs[3].Text != "last" {
		t.Fatalf("%q %q %q", l.Logs[1].Text, l.Logs[2].Text, l.Logs[3].Text)
	}
}

// A line a core cut can end in part of a secret, which masking cannot
// recognise: that end is dropped.
func TestCutLineDropsPartialSecret(t *testing.T) {
	s, sink := logService(t)
	text := strings.Repeat("z", 100) + " password " + secretPassword[:8]
	sink(core.LogLine{Time: time.Now(), Level: "warn", Text: text, Cut: true})
	l := s.Logs(api.LogQuery{Q: "zzzz"})
	if len(l.Logs) != 1 || strings.Contains(l.Logs[0].Text, secretPassword[:8]) || !strings.HasSuffix(l.Logs[0].Text, "…(cut)") {
		t.Fatalf("%+v", l.Logs)
	}
}

// Each daemon's log has its own boot, and a cursor past the end (from an
// earlier daemon) reads every line.
func TestLogsBootAndStaleCursor(t *testing.T) {
	s, sink := logService(t)
	sink(core.LogLine{Time: time.Now(), Level: "warn", Text: "one"})
	sink(core.LogLine{Time: time.Now(), Level: "warn", Text: "two"})
	l := s.Logs(api.LogQuery{Since: 99})
	if len(l.Logs) != 2 || l.Boot == "" || l.Next != 2 {
		t.Fatalf("stale cursor: %+v", l)
	}
	other, _ := logService(t)
	if other.Logs(api.LogQuery{}).Boot == l.Boot {
		t.Fatal("two daemons share a boot")
	}
}
