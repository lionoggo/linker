//go:build !(with_tailscale && with_gvisor)

package singbox

// tailnetBuilt: this build has no Tailscale endpoint (a config with one
// fails to check with the upstream "not included in this build").
const tailnetBuilt = false
