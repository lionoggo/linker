package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func urlEnv(t *testing.T, stdin, url, file string) *Env {
	t.Helper()
	return &Env{Stdin: strings.NewReader(stdin), vals: map[string]any{"url": &url, "url-file": &file}}
}

func TestURLInput(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "sub.txt")
	if err := os.WriteFile(f, []byte("\n  https://example.com/sub?token=x  \nsecond\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, stdin, url, file, want string
	}{
		{"flag", "", "https://a.example/s", "", "https://a.example/s"},
		{"dash reads stdin", "https://b.example/s\n", "-", "", "https://b.example/s"},
		{"file", "", "", f, "https://example.com/sub?token=x"},
		{"file from stdin", "https://c.example/s", "", "-", "https://c.example/s"},
	} {
		got, err := urlInput(urlEnv(t, tc.stdin, tc.url, tc.file), true)
		if err != nil || got != tc.want {
			t.Errorf("%s: %q %v", tc.name, got, err)
		}
	}
	for _, tc := range []struct{ name, stdin, url, file string }{
		{"both", "", "https://a.example", f},
		{"none", "", "", ""},
		{"empty stdin", "\n\n", "-", ""},
		{"missing file", "", "", filepath.Join(dir, "nope")},
	} {
		if _, err := urlInput(urlEnv(t, tc.stdin, tc.url, tc.file), true); err == nil {
			t.Errorf("%s: no error", tc.name)
		}
	}
	if u, err := urlInput(urlEnv(t, "", "", ""), false); u != "" || err != nil {
		t.Errorf("optional: %q %v", u, err)
	}
}

// The address read from stdin reaches the daemon; with none running the
// command gets as far as asking it (exit 6), not a usage error.
func TestSubAddReadsTheAddressFromStdin(t *testing.T) {
	var out, errb strings.Builder
	code := Main([]string{"--home", t.TempDir(), "sub", "add", "--name", "a", "--url", "-"}, strings.NewReader("https://example.com/s\n"), &out, &errb)
	if code != ExitUnavailable {
		t.Fatalf("exit %d %s", code, errb.String())
	}
	errb.Reset()
	code = Main([]string{"--home", t.TempDir(), "sub", "add", "--name", "a"}, strings.NewReader(""), &out, &errb)
	if code != ExitUsage || !strings.Contains(errb.String(), "--url-file") {
		t.Fatalf("no url: exit %d %s", code, errb.String())
	}
}
