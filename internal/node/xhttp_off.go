//go:build !with_xhttp

package node

// XHTTPBuilt reports whether this build runs XHTTP lines (the with_xhttp
// tag). Without it, links and Clash proxies using XHTTP are skipped with
// SkipXHTTP instead of imported.
const XHTTPBuilt = false
