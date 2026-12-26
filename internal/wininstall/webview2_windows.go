package wininstall

import (
	"os"

	"golang.org/x/sys/windows/registry"
)

// webView2Clients are the WebView2 Runtime and the Edge preview channels
// that can stand in for it, as Edge's updater names them.
var webView2Clients = []string{
	"{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}", // the Runtime
	"{2CD8A007-E189-409D-A2C8-9AF4EF3C72AA}", // Beta
	"{0D50BFEC-CD6A-4F9A-964C-C7416E3ACB10}", // Dev
	"{65C35B14-6C1D-4122-AC46-7148CC9D6497}", // Canary
}

// WebView2Installed reports whether Windows has Microsoft's WebView2, which
// draws the app's window. Some Windows 10 machines do not.
func WebView2Installed() bool {
	if os.Getenv("WEBVIEW2_BROWSER_EXECUTABLE_FOLDER") != "" {
		return true // a copy the person points at
	}
	for _, id := range webView2Clients {
		for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
			// ClientState's EBWebView is what the loader itself reads;
			// Clients' pv is what Microsoft documents.
			if webView2Value(root, `Software\Microsoft\EdgeUpdate\ClientState\`+id, "EBWebView") ||
				webView2Value(root, `Software\Microsoft\EdgeUpdate\Clients\`+id, "pv") {
				return true
			}
		}
	}
	return false
}

func webView2Value(root registry.Key, path, name string) bool {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE|registry.WOW64_32KEY)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(name)
	return err == nil && v != "" && v != "0.0.0.0"
}
