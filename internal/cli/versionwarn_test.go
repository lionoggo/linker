package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/client"
	"github.com/chenhg5/linker/internal/version"
)

func TestMuchOlder(t *testing.T) {
	for _, c := range []struct {
		cli, daemon string
		want        bool
	}{
		{"v0.3.30", "v0.4.3", true}, // #315
		{"v0.4.3", "v1.0.0", true},
		{"v0.4.1", "v0.4.3", false}, // a couple of patches: no noise after each update
		{"v0.4.0", "v0.4.5", true},
		{"v0.4.3", "v0.4.3", false},
		{"v0.4.3", "v0.3.30", false}, // a newer command
		{"v0.5.0", "v0.4.9", false},
		{"dev", "v0.4.3", false}, // development builds
		{"v0.4.3", "", false},    // a daemon that does not say
		{"v0.3.30-4-gabc", "v0.4.3", true},
	} {
		if got := muchOlder(c.cli, c.daemon); got != c.want {
			t.Errorf("muchOlder(%q, %q) = %v", c.cli, c.daemon, got)
		}
	}
}

// A linker command much older than Linker says so on stderr, once per
// command, and leaves stdout alone.
func TestWarnOldCLI(t *testing.T) {
	old := version.Version
	defer func() { version.Version = old }()
	daemon := "v0.4.3"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if daemon != "" {
			w.Header().Set(api.VersionHeader, daemon)
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	call := func() *client.Client {
		c := client.NewWith(strings.TrimPrefix(srv.URL, "http://"), "t")
		if err := c.Do(context.Background(), "GET", "/v1/status", nil, nil); err != nil {
			t.Fatal(err)
		}
		return c
	}

	version.Version = "v0.3.30"
	var b strings.Builder
	warnOldCLI(&b, false, call())
	if got := b.String(); !strings.Contains(got, "this linker command is v0.3.30 and Linker is v0.4.3") || !strings.Contains(got, "hint: update the command to v0.4.3") {
		t.Fatalf("text: %q", got)
	}
	b.Reset()
	warnOldCLI(&b, true, call())
	var w map[string]string
	if err := json.Unmarshal([]byte(b.String()), &w); err != nil || w["warning"] != "cli_outdated" || !strings.Contains(w["message"], "v0.4.3") {
		t.Fatalf("json: %q %v", b.String(), err)
	}

	for _, quiet := range []struct{ cli, daemon string }{{"v0.4.2", "v0.4.3"}, {"dev", "v0.4.3"}, {"v0.3.30", ""}} {
		version.Version, daemon = quiet.cli, quiet.daemon
		b.Reset()
		warnOldCLI(&b, false, call())
		if b.Len() != 0 {
			t.Errorf("%s against %q: %q", quiet.cli, quiet.daemon, b.String())
		}
	}
	b.Reset()
	warnOldCLI(&b, false, nil) // a command that did not talk to Linker
	if b.Len() != 0 {
		t.Fatalf("no client: %q", b.String())
	}
}
