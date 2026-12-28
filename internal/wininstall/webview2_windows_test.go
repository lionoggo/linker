package wininstall

import (
	"os"
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestWebView2Installed(t *testing.T) {
	t.Setenv("WEBVIEW2_BROWSER_EXECUTABLE_FOLDER", "")
	if os.Getenv("GITHUB_ACTIONS") == "true" && !WebView2Installed() {
		t.Error("GitHub's Windows machines have WebView2; it was not found")
	}
	if webView2Value(registry.CURRENT_USER, `Software\LinkerTest-no-such-key`, "pv") {
		t.Error("a missing key counts as installed")
	}
	old := webView2Clients
	t.Cleanup(func() { webView2Clients = old })
	webView2Clients = []string{"{00000000-0000-0000-0000-000000000000}"}
	if WebView2Installed() {
		t.Error("found with no client installed")
	}
	t.Setenv("WEBVIEW2_BROWSER_EXECUTABLE_FOLDER", `C:\webview2`)
	if !WebView2Installed() {
		t.Error("the person's own copy is ignored")
	}
}
